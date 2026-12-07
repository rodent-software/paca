package gitlfs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/artifact/gitlfs"
	"rodent.software/paca/internal/artifact/storetest"
)

type dirRepository struct {
	root    string
	objects string
}

func (r dirRepository) objectFile(digest artifact.Digest) string {
	return filepath.Join(r.blobRoot(), "objects/sha256", digest.Hex())
}

func (r dirRepository) blobRoot() string {
	if r.objects != "" {
		return r.objects
	}
	return r.root
}

func (r dirRepository) ReadFile(_ context.Context, path string) ([]byte, error) {
	data, err := os.ReadFile(r.file(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, artifact.ErrNotFound
	}
	return data, err
}

func (r dirRepository) Stat(_ context.Context, digest artifact.Digest) (artifact.BlobInfo, error) {
	if _, err := artifact.ParseDigest(string(digest)); err != nil {
		return artifact.BlobInfo{}, err
	}
	info, err := os.Stat(r.objectFile(digest))
	if errors.Is(err, os.ErrNotExist) {
		return artifact.BlobInfo{}, artifact.ErrNotFound
	}
	if err != nil {
		return artifact.BlobInfo{}, err
	}
	return artifact.BlobInfo{Digest: digest, Size: info.Size()}, nil
}

func (r dirRepository) Open(_ context.Context, digest artifact.Digest, offset, length int64) (io.ReadCloser, error) {
	if _, err := artifact.ParseDigest(string(digest)); err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, errors.New("negative offset")
	}
	file, err := os.Open(r.objectFile(digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil, artifact.ErrNotFound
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
		return nil, errors.New("offset past end")
	}
	remaining := info.Size() - offset
	if length < 0 || length > remaining {
		length = remaining
	}
	return &sectionReadCloser{file: file, reader: io.NewSectionReader(file, offset, length)}, nil
}

func (r dirRepository) Put(_ context.Context, digest artifact.Digest, size int64, reader io.Reader) (bool, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return false, err
	}
	if int64(len(data)) != size {
		return false, errors.New("size mismatch")
	}
	if actual := artifact.FromBytes(data); actual != digest {
		return false, artifact.MismatchError{Expected: digest, Actual: actual}
	}
	path := r.objectFile(digest)
	if info, err := os.Stat(path); err == nil && info.Size() == size {
		return false, nil
	}
	writeTestFileRaw(path, data)
	return true, nil
}

