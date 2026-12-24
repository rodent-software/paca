package pacafile

import (
	"strings"
	"testing"
)

const testSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestScratchBootstrapResolve(t *testing.T) {
	cases := []struct {
		name     string
		yaml     string
		hostOS   string
		hostArch string
		backend  string
	}{
		{
			name:   "linux",
			yaml:   "name: alpine\nfrom: scratch\nplatform: {os: linux, arch: amd64}\nbootstrap:\n  linux:\n    rootfs:\n      url: https://example.test/alpine.tar.gz\n      sha256: " + testSHA + "\nbuild:\n  steps:\n    - run: cat /etc/os-release\n",
			hostOS: "linux", hostArch: "amd64", backend: "linux-rootfs",
		},
		{
			name:   "macos",
			yaml:   "name: macos\nfrom: scratch\nplatform: {os: macos, arch: arm64}\nbootstrap:\n  macos:\n    restoreImage:\n      url: https://example.test/macos.ipsw\n      sha256: " + testSHA + "\n    diskSize: 64GiB\nbuild:\n  steps:\n    - run: sw_vers\n",
			hostOS: "darwin", hostArch: "arm64", backend: "macos-vz",
		},
		{
			name:   "windows",
			yaml:   "name: windows\nfrom: scratch\nplatform: {os: windows, arch: amd64}\nbootstrap:\n  windows:\n    iso:\n      url: https://example.test/windows.iso\n      sha256: " + testSHA + "\n    diskSize: 64GiB\n    imageIndex: 1\nbuild:\n  steps:\n    - run: ver\n",
			hostOS: "windows", hostArch: "amd64", backend: "windows-hcs",
		},
	}
	var digests []string
	for _, tc := range cases {
		file, err := Parse([]byte(tc.yaml))
		if err != nil {
			t.Fatalf("%s Parse: %v", tc.name, err)
		}
		if !file.IsScratch() {
			t.Fatalf("%s IsScratch = false", tc.name)
		}
		plan, err := ResolveWithOptions(file, tc.hostOS, tc.hostArch, ResolveOptions{})
		if err != nil {
			t.Fatalf("%s Resolve: %v", tc.name, err)
		}
		if plan.Backend != tc.backend {
			t.Fatalf("%s plan = %+v", tc.name, plan)
		}
		if !strings.HasPrefix(plan.ScratchDigest.String(), "sha256:") {
			t.Fatalf("%s scratch digest = %q", tc.name, plan.ScratchDigest)
		}
		digests = append(digests, plan.ScratchDigest.String())
	}
	seen := map[string]bool{}
	for _, digest := range digests {
		if seen[digest] {
			t.Fatalf("different platform bootstraps shared digest %s", digest)
		}
		seen[digest] = true
	}
}

func TestScratchBootstrapValidation(t *testing.T) {
	base := "name: x\nfrom: scratch\nplatform: {os: linux, arch: amd64}\nbuild:\n  steps:\n    - run: true\n"
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"missing bootstrap", base, "bootstrap is required"},
		{"wrong platform", base + "bootstrap:\n  macos:\n    restoreImage: {url: https://example.test/a.ipsw, sha256: " + testSHA + "}\n", "bootstrap.linux is required"},
		{"both platforms", base + "bootstrap:\n  linux:\n    rootfs: {url: https://example.test/a.tar.gz, sha256: " + testSHA + "}\n  windows:\n    iso: {url: https://example.test/a.iso, sha256: " + testSHA + "}\n", "exactly one"},
		{"bad source scheme", base + "bootstrap:\n  linux:\n    rootfs: {url: oci://example.test/a, sha256: " + testSHA + "}\n", "must use https"},
		{"bad checksum", base + "bootstrap:\n  linux:\n    rootfs: {url: https://example.test/a.tar.gz, sha256: nope}\n", "sha256"},
		{"unknown nested field", base + "bootstrap:\n  linux:\n    rootfs: alpine-3.22.8-amd64\n    extra: true\n", "field extra not found"},
	}
	for _, tc := range tests {
		if _, err := Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s error = %v, want %q", tc.name, err, tc.want)
		}
	}
	withBootstrap := base + "bootstrap:\n  linux:\n    rootfs: {url: https://example.test/a.tar.gz, sha256: " + testSHA + "}\n"
	broken := strings.Replace(withBootstrap, "from: scratch", "from: base", 1)
	if _, err := Parse([]byte(broken)); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("local from with bootstrap error = %v", err)
	}
	short := "name: short\nbootstrap: alpine-3.22.8-amd64\n"
	shortFile, err := Parse([]byte(short))
	if err != nil {
		t.Fatalf("short form: %v", err)
	}
	if shortFile.Platform == nil || shortFile.Platform.OS != "linux" || shortFile.Platform.Arch != "amd64" {
		t.Fatalf("short form platform = %+v", shortFile.Platform)
	}
	if _, err := Resolve(shortFile, "linux", "amd64"); err != nil {
		t.Fatalf("short form resolve: %v", err)
	}
	if len(shortFile.Build.Steps) != 0 {
		t.Fatalf("short form steps = %+v", shortFile.Build.Steps)
	}
}

