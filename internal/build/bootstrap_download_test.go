package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/pacafile"
)

func TestResolveBootstrapSourceDownloadsCachesAndResumes(t *testing.T) {
	payload := []byte("bootstrap installation media bytes")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	expected := "sha256:" + digest
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if start := r.Header.Get("Range"); start != "" {
			var offset int
			if _, err := fmt.Sscanf(start, "bytes=%d-", &offset); err != nil || offset < 0 || offset > len(payload) {
				rw.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			rw.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(payload)-1, len(payload)))
			rw.WriteHeader(http.StatusPartialContent)
			_, _ = rw.Write(payload[offset:])
			return
		}
		_, _ = rw.Write(payload)
	}))
	defer server.Close()

	home := t.TempDir()
	source := pacafile.Source{URL: server.URL + "/media.tar.gz", SHA256: expected}
	var log strings.Builder
	got, err := resolveBootstrapSource(context.Background(), home, source, "rootfs", &log)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(home, "cache", "bootstrap", digest, "media.tar.gz")
	if got != wantPath {
		t.Fatalf("downloaded path = %q, want %q", got, wantPath)
	}
	if data, err := os.ReadFile(got); err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("downloaded data = %q, %v", data, err)
	}
	if !strings.Contains(log.String(), "fetching rootfs from") || !strings.Contains(log.String(), "fetched rootfs") {
		t.Fatalf("download log = %q", log.String())
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
	log.Reset()
	got, err = resolveBootstrapSource(context.Background(), home, source, "rootfs", &log)
	if err != nil || got != wantPath {
		t.Fatalf("cached source = %q, %v", got, err)
	}
	if requests.Load() != 1 || !strings.Contains(log.String(), "using cached rootfs") {
		t.Fatalf("cache was not used: requests=%d log=%q", requests.Load(), log.String())
	}

	// A resumed download verifies the combined bytes even when the partial file
	// already contains the first half.
	resumeHome := t.TempDir()
	partialDir := filepath.Join(resumeHome, "cache", "bootstrap", digest)
	if err := os.MkdirAll(partialDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partialDir, ".download.part"), payload[:10], 0o644); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	got, err = resolveBootstrapSource(context.Background(), resumeHome, source, "rootfs", &log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "resuming rootfs") {
		t.Fatalf("resume log = %q", log.String())
	}
	if data, err := os.ReadFile(got); err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("resumed data = %q, %v", data, err)
	}

	// A server that answers Range with 200 starts over instead of appending to
	// the partial file.
	restartHome := t.TempDir()
	restartDir := filepath.Join(restartHome, "cache", "bootstrap", digest)
	if err := os.MkdirAll(restartDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restartDir, ".download.part"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write(payload)
	}))
	defer plain.Close()
	plainSource := pacafile.Source{URL: plain.URL + "/plain.tar.gz", SHA256: expected}
	got, err = resolveBootstrapSource(context.Background(), restartHome, plainSource, "rootfs", nil)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(got); err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("restarted data = %q, %v", data, err)
	}

	// A 416 response accepts an already-complete partial without another body.
	completeHome := t.TempDir()
	completeDir := filepath.Join(completeHome, "cache", "bootstrap", digest)
	if err := os.MkdirAll(completeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(completeDir, ".download.part"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	onlyRange := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	}))
	defer onlyRange.Close()
	rangeSource := pacafile.Source{URL: onlyRange.URL + "/complete.tar.gz", SHA256: expected}
	got, err = resolveBootstrapSource(context.Background(), completeHome, rangeSource, "rootfs", nil)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(got); err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("416 complete data = %q, %v", data, err)
	}

	// A 416 response with a bad partial restarts with a fresh, un-ranged GET.
	var fallbackRequests atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		fallbackRequests.Add(1)
		if r.Header.Get("Range") != "" {
			rw.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		_, _ = rw.Write(payload)
	}))
	defer fallback.Close()
	fallbackHome := t.TempDir()
	fallbackDir := filepath.Join(fallbackHome, "cache", "bootstrap", digest)
	if err := os.MkdirAll(fallbackDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fallbackDir, ".download.part"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	fallbackSource := pacafile.Source{URL: fallback.URL + "/fallback.tar.gz", SHA256: expected}
	got, err = resolveBootstrapSource(context.Background(), fallbackHome, fallbackSource, "rootfs", nil)
	if err != nil {
		t.Fatal(err)
	}
	if fallbackRequests.Load() != 2 {
		t.Fatalf("fallback requests = %d, want 2", fallbackRequests.Load())
	}
	if data, err := os.ReadFile(got); err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("fallback data = %q, %v", data, err)
	}
}

func TestResolveBootstrapSourceErrors(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	badDigest := pacafile.Source{URL: "https://example.test/a", SHA256: "not-a-digest"}
	if _, err := resolveBootstrapSource(ctx, home, badDigest, "rootfs", nil); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad digest error = %v", err)
	}
	if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{URL: "://bad", SHA256: strings.Repeat("a", 64)}, "rootfs", nil); err == nil || !strings.Contains(err.Error(), "URL") {
		t.Fatalf("bad URL error = %v", err)
	}
	if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{URL: "file://", SHA256: strings.Repeat("a", 64)}, "rootfs", nil); err == nil {
		t.Fatal("empty file URL accepted")
	}
	if runtime.GOOS != "windows" {
		if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{URL: "file://remote-host/tmp/x", SHA256: strings.Repeat("a", 64)}, "rootfs", nil); err == nil {
			t.Fatal("remote file URL host accepted")
		}
	}

	missing := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		http.Error(rw, "gone", http.StatusNotFound)
	}))
	defer missing.Close()
	if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{URL: missing.URL + "/x", SHA256: strings.Repeat("a", 64)}, "rootfs", nil); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("404 error = %v", err)
	}

	badContent := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write([]byte("wrong content"))
	}))
	defer badContent.Close()
	if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{URL: badContent.URL + "/media.bin", SHA256: strings.Repeat("a", 64)}, "rootfs", nil); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("checksum mismatch error = %v", err)
	}
}

func TestDownloadProgressAndFileURLValidation(t *testing.T) {
	var logs []string
	last := time.Now().Add(-5 * time.Second)
	p := &downloadProgress{
		label: "rootfs", written: 512, total: 2048, start: last, last: last,
		logf: func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		},
	}
	if n, err := p.Write(make([]byte, 128)); err != nil || n != 128 {
		t.Fatalf("progress Write = %d, %v", n, err)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "rootfs") || !strings.Contains(logs[0], "ETA") {
		t.Fatalf("progress report = %v", logs)
	}
	p.report(true)
	if len(logs) != 2 {
		t.Fatalf("done report not produced: %v", logs)
	}
	unknownTotal := &downloadProgress{label: "x", written: 10, start: time.Now().Add(-time.Second), last: time.Now(), logf: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}}
	unknownTotal.report(false)
	if len(logs) != 3 || !strings.Contains(logs[2], "10 B") {
		t.Fatalf("unknown-total report = %v", logs)
	}
	if err := verifyFileDigest(filepath.Join(t.TempDir(), "missing"), artifact.Digest("sha256:"+strings.Repeat("0", 64))); err == nil {
		t.Fatal("missing file digest accepted")
	}
}
