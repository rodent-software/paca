// Package gitlfs implements a repository-scoped Paca artifact store backed by a
// Git repository using Git LFS for content. The Git metadata branch holds the
// index and manifests; blobs are content-addressed LFS objects.
package gitlfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/internal/artifact"
)

// Repository exposes the metadata and blob views of one Git repository.
//
// GitRepository implements the metadata side, and LFSClient implements the blob
// side over the pure-SSH Git LFS transfer protocol.
type Repository interface {
	artifact.BlobStore
	ReadFile(ctx context.Context, path string) ([]byte, error)
	WriteFiles(ctx context.Context, message string, files map[string][]byte, remove []string) error
}

// Index is the Paca metadata index stored at index.json in a Git repository.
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

const (
	indexVersion           = 1
	metadataWriteAttempts  = 5
	metadataRetryBaseDelay = 25 * time.Millisecond
)

// ErrConflict means another writer changed the metadata branch. Store
// operations reread the index and retry; callers see this only after the
// retry limit.
var ErrConflict = errors.New("metadata changed concurrently")

// Store is an artifact.Store scoped to one Git repository.
type Store struct {
	Repo Repository
}

// New returns a store scoped to one Git repository.
func New(repo Repository) *Store {
	return &Store{Repo: repo}
}

var (
	_ artifact.Store   = (*Store)(nil)
	_ artifact.Tagger  = (*Store)(nil)
	_ artifact.Lister  = (*Store)(nil)
	_ artifact.Deleter = (*Store)(nil)
)

func manifestPath(digest artifact.Digest) string {
	return "manifests/sha256/" + digest.Hex() + ".json"
}

func objectPath(digest artifact.Digest) string {
	return "objects/sha256/" + digest.Hex()
}