func TestParseSizeBytes(t *testing.T) {
	for value, want := range map[string]uint64{
		"1":    1 << 20,
		"2GiB": 2 << 30,
		"512M": 512 << 20,
		"1TiB": 1 << 40,
	} {
		got, err := ParseSizeBytes(value)
		if err != nil || got != want {
			t.Fatalf("ParseSizeBytes(%q) = %d, %v; want %d", value, got, err, want)
		}
	}
}

func TestScratchCatalogAlias(t *testing.T) {
	alias := `name: macos-base
from: scratch
platform: {os: macos, arch: arm64}
bootstrap:
  macos:
    restoreImage: macos-27.3.1-arm64
build:
  steps:
    - run: sw_vers
`
	explicit := strings.Replace(alias, "restoreImage: macos-27.3.1-arm64", `restoreImage:
      url: https://updates.cdn-apple.com/2026FallFCS/b4fd2908-58c9-4027-b19b-0a631089ba22/UniversalMac_27.3.1_26C91_Restore.ipsw
      sha256: 92b0957141a4685d6beed7c9b8c58b2384ca18c28c3bac627b0aa9e0c45845e8
    diskSize: 64GiB`, 1)
	aliasFile, err := Parse([]byte(alias))
	if err != nil {
		t.Fatal(err)
	}
	explicitFile, err := Parse([]byte(explicit))
	if err != nil {
		t.Fatal(err)
	}
	aliasPlan, err := Resolve(aliasFile, "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	explicitPlan, err := Resolve(explicitFile, "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if aliasPlan.ScratchDigest != explicitPlan.ScratchDigest {
		t.Fatalf("catalog digest %s != explicit digest %s", aliasPlan.ScratchDigest, explicitPlan.ScratchDigest)
	}
	resolved, err := aliasFile.ResolvedBootstrap()
	if err != nil {
		t.Fatal(err)
	}
	if resolved.MacOS == nil || resolved.MacOS.RestoreImage.URL == "" || resolved.MacOS.DiskSize != "64GiB" {
		t.Fatalf("resolved bootstrap = %+v", resolved.MacOS)
	}

	unknown := strings.Replace(alias, "macos-27.3.1-arm64", "no-such-source", 1)
	if _, err := Parse([]byte(unknown)); err == nil || !strings.Contains(err.Error(), "unknown catalog source") {
		t.Fatalf("unknown catalog error = %v", err)
	}
	wrongKind := `name: x
from: scratch
platform: {os: linux, arch: amd64}
bootstrap:
  linux:
    rootfs: macos-27.3.1-arm64
build:
  steps:
    - run: true
`
	if _, err := Parse([]byte(wrongKind)); err == nil || !strings.Contains(err.Error(), "not linux") {
		t.Fatalf("wrong kind error = %v", err)
	}
	wrongPlatform := strings.Replace(alias, "os: macos, arch: arm64", "os: macos, arch: amd64", 1)
	if _, err := Parse([]byte(wrongPlatform)); err == nil || !strings.Contains(err.Error(), "not macos/amd64") {
		t.Fatalf("wrong platform error = %v", err)
	}
}
