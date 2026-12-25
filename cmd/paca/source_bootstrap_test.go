package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	baseimages "rodent.software/paca/images"
	"rodent.software/paca/pacafile"
)

func TestResolveCatalogEntryAndBootstrapForEntry(t *testing.T) {
	entry, err := resolveCatalogEntry("ubuntu-24.04.5-amd64")
	if err != nil || entry.OS != "linux" || entry.Arch != "amd64" {
		t.Fatalf("exact catalog lookup = %+v, %v", entry, err)
	}
	if entry, err := resolveCatalogEntry("windows"); err != nil || entry.Kind != "windows" {
		t.Fatalf("unique platform lookup = %+v, %v", entry, err)
	}
	if _, err := resolveCatalogEntry("linux"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous platform lookup = %v", err)
	}
	if _, err := resolveCatalogEntry("no-such-image"); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown catalog lookup = %v", err)
	}
	source := pacafile.Source{Catalog: entry.Name}
	for kind, build := range map[string]func(*pacafile.Bootstrap) bool{
		"linux":   func(b *pacafile.Bootstrap) bool { return b.Linux != nil && b.Linux.Rootfs.Catalog == entry.Name },
		"macos":   func(b *pacafile.Bootstrap) bool { return b.MacOS != nil && b.MacOS.RestoreImage.Catalog == entry.Name },
		"windows": func(b *pacafile.Bootstrap) bool { return b.Windows != nil && b.Windows.ISO.Catalog == entry.Name },
	} {
		e := baseimages.CatalogEntry{Name: entry.Name, Kind: kind, DiskSize: "64GiB", ImageIndex: 3}
		got := bootstrapForEntry(e, source)
		if got == nil || !build(got) {
			t.Errorf("bootstrapForEntry(%s) = %+v", kind, got)
		}
		if kind == "windows" && got.Windows.ImageIndex != 3 {
			t.Errorf("windows image index = %d, want 3", got.Windows.ImageIndex)
		}
	}
	if got := bootstrapForEntry(baseimages.CatalogEntry{Kind: "other"}, source); got != nil {
		t.Fatalf("unknown bootstrap kind = %+v", got)
	}
	if got := bootstrapForEntry(baseimages.CatalogEntry{Kind: "windows"}, source); got == nil || got.Windows.ImageIndex != 1 {
		t.Fatalf("default windows image index = %+v", got)
	}
}

func TestSourceCacheCommands(t *testing.T) {
	home := t.TempDir()
	if err := sourceCommand(nil); err == nil {
		t.Fatal("source with no arguments was accepted")
	}
	if err := sourceCommand([]string{"list", "--home"}); err == nil {
		t.Fatal("--home without a value was accepted")
	}
	if err := sourceCommand([]string{"bad", "--home", home}); err == nil {
		t.Fatal("unknown source action was accepted")
	}
	if err := sourceCommand([]string{"verify", "--home", home}); err == nil {
		t.Fatal("verify without a catalog name was accepted")
	}
	if err := listBootstrapSources(home); err != nil {
		t.Fatalf("empty list: %v", err)
	}
	if err := pruneBootstrapSources(home); err != nil {
		t.Fatalf("empty prune: %v", err)
	}
	if err := sourceCommand([]string{"list", "--home=" + home}); err != nil {
		t.Fatalf("sourceCommand list: %v", err)
	}
	if err := verifyBootstrapSource(home, "no-such-catalog"); err == nil {
		t.Fatal("unknown catalog verify was accepted")
	}
	if err := verifyBootstrapSource(home, "alpine-3.22.8-amd64"); err == nil {
		t.Fatal("uncached source verify was accepted")
	}
	entry, ok := baseimages.Lookup("alpine-3.22.8-amd64")
	if !ok {
		t.Fatal("catalog entry missing")
	}
	digest, err := pacafile.ParseSourceDigest(entry.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cacheRoot(home), digest.Hex())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	media := filepath.Join(dir, "rootfs.tar.gz")
	if err := os.WriteFile(media, []byte("not the real media"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyBootstrapSource(home, entry.Name); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("mismatched source verify = %v", err)
	}
	if err := listBootstrapSources(home); err != nil {
		t.Fatalf("list with cached media: %v", err)
	}
	if err := pruneBootstrapSources(home); err != nil {
		t.Fatalf("prune cached media: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("pruned cache directory still exists: %v", err)
	}
	// A hidden partial file is not a cached source, and a directory entry is
	// presented only when a regular file exists inside it.
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".download.part"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := findCachedFile(dir); ok {
		t.Fatal("partial file was reported as cached")
	}
	if err := os.WriteFile(filepath.Join(dir, "media.iso"), []byte("media"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := findCachedFile(dir); !ok || filepath.Base(got) != "media.iso" {
		t.Fatalf("findCachedFile = %q, %v", got, ok)
	}
	if got := catalogNamesForDigest(entry.SHA256); !strings.Contains(got, entry.Name) {
		t.Fatalf("catalogNamesForDigest = %q", got)
	}
	if got := formatSize(2 * 1024 * 1024); got != "2.0 MiB" {
		t.Fatalf("formatSize = %q", got)
	}
}

func TestCatalogDigestNameMatching(t *testing.T) {
	// An unknown digest has no catalog name, while every catalog digest maps back
	// to at least its own entry.
	if got := catalogNamesForDigest(strings.Repeat("0", 64)); got != "-" {
		t.Fatalf("empty digest names = %q", got)
	}
	entry := baseimages.Entries()[0]
	if got := catalogNamesForDigest(entry.SHA256); !strings.Contains(got, entry.Name) {
		t.Fatalf("digest names = %q, want %q", got, entry.Name)
	}
	if got := hex.EncodeToString(sha256.New().Sum(nil)); len(got) != 64 {
		t.Fatalf("sanity hash length = %d", len(got))
	}
}
