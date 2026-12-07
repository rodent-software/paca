// Package cache defines the platform-neutral step cache used by Paca image
// builds. It keys a normalized build step by its parent snapshot and inputs,
// and stores the resulting build-volume snapshot by digest.
package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"rodent.software/paca/internal/artifact"
)

// Key identifies one cacheable step. Inputs are content digests that affect
// the result: copied context, secret fingerprints, and any other build input.
type Key struct {
	Parent   artifact.Digest   `json:"parent"`
	Step     artifact.Digest   `json:"step"`
	Platform string            `json:"platform"`
	Builder  string            `json:"builder"`
	Inputs   []artifact.Digest `json:"inputs,omitempty"`
}

// Digest returns the content address of the normalized key.
func (k Key) Digest() (artifact.Digest, error) {
	if k.Parent == "" || k.Step == "" || k.Platform == "" || k.Builder == "" {
		return "", errors.New("cache key needs parent, step, platform and builder")
	}
	inputs := append([]artifact.Digest(nil), k.Inputs...)
	sort.Slice(inputs, func(i, j int) bool { return inputs[i] < inputs[j] })
	normalized := Key{
		Parent:   k.Parent,
		Step:     k.Step,
		Platform: k.Platform,
		Builder:  k.Builder,
		Inputs:   inputs,
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return artifact.FromBytes(data), nil
}

// DigestJSON returns the content digest of a normalized, JSON-serializable
// value. Builders use it to turn a step description into the Step field of a
// Key.
func DigestJSON(value any) (artifact.Digest, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return artifact.FromBytes(data), nil
}

// Entry maps a key digest to a snapshot manifest digest.
type Entry struct {
	Key      artifact.Digest   `json:"key"`
	Snapshot artifact.Digest   `json:"snapshot"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Store persists cache entries. It is deliberately separate from
// artifact.Store: snapshot blobs and manifests live in the artifact store,
// while this small index maps a step key to the snapshot to restore.
type Store interface {
	Lookup(ctx context.Context, key Key) (Entry, bool, error)
	Put(ctx context.Context, key Key, entry Entry) error
	Delete(ctx context.Context, key Key) error
}

// Snapshotter saves and restores a build volume. Linux, macOS and Windows
// provide their own implementation; the cache algorithm does not depend on
// the hypervisor or disk format.
type Snapshotter interface {
	Snapshot(ctx context.Context, runDir string) (artifact.Digest, error)
	Restore(ctx context.Context, snapshot artifact.Digest, runDir string) error
}

// ParentSnapshotter is an optional specialization for stores that can produce
// an incremental child snapshot from a known parent state.
type ParentSnapshotter interface {
	SnapshotChild(ctx context.Context, runDir string, parent artifact.Digest) (artifact.Digest, error)
}

// LocalStore is a filesystem-backed cache index. Snapshot bytes remain in the
// artifact store; this only stores small JSON entries under <root>/keys.
type LocalStore struct {
	Root string

	mu sync.Mutex
}

// NewLocalStore creates or opens a cache index.
func NewLocalStore(root string) (*LocalStore, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(absolute, "keys"), 0o755); err != nil {
		return nil, err
	}
	return &LocalStore{Root: absolute}, nil
}

var _ Store = (*LocalStore)(nil)

func (s *LocalStore) path(key artifact.Digest) string {
	return filepath.Join(s.Root, "keys", key.Hex()+".json")
}

// Lookup reads a cache entry. A missing entry is not an error.
func (s *LocalStore) Lookup(_ context.Context, key Key) (Entry, bool, error) {
	digest, err := key.Digest()
	if err != nil {
		return Entry{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, err
	}
	var entry Entry
	if err := json.Unmarshal(data, &entry); err != nil {
		return Entry{}, false, fmt.Errorf("cache entry %s: %w", digest, err)
	}
	if entry.Key != digest {
		return Entry{}, false, fmt.Errorf("cache entry %s names key %s", digest, entry.Key)
	}
	if entry.Snapshot == "" {
		return Entry{}, false, fmt.Errorf("cache entry %s has no snapshot", digest)
	}
	return entry, true, nil
}

// Put writes a cache entry atomically.
func (s *LocalStore) Put(_ context.Context, key Key, entry Entry) error {
	digest, err := key.Digest()
	if err != nil {
		return err
	}
	if entry.Snapshot == "" {
		return errors.New("cache entry needs a snapshot")
	}
	entry.Key = digest
	data, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp, err := os.CreateTemp(filepath.Join(s.Root, "keys"), ".entry-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.path(digest))
}

// Delete removes a cache entry.
func (s *LocalStore) Delete(_ context.Context, key Key) error {
	digest, err := key.Digest()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = os.Remove(s.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// StepCache combines the cache index with a backend snapshotter.
type StepCache struct {
	Store     Store
	Snapshots Snapshotter
}

// Lookup returns the snapshot for a step when it is cached.
func (c StepCache) Lookup(ctx context.Context, key Key) (Entry, bool, error) {
	if c.Store == nil {
		return Entry{}, false, nil
	}
	return c.Store.Lookup(ctx, key)
}

// Save snapshots the build volume after a successful step and records it.
func (c StepCache) Save(ctx context.Context, key Key, runDir string, metadata map[string]string) (Entry, error) {
	if c.Store == nil || c.Snapshots == nil {
		return Entry{}, errors.New("step cache needs a store and snapshotter")
	}
	var snapshot artifact.Digest
	var err error
	if parent, ok := c.Snapshots.(ParentSnapshotter); ok {
		snapshot, err = parent.SnapshotChild(ctx, runDir, key.Parent)
	} else {
		snapshot, err = c.Snapshots.Snapshot(ctx, runDir)
	}
	if err != nil {
		return Entry{}, err
	}
	entry := Entry{Snapshot: snapshot, Metadata: metadata}
	if err := c.Store.Put(ctx, key, entry); err != nil {
		return Entry{}, err
	}
	digest, err := key.Digest()
	if err != nil {
		return Entry{}, err
	}
	entry.Key = digest
	return entry, nil
}

// Restore materializes a cached snapshot into a build directory.
func (c StepCache) Restore(ctx context.Context, entry Entry, runDir string) error {
	if c.Snapshots == nil {
		return errors.New("step cache has no snapshotter")
	}
	if entry.Snapshot == "" {
		return errors.New("cache entry has no snapshot")
	}
	return c.Snapshots.Restore(ctx, entry.Snapshot, runDir)
}

// TreeDigest is a small helper for build inputs that are files or directories.
// It hashes relative paths, file modes, symlink targets and file content.
func TreeDigest(root string) (artifact.Digest, error) {
	return TreeDigestExcluding(root)
}

// TreeDigestExcluding hashes a tree while omitting the given absolute paths.
// It is used for the build context, where Paca's own lockfile must not feed
// back into the next build's digest.
func TreeDigestExcluding(root string, exclude ...string) (artifact.Digest, error) {
	excluded := make(map[string]bool, len(exclude))
	for _, path := range exclude {
		if path == "" {
			continue
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		excluded[absolute] = true
	}
	hash := sha256.New()
	entries := make([]string, 0)
	err := filepath.Walk(root, func(current string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		absolute, err := filepath.Abs(current)
		if err != nil {
			return err
		}
		if excluded[absolute] {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		entries = append(entries, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(entries)
	for _, relative := range entries {
		current := filepath.Join(root, filepath.FromSlash(relative))
		info, err := os.Lstat(current)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00", relative, info.Mode())
		switch {
		case info.Mode().IsRegular():
			file, err := os.Open(current)
			if err != nil {
				return "", err
			}
			if _, err := fmt.Fprintf(hash, "size=%d\x00", info.Size()); err != nil {
				file.Close()
				return "", err
			}
			if _, err := file.WriteTo(hash); err != nil {
				file.Close()
				return "", err
			}
			file.Close()
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(current)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(hash, "link=%s\x00", link)
		}
	}
	return artifact.Digest("sha256:" + hex.EncodeToString(hash.Sum(nil))), nil
}
