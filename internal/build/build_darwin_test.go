//go:build darwin

package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/pacafile"
)

func TestLoadLocalBaseRequiresBuiltImage(t *testing.T) {
	homeDir := t.TempDir()
	plan := pacafile.Plan{File: pacafile.File{From: "missing-base"}}
	if _, _, _, err := loadLocalBase(plan, homeDir); err == nil || !strings.Contains(err.Error(), "is not built locally") {
		t.Fatalf("missing base error = %v", err)
	}
	dir := filepath.Join(homeDir, "vms", "mac-base")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"version":1,"os":"darwin","arch":"arm64","boot":"disk","diskFormat":"raw"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	name, img, digest, err := loadLocalBase(pacafile.Plan{File: pacafile.File{From: "mac-base"}}, homeDir)
	if err != nil {
		t.Fatal(err)
	}
	if name != "mac-base" || img.Config.OS != "darwin" || digest == "" {
		t.Fatalf("base = %s %+v %s", name, img.Config, digest)
	}
}
