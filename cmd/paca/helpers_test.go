package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	baseimages "rodent.software/paca/images"
	"rodent.software/paca/internal/image"
)

func TestParseAgeAndByteFormatting(t *testing.T) {
	t.Parallel()
	for value, wantSeconds := range map[string]int64{"": 0, "30": 30, "24h": 24 * 3600, "1m30s": 90} {
		if got := parseAge(value); got.Seconds() != float64(wantSeconds) {
			t.Errorf("parseAge(%q) = %v, want %ds", value, got, wantSeconds)
		}
	}
	if got := imagePlatform(image.Summary{OS: "linux", Arch: "arm64"}); got != "linux/arm64" {
		t.Fatalf("imagePlatform = %q", got)
	}
	for bytes, want := range map[int64]string{
		0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 1 << 20: "1.0 MiB", 1 << 30: "1.0 GiB",
	} {
		if got := humanBytes(bytes); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", bytes, got, want)
		}
		if got := formatSize(bytes); got == "" {
			t.Errorf("formatSize(%d) is empty", bytes)
		}
	}
}

func TestOptionParsingHelpers(t *testing.T) {
	t.Parallel()
	args := []string{"--name", "demo", "--count=3", "--flag", "--other=false"}
	index := 0
	if got, err := optionValue(args, &index, "--name"); err != nil || got != "demo" || index != 1 {
		t.Fatalf("optionValue separate = %q, %v, index=%d", got, err, index)
	}
	index = 0
	if err := nextValue(args, &index, "--name"); err != nil || index != 1 {
		t.Fatalf("nextValue = %v, index=%d", err, index)
	}
	index = 2
	if got, err := optionIntValue(args, &index, "--count"); err != nil || got != 3 {
		t.Fatalf("optionIntValue = %d, %v", got, err)
	}
	index = 3
	if got, err := optionBoolValue(args, &index, "--flag"); err != nil || !got {
		t.Fatalf("optionBoolValue = %v, %v", got, err)
	}
	index = 4
	if got, err := optionBoolValue(args, &index, "--other"); err != nil || got {
		t.Fatalf("optionBoolValue false = %v, %v", got, err)
	}
	if got, err := optionBoolValue([]string{"--other=not-bool"}, new(int), "--other"); err == nil || got {
		t.Fatalf("optionBoolValue invalid = %v, %v", got, err)
	}
	index = len(args) - 1
	if err := nextValue(args, &index, "--missing"); err == nil {
		t.Fatal("nextValue accepted a missing value")
	}
	if _, err := optionIntValue([]string{"--count=abc"}, new(int), "--count"); err == nil {
		t.Fatal("optionIntValue accepted a non-number")
	}
}

