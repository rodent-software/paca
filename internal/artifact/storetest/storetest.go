// Package storetest contains reusable conformance checks for artifact.Store
// implementations.
package storetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"rodent.software/paca/internal/artifact"
)

// Factory returns an empty store for one test.
type Factory func(t *testing.T) artifact.Store

// Run exercises the read and write parts of the Store contract.
func Run(t *testing.T, factory Factory) {
	t.Helper()
	ctx := context.Background()
	store := factory(t)

	config := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`)
	layer := []byte("0123456789")
	configDigest := artifact.FromBytes(config)
	layerDigest := artifact.FromBytes(layer)
	for _, blob := range []struct {
		digest artifact.Digest
		data   []byte
	}{{configDigest, config}, {layerDigest, layer}} {
		created, err := store.Put(ctx, blob.digest, int64(len(blob.data)), bytes.NewReader(blob.data))
		if err != nil {
			t.Fatalf("Put %s: %v", blob.digest, err)
		}
		if !created {
			t.Fatalf("Put %s reported an existing object", blob.digest)
		}
	}
	created, err := store.Put(ctx, layerDigest, int64(len(layer)), bytes.NewReader(layer))
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("duplicate Put created a new object")
	}
	if _, err := store.Put(ctx, layerDigest, 1, bytes.NewReader([]byte("x"))); err == nil {
		t.Fatal("size mismatch was accepted")
	}

	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        artifact.Descriptor{MediaType: artifact.MediaTypeConfig, Digest: configDigest, Size: int64(len(config))},
		Blobs:         []artifact.Descriptor{{MediaType: artifact.MediaTypeRootfsLayer, Digest: layerDigest, Size: int64(len(layer))}},
	}
	ref, _ := artifact.ParseReference("paca://example/image:latest")
	digest, err := store.PutManifest(ctx, ref, manifest)
	if err != nil {
		t.Fatalf("PutManifest: %v", err)
	}
	if tagger, ok := store.(artifact.Tagger); ok {
		if err := tagger.Tag(ctx, ref.Name, "latest", digest); err != nil {
			t.Fatalf("Tag: %v", err)
		}
	}

	RunRead(t, ReadFixture{
		Store:          store,
		Ref:            ref,
		ManifestDigest: digest,
		Blob:           artifact.Descriptor{MediaType: artifact.MediaTypeRootfsLayer, Digest: layerDigest, Size: int64(len(layer))},
		ImageName:      ref.Name,
	})

	if tagger, ok := store.(artifact.Tagger); ok {
		if err := tagger.Tag(ctx, ref.Name, "old", digest); err != nil {
			t.Fatalf("Tag old: %v", err)
		}
		if deleter, ok := store.(artifact.Deleter); ok {
			if err := deleter.DeleteManifest(ctx, artifact.Reference{Name: ref.Name, Tag: "old"}); err != nil {
				t.Fatalf("DeleteManifest old: %v", err)
			}
			if lister, ok := store.(artifact.Lister); ok {
				tags, err := lister.Tags(ctx, ref.Name)
				if err != nil {
					t.Fatalf("Tags after delete: %v", err)
				}
				if contains(tags, "old") {
					t.Fatalf("old tag survived delete: %v", tags)
				}
			}
		}
	}
}

// ReadFixture describes one seeded image in a store.
type ReadFixture struct {
	Store          artifact.Store
	Ref            artifact.Reference
	ManifestDigest artifact.Digest
	Blob           artifact.Descriptor
	ImageName      string
	RangeWant      string
}

// RunRead exercises resolution, manifest reads and blob reads. It does not
// write to the store.
func RunRead(t *testing.T, fixture ReadFixture) {
	t.Helper()
	ctx := context.Background()
	if fixture.Store == nil {
		t.Fatal("store is nil")
	}
	if fixture.Ref.Name == "" {
		t.Fatal("fixture reference has no name")
	}

	manifest, err := fixture.Store.Resolve(ctx, fixture.Ref)
	if err != nil {
		t.Fatalf("Resolve %s: %v", fixture.Ref.String(), err)
	}
	if manifest.Digest != fixture.ManifestDigest {
		t.Fatalf("resolved digest = %s, want %s", manifest.Digest, fixture.ManifestDigest)
	}
	byDigest, err := fixture.Store.GetManifest(ctx, fixture.ManifestDigest)
	if err != nil {
		t.Fatalf("GetManifest: %v", err)
	}
	if byDigest.Digest != fixture.ManifestDigest {
		t.Fatalf("manifest digest = %s, want %s", byDigest.Digest, fixture.ManifestDigest)
	}

	info, err := fixture.Store.Stat(ctx, fixture.Blob.Digest)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != fixture.Blob.Size {
		t.Fatalf("blob size = %d, want %d", info.Size, fixture.Blob.Size)
	}
	reader, err := fixture.Store.Open(ctx, fixture.Blob.Digest, 2, 3)
	if err != nil {
		t.Fatalf("Open range: %v", err)
	}
	part, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read range: %v / %v", readErr, closeErr)
	}
	want := fixture.RangeWant
	if want == "" {
		want = "234"
	}
	if string(part) != want {
		t.Fatalf("range = %q, want %q", part, want)
	}

	if lister, ok := fixture.Store.(artifact.Lister); ok {
		tags, err := lister.Tags(ctx, fixture.ImageName)
		if err != nil {
			t.Fatalf("Tags: %v", err)
		}
		if !contains(tags, fixture.Ref.TagOrLatest()) {
			t.Fatalf("tags = %v, want %s", tags, fixture.Ref.TagOrLatest())
		}
	}

	missing := artifact.FromBytes([]byte("missing"))
	if _, err := fixture.Store.Stat(ctx, missing); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("missing Stat = %v", err)
	}
	if _, err := fixture.Store.GetManifest(ctx, missing); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("missing GetManifest = %v", err)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
