package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/internal/oci"
)

type mapBlobs map[oci.Digest][]byte

func (m mapBlobs) Blob(_ context.Context, digest oci.Digest, _ int64) ([]byte, error) {
	data, ok := m[digest]
	if !ok {
		return nil, os.ErrNotExist
	}
	return data, nil
}

type tarEntry struct {
	name     string
	body     string
	typeflag byte
	link     string
	mode     int64
}

func tarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{Name: entry.name, Mode: mode, Typeflag: entry.typeflag, Linkname: entry.link}
		if entry.typeflag == 0 {
			header.Typeflag = tar.TypeReg
			header.Size = int64(len(entry.body))
		}
		if entry.typeflag == tar.TypeDir {
			header.Mode = 0o755
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func TestUnpackRootfs(t *testing.T) {
	config := []byte(`{"os":"linux","architecture":"` + runtime.GOARCH + `","config":{"Env":["PATH=/bin"],"Cmd":["/bin/sh"],"User":"nobody","WorkingDir":"/work"}}`)
	lower := tarGz(t, []tarEntry{
		{name: "bin/", typeflag: tar.TypeDir},
		{name: "bin/busybox", body: "binary"},
		{name: "bin/sh", typeflag: tar.TypeSymlink, link: "/bin/busybox"},
		{name: "etc/old", body: "old"},
		{name: "etc/keep", body: "keep"},
		{name: "dir/old", body: "old"},
	})
	upper := tarGz(t, []tarEntry{
		{name: "etc/.wh.old"},
		{name: "etc/new", body: "new"},
		{name: "dir/.wh..wh..opq"},
		{name: "dir/new", body: "new"},
	})
	configDigest := oci.FromBytes(config)
	lowerDigest := oci.FromBytes(lower)
	upperDigest := oci.FromBytes(upper)
	resolved := oci.ResolvedImage{
		Manifest: oci.Manifest{
			Config: &oci.Descriptor{MediaType: oci.MediaTypeOCIManifest, Digest: configDigest.String(), Size: int64(len(config))},
			Layers: []oci.Descriptor{
				{MediaType: "application/vnd.oci.image.layer.v1.tar+gzip", Digest: lowerDigest.String(), Size: int64(len(lower))},
				{MediaType: "application/vnd.oci.image.layer.v1.tar+gzip", Digest: upperDigest.String(), Size: int64(len(upper))},
			},
		},
		ManifestBytes: []byte(`{"schemaVersion":2}`),
	}
	blobs := mapBlobs{configDigest: config, lowerDigest: lower, upperDigest: upper}
	dir := filepath.Join(t.TempDir(), "alpine")
	source, err := UnpackRootfs(context.Background(), resolved, "alpine", dir, false, blobs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if source.ChunkCount != 2 || source.Digest == "" {
		t.Fatalf("source = %+v", source)
	}
	for _, path := range []string{"bin/busybox", "etc/keep", "etc/new", "dir/new"} {
		if _, err := os.Stat(filepath.Join(dir, "rootfs", path)); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, path := range []string{"etc/old", "dir/old"} {
		if _, err := os.Stat(filepath.Join(dir, "rootfs", path)); !os.IsNotExist(err) {
			t.Errorf("%s survived: %v", path, err)
		}
	}
	link, err := os.Readlink(filepath.Join(dir, "rootfs", "bin", "sh"))
	if err != nil {
		t.Fatal(err)
	}
	if link != "busybox" {
		t.Fatalf("bin/sh -> %q, want busybox", link)
	}
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !img.IsRootfs() || img.Config.OS != "linux" || img.Config.Arch != runtime.GOARCH {
		t.Fatalf("image = %+v", img.Config)
	}
	if img.OCIConfig == nil || strings.Join(img.OCIConfig.Config.Cmd, " ") != "/bin/sh" || img.OCIConfig.Config.User != "nobody" {
		t.Fatalf("oci config = %+v", img.OCIConfig)
	}
	if sum := img.Summary(); sum.Driver != "kvm" || sum.DiskFormat != "rootfs" {
		t.Fatalf("summary = %+v", sum)
	}
	if err := InstallLinuxAgent(dir, []byte("agent"), 1024); err != nil {
		t.Fatal(err)
	}
	img, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !img.Prepared() || img.Agent.GuestOS != "linux" || img.Agent.Port != 1024 {
		t.Fatalf("agent = %+v", img.Agent)
	}
	data, err := os.ReadFile(filepath.Join(dir, "rootfs", "usr", "local", "bin", "paca-agent"))
	if err != nil || string(data) != "agent" {
		t.Fatalf("agent file = %q, %v", data, err)
	}
}

func TestUnpackRootfsRejectsWrongPlatform(t *testing.T) {
	config := []byte(`{"os":"linux","architecture":"not-` + runtime.GOARCH + `"}`)
	digest := oci.FromBytes(config)
	resolved := oci.ResolvedImage{Manifest: oci.Manifest{
		Config: &oci.Descriptor{Digest: digest.String(), Size: int64(len(config))},
		Layers: []oci.Descriptor{{MediaType: "application/vnd.oci.image.layer.v1.tar", Digest: oci.FromBytes(nil).String()}},
	}}
	if _, err := UnpackRootfs(context.Background(), resolved, "x", filepath.Join(t.TempDir(), "x"), false, mapBlobs{digest: config}, nil); err == nil {
		t.Fatal("wrong platform was accepted")
	}
}

func TestUnpackRootfsWritesManifest(t *testing.T) {
	config := []byte(`{"os":"linux","architecture":"` + runtime.GOARCH + `"}`)
	layer := tarGz(t, []tarEntry{{name: "etc/os-release", body: "Alpine"}})
	configDigest := oci.FromBytes(config)
	layerDigest := oci.FromBytes(layer)
	manifest := []byte(`{"schemaVersion":2,"layers":[]}`)
	resolved := oci.ResolvedImage{
		Manifest:      oci.Manifest{Config: &oci.Descriptor{Digest: configDigest.String(), Size: int64(len(config))}, Layers: []oci.Descriptor{{MediaType: "application/vnd.oci.image.layer.v1.tar+gzip", Digest: layerDigest.String(), Size: int64(len(layer))}}},
		ManifestBytes: manifest,
	}
	dir := filepath.Join(t.TempDir(), "x")
	if _, err := UnpackRootfs(context.Background(), resolved, "x", dir, false, mapBlobs{configDigest: config, layerDigest: layer}, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil || !bytes.Equal(data, manifest) {
		t.Fatalf("manifest = %q, %v", data, err)
	}
	var oc oci.Manifest
	if err := json.Unmarshal(data, &oc); err != nil {
		t.Fatal(err)
	}
}