func (r dirRepository) WriteFiles(_ context.Context, _ string, files map[string][]byte, remove []string) error {
	for _, path := range remove {
		if err := os.Remove(r.file(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for path, data := range files {
		writeTestFileRaw(r.file(path), data)
	}
	return nil
}

func (r dirRepository) file(path string) string {
	return filepath.Join(r.root, filepath.FromSlash(path))
}

type sectionReadCloser struct {
	file   *os.File
	reader io.Reader
}

func (s *sectionReadCloser) Read(p []byte) (int, error) { return s.reader.Read(p) }
func (s *sectionReadCloser) Close() error               { return s.file.Close() }

func TestStoreReadsMultipleImages(t *testing.T) {
	root := t.TempDir()
	objects := t.TempDir()
	config := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	alpha := seedImage(t, root, objects, "images/alpha", "latest", config, []byte("0123456789"))
	beta := seedImage(t, root, objects, "images/beta", "latest", config, []byte("abcdefghij"))
	writeIndex(t, root, map[string]gitlfs.Image{
		"images/alpha": {Tags: map[string]artifact.Digest{"latest": alpha.digest}},
		"images/beta":  {Tags: map[string]artifact.Digest{"latest": beta.digest}},
	})

	store := gitlfs.New(dirRepository{root: root, objects: objects})
	for _, fixture := range []storetest.ReadFixture{alpha.fixture(store, "234"), beta.fixture(store, "cde")} {
		storetest.RunRead(t, fixture)
	}

	ref, _ := artifact.ParseReference("paca://images/alpha")
	manifest, err := store.Resolve(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Digest != alpha.digest {
		t.Fatalf("default tag resolved to %s, want %s", manifest.Digest, alpha.digest)
	}
	tags, err := store.Tags(context.Background(), "images/alpha")
	if err != nil || len(tags) != 1 || tags[0] != "latest" {
		t.Fatalf("tags = %v, %v", tags, err)
	}
}

func TestStoreConformance(t *testing.T) {
	root := t.TempDir()
	objects := t.TempDir()
	storetest.Run(t, func(t *testing.T) artifact.Store {
		return gitlfs.New(dirRepository{root: root, objects: objects})
	})
}

func TestStoreRejectsManifestMismatch(t *testing.T) {
	root := t.TempDir()
	objects := t.TempDir()
	config := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	image := seedImage(t, root, objects, "images/alpha", "latest", config, []byte("0123456789"))
	writeIndex(t, root, map[string]gitlfs.Image{
		"images/alpha": {Tags: map[string]artifact.Digest{"latest": image.digest}},
	})
	path := filepath.Join(root, "manifests/sha256", image.digest.Hex()+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"schemaVersion":1`), []byte(`"schemaVersion":1 `), 1)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	store := gitlfs.New(dirRepository{root: root, objects: objects})
	if _, err := store.GetManifest(context.Background(), image.digest); err == nil {
		t.Fatal("tampered manifest was accepted")
	}
}

type seededImage struct {
	digest artifact.Digest
	blob   artifact.Descriptor
	name   string
	tag    string
}

func (s seededImage) fixture(store artifact.Store, rangeWant string) storetest.ReadFixture {
	ref, _ := artifact.ParseReference("paca://" + s.name + ":" + s.tag)
	return storetest.ReadFixture{
		Store:          store,
		Ref:            ref,
		ManifestDigest: s.digest,
		Blob:           s.blob,
		ImageName:      s.name,
		RangeWant:      rangeWant,
	}
}

func seedImage(t *testing.T, root, objects, name, tag string, config, content []byte) seededImage {
	t.Helper()
	configDigest := artifact.FromBytes(config)
	contentDigest := artifact.FromBytes(content)
	for _, blob := range []struct {
		digest artifact.Digest
		data   []byte
	}{{configDigest, config}, {contentDigest, content}} {
		writeTestFile(t, filepath.Join(objects, "objects/sha256", blob.digest.Hex()), blob.data)
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        artifact.Descriptor{MediaType: artifact.MediaTypeConfig, Digest: configDigest, Size: int64(len(config))},
		Blobs: []artifact.Descriptor{{
			MediaType: artifact.MediaTypeRootfsLayer,
			Digest:    contentDigest,
			Size:      int64(len(content)),
		}},
	}
	data, err := artifact.MarshalManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	digest := artifact.FromBytes(data)
	writeTestFile(t, filepath.Join(root, "manifests/sha256", digest.Hex()+".json"), data)
	return seededImage{
		digest: digest,
		blob:   manifest.Blobs[0],
		name:   name,
		tag:    tag,
	}
}

func writeIndex(t *testing.T, root string, images map[string]gitlfs.Image) {
	t.Helper()
	index := gitlfs.Index{SchemaVersion: 1, Images: images}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "index.json"), data)
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	writeTestFileRaw(path, data)
}

func writeTestFileRaw(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		panic(err)
	}
}

func TestResolverLongestPrefix(t *testing.T) {
	root := t.TempDir()
	base := dirRepository{root: root}
	team := dirRepository{root: filepath.Join(root, "team")}
	resolver := gitlfs.Resolver{Prefixes: map[string]gitlfs.Repository{
		"forge.example.com/paca/acme":      base,
		"forge.example.com/paca/acme/team": team,
	}}

	ref, _ := artifact.ParseReference("paca://forge.example.com/paca/acme/images/alpha:latest")
	store, rewritten, err := resolver.StoreFor(ref)
	if err != nil {
		t.Fatal(err)
	}
	if rewritten.Name != "images/alpha" || rewritten.Tag != "latest" {
		t.Fatalf("rewritten = %+v", rewritten)
	}
	if got, ok := store.Repo.(dirRepository); !ok || got.root != base.root {
		t.Fatal("resolver chose the wrong repository")
	}

	ref, _ = artifact.ParseReference("paca://forge.example.com/paca/acme/team/images/alpha:latest")
	store, rewritten, err = resolver.StoreFor(ref)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := store.Repo.(dirRepository); !ok || rewritten.Name != "images/alpha" || got.root != team.root {
		t.Fatalf("nested = %+v / %T", rewritten, store.Repo)
	}

	ref, _ = artifact.ParseReference("paca://forge.example.com/paca/acmeevil/images/alpha:latest")
	if _, _, err := resolver.StoreFor(ref); err == nil {
		t.Fatal("prefix matched across a path boundary")
	}
	ref, _ = artifact.ParseReference("paca://forge.example.com/paca/acme:latest")
	if _, _, err := resolver.StoreFor(ref); err == nil {
		t.Fatal("repository-only reference was accepted")
	}
	ref, _ = artifact.ParseReference("file:///tmp/image")
	if _, _, err := resolver.StoreFor(ref); err == nil {
		t.Fatal("non-paca reference was accepted")
	}
}

type conflictRepository struct {
	dirRepository
	onConflict func()
}

func (r *conflictRepository) WriteFiles(ctx context.Context, message string, files map[string][]byte, remove []string) error {
	if r.onConflict != nil {
		conflict := r.onConflict
		r.onConflict = nil
		conflict()
		return gitlfs.ErrConflict
	}
	return r.dirRepository.WriteFiles(ctx, message, files, remove)
}

func TestStoreRetriesConcurrentTag(t *testing.T) {
	root := t.TempDir()
	objects := t.TempDir()
	target := artifact.FromBytes([]byte("target"))
	other := artifact.FromBytes([]byte("other"))
	repository := &conflictRepository{dirRepository: dirRepository{root: root, objects: objects}}
	repository.onConflict = func() {
		writeIndex(t, root, map[string]gitlfs.Image{
			"images/other": {Tags: map[string]artifact.Digest{"latest": other}},
		})
	}
	store := gitlfs.New(repository)
	if err := store.Tag(context.Background(), "images/alpha", "latest", target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var index gitlfs.Index
	if err := json.Unmarshal(data, &index); err != nil {
		t.Fatal(err)
	}
	if got := index.Images["images/alpha"].Tags["latest"]; got != target {
		t.Fatalf("alpha tag = %s, want %s", got, target)
	}
	if got := index.Images["images/other"].Tags["latest"]; got != other {
		t.Fatalf("other tag = %s, want %s; concurrent update was lost", got, other)
	}
}
