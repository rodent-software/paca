package main

import (
	"runtime/debug"
	"testing"
)

func TestVersionStamped(t *testing.T) {
	previous := version
	t.Cleanup(func() { version = previous })
	for _, test := range []struct{ in, want string }{
		{"v0.1.0-alpha.1", "0.1.0-alpha.1"},
		{"0.1.0", "0.1.0"},
	} {
		version = test.in
		if got := buildVersion(); got != test.want {
			t.Errorf("buildVersion(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}

func TestVersionFromBuildInfo(t *testing.T) {
	got := versionFromBuildInfo(&debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0-alpha.1"},
	})
	if got != "0.1.0-alpha.1" {
		t.Fatalf("module version = %q", got)
	}
	got = versionFromBuildInfo(&debug.BuildInfo{
		Main: debug.Module{Version: "(devel)"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "abcdef0123456789"},
			{Key: "vcs.modified", Value: "true"},
		},
	})
	if got != "abcdef012345.dirty" {
		t.Fatalf("source version = %q", got)
	}
}
