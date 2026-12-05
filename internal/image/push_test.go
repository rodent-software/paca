package image

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"rodent.software/paca/internal/oci"
)

type fakeUploader struct {
	blobs    map[oci.Digest][]byte
	manifest []byte
	name     string
	media    string
}

func (f *fakeUploader) UploadBlob(_ context.Context, digest oci.Digest, data []byte) (bool, error) {
	if f.blobs == nil {
		f.blobs = make(map[oci.Digest][]byte)
	}
	if _, ok := f.blobs[digest]; ok {
		return false, nil
	}
	f.blobs[digest] = data
	return true, nil
}

func (f *fakeUploader) PutManifest(_ context.Context, data []byte, name, media string) (oci.Digest, error) {
	f.manifest, f.name, f.media = data, name, media
	return oci.FromBytes(data), nil
}

func TestPushImage(t *testing.T) {
	store, err := oci.NewContentStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := []byte(`{"os":"darwin"}`)
	layer := []byte("layer")
	configDigest, _ := store.Put(config)
	layerDigest, _ := store.Put(layer)
	manifest := oci.Manifest{
		SchemaVersion: 2,
		MediaType:     oci.MediaTypeOCIManifest,
		Config:        &oci.Descriptor{MediaType: "application/vnd.oci.image.config.v1+json", Digest: configDigest.String(), Size: int64(len(config))},
		Layers:        []oci.Descriptor{{MediaType: oci.TartDiskV2, Digest: layerDigest.String(), Size: int64(len(layer))}},
	}
	bytes, _ := json.Marshal(manifest)
	if _, err := store.Put(bytes); err != nil {
		t.Fatal(err)
	}
	img := Image{Name: "test", Manifest: &manifest, ManifestBytes: bytes}
	target, _ := oci.ParseReference("ghcr.io/example/test:v1")
	remote := &fakeUploader{}
	outcome, err := Push(context.Background(), img, target, store, remote, nil)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Uploaded != 2 || outcome.Skipped != 0 {
		t.Fatalf("outcome = %+v", outcome)
	}
	if remote.name != "v1" || remote.media != oci.MediaTypeOCIManifest {
		t.Fatalf("manifest push = %s/%s", remote.name, remote.media)
	}
	if string(remote.manifest) != string(bytes) {
		t.Fatal("pushed manifest differs")
	}
}

func TestPushMissingBlob(t *testing.T) {
	store, err := oci.NewContentStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manifest := oci.Manifest{
		SchemaVersion: 2,
		Layers: []oci.Descriptor{{
			MediaType: oci.TartDiskV2, Digest: oci.FromBytes([]byte("missing")).String(), Size: 7,
		}},
	}
	bytes, _ := json.Marshal(manifest)
	img := Image{Name: "test", Manifest: &manifest, ManifestBytes: bytes}
	target, _ := oci.ParseReference("ghcr.io/example/test:v1")
	_, err = Push(context.Background(), img, target, store, &fakeUploader{}, nil)
	if err == nil || !strings.Contains(err.Error(), "missing locally") {
		t.Fatalf("error = %v", err)
	}
}
