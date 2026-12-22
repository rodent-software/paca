//go:build !windows

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func testAssetsArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "assets/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "assets/linux/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "assets/linux/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testAssetsServer(t *testing.T, archive []byte, sum string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	sums := fmt.Sprintf("%s  paca-linux-assets-amd64.tar.gz\n", sum)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/channels/stable/paca-linux-assets-amd64.tar.gz":
			_, _ = w.Write(archive)
		case "/channels/stable/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func TestInstallLinuxAssetsFromRelease(t *testing.T) {
	files := map[string][]byte{
		"vmlinuz":               []byte("kernel"),
		"initramfs.cpio.gz":     []byte("initramfs"),
		"initramfs-net.cpio.gz": []byte("network"),
		"scratch.ext4":          append(make([]byte, 128*1024), []byte("ext4")...),
	}
	archive := testAssetsArchive(t, files)
	sum := sha256.Sum256(archive)
	server, requests := testAssetsServer(t, archive, hex.EncodeToString(sum[:]))
	home := t.TempDir()
	if err := installLinuxAssetsFromRelease(context.Background(), server.Client(), server.URL+"/channels/stable", "amd64", home, false, nil); err != nil {
		t.Fatal(err)
	}
	assetDir := filepath.Join(home, "assets", "linux")
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(assetDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s contents differ", name)
		}
	}
	if !linuxAssetsInstalled(assetDir, "amd64") {
		t.Fatal("installed assets were not detected")
	}
	before := requests.Load()
	if err := installLinuxAssetsFromRelease(context.Background(), server.Client(), server.URL+"/channels/stable", "amd64", home, false, nil); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != before {
		t.Fatal("a repeated install without --force downloaded assets again")
	}
	if err := installLinuxAssetsFromRelease(context.Background(), server.Client(), server.URL+"/channels/stable", "amd64", home, true, nil); err != nil {
		t.Fatal(err)
	}
	if requests.Load() == before {
		t.Fatal("--force did not download assets again")
	}
}

func TestInstallLinuxAssetsRejectsBadChecksum(t *testing.T) {
	archive := testAssetsArchive(t, map[string][]byte{
		"vmlinuz":               []byte("kernel"),
		"initramfs.cpio.gz":     []byte("initramfs"),
		"initramfs-net.cpio.gz": []byte("network"),
		"scratch.ext4":          []byte("scratch"),
	})
	server, _ := testAssetsServer(t, archive, strings.Repeat("0", 64))
	home := t.TempDir()
	err := installLinuxAssetsFromRelease(context.Background(), server.Client(), server.URL+"/channels/stable", "amd64", home, false, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(home, "assets", "linux")); !os.IsNotExist(statErr) {
		t.Fatal("bad checksum still installed assets")
	}
}

func TestInstallLinuxAssetsRejectsUnsafeEntry(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	data := []byte("bad")
	if err := tw.WriteHeader(&tar.Header{Name: "../outside", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	err := extractLinuxAssetsArchive(buf.Bytes(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "unexpected entry") {
		t.Fatalf("error = %v", err)
	}
}
