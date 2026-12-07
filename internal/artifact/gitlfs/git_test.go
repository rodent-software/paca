package gitlfs_test

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/artifact/gitlfs"
	"rodent.software/paca/internal/artifact/storetest"
)

func TestGitRepositoryConformance(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	remote := initBareRepo(t)
	blobs := newBlobStore(t)
	dir := t.TempDir()
	repository, err := gitlfs.NewGitRepository(gitlfs.GitOptions{
		Remote: remote,
		Branch: "paca",
		Dir:    filepath.Join(dir, "work"),
		Blobs:  blobs,
	})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Run(t, func(t *testing.T) artifact.Store {
		return gitlfs.New(repository)
	})
}

func TestGitRepositoryPersistsMetadata(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	remote := initBareRepo(t)
	blobs := newBlobStore(t)
	dir := t.TempDir()
	first, err := gitlfs.NewGitRepository(gitlfs.GitOptions{
		Remote: remote,
		Dir:    filepath.Join(dir, "first"),
		Blobs:  blobs,
	})
	if err != nil {
		t.Fatal(err)
	}
	store := gitlfs.New(first)
	ctx := context.Background()
	config := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	layer := []byte("0123456789")
	configDigest := artifact.FromBytes(config)
	layerDigest := artifact.FromBytes(layer)
	for _, blob := range []struct {
		digest artifact.Digest
		data   []byte
	}{{configDigest, config}, {layerDigest, layer}} {
		if _, err := store.Put(ctx, blob.digest, int64(len(blob.data)), bytes.NewReader(blob.data)); err != nil {
			t.Fatal(err)
		}
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        artifact.Descriptor{MediaType: artifact.MediaTypeConfig, Digest: configDigest, Size: int64(len(config))},
		Blobs:         []artifact.Descriptor{{MediaType: artifact.MediaTypeRootfsLayer, Digest: layerDigest, Size: int64(len(layer))}},
	}
	ref, _ := artifact.ParseReference("paca://images/alpha:latest")
	digest, err := store.PutManifest(ctx, ref, manifest)
	if err != nil {
		t.Fatal(err)
	}

	second, err := gitlfs.NewGitRepository(gitlfs.GitOptions{
		Remote: remote,
		Dir:    filepath.Join(dir, "second"),
		Blobs:  blobs,
	})
	if err != nil {
		t.Fatal(err)
	}
	other := gitlfs.New(second)
	resolved, err := other.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Digest != digest {
		t.Fatalf("resolved = %s, want %s", resolved.Digest, digest)
	}
	tags, err := other.Tags(ctx, "images/alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 1 || tags[0] != "latest" {
		t.Fatalf("tags = %v", tags)
	}
}

func TestGitRepositoryMissingFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	repository, err := gitlfs.NewGitRepository(gitlfs.GitOptions{
		Remote: initBareRepo(t),
		Dir:    filepath.Join(t.TempDir(), "work"),
		Blobs:  newBlobStore(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.ReadFile(context.Background(), "index.json"); err != artifact.ErrNotFound {
		t.Fatalf("ReadFile = %v, want ErrNotFound", err)
	}
}

func initBareRepo(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "remote.git")
	cmd := exec.Command("git", "init", "--bare", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v: %s", err, output)
	}
	return path
}

func newBlobStore(t *testing.T) artifact.Store {
	t.Helper()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}