func TestParseCreateArgs(t *testing.T) {
	t.Parallel()
	args := []string{
		"alpine", "--name", "demo", "--network=bridge", "--policy", "closed",
		"--no-image-policy=false", "--boot-timeout=45", "--memory", "1024", "--cpu=2",
		"--secret", "token=env:TOKEN,target=/run/secrets/token", "--publish=8080:80",
		"--kernel=/k", "--initramfs", "/i", "--agent=/a", "--rootfs=copy", "--home", "/h",
	}
	state, err := parseCreateArgs(args, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if state.Image != "alpine" || state.HomePath != "/h" || state.Options.Name != "demo" ||
		state.Options.Network != "bridge" || len(state.Options.Policies) != 1 || state.Options.Policies[0] != "closed" ||
		state.Options.NoImagePolicy || state.Options.BootTimeout.Seconds() != 45 ||
		state.Options.MemoryMiB != 1024 || state.Options.CPUCount != 2 ||
		len(state.Options.Secrets) != 1 || state.Options.Secrets[0].ID != "token" ||
		len(state.Options.Publish) != 1 || state.Options.Kernel != "/k" ||
		state.Options.Initramfs != "/i" || state.Options.AgentPath != "/a" || state.Options.RootfsMode != "copy" {
		t.Fatalf("parseCreateArgs = %+v", state)
	}
	handled := false
	extraState, err := parseCreateArgs([]string{"alpine", "--extra"}, 10, func(args []string, index *int, state *createParseState) (bool, error) {
		handled = true
		return true, nil
	})
	if err != nil || !handled || extraState.Image != "alpine" {
		t.Fatalf("extra handler = %+v, %v, handled=%v", extraState, err, handled)
	}
	if _, err := parseCreateArgs([]string{"--unknown"}, 10, nil); err == nil {
		t.Fatal("unknown option was accepted")
	}
	if _, err := parseCreateArgs([]string{}, 10, nil); err == nil {
		t.Fatal("missing image was accepted")
	}
	if _, err := parseCreateArgs([]string{"one", "two"}, 10, nil); err == nil {
		t.Fatal("two images were accepted")
	}
	if _, err := parseCreateArgs([]string{"alpine", "--secret=bad"}, 10, nil); err == nil {
		t.Fatal("invalid secret spec was accepted")
	}
}

func TestParseShareStandalone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix share syntax; Windows has TestParseShareWindows")
	}
	dir := t.TempDir()
	if _, err := parseShare("relative:tag", 0); err == nil {
		t.Fatal("parseShare accepted a relative path")
	}
	if _, err := parseShare(filepath.Join(dir, "missing"), 0); err == nil {
		t.Fatal("parseShare accepted a missing directory")
	}
	first, err := parseShare(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantMount := "/workspace"
	if runtime.GOOS == "darwin" {
		wantMount = "/Volumes/paca/" + filepath.Base(dir)
	}
	if first.HostPath != dir || first.MountPoint != wantMount || first.Tag != filepath.Base(dir) || first.ReadOnly {
		t.Fatalf("first share = %+v, want mount %s", first, wantMount)
	}
	second, err := parseShare(dir+":tag:/mnt/custom:ro", 1)
	if err != nil {
		t.Fatal(err)
	}
	if second.Tag != "tag" || second.MountPoint != "/mnt/custom" || !second.ReadOnly {
		t.Fatalf("second share = %+v", second)
	}
}

func TestSourceCacheHelpers(t *testing.T) {
	t.Parallel()
	entries := baseimages.Entries()
	if len(entries) == 0 {
		t.Fatal("catalog is empty")
	}
	digest := entries[0].SHA256
	if got := catalogNamesForDigest(digest); !strings.Contains(got, entries[0].Name) {
		t.Fatalf("catalogNamesForDigest(%s) = %q", digest, got)
	}
	if got := catalogNamesForDigest(strings.Repeat("0", 64)); got != "-" {
		t.Fatalf("unknown digest catalog names = %q", got)
	}
	root := t.TempDir()
	if _, ok := findCachedFile(root); ok {
		t.Fatal("empty directory has a cached file")
	}
	write := func(name string, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".partial", "partial")
	if _, ok := findCachedFile(root); ok {
		t.Fatal("hidden partial file was reported as cached")
	}
	write("media.iso", "0123456789")
	got, ok := findCachedFile(root)
	if !ok || filepath.Base(got) != "media.iso" {
		t.Fatalf("findCachedFile = %q, %v", got, ok)
	}
	if size := treeFileSize(root); size != int64(len("partial")+len("0123456789")) {
		t.Fatalf("treeFileSize = %d", size)
	}
	if got := fileURL("/tmp/a b.iso"); got != "file:///tmp/a%20b.iso" {
		t.Fatalf("fileURL = %q", got)
	}
	secretFile := filepath.Join(root, "secrets.txt")
	if err := os.WriteFile(secretFile, []byte("\ntoken=env:TOKEN,target=/run/secrets/token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	specs, err := appendRuntimeSecretFile(secretFile, nil)
	if err != nil || len(specs) != 1 || specs[0].ID != "token" || specs[0].Target != "/run/secrets/token" {
		t.Fatalf("appendRuntimeSecretFile = %+v, %v", specs, err)
	}
	if _, err := parseRuntimeSecret("bad"); err == nil {
		t.Fatal("parseRuntimeSecret accepted a malformed spec")
	}
}
