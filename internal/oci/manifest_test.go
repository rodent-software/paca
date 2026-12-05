package oci

import (
	"strings"
	"testing"
)

func TestSelectPlatform(t *testing.T) {
	index := Index{Manifests: []Descriptor{
		{Digest: "sha256:" + strings.Repeat("1", 64), Platform: &Platform{OS: "linux", Architecture: "amd64"}},
		{Digest: "sha256:" + strings.Repeat("2", 64), Platform: &Platform{OS: "darwin", Architecture: "arm64"}},
	}}
	got, err := SelectPlatform(index, Platform{OS: "darwin", Architecture: "arm64"}, "test:latest")
	if err != nil {
		t.Fatal(err)
	}
	if got.Digest != "sha256:"+strings.Repeat("2", 64) {
		t.Fatalf("selected %s", got.Digest)
	}
	_, err = SelectPlatform(index, Platform{OS: "windows", Architecture: "amd64"}, "test:latest")
	if err == nil || !strings.Contains(err.Error(), "available") {
		t.Fatalf("missing platform error = %v", err)
	}
}

func TestIsIndex(t *testing.T) {
	if !IsIndex("application/vnd.oci.image.index.v1+json", nil) {
		t.Fatal("OCI index content type was not recognized")
	}
	if !IsIndex("", []byte(`{"manifests":[{"digest":"sha256:x"}]}`)) {
		t.Fatal("manifest list JSON was not recognized")
	}
	if IsIndex("", []byte(`{"layers":[]}`)) {
		t.Fatal("manifest was mistaken for an index")
	}
}
