// Package vole implements a repository-scoped Paca artifact store backed by a
// Vole repository.
//
// This first slice is read-only: it resolves manifests and fetches blobs from an
// already-seeded repository. Uploads and tag writes follow in a later slice.
package vole

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"

	"rodent.software/paca/internal/artifact"
)

// ErrReadOnly is returned until the Vole upload/tag path is implemented.
var ErrReadOnly = errors.New("vole store is read-only")

// Repository exposes the metadata and blob views of one Vole repository.
//
// Production will implement ReadFile over the Paca metadata branch and the blob
// methods over Vole's LFS transfer. Tests use a seeded local directory.
type Repository interface {
	artifact.BlobStore
	ReadFile(ctx context.Context, path string) ([]byte, error)
}

// Index is the Paca metadata index stored at index.json in a Vole repository.
// Images are keyed by their path inside the repository so one project-scoped
// repository can hold multiple independently named images.
type Index struct {
	SchemaVersion int              `json:"schemaVersion"`
	Images        map[string]Image `json:"images,omitempty"`
}

// Image is one named image inside a repository.
type Image struct {
	Tags map[string]artifact.Digest `json:"tags,omitempty"`
}

const indexVersion = 1

// RepoStore is an artifact.Store scoped to one Vole repository.
type RepoStore struct {
	Repo Repository
}

// New returns a store scoped to one Vole repository.
func New(repo Repository) *RepoStore {
	return &RepoStore{Repo: repo}
}

var (
	_ artifact.Store   = (*RepoStore)(nil)
	_ artifact.Tagger  = (*RepoStore)(nil)
	_ artifact.Lister  = (*RepoStore)(nil)
	_ artifact.Deleter = (*RepoStore)(nil)
)

func manifestPath(digest artifact.Digest) string {
	return "manifests/sha256/" + digest.Hex() + ".json"
}

// Stat returns a blob's size.
func (s *RepoStore) Stat(ctx context.Context, digest artifact.Digest) (artifact.BlobInfo, error) {
	if s.Repo == nil {
		return artifact.BlobInfo{}, errors.New("vole store has no repository")
	}
	return s.Repo.Stat(ctx, digest)
}

// Open opens a blob range.
func (s *RepoStore) Open(ctx context.Context, digest artifact.Digest, offset, length int64) (io.ReadCloser, error) {
	if s.Repo == nil {
		return nil, errors.New("vole store has no repository")
	}
	return s.Repo.Open(ctx, digest, offset, length)
}

// Put is not available in the read-only slice.
func (s *RepoStore) Put(context.Context, artifact.Digest, int64, io.Reader) (bool, error) {
	return false, ErrReadOnly
}

func (s *RepoStore) loadIndex(ctx context.Context) (Index, error) {
	if s.Repo == nil {
		return Index{}, errors.New("vole store has no repository")
	}
	data, err := s.Repo.ReadFile(ctx, "index.json")
	if err != nil {
		return Index{}, err
	}
	var index Index
	if err := json.Unmarshal(data, &index); err != nil {
		return Index{}, fmt.Errorf("decode vole index: %w", err)
	}
	if index.SchemaVersion != indexVersion {
		return Index{}, fmt.Errorf("unsupported vole index schema %d", index.SchemaVersion)
	}
	if index.Images == nil {
		index.Images = map[string]Image{}
	}
	return index, nil
}

func (s *RepoStore) tagDigest(ctx context.Context, name, tag string) (artifact.Digest, error) {
	index, err := s.loadIndex(ctx)
	if err != nil {
		if errors.Is(err, artifact.ErrNotFound) {
			return "", artifact.ErrNotFound
		}
		return "", err
	}
	image, ok := index.Images[name]
	if !ok {
		return "", fmt.Errorf("%s:%s: %w", name, tag, artifact.ErrNotFound)
	}
	digest, ok := image.Tags[tag]
	if !ok {
		return "", fmt.Errorf("%s:%s: %w", name, tag, artifact.ErrNotFound)
	}
	return digest, nil
}

// Resolve resolves a digest or a per-image tag.
func (s *RepoStore) Resolve(ctx context.Context, ref artifact.Reference) (artifact.Manifest, error) {
	if s.Repo == nil {
		return artifact.Manifest{}, errors.New("vole store has no repository")
	}
	if ref.Digest != "" {
		return s.GetManifest(ctx, ref.Digest)
	}
	if ref.Name == "" {
		return artifact.Manifest{}, errors.New("reference has no image name")
	}
	digest, err := s.tagDigest(ctx, ref.Name, ref.TagOrLatest())
	if err != nil {
		return artifact.Manifest{}, err
	}
	return s.GetManifest(ctx, digest)
}

// GetManifest reads and verifies a manifest by digest.
func (s *RepoStore) GetManifest(ctx context.Context, digest artifact.Digest) (artifact.Manifest, error) {
	if s.Repo == nil {
		return artifact.Manifest{}, errors.New("vole store has no repository")
	}
	if _, err := artifact.ParseDigest(string(digest)); err != nil {
		return artifact.Manifest{}, err
	}
	data, err := s.Repo.ReadFile(ctx, manifestPath(digest))
	if err != nil {
		if errors.Is(err, artifact.ErrNotFound) {
			return artifact.Manifest{}, artifact.ErrNotFound
		}
		return artifact.Manifest{}, err
	}
	manifest, err := artifact.ParseManifest(data)
	if err != nil {
		return artifact.Manifest{}, err
	}
	if manifest.Digest != digest {
		return artifact.Manifest{}, artifact.MismatchError{Expected: digest, Actual: manifest.Digest}
	}
	return manifest, nil
}

// PutManifest is not available in the read-only slice.
func (s *RepoStore) PutManifest(context.Context, artifact.Reference, artifact.Manifest) (artifact.Digest, error) {
	return "", ErrReadOnly
}

// Tag is not available in the read-only slice.
func (s *RepoStore) Tag(context.Context, string, string, artifact.Digest) error {
	return ErrReadOnly
}

// Tags lists the tags for one image.
func (s *RepoStore) Tags(ctx context.Context, name string) ([]string, error) {
	index, err := s.loadIndex(ctx)
	if err != nil {
		if errors.Is(err, artifact.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	image, ok := index.Images[name]
	if !ok {
		return nil, nil
	}
	tags := make([]string, 0, len(image.Tags))
	for tag := range image.Tags {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	return tags, nil
}

// DeleteManifest is not available in the read-only slice.
func (s *RepoStore) DeleteManifest(context.Context, artifact.Reference) error {
	return ErrReadOnly
}
