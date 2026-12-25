package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/run"
)

func TestPublishReplacesLocalImage(t *testing.T) {
	home := t.TempDir()
	makeBuilt := func(content string) (string, Image) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "rootfs", "etc", "os-release"), content)
		return dir, Image{
			Name: "built",
			Dir:  dir,
			Config: Config{
				OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs",
				CPUCount: 2, MemorySize: 1 << 30, MACAddress: "02:00:00:00:00:01",
			},
			Agent: &AgentMarker{ProtocolVersion: 1, Port: 1024, User: "root",
				InstalledAt: "2026-01-01T00:00:00Z", AgentPath: "/paca-agent", GuestOS: "linux"},
			Policy: []byte("version: 1\ndefault: deny\nrules: []\n"),
		}
	}
	options := PublishOptions{
		Source: Source{Name: "demo", Definition: "demo.Pacafile", DefinitionDigest: "sha256:" + strings.Repeat("a", 64), Base: "scratch:" + strings.Repeat("b", 64)},
	}
	builtDir, built := makeBuilt("first\n")
	published, digest, err := Publish(home, built, options)
	if err != nil {
		t.Fatal(err)
	}
	if published.Identity() != digest {
		t.Fatalf("identity = %s, returned digest = %s", published.Identity(), digest)
	}
	if published.Source == nil || published.Source.Name != "demo" || published.Source.Definition != "demo.Pacafile" ||
		published.Source.Reference != "demo" || published.Source.Directory != filepath.Join(home, "vms", "demo") ||
		published.Source.AssembledAt == "" || published.Source.Digest != digest.String() {
		t.Fatalf("source = %+v", published.Source)
	}
	if published.Agent == nil || published.Agent.InstalledAt != "2026-01-01T00:00:00Z" || published.Policy == nil {
		t.Fatalf("published image = %+v", published)
	}
	if _, err := os.Stat(filepath.Join(builtDir, "rootfs")); !os.IsNotExist(err) {
		t.Fatalf("built rootfs remained after publish: %v", err)
	}
	rootfsDir := published.RootfsPath()
	if err := os.Chtimes(rootfsDir, time.Unix(1000, 0), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	if modified, err := published.Age(); err != nil || modified.IsZero() {
		t.Fatalf("Age = %v, %v", modified, err)
	}

	_, second := makeBuilt("second\n")
	second.Policy = []byte("version: 1\ndefault: allow\nrules: []\n")
	replaced, secondDigest, err := Publish(home, second, options)
	if err != nil {
		t.Fatal(err)
	}
	if secondDigest == digest {
		t.Fatal("changing the image content did not change its identity")
	}
	data, err := os.ReadFile(filepath.Join(replaced.RootfsPath(), "etc", "os-release"))
	if err != nil || string(data) != "second\n" {
		t.Fatalf("replaced rootfs = %q, %v", data, err)
	}
	entries, err := os.ReadDir(filepath.Join(home, "vms"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "demo" {
		t.Fatalf("vms entries after replace = %v", entries)
	}
}

func TestPublishDiskImageAndErrors(t *testing.T) {
	home := t.TempDir()
	builtDir := t.TempDir()
	write(t, filepath.Join(builtDir, "disk.vhdx"), "vhd")
	write(t, filepath.Join(builtDir, "nvram.bin"), "nvram")
	built := Image{
		Dir: builtDir,
		Config: Config{
			OS: "windows", Arch: "amd64", DiskFormat: "vhdx", CPUCount: 2,
			MemorySize: 2 << 30, MACAddress: "02:00:00:00:00:01", VTPM: true,
		},
	}
	published, digest, err := Publish(home, built, PublishOptions{
		Source: Source{Name: "win", Definition: "win.Pacafile", DefinitionDigest: artifact.FromBytes([]byte("win")).String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if digest == "" || published.Config.DiskFormat != "vhdx" || published.Summary().Driver != "hyperv" {
		t.Fatalf("published = %+v", published)
	}
	if data, err := os.ReadFile(filepath.Join(published.Dir, "disk.vhdx")); err != nil || string(data) != "vhd" {
		t.Fatalf("disk = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(published.Dir, "nvram.bin")); err != nil || string(data) != "nvram" {
		t.Fatalf("nvram = %q, %v", data, err)
	}
	if _, _, err := Publish(home, Image{Dir: t.TempDir()}, PublishOptions{Source: Source{Name: "../bad"}}); err == nil {
		t.Fatal("Publish accepted an invalid name")
	}
	if _, _, err := Publish(home, Image{Dir: t.TempDir(), Config: Config{OS: "linux", Boot: "rootfs", DiskFormat: "rootfs"}}, PublishOptions{Source: Source{Name: "empty"}}); err == nil || !strings.Contains(err.Error(), "no rootfs") {
		t.Fatalf("missing rootfs error = %v", err)
	}
}

func TestNormalizeRootfsArchiveIsDeterministic(t *testing.T) {
	makeArchive := func(compress bool, entries ...tar.Header) []byte {
		t.Helper()
		var tarBuf bytes.Buffer
		tw := tar.NewWriter(&tarBuf)
		for i := range entries {
			header := entries[i]
			if header.Typeflag == tar.TypeReg {
				content := "hello from " + header.Name + "\n"
				header.Size = int64(len(content))
				if err := tw.WriteHeader(&header); err != nil {
					t.Fatal(err)
				}
				if _, err := tw.Write([]byte(content)); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := tw.WriteHeader(&header); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if !compress {
			return tarBuf.Bytes()
		}
		var gzBuf bytes.Buffer
		gz := gzip.NewWriter(&gzBuf)
		if _, err := gz.Write(tarBuf.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return gzBuf.Bytes()
	}
	input := makeArchive(true,
		tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(12345, 0)},
		tar.Header{Name: "./etc/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(12345, 0)},
		tar.Header{Name: "./etc/motd", Typeflag: tar.TypeReg, Mode: 0o640, ModTime: time.Unix(12345, 0)},
		tar.Header{Name: "./link", Typeflag: tar.TypeSymlink, Linkname: "etc/motd", ModTime: time.Unix(12345, 0)},
	)
	var first, second bytes.Buffer
	if err := NormalizeRootfsArchive(bytes.NewReader(input), &first); err != nil {
		t.Fatal(err)
	}
	if err := NormalizeRootfsArchive(bytes.NewReader(input), &second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("normalized rootfs archive is not deterministic")
	}
	gz, err := gzip.NewReader(bytes.NewReader(first.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
		if !header.ModTime.Equal(time.Unix(0, 0).UTC()) {
			t.Errorf("%s modtime = %v", header.Name, header.ModTime)
		}
		if header.Name == "etc/motd" {
			data, err := io.ReadAll(tr)
			if err != nil || string(data) != "hello from ./etc/motd\n" {
				t.Errorf("motd content = %q, %v", data, err)
			}
			if header.Mode != 0o640 {
				t.Errorf("motd mode = %o", header.Mode)
			}
		}
		if header.Name == "link" && header.Linkname != "etc/motd" {
			t.Errorf("link target = %q", header.Linkname)
		}
	}
	if strings.Join(names, ",") != "etc/,etc/motd,link" {
		t.Fatalf("normalized names = %v", names)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	// Plain tar input is accepted and still emitted as a reproducible gzip.
	plain := makeArchive(false, tar.Header{Name: "file", Typeflag: tar.TypeReg, Mode: 0o600})
	var normalized bytes.Buffer
	if err := NormalizeRootfsArchive(bytes.NewReader(plain), &normalized); err != nil {
		t.Fatal(err)
	}
	if err := NormalizeRootfsArchive(bytes.NewReader([]byte("PK\x03\x04zip")), &normalized); err == nil || !strings.Contains(err.Error(), "zip rootfs archives") {
		t.Fatalf("zip archive error = %v", err)
	}
	unsafe := makeArchive(false, tar.Header{Name: "../escape", Typeflag: tar.TypeReg, Mode: 0o600})
	if err := NormalizeRootfsArchive(bytes.NewReader(unsafe), &normalized); err == nil {
		t.Fatal("traversal entry was accepted")
	}

	sourcePath := filepath.Join(t.TempDir(), "source.tar.gz")
	if err := os.WriteFile(sourcePath, input, 0o644); err != nil {
		t.Fatal(err)
	}
	destPath := filepath.Join(t.TempDir(), "normalized.tar.gz")
	if err := normalizeRootfsTarFile(sourcePath, destPath); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(destPath); err != nil || len(data) == 0 {
		t.Fatalf("normalized file = %d bytes, %v", len(data), err)
	}

	layersDir := filepath.Join(t.TempDir(), RootfsLayersDirectory)
	if err := os.MkdirAll(filepath.Join(layersDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(layersDir, "200.tar.gz"), "b")
	write(t, filepath.Join(layersDir, "100.tar.gz"), "a")
	layers, err := (Image{Dir: filepath.Dir(layersDir)}).RootfsLayers()
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) != 2 || filepath.Base(layers[0]) != "100.tar.gz" || filepath.Base(layers[1]) != "200.tar.gz" {
		t.Fatalf("RootfsLayers = %v", layers)
	}
	if none, err := (Image{Dir: t.TempDir()}).RootfsLayers(); err != nil || none != nil {
		t.Fatalf("missing layers = %v, %v", none, err)
	}
}

func seedPruneHome(t *testing.T, now time.Time) (string, map[string]string) {
	t.Helper()
	home := t.TempDir()
	makeImage := func(name, definition, builtAt string, size int) string {
		dir := filepath.Join(home, "vms", name)
		write(t, filepath.Join(dir, "config.json"), `{"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":1073741824,"macAddress":"02:00:00:00:00:01"}`)
		source := `{"name":"` + name + `","assembledAt":"` + builtAt + `","definition":"` + definition + `","builtAt":"` + builtAt + `"}`
		write(t, filepath.Join(dir, "source.json"), source)
		write(t, filepath.Join(dir, "rootfs", "file"), strings.Repeat("x", size))
		return dir
	}
	old := now.Add(-2 * time.Hour).Format(time.RFC3339)
	recent := now.Add(-30 * time.Minute).Format(time.RFC3339)
	dirs := map[string]string{
		"old":      makeImage("old", "old.Pacafile", old, 100),
		"inuse":    makeImage("inuse", "inuse.Pacafile", old, 80),
		"recent":   makeImage("recent", "recent.Pacafile", recent, 60),
		"imported": makeImage("imported", "", old, 40),
	}
	write(t, filepath.Join(dirs["imported"], "source.json"), `{"name":"imported","reference":"import","assembledAt":"`+old+`"}`)
	hidden := filepath.Join(home, "vms", ".staging")
	write(t, filepath.Join(hidden, "config.json"), `{}`)
	dirs[".staging"] = hidden
	activeRunDir := filepath.Join(home, "runs", "active")
	if err := run.SaveAt(activeRunDir, run.State{Name: "active", Image: "inuse", ImageDirectory: dirs["inuse"]}); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, "store")
	write(t, filepath.Join(legacy, "chunk"), strings.Repeat("y", 32))
	return home, dirs
}

func TestPruneBuiltImagesAndLegacyStore(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	home, dirs := seedPruneHome(t, now)
	oldSize, err := directorySize(dirs["old"])
	if err != nil {
		t.Fatal(err)
	}
	legacySize, err := directorySize(filepath.Join(home, "store"))
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	result, err := Prune(context.Background(), home, PruneOptions{
		Images: true, Age: time.Hour, Now: now, Log: func(line string) { logs = append(logs, line) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Images) != 1 || result.Images[0] != "old" {
		t.Fatalf("pruned images = %v", result.Images)
	}
	if result.ImageBytes != oldSize || result.LegacyStoreBytes != legacySize || result.Reclaimed() != oldSize+legacySize {
		t.Fatalf("prune sizes = %+v, want image=%d legacy=%d", result, oldSize, legacySize)
	}
	if len(logs) < 2 {
		t.Fatalf("prune logs = %v", logs)
	}
	if _, err := os.Stat(dirs["old"]); !os.IsNotExist(err) {
		t.Fatalf("old image still exists: %v", err)
	}
	for _, kept := range []string{"inuse", "recent", "imported", ".staging"} {
		if _, err := os.Stat(dirs[kept]); err != nil {
			t.Errorf("kept image %s: %v", kept, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "store")); !os.IsNotExist(err) {
		t.Fatalf("legacy store still exists: %v", err)
	}

	home2, dirs2 := seedPruneHome(t, now)
	oldSize2, _ := directorySize(dirs2["old"])
	dry, err := Prune(context.Background(), home2, PruneOptions{Images: true, Age: time.Hour, Now: now, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.Images) != 1 || dry.ImageBytes != oldSize2 || dry.LegacyStoreBytes == 0 {
		t.Fatalf("dry-run result = %+v", dry)
	}
	if _, err := os.Stat(dirs2["old"]); err != nil {
		t.Fatalf("dry-run removed the image: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home2, "store")); err != nil {
		t.Fatalf("dry-run removed the legacy store: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Prune(ctx, home, PruneOptions{}); err == nil {
		t.Fatal("Prune ignored a canceled context")
	}
}
