package agentcmd

import (
	"runtime/debug"
	"testing"
)

func TestAgentBuildVersionStamped(t *testing.T) {
	previous := version
	t.Cleanup(func() { version = previous })
	for _, test := range []struct {
		stamp string
		want  string
	}{
		{"v0.1.0", "0.1.0"},
		{"0.2.0-rc1", "0.2.0-rc1"},
	} {
		version = test.stamp
		if got := agentBuildVersion(); got != test.want {
			t.Errorf("agentBuildVersion() with stamp %q = %q, want %q", test.stamp, got, test.want)
		}
	}
}

func TestAgentVersionFromBuildInfo(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.3.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
		},
	}
	if got := agentVersionFromBuildInfo(info); got != "0123456789ab" {
		t.Fatalf("revision version = %q", got)
	}
	info.Settings = append(info.Settings, debug.BuildSetting{Key: "vcs.modified", Value: "true"})
	if got := agentVersionFromBuildInfo(info); got != "0123456789ab.dirty" {
		t.Fatalf("dirty version = %q", got)
	}
	if got := agentVersionFromBuildInfo(&debug.BuildInfo{Main: debug.Module{Version: "v0.3.0"}}); got != "0.3.0" {
		t.Fatalf("module version = %q", got)
	}
	if got := agentVersionFromBuildInfo(&debug.BuildInfo{}); got != "devel" {
		t.Fatalf("devel version = %q", got)
	}
}
