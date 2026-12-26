package linuxassets

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAssetMetadataHelpers(t *testing.T) {
	oldVersion, oldRelease := hostVersion, hostRelease
	t.Cleanup(func() { hostVersion, hostRelease = oldVersion, oldRelease })
	SetHostVersion("v0.5.0", true)
	if HostVersion() != "0.5.0" || !HostRelease() {
		t.Fatalf("SetHostVersion release = %q %v", HostVersion(), HostRelease())
	}
	SetHostVersion("0.5.1-dev-abc", false)
	if HostVersion() != "0.5.1-dev-abc" || HostRelease() {
		t.Fatalf("SetHostVersion dev = %q %v", HostVersion(), HostRelease())
	}
	SetHostVersion("", true)
	if HostVersion() != "" || HostRelease() {
		t.Fatalf("SetHostVersion empty = %q %v", HostVersion(), HostRelease())
	}
	if BundleName("amd64") != "paca-linux-assets-amd64.tar.gz" || AssetDir("/home") != filepath.Join("/home", "assets", "linux") {
		t.Fatal("asset naming mismatch")
	}
	for _, version := range []string{"1.2.3", "v1.2.3", "abc-def_1"} {
		if err := validateVersion(strings.TrimPrefix(version, "v")); err != nil {
			t.Errorf("validateVersion(%q) = %v", version, err)
		}
	}
	if err := validateVersion(""); err == nil || validateVersion("bad/name") == nil {
		t.Fatal("validateVersion accepted invalid input")
	}
	if err := validateChannel("stable"); err != nil {
		t.Fatalf("validateChannel stable = %v", err)
	}
	if err := validateChannel(""); err == nil || validateChannel("bad/channel") == nil {
		t.Fatal("validateChannel accepted invalid input")
	}
	if err := validateArch("amd64"); err != nil {
		t.Fatalf("validateArch amd64 = %v", err)
	}
	if err := validateArch("arm64"); err != nil {
		t.Fatalf("validateArch arm64 = %v", err)
	}
	if err := validateArch("mips"); err == nil {
		t.Fatal("validateArch accepted mips")
	}
	if got := firstNonEmpty("", "b", "c"); got != "b" {
		t.Fatalf("firstNonEmpty = %q", got)
	}
	if got := normalizeVersion(" v1 "); got != "1" {
		t.Fatalf("normalizeVersion = %q", got)
	}
	for _, value := range []string{"offline", "never", "0", "false", "no"} {
		t.Setenv(EnvOffline, value)
		if !offlineEnv() {
			t.Errorf("offlineEnv(%q) = false", value)
		}
	}
	t.Setenv(EnvOffline, "online")
	if offlineEnv() {
		t.Fatal("offlineEnv online = true")
	}
}
