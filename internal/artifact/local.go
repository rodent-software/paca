package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned when a blob or manifest is absent.
var ErrNotFound = errors.New("artifact not found")

// LocalStore stores Paca blobs and manifests under a local directory.
//
// The layout is:
//
//	<root>/blobs/sha256/<hex>
//	<root>/manifests/sha256/<hex>.json
//	<root>/tags/<name-hash>.json
type LocalStore struct {
	Root string

	mu sync.Mutex
}

// NewLocalStore opens or creates a local artifact store.
func NewLocalStore(root string) (*LocalStore, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{
		filepath.Join(absolute, "blobs", "sha256"),
		filepath.Join(absolute, "manifests", "sha256"),
		filepath.Join(absolute, "tags"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	return &LocalStore{Root: absolute}, nil
}

var _ Store = (*LocalStore)(nil)

func (s *LocalStore) blobPath(digest Digest) string {
	return filepath.Join(s.Root, "blobs", "sha256", digest.Hex())
}

func (s *LocalStore) manifestPath(digest Digest) string {
	return filepath.Join(s.Root, "manifests", "sha256", digest.Hex()+".json")
}

// Stat returns a blob's size.
func (s *LocalStore) Stat(_ context.Context, digest Digest) (BlobInfo, error) {
	if _, err := ParseDigest(string(digest)); err != nil {
		return BlobInfo{}, err
	}
	info, err := os.Stat(s.blobPath(digest))
	if errors.Is(err, os.ErrNotExist) {
		return BlobInfo{}, ErrNotFound
	}
	if err != nil {
		return BlobInfo{}, err
	}
	return BlobInfo{Digest: digest, Size: info.Size()}, nil
}

type sectionReadCloser struct {
	file   *os.File
	reader io.Reader
}

func (s *sectionReadCloser) Read(p []byte) (int, error) { return s.reader.Read(p) }
func (s *sectionReadCloser) Close() error               { return s.file.Close() }

// Open opens a blob, optionally restricted to a byte range. A negative length
// means "to the end".
func (s *LocalStore) Open(_ context.Context, digest Digest, offset, length int64) (io.ReadCloser, error) {
	if _, err := ParseDigest(string(digest)); err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, fmt.Errorf("negative blob offset")
	}
	file, err := os.Open(s.blobPath(digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if offset > info.Size() {
		file.Close()
		return nil, fmt.Errorf("blob %s is %d bytes, offset %d is past the end", digest, info.Size(), offset)
	}
	remaining := info.Size() - offset
	if length < 0 || length > remaining {
		length = remaining
	}
	return &sectionReadCloser{file: file, reader: io.NewSectionReader(file, offset, length)}, nil
}

// Put streams a content-addressed blob into the store. Existing identical
// content is left in place and reported as not created.
func (s *LocalStore) Put(_ context.Context, digest Digest, size int64, r io.Reader) (bool, error) {
	if _, err := ParseDigest(string(digest)); err != nil {
		return false, err
	}
	if size < 0 {
		return false, fmt.Errorf("negative blob size")
	}
	target := s.blobPath(digest)
	if info, err := os.Stat(target); err == nil && (size == 0 || info.Size() == size) {
		return false, nil
	}
	tmp, err := os.CreateTemp(filepath.Join(s.Root, "blobs", "sha256"), ".incoming-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hash), r)
	if err != nil {
		tmp.Close()
		return false, err
	}
	if written != size {
		tmp.Close()
		return false, fmt.Errorf("blob %s: read %d bytes, expected %d", digest, written, size)
	}
	actual := Digest("sha256:" + hex.EncodeToString(hash.Sum(nil)))
	if actual != digest {
		tmp.Close()
		return false, MismatchError{Expected: digest, Actual: actual}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return false, err
	}
	return true, nil
}

type tagRecord struct {
	Name string            `json:"name"`
	Tags map[string]Digest `json:"tags"`
}

func (s *LocalStore) tagPath(name string) string {
	sum := sha256.Sum256([]byte(name))
	return filepath.Join(s.Root, "tags", hex.EncodeToString(sum[:])+".json")
}

func (s *LocalStore) readTags(name string) (tagRecord, error) {
	data, err := os.ReadFile(s.tagPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return tagRecord{Name: name, Tags: map[string]Digest{}}, nil
	}
	if err != nil {
		return tagRecord{}, err
	}
	var record tagRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return tagRecord{}, err
	}
	if record.Name != name {
		return tagRecord{}, fmt.Errorf("tag record for %q names %q", name, record.Name)
	}
	if record.Tags == nil {
		record.Tags = map[string]Digest{}
	}
	return record, nil
}

func (s *LocalStore) writeTags(record tagRecord) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.Root, "tags"), ".tags-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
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
	return os.Rename(tmpName, s.tagPath(record.Name))
}

// Tag points a mutable tag at a manifest digest.
func (s *LocalStore) Tag(_ context.Context, name, tag string, digest Digest) error {
	if name == "" || tag == "" {
		return fmt.Errorf("tag needs a name and tag")
	}
	if strings.ContainsAny(tag, "/\x00\r\n") {
		return fmt.Errorf("invalid tag %q", tag)
	}
	if _, err := ParseDigest(string(digest)); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.readTags(name)
	if err != nil {
		return err
	}
	record.Tags[tag] = digest
	return s.writeTags(record)
}

// Tags lists the tags for a name.
func (s *LocalStore) Tags(_ context.Context, name string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.readTags(name)
	if err != nil {
		return nil, err
	}
	tags := make([]string, 0, len(record.Tags))
	for tag := range record.Tags {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	return tags, nil
}

// PutManifest stores a manifest and optionally updates a tag.
func (s *LocalStore) PutManifest(_ context.Context, ref Reference, manifest Manifest) (Digest, error) {
	data, err := MarshalManifest(manifest)
	if err != nil {
		return "", err
	}
	digest := FromBytes(data)
	if ref.Digest != "" && ref.Digest != digest {
		return "", MismatchError{Expected: ref.Digest, Actual: digest}
	}
	target := s.manifestPath(digest)
	if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
		tmp, err := os.CreateTemp(filepath.Join(s.Root, "manifests", "sha256"), ".manifest-*")
		if err != nil {
			return "", err
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			return "", err
		}
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			return "", err
		}
		if err := tmp.Close(); err != nil {
			return "", err
		}
		if err := os.Rename(tmpName, target); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if ref.Name != "" && ref.Tag != "" {
		if err := s.Tag(context.Background(), ref.Name, ref.Tag, digest); err != nil {
			return "", err
		}
	}
	return digest, nil
}

// GetManifest reads a manifest by digest.
func (s *LocalStore) GetManifest(_ context.Context, digest Digest) (Manifest, error) {
	if _, err := ParseDigest(string(digest)); err != nil {
		return Manifest{}, err
	}
	data, err := os.ReadFile(s.manifestPath(digest))
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, ErrNotFound
	}
	if err != nil {
		return Manifest{}, err
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.Digest != digest {
		return Manifest{}, MismatchError{Expected: digest, Actual: manifest.Digest}
	}
	return manifest, nil
}

// Resolve resolves a digest or tag to a manifest.
func (s *LocalStore) Resolve(_ context.Context, ref Reference) (Manifest, error) {
	if ref.Name == "" {
		return Manifest{}, fmt.Errorf("reference has no name")
	}
	if ref.Digest != "" {
		manifest, err := s.GetManifest(context.Background(), ref.Digest)
		if err != nil {
			return Manifest{}, err
		}
		return manifest, nil
	}
	tag := ref.TagOrLatest()
	s.mu.Lock()
	record, err := s.readTags(ref.Name)
	s.mu.Unlock()
	if err != nil {
		return Manifest{}, err
	}
	digest, ok := record.Tags[tag]
	if !ok {
		return Manifest{}, fmt.Errorf("%s:%s: %w", ref.Name, tag, ErrNotFound)
	}
	return s.GetManifest(context.Background(), digest)
}

// Prune removes blobs that no stored manifest references and whose mtime is
// older than cutoff. It returns the number of bytes reclaimed. Manifests and
// tags are metadata and are kept; removing a tag does not immediately free the
// blobs it referenced, so a later prune can still resolve an in-flight read.
func (s *LocalStore) Prune(ctx context.Context, cutoff time.Time) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	referenced := map[Digest]bool{}
	manifests, err := os.ReadDir(filepath.Join(s.Root, "manifests", "sha256"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	for _, entry := range manifests {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.Root, "manifests", "sha256", entry.Name()))
		if err != nil {
			return 0, err
		}
		manifest, err := ParseManifest(data)
		if err != nil {
			// A damaged manifest is not a reason to delete every blob it might
			// have named. Skip it and leave its blobs alone.
			continue
		}
		if manifest.Config.Digest != "" {
			referenced[manifest.Config.Digest] = true
		}
		for _, descriptor := range manifest.Blobs {
			referenced[descriptor.Digest] = true
		}
	}

	blobs, err := os.ReadDir(filepath.Join(s.Root, "blobs", "sha256"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	var reclaimed int64
	for _, entry := range blobs {
		if entry.IsDir() {
			continue
		}
		digest := Digest("sha256:" + entry.Name())
		if _, err := ParseDigest(string(digest)); err != nil {
			continue
		}
		if referenced[digest] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return reclaimed, err
		}
		if !cutoff.IsZero() && info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(s.Root, "blobs", "sha256", entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return reclaimed, err
		}
		reclaimed += info.Size()
	}
	return reclaimed, nil
}

// DeleteManifest removes a tag or a manifest file. Blobs are left for a
// separate prune operation.
func (s *LocalStore) DeleteManifest(_ context.Context, ref Reference) error {
	if ref.Name == "" {
		return fmt.Errorf("reference has no name")
	}
	if ref.Digest != "" {
		err := os.Remove(s.manifestPath(ref.Digest))
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	tag := ref.TagOrLatest()
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.readTags(ref.Name)
	if err != nil {
		return err
	}
	if _, ok := record.Tags[tag]; !ok {
		return fmt.Errorf("%s:%s: %w", ref.Name, tag, ErrNotFound)
	}
	delete(record.Tags, tag)
	return s.writeTags(record)
}