func pointer(digest artifact.Digest, size int64) []byte {
	return []byte(fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid %s\nsize %d\n", digest, size))
}

func validateTag(tag string) error {
	if tag == "" || strings.ContainsAny(tag, "/\x00\r\n") {
		return fmt.Errorf("invalid tag %q", tag)
	}
	return nil
}

func emptyIndex() Index {
	return Index{SchemaVersion: indexVersion, Images: map[string]Image{}}
}

func marshalIndex(index Index) ([]byte, error) {
	if index.Images == nil {
		index.Images = map[string]Image{}
	}
	return json.MarshalIndent(index, "", "  ")
}

func cloneFiles(files map[string][]byte) map[string][]byte {
	cloned := make(map[string][]byte, len(files))
	for path, data := range files {
		cloned[path] = data
	}
	return cloned
}

func (s *Store) updateMetadata(ctx context.Context, message string, update func() (map[string][]byte, []string, error)) error {
	for attempt := 0; attempt < metadataWriteAttempts; attempt++ {
		files, remove, err := update()
		if err != nil {
			return err
		}
		err = s.Repo.WriteFiles(ctx, message, files, remove)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrConflict) {
			return err
		}
		if attempt+1 == metadataWriteAttempts {
			return err
		}
		delay := time.Duration(attempt+1) * metadataRetryBaseDelay
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	return nil
}

// Stat returns a blob's size.
func (s *Store) Stat(ctx context.Context, digest artifact.Digest) (artifact.BlobInfo, error) {
	if s.Repo == nil {
		return artifact.BlobInfo{}, errors.New("Git LFS store has no repository")
	}
	return s.Repo.Stat(ctx, digest)
}

// Open opens a blob range.
func (s *Store) Open(ctx context.Context, digest artifact.Digest, offset, length int64) (io.ReadCloser, error) {
	if s.Repo == nil {
		return nil, errors.New("Git LFS store has no repository")
	}
	return s.Repo.Open(ctx, digest, offset, length)
}

// Put uploads one content-addressed blob to the repository.
func (s *Store) Put(ctx context.Context, digest artifact.Digest, size int64, r io.Reader) (bool, error) {
	if s.Repo == nil {
		return false, errors.New("Git LFS store has no repository")
	}
	return s.Repo.Put(ctx, digest, size, r)
}

func (s *Store) loadIndex(ctx context.Context) (Index, error) {
	if s.Repo == nil {
		return Index{}, errors.New("Git LFS store has no repository")
	}
	data, err := s.Repo.ReadFile(ctx, "index.json")
	if err != nil {
		return Index{}, err
	}
	var index Index
	if err := json.Unmarshal(data, &index); err != nil {
		return Index{}, fmt.Errorf("decode Git LFS index: %w", err)
	}
	if index.SchemaVersion != indexVersion {
		return Index{}, fmt.Errorf("unsupported Git LFS index schema %d", index.SchemaVersion)
	}
	if index.Images == nil {
		index.Images = map[string]Image{}
	}
	return index, nil
}

func (s *Store) tagDigest(ctx context.Context, name, tag string) (artifact.Digest, error) {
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
func (s *Store) Resolve(ctx context.Context, ref artifact.Reference) (artifact.Manifest, error) {
	if s.Repo == nil {
		return artifact.Manifest{}, errors.New("Git LFS store has no repository")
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
func (s *Store) GetManifest(ctx context.Context, digest artifact.Digest) (artifact.Manifest, error) {
	if s.Repo == nil {
		return artifact.Manifest{}, errors.New("Git LFS store has no repository")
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

// PutManifest stores a manifest, its object pointers and any requested tag.
func (s *Store) PutManifest(ctx context.Context, ref artifact.Reference, manifest artifact.Manifest) (artifact.Digest, error) {
	if s.Repo == nil {
		return "", errors.New("Git LFS store has no repository")
	}
	data, err := artifact.MarshalManifest(manifest)
	if err != nil {
		return "", err
	}
	digest := artifact.FromBytes(data)
	if ref.Digest != "" && ref.Digest != digest {
		return "", artifact.MismatchError{Expected: ref.Digest, Actual: digest}
	}
	baseFiles := map[string][]byte{
		manifestPath(digest):               data,
		objectPath(manifest.Config.Digest): pointer(manifest.Config.Digest, manifest.Config.Size),
	}
	for _, blob := range manifest.Blobs {
		baseFiles[objectPath(blob.Digest)] = pointer(blob.Digest, blob.Size)
	}
	update := func() (map[string][]byte, []string, error) {
		files := cloneFiles(baseFiles)
		if ref.Name != "" && ref.Tag != "" {
			if err := validateTag(ref.Tag); err != nil {
				return nil, nil, err
			}
			index, err := s.loadIndex(ctx)
			if err != nil {
				if !errors.Is(err, artifact.ErrNotFound) {
					return nil, nil, err
				}
				index = emptyIndex()
			}
			image := index.Images[ref.Name]
			if image.Tags == nil {
				image.Tags = map[string]artifact.Digest{}
			}
			image.Tags[ref.Tag] = digest
			index.Images[ref.Name] = image
			indexData, err := marshalIndex(index)
			if err != nil {
				return nil, nil, err
			}
			files["index.json"] = indexData
		}
		return files, nil, nil
	}
	if err := s.updateMetadata(ctx, "paca: put manifest "+digest.Hex(), update); err != nil {
		return "", err
	}
	return digest, nil
}

// Tag points a mutable tag at a manifest digest.
func (s *Store) Tag(ctx context.Context, name, tag string, digest artifact.Digest) error {
	if s.Repo == nil {
		return errors.New("Git LFS store has no repository")
	}
	if name == "" {
		return errors.New("tag needs an image name")
	}
	if err := validateTag(tag); err != nil {
		return err
	}
	if _, err := artifact.ParseDigest(string(digest)); err != nil {
		return err
	}
	update := func() (map[string][]byte, []string, error) {
		index, err := s.loadIndex(ctx)
		if err != nil {
			if !errors.Is(err, artifact.ErrNotFound) {
				return nil, nil, err
			}
			index = emptyIndex()
		}
		image := index.Images[name]
		if image.Tags == nil {
			image.Tags = map[string]artifact.Digest{}
		}
		image.Tags[tag] = digest
		index.Images[name] = image
		data, err := marshalIndex(index)
		if err != nil {
			return nil, nil, err
		}
		return map[string][]byte{"index.json": data}, nil, nil
	}
	return s.updateMetadata(ctx, "paca: tag "+name+":"+tag, update)
}

// Tags lists the tags for one image.
func (s *Store) Tags(ctx context.Context, name string) ([]string, error) {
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

// DeleteManifest removes a tag, or a manifest that no tag references.
func (s *Store) DeleteManifest(ctx context.Context, ref artifact.Reference) error {
	if s.Repo == nil {
		return errors.New("Git LFS store has no repository")
	}
	if ref.Name == "" && ref.Digest == "" {
		return errors.New("delete needs an image name or digest")
	}
	if ref.Digest == "" {
		tag := ref.TagOrLatest()
		update := func() (map[string][]byte, []string, error) {
			index, err := s.loadIndex(ctx)
			if err != nil {
				return nil, nil, err
			}
			image, ok := index.Images[ref.Name]
			if !ok {
				return nil, nil, fmt.Errorf("%s:%s: %w", ref.Name, tag, artifact.ErrNotFound)
			}
			if _, ok := image.Tags[tag]; !ok {
				return nil, nil, fmt.Errorf("%s:%s: %w", ref.Name, tag, artifact.ErrNotFound)
			}
			delete(image.Tags, tag)
			index.Images[ref.Name] = image
			data, err := marshalIndex(index)
			if err != nil {
				return nil, nil, err
			}
			return map[string][]byte{"index.json": data}, nil, nil
		}
		return s.updateMetadata(ctx, "paca: remove tag "+ref.Name+":"+tag, update)
	}
	update := func() (map[string][]byte, []string, error) {
		index, err := s.loadIndex(ctx)
		if err != nil && !errors.Is(err, artifact.ErrNotFound) {
			return nil, nil, err
		}
		if err == nil {
			for name, image := range index.Images {
				for tag, digest := range image.Tags {
					if digest == ref.Digest {
						return nil, nil, fmt.Errorf("manifest %s is still tagged as %s:%s", ref.Digest, name, tag)
					}
				}
			}
		}
		return nil, []string{manifestPath(ref.Digest)}, nil
	}
	return s.updateMetadata(ctx, "paca: remove manifest "+ref.Digest.Hex(), update)
}
