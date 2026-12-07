//go:build darwin

package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
)

func writeTestImageConfig(t *testing.T, homeDir, name, contents string) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRejectsLinuxArchMismatchBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	writeTestImageConfig(t, homeDir, "other", `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912}`)
	_, err := Create(homeDir, "other", CreateOptions{Name: "job"})
	if err == nil || !strings.Contains(err.Error(), "emulation is not supported") {
		t.Fatalf("Create = %v", err)
	}
	if _, statErr := os.Stat(home.RunDir(homeDir, "job")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected create left a run directory: %v", statErr)
	}
}

func TestCreateRejectsLinuxBridgeNetwork(t *testing.T) {
	homeDir := t.TempDir()
	writeTestImageConfig(t, homeDir, "linux", `{"version":1,"os":"linux","arch":"arm64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912}`)
	_, err := Create(homeDir, "linux", CreateOptions{Name: "job", Network: "bridge"})
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Create = %v", err)
	}
}

func TestCreateRejectsWindowsGuest(t *testing.T) {
	homeDir := t.TempDir()
	writeTestImageConfig(t, homeDir, "win", `{"version":1,"os":"windows","arch":"amd64","boot":"disk","diskFormat":"vhdx","cpuCount":2,"memorySize":2147483648}`)
	_, err := Create(homeDir, "win", CreateOptions{Name: "job"})
	if err == nil || !strings.Contains(err.Error(), "windows/amd64") {
		t.Fatalf("Create = %v", err)
	}
}
