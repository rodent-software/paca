package vole_test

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
	"rodent.software/paca/internal/artifact/storetest"
	"rodent.software/paca/internal/artifact/vole"
)

type dirRepository struct {
	root string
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
	info, err := os.Stat(r.file("objects/sha256/" + digest.Hex()))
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
	file, err := os.Open(r.file("objects/sha256/" + digest.Hex()))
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

func (r dirRepository) Put(context.Context, artifact.Digest, int64, io.Reader) (bool, error) {
	return false, errors.New("read-only fixture")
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

func TestRepoStoreReadsMultipleImages(t *testing.T) {
	root := t.TempDir()
	config := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	alpha := seedImage(t, root, "images/alpha", "latest", config, []byte("0123456789"))
	beta := seedImage(t, root, "images/beta", "latest", config, []byte("abcdefghij"))
	writeIndex(t, root, map[string]vole.Image{
		"images/alpha": {Tags: map[string]artifact.Digest{"latest": alpha.digest}},
		"images/beta":  {Tags: map[string]artifact.Digest{"latest": beta.digest}},
	})

	store := vole.New(dirRepository{root: root})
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

func TestRepoStoreWritePathIsReadOnly(t *testing.T) {
	root := t.TempDir()
	config := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	image := seedImage(t, root, "images/alpha", "latest", config, []byte("0123456789"))
	writeIndex(t, root, map[string]vole.Image{
		"images/alpha": {Tags: map[string]artifact.Digest{"latest": image.digest}},
	})
	store := vole.New(dirRepository{root: root})
	ctx := context.Background()
	digest := artifact.FromBytes([]byte("new"))
	if _, err := store.Put(ctx, digest, 3, bytes.NewReader([]byte("new"))); !errors.Is(err, vole.ErrReadOnly) {
		t.Fatalf("Put = %v", err)
	}
	if _, err := store.PutManifest(ctx, artifact.Reference{}, artifact.Manifest{}); !errors.Is(err, vole.ErrReadOnly) {
		t.Fatalf("PutManifest = %v", err)
	}
	if err := store.Tag(ctx, "images/alpha", "next", digest); !errors.Is(err, vole.ErrReadOnly) {
		t.Fatalf("Tag = %v", err)
	}
	if err := store.DeleteManifest(ctx, artifact.Reference{Name: "images/alpha", Tag: "latest"}); !errors.Is(err, vole.ErrReadOnly) {
		t.Fatalf("DeleteManifest = %v", err)
	}
}

func TestRepoStoreRejectsManifestMismatch(t *testing.T) {
	root := t.TempDir()
	config := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	image := seedImage(t, root, "images/alpha", "latest", config, []byte("0123456789"))
	writeIndex(t, root, map[string]vole.Image{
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
	store := vole.New(dirRepository{root: root})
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

func seedImage(t *testing.T, root, name, tag string, config, content []byte) seededImage {
	t.Helper()
	configDigest := artifact.FromBytes(config)
	contentDigest := artifact.FromBytes(content)
	for _, blob := range []struct {
		digest artifact.Digest
		data   []byte
	}{{configDigest, config}, {contentDigest, content}} {
		writeTestFile(t, filepath.Join(root, "objects/sha256", blob.digest.Hex()), blob.data)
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

func writeIndex(t *testing.T, root string, images map[string]vole.Image) {
	t.Helper()
	index := vole.Index{SchemaVersion: 1, Images: images}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "index.json"), data)
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolverLongestPrefix(t *testing.T) {
	root := t.TempDir()
	base := dirRepository{root: root}
	team := dirRepository{root: filepath.Join(root, "team")}
	resolver := vole.Resolver{Prefixes: map[string]vole.Repository{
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
	if store.Repo != base {
		t.Fatal("resolver chose the wrong repository")
	}

	ref, _ = artifact.ParseReference("paca://forge.example.com/paca/acme/team/images/alpha:latest")
	store, rewritten, err = resolver.StoreFor(ref)
	if err != nil {
		t.Fatal(err)
	}
	if rewritten.Name != "images/alpha" || store.Repo != team {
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
