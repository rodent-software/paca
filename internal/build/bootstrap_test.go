//go:build linux || darwin || windows

package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/pacafile"
)

func TestResolveBootstrapSourceFileURL(t *testing.T) {
	dir := t.TempDir()
	media := filepath.Join(dir, "rootfs.tar.gz")
	data := []byte("test rootfs archive")
	if err := os.WriteFile(media, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	fileURL := "file://" + filepath.ToSlash(media)
	if runtime.GOOS == "windows" {
		fileURL = "file:///" + strings.TrimPrefix(filepath.ToSlash(media), "/")
	}
	got, err := resolveBootstrapSource(context.Background(), dir, pacafile.Source{
		URL:    fileURL,
		SHA256: digest,
	}, "test rootfs", nil)
	if err != nil {
		t.Fatalf("resolveBootstrapSource: %v", err)
	}
	if got != media {
		t.Fatalf("source path = %q, want %q", got, media)
	}
	_, err = resolveBootstrapSource(context.Background(), dir, pacafile.Source{
		URL:    fileURL,
		SHA256: strings.Repeat("0", 64),
	}, "test rootfs", nil)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("wrong checksum error = %v", err)
	}
}
