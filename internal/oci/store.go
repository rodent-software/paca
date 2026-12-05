package oci

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// ContentStore is an OCI image layout at <root>/blobs/sha256/<hex>.
// Blobs are immutable; Put writes a temporary file and renames it.
type ContentStore struct {
	Root string
}

// NewContentStore creates or opens a store.
func NewContentStore(root string) (*ContentStore, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	store := &ContentStore{Root: absolute}
	if err := os.MkdirAll(filepath.Join(absolute, "blobs", "sha256"), 0o755); err != nil {
		return nil, err
	}
	layout := filepath.Join(absolute, "oci-layout")
	if _, err := os.Stat(layout); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(layout, []byte(`{"imageLayoutVersion":"1.0.0"}`), 0o644); err != nil {
			return nil, err
		}
	}
	return store, nil
}

func (s *ContentStore) Path(d Digest) string {
	return filepath.Join(s.Root, "blobs", d.Algorithm, d.Hex)
}

func (s *ContentStore) Contains(d Digest) bool {
	_, err := os.Stat(s.Path(d))
	return err == nil
}

// Data returns a blob and verifies its digest. A missing blob returns nil.
func (s *ContentStore) Data(d Digest) ([]byte, error) {
	data, err := os.ReadFile(s.Path(d))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	actual := FromBytes(data)
	if actual != d {
		return nil, MismatchError{Expected: d, Actual: actual}
	}
	return data, nil
}

// Put stores data and returns its digest.
func (s *ContentStore) Put(data []byte) (Digest, error) {
	d := FromBytes(data)
	path := s.Path(d)
	if _, err := os.Stat(path); err == nil {
		return d, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Digest{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+d.Hex+".")
	if err != nil {
		return Digest{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return Digest{}, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return Digest{}, err
	}
	if err := tmp.Close(); err != nil {
		return Digest{}, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return Digest{}, err
	}
	return d, nil
}

// PutExpecting stores data only if it has the expected digest.
func (s *ContentStore) PutExpecting(data []byte, expected Digest) (Digest, error) {
	actual := FromBytes(data)
	if actual != expected {
		return Digest{}, MismatchError{Expected: expected, Actual: actual}
	}
	return s.Put(data)
}

// AllDigests lists stored sha256 blobs.
func (s *ContentStore) AllDigests() ([]Digest, error) {
	entries, err := os.ReadDir(filepath.Join(s.Root, "blobs", "sha256"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	digests := make([]Digest, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		d, err := ParseDigest("sha256:" + entry.Name())
		if err != nil {
			continue
		}
		digests = append(digests, d)
	}
	sort.Slice(digests, func(i, j int) bool { return digests[i].Hex < digests[j].Hex })
	return digests, nil
}

// TotalBytes returns the sum of stored blob sizes.
func (s *ContentStore) TotalBytes() (int64, error) {
	digests, err := s.AllDigests()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, d := range digests {
		info, err := os.Stat(s.Path(d))
		if err != nil {
			return 0, fmt.Errorf("stat %s: %w", d, err)
		}
		total += info.Size()
	}
	return total, nil
}
