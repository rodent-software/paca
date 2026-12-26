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
			yaml:   "name: alpine\nplatform: linux/amd64\nbootstrap:\n  url: https://example.test/alpine.tar.gz\n  sha256: " + testSHA + "\nbuild:\n  steps:\n    - run: cat /etc/os-release\n",
			hostOS: "linux", hostArch: "amd64", backend: "linux-rootfs",
		},
		{
			name:   "macos",
			yaml:   "name: macos\nplatform: macos/arm64\nbootstrap:\n  url: https://example.test/macos.ipsw\n  sha256: " + testSHA + "\nresources:\n  disk: 96GiB\nbuild:\n  steps:\n    - run: sw_vers\n",
			hostOS: "darwin", hostArch: "arm64", backend: "macos-vz",
		},
		{
			name:   "windows",
			yaml:   "name: windows\nplatform: windows/amd64\nbootstrap:\n  url: https://example.test/windows.iso\n  sha256: " + testSHA + "  \n  imageIndex: 2\nresources:\n  disk: 96GiB\nbuild:\n  steps:\n    - run: ver\n",
			hostOS: "windows", hostArch: "amd64", backend: "windows-hcs",
		},
	}
	wantDisks := map[string]uint64{
		"linux":   8 << 30,
		"macos":   96 << 30,
		"windows": 96 << 30,
	}
	var digests []string
	for _, tc := range cases {
		file, err := Parse([]byte(tc.yaml))
		if err != nil {
			t.Fatalf("%s Parse: %v", tc.name, err)
		}
		plan, err := ResolveWithOptions(file, tc.hostOS, tc.hostArch, ResolveOptions{})
		if err != nil {
			t.Fatalf("%s Resolve: %v", tc.name, err)
		}
		if plan.Backend != tc.backend {
			t.Fatalf("%s plan = %+v", tc.name, plan)
		}
		if plan.DiskSizeBytes != wantDisks[tc.name] {
			t.Fatalf("%s disk = %d, want %d", tc.name, plan.DiskSizeBytes, wantDisks[tc.name])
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
	base := "name: x\nplatform: {os: linux, arch: amd64}\nbuild:\n  steps:\n    - run: true\n"
	custom := "bootstrap:\n  url: https://example.test/a.tar.gz\n  sha256: " + testSHA + "\n"
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"missing bootstrap", base, "bootstrap is required"},
		{"bad source scheme", base + "bootstrap:\n  url: oci://example.test/a\n  sha256: " + testSHA + "\n", "must use https"},
		{"bad checksum", base + "bootstrap:\n  url: https://example.test/a.tar.gz\n  sha256: nope\n", "sha256"},
		{"unknown nested field", base + "bootstrap:\n  url: https://example.test/a.tar.gz\n  sha256: " + testSHA + "\n  extra: true\n", "field extra not found"},
		{"catalog and url", base + "bootstrap:\n  catalog: alpine-3.22.8-amd64\n  url: https://example.test/a.tar.gz\n  sha256: " + testSHA + "\n", "mutually exclusive"},
		{"from field removed", "name: x\nfrom: scratch\n" + custom, "from field was removed"},
		{"old nested bootstrap", "name: x\nbootstrap:\n  linux:\n    rootfs: alpine-3.22.8-amd64\n", "bootstrap is flat now"},
		{"old diskSize", "name: x\nplatform: windows/amd64\nbootstrap:\n  catalog: windows-11-enterprise-eval-amd64\n  diskSize: 64GiB\n", "bootstrap.diskSize moved to resources.disk"},
		{"catalog platform mismatch", "name: x\nplatform: linux/arm64\nbootstrap: alpine-3.22.8-amd64\n", "not linux/arm64"},
		{"windows field on linux", base + "bootstrap:\n  catalog: alpine-3.22.8-amd64\n  imageIndex: 2\n", "only valid for Windows"},
		{"product key on macos", "name: x\nplatform: macos/arm64\nbootstrap:\n  catalog: macos-27.3.1-arm64\n  productKey: key\n", "only valid for Windows"},
		{"fractional windows disk", "name: x\nplatform: windows/amd64\nbootstrap: windows-11-enterprise-eval-amd64\nresources:\n  disk: 1536MiB\n", "whole number of GiB"},
		{"zero disk", base + "resources:\n  disk: 0\n" + custom, "invalid size"},
		{"old version", "version: v1alpha2\nname: x\nbootstrap: alpine-3.22.8-amd64\n", "v1alpha2"},
	}
	for _, tc := range tests {
		if _, err := Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s error = %v, want %q", tc.name, err, tc.want)
		}
	}
	short := "name: short\nbootstrap: alpine-3.22.8-amd64\n"
	shortFile, err := Parse([]byte(short))
	if err != nil {
		t.Fatalf("short form: %v", err)
	}
	if shortFile.Platform == nil || shortFile.Platform.OS != "linux" || shortFile.Platform.Arch != "amd64" {
		t.Fatalf("short form platform = %+v", shortFile.Platform)
	}
	shortPlan, err := Resolve(shortFile, "linux", "amd64")
	if err != nil {
		t.Fatalf("short form resolve: %v", err)
	}
	if shortPlan.DiskSizeBytes != DefaultLinuxDiskSize {
		t.Fatalf("short form disk = %d", shortPlan.DiskSizeBytes)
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
bootstrap: macos-27.3.1-arm64
resources:
  disk: 64GiB
build:
  steps:
    - run: sw_vers
`
	explicit := `name: macos-base
platform: macos/arm64
bootstrap:
  url: https://updates.cdn-apple.com/2026FallFCS/b4fd2908-58c9-4027-b19b-0a631089ba22/UniversalMac_27.3.1_26C91_Restore.ipsw
  sha256: 92b0957141a4685d6beed7c9b8c58b2384ca18c28c3bac627b0aa9e0c45845e8
resources:
  disk: 64GiB
build:
  steps:
    - run: sw_vers
`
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
	if resolved.URL == "" || resolved.Catalog != "" || resolved.SHA256 != "92b0957141a4685d6beed7c9b8c58b2384ca18c28c3bac627b0aa9e0c45845e8" {
		t.Fatalf("resolved bootstrap = %+v", resolved)
	}

	unknown := strings.Replace(alias, "macos-27.3.1-arm64", "no-such-source", 1)
	if _, err := Parse([]byte(unknown)); err == nil || !strings.Contains(err.Error(), "unknown catalog source") {
		t.Fatalf("unknown catalog error = %v", err)
	}
	wrongKind := `name: x
platform: linux/amd64
bootstrap: macos-27.3.1-arm64
build:
  steps:
    - run: true
`
	if _, err := Parse([]byte(wrongKind)); err == nil || !strings.Contains(err.Error(), "not linux/amd64") {
		t.Fatalf("wrong kind error = %v", err)
	}
	wrongPlatform := strings.Replace(alias, "bootstrap: macos-27.3.1-arm64", "platform: macos/amd64\nbootstrap: macos-27.3.1-arm64", 1)
	if _, err := Parse([]byte(wrongPlatform)); err == nil || !strings.Contains(err.Error(), "not macos/amd64") {
		t.Fatalf("wrong platform error = %v", err)
	}
}

func TestLinuxDiskSize(t *testing.T) {
	file, err := Parse([]byte("name: linux\nbootstrap: alpine-3.22.8-amd64\nresources:\n  disk: 24GiB\n"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Resolve(file, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if plan.DiskSizeBytes != 24<<30 {
		t.Fatalf("disk = %d, want 24GiB", plan.DiskSizeBytes)
	}
	other, err := Parse([]byte("name: linux\nbootstrap: alpine-3.22.8-amd64\nresources:\n  disk: 32GiB\n"))
	if err != nil {
		t.Fatal(err)
	}
	otherPlan, err := Resolve(other, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if plan.ScratchDigest == otherPlan.ScratchDigest {
		t.Fatal("changing resources.disk did not change the bootstrap digest")
	}
}

func TestBootstrapDigestKeepsExistingBaseCacheKeys(t *testing.T) {
	cases := []struct {
		name, yaml, hostOS, hostArch, want string
	}{
		{"linux catalog", "name: x\nbootstrap: ubuntu-24.04.5-amd64\n", "linux", "amd64", "sha256:3e59a7164e2d812bdae6777ecedc642e895a10a3b6446e09ede27bf9e4b1c3b8"},
		{"linux custom", "name: x\nplatform: linux/amd64\nbootstrap:\n  url: https://example.test/rootfs.tar.gz\n  sha256: " + testSHA + "\n", "linux", "amd64", "sha256:c94ad7f152eb6039573c8349770aaf7618a650c001c804c5182e0b84a8e1e765"},
		{"macos catalog", "name: x\nbootstrap: macos-27.3.1-arm64\nresources:\n  disk: 64GiB\n", "darwin", "arm64", "sha256:f0bf236e104bdc9b63d40725c95c11ce84bb6a9beb086c49a42685e1cdd79dc8"},
		{"windows catalog", "name: x\nbootstrap: windows-11-enterprise-eval-amd64\nresources:\n  disk: 64GiB\n", "windows", "amd64", "sha256:4b0b085f59ef129993d20356d82a5011862b71ad1ae9665c3db039a322049311"},
	}
	for _, tc := range cases {
		file, err := Parse([]byte(tc.yaml))
		if err != nil {
			t.Fatalf("%s Parse: %v", tc.name, err)
		}
		plan, err := Resolve(file, tc.hostOS, tc.hostArch)
		if err != nil {
			t.Fatalf("%s Resolve: %v", tc.name, err)
		}
		if plan.ScratchDigest.String() != tc.want {
			t.Fatalf("%s digest = %s, want %s", tc.name, plan.ScratchDigest, tc.want)
		}
	}
}
