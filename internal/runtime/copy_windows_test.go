//go:build windows

package runtime

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsExtractGuestTarOverwritesReadOnlyFile(t *testing.T) {
	destination := t.TempDir()
	target := filepath.Join(destination, "pack.rev")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o444); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o200 != 0 {
		t.Fatalf("test setup did not make %s read-only: %v", target, info.Mode())
	}

	var buffer bytes.Buffer
	tw := tar.NewWriter(&buffer)
	body := []byte("new contents")
	if err := tw.WriteHeader(&tar.Header{Name: "pack.rev", Mode: 0o444, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	if err := windowsExtractGuestTar(bytes.NewReader(buffer.Bytes()), destination, true, true); err != nil {
		t.Fatalf("extract over read-only file: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("contents = %q, want %q", got, body)
	}
}

func TestClearWindowsReadOnlyIgnoresMissingAndWritableFiles(t *testing.T) {
	dir := t.TempDir()
	if err := clearWindowsReadOnly(filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	writable := filepath.Join(dir, "writable")
	if err := os.WriteFile(writable, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := clearWindowsReadOnly(writable); err != nil {
		t.Fatalf("writable file: %v", err)
	}
}
