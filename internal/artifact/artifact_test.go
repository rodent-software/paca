package artifact

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

func TestManifestRoundTrip(t *testing.T) {
	config := []byte(`{"os":"linux"}`)
	manifest := Manifest{
		SchemaVersion: 1,
		MediaType:     MediaTypeManifest,
		Config: Descriptor{
			MediaType: MediaTypeConfig,
			Digest:    FromBytes(config),
			Size:      int64(len(config)),
		},
		Annotations: map[string]string{"org.paca.reference": "paca://example/test:latest"},
	}
	data, err := MarshalManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Digest != FromBytes(data) || parsed.Config.Digest != FromBytes(config) {
		t.Fatalf("manifest = %+v", parsed)
	}
}

func TestReference(t *testing.T) {
	ref, err := ParseReference("paca://forge.example.com/acme/images/macos:latest")
	if err != nil {
		t.Fatal(err)
	}
	if ref.Scheme != "paca" || ref.Name != "forge.example.com/acme/images/macos" || ref.Tag != "latest" {
		t.Fatalf("ref = %+v", ref)
	}
	if got := ref.String(); got != "paca://forge.example.com/acme/images/macos:latest" {
		t.Fatalf("string = %s", got)
	}
	digest := FromBytes([]byte("manifest"))
	ref, err = ParseReference("paca://example/test@" + digest.String())
	if err != nil {
		t.Fatal(err)
	}
	if ref.Digest != digest {
		t.Fatalf("digest = %s", ref.Digest)
	}
	if _, err := ParseReference("oci://ghcr.io/library/alpine:latest"); err == nil {
		t.Fatal("oci reference accepted")
	}
}

func TestLocalStoreRoundTrip(t *testing.T) {
	store, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	config := []byte(`{"os":"linux"}`)
	layer := []byte("rootfs layer")
	configDigest := FromBytes(config)
	layerDigest := FromBytes(layer)
	if created, err := store.Put(ctx, configDigest, int64(len(config)), bytes.NewReader(config)); err != nil || !created {
		t.Fatalf("put config = %v, %v", created, err)
	}
	if created, err := store.Put(ctx, layerDigest, int64(len(layer)), bytes.NewReader(layer)); err != nil || !created {
		t.Fatalf("put layer = %v, %v", created, err)
	}
	if created, err := store.Put(ctx, layerDigest, int64(len(layer)), bytes.NewReader(layer)); err != nil || created {
		t.Fatalf("duplicate put = %v, %v", created, err)
	}
	manifest := Manifest{
		SchemaVersion: 1,
		MediaType:     MediaTypeManifest,
		Config:        Descriptor{MediaType: MediaTypeConfig, Digest: configDigest, Size: int64(len(config))},
		Blobs:         []Descriptor{{MediaType: MediaTypeRootfsLayer, Digest: layerDigest, Size: int64(len(layer))}},
	}
	ref, _ := ParseReference("paca://example/test:latest")
	digest, err := store.PutManifest(ctx, ref, manifest)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := store.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Digest != digest {
		t.Fatalf("resolved = %s, want %s", resolved.Digest, digest)
	}
	reader, err := store.Open(ctx, layerDigest, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(reader)
	reader.Close()
	if string(part) != "otf" {
		t.Fatalf("range = %q", part)
	}
	if _, err := store.Stat(ctx, FromBytes([]byte("missing"))); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing stat = %v", err)
	}
}
