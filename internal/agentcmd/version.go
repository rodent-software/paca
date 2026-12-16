package agentcmd

import (
	"runtime/debug"
	"strings"
)

// version is set by a release build with -X
// rodent.software/paca/internal/agentcmd.version=<version>.
var version string

// agentBuildVersion is what `paca-agent -version` prints. A stamped build
// prints the release version without a leading v; a source build prints the
// commit Go recorded, with .dirty when the tree had uncommitted changes.
func agentBuildVersion() string {
	if value := strings.TrimSpace(version); value != "" {
		return strings.TrimPrefix(value, "v")
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "devel"
	}
	return agentVersionFromBuildInfo(info)
}

func agentVersionFromBuildInfo(info *debug.BuildInfo) string {
	revision, dirty := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			dirty = setting.Value == "true"
		}
	}
	revision = strings.TrimSpace(revision)
	if revision != "" {
		if len(revision) > 12 {
			revision = revision[:12]
		}
		if dirty {
			revision += ".dirty"
		}
		return revision
	}
	if value := strings.TrimSpace(info.Main.Version); value != "" && value != "(devel)" {
		return strings.TrimPrefix(value, "v")
	}
	return "devel"
}
