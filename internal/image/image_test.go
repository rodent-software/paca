package image

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPreparedImage(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{
		"version": 1, "os": "darwin", "arch": "arm64", "cpuCount": 4,
		"memorySize": 8589934592, "macAddress": "02:00:00:00:00:01",
		"diskFormat": "raw"
	}`)
	write(t, filepath.Join(dir, "agent.json"), `{
		"protocolVersion": 1, "port": 8080, "user": "root",
		"installedAt": "2026-12-05T03:26:50Z", "agentPath": "/usr/local/bin/paca-agent",
		"guestOS": "darwin"
	}`)
	write(t, filepath.Join(dir, "source.json"), `{
		"name": "tahoe-base", "reference": "paca://example/tahoe:latest",
		"digest": "sha256:abc", "directory": "/tmp/tahoe-base",
		"assembledAt": "2026-12-05T03:26:50Z", "uncompressedDiskBytes": 1024,
		"chunkCount": 2, "nvramBytes": 64
	}`)
	write(t, filepath.Join(dir, "manifest.json"), `{"schemaVersion":1,"mediaType":"application/vnd.paca.image.v1+json","config":{"mediaType":"application/vnd.paca.config.v1+json","digest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","size":1}}`)
	write(t, filepath.Join(dir, "disk.img"), "disk")
	write(t, filepath.Join(dir, "nvram.bin"), "nvram")

	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !img.Prepared() || img.Agent.ProtocolVersion != 1 || img.Agent.Port != 8080 {
		t.Fatalf("agent = %+v", img.Agent)
	}
	if img.Source.Reference != "paca://example/tahoe:latest" || img.Source.ChunkCount != 2 {
		t.Fatalf("source = %+v", img.Source)
	}
	summary := img.Summary()
	if summary.OS != "darwin" || summary.Driver != "vz" || summary.DiskFormat != "raw" {
		t.Fatalf("summary = %+v", summary)
	}
	if summary.DiskBytes != 4 || summary.NVRAMBytes != 5 {
		t.Fatalf("sizes = %d/%d", summary.DiskBytes, summary.NVRAMBytes)
	}
}

func TestListSkipsNonImages(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "vms", "good", "config.json"), `{"os":"darwin","arch":"arm64","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`)
	write(t, filepath.Join(home, "vms", "not-an-image", "readme"), "x")
	images, err := List(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0].Name != "good" {
		t.Fatalf("images = %+v", images)
	}
}

func TestWindowsDiskSelection(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{"os":"windows","arch":"amd64","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`)
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if img.Config.OS != "windows" || img.Config.Arch != "amd64" {
		t.Fatalf("config = %+v", img.Config)
	}
	if got := filepath.Base(img.DiskPath()); got != "disk.vhdx" {
		t.Fatalf("disk = %s", got)
	}
	if got := img.Summary().Driver; got != "hyperv" {
		t.Fatalf("driver = %s", got)
	}
}

func TestWindowsRawDiskSelection(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{"os":"windows","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`)
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(img.DiskPath()); got != "disk.img" {
		t.Fatalf("disk = %s", got)
	}
	if got := img.Summary().Driver; got != "vz" {
		t.Fatalf("driver = %s", got)
	}
}

func write(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadIgnoresLegacyManifest(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{"os":"darwin","arch":"arm64","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01","diskFormat":"raw"}`)
	write(t, filepath.Join(dir, "manifest.json"), `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","size":1},"layers":[]}`)
	write(t, filepath.Join(dir, "disk.img"), "disk")
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !img.LegacyManifest || img.Manifest != nil {
		t.Fatalf("legacy image = %+v", img)
	}
	if !img.Summary().LegacyManifest {
		t.Fatal("summary did not report the legacy manifest")
	}
}

func TestLoadRejectsBrokenPacaManifest(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{"os":"darwin","arch":"arm64","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01","diskFormat":"raw"}`)
	write(t, filepath.Join(dir, "manifest.json"), `{"schemaVersion":1,"mediaType":"application/vnd.paca.image.v1+json","config":{"mediaType":"application/vnd.paca.config.v1+json","digest":"not-a-digest","size":1}}`)
	if _, err := Load(dir); err == nil {
		t.Fatal("broken Paca manifest was accepted")
	}
}
