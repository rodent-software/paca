package build

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/pacafile"
)

func artifactDigestForTest(data []byte) artifact.Digest {
	return artifact.FromBytes(data)
}

func testPlanWithSecrets(secrets ...pacafile.Secret) pacafile.Plan {
	run := "true"
	file := pacafile.File{
		Name:     "test",
		From:     "scratch",
		Platform: &pacafile.Platform{OS: "linux", Arch: "amd64"},
		Bootstrap: &pacafile.Bootstrap{Linux: &pacafile.LinuxBootstrap{
			Rootfs: pacafile.Source{URL: "https://example.test/rootfs.tar.gz", SHA256: strings.Repeat("a", 64)},
		}},
		Build: pacafile.Build{Steps: []pacafile.Step{{Run: &run}}, Secrets: secrets},
	}
	return pacafile.Plan{File: file, Platform: *file.Platform}
}

func TestPreflightSecretValidation(t *testing.T) {
	t.Setenv("PACA_TEST_SECRET", "value")
	home := t.TempDir()
	plan := testPlanWithSecrets()
	if err := Preflight(plan, nil, home); err != nil {
		t.Fatalf("clean preflight = %v", err)
	}
	if err := Preflight(plan, map[string]string{"extra": "env:PACA_TEST_SECRET"}, home); err == nil || !strings.Contains(err.Error(), "unknown --secret id") {
		t.Fatalf("unknown secret preflight = %v", err)
	}
	plan = testPlanWithSecrets(pacafile.Secret{ID: "token", Target: "/run/secrets/token"})
	if err := Preflight(plan, nil, home); err == nil || !strings.Contains(err.Error(), "has no --secret source") {
		t.Fatalf("missing secret source = %v", err)
	}
	if err := Preflight(plan, map[string]string{"token": "  "}, home); err == nil {
		t.Fatal("blank secret source accepted")
	}
	if err := Preflight(plan, map[string]string{"token": "env:PACA_TEST_SECRET"}, home); err != nil {
		t.Fatalf("env secret preflight = %v", err)
	}
	if err := Preflight(plan, map[string]string{"token": "env:PACA_MISSING"}, home); err == nil {
		t.Fatal("unset env secret accepted")
	}
	secretFile := filepath.Join(home, "secret")
	if err := os.WriteFile(secretFile, []byte("value"), 0o600); err != nil {
		t.Fatal(err)
	}
	hardenTestSecretFile(t, secretFile)
	if err := Preflight(plan, map[string]string{"token": "file:" + secretFile}, home); err != nil {
		t.Fatalf("file secret preflight = %v", err)
	}
	if err := Preflight(plan, map[string]string{"token": "file:" + filepath.Join(home, "missing")}, home); err == nil {
		t.Fatal("missing file secret accepted")
	}
	if err := checkSecretSource("env:PACA_TEST_SECRET", ""); err != nil {
		t.Fatalf("checkSecretSource default home = %v", err)
	}
}

func TestBootstrapSourceHelpers(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{Catalog: "no-such-catalog"}, "rootfs", nil); err == nil {
		t.Fatal("unknown catalog source accepted")
	}
	if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{URL: "ns://bad", SHA256: strings.Repeat("a", 64)}, "rootfs", nil); err == nil {
		t.Fatal("unsupported URL scheme accepted")
	}
	if _, err := resolveBootstrapSource(ctx, home, pacafile.Source{URL: "https://example.test/a", SHA256: "bad"}, "rootfs", nil); err == nil {
		t.Fatal("bad digest accepted")
	}
	content := []byte("bootstrap content")
	digest := artifactDigestForTest(content)
	file := filepath.Join(home, "media.bin")
	if err := os.WriteFile(file, content, 0o644); err != nil {
		t.Fatal(err)
	}
	source := pacafile.Source{URL: "file://" + filepath.ToSlash(file), SHA256: digest.String()}
	if runtime.GOOS == "windows" {
		source.URL = "file:///" + strings.TrimPrefix(filepath.ToSlash(file), "/")
	}
	got, err := resolveBootstrapSource(ctx, home, source, "rootfs", nil)
	if err != nil || got != file {
		t.Fatalf("local bootstrap source = %q, %v", got, err)
	}
	if err := os.WriteFile(file, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveBootstrapSource(ctx, home, source, "rootfs", nil); err == nil {
		t.Fatal("tampered local media accepted")
	}
	cacheDir := filepath.Join(home, "cache")
	if cached, ok := cachedBootstrapFile(cacheDir); ok || cached != "" {
		t.Fatalf("missing cache file reported: %q %v", cached, ok)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, ".partial"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := cachedBootstrapFile(cacheDir); ok {
		t.Fatal("partial file reported as cached")
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "media.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := cachedBootstrapFile(cacheDir); !ok || filepath.Base(got) != "media.bin" {
		t.Fatalf("cachedBootstrapFile = %q %v", got, ok)
	}
	if got := formatByteCount(1024); !strings.Contains(got, "KiB") && !strings.Contains(got, "1") {
		t.Fatalf("formatByteCount = %q", got)
	}
	if pacaVersion() == "" {
		t.Fatal("pacaVersion empty")
	}
	if _, err := fileURLPath(&url.URL{Scheme: "https", Host: "example.test", Path: "/x"}); err == nil {
		t.Fatal("https URL accepted as a local file URL")
	}
	wantPath := "/tmp/a b"
	if runtime.GOOS == "windows" {
		wantPath = filepath.FromSlash("tmp/a b")
	}
	if got, err := fileURLPath(&url.URL{Scheme: "file", Path: "/tmp/a b"}); err != nil || got != wantPath {
		t.Fatalf("fileURLPath = %q, %v; want %q", got, err, wantPath)
	}
	if err := os.WriteFile(file, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyFileDigest(file, artifactDigestForTest(content)); err != nil {
		t.Fatalf("verifyFileDigest = %v", err)
	}
	if err := verifyFileDigest(file, artifactDigestForTest([]byte("other"))); err == nil {
		t.Fatal("verifyFileDigest accepted wrong digest")
	}
	cacheTarget, err := cacheTargetPath(cacheDir, &url.URL{Path: "/downloads/media.iso"})
	if err != nil || filepath.Base(cacheTarget) == "" {
		t.Fatalf("cacheTargetPath = %q, %v", cacheTarget, err)
	}
}
