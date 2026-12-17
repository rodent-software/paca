//go:build darwin

package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
	otherArch := "amd64"
	if runtime.GOARCH == "amd64" {
		otherArch = "arm64"
	}
	config := fmt.Sprintf(`{"version":1,"os":"linux","arch":%q,"boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912}`, otherArch)
	writeTestImageConfig(t, homeDir, "other", config)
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
	config := fmt.Sprintf(`{"version":1,"os":"linux","arch":%q,"boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912}`, runtime.GOARCH)
	writeTestImageConfig(t, homeDir, "linux", config)
	_, err := Create(homeDir, "linux", CreateOptions{Name: "job", Network: "bridge"})
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Create = %v", err)
	}
}

func TestCreateRejectsWindowsGuest(t *testing.T) {
	for name, config := range map[string]string{
		"arm64 raw":  `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":2147483648}`,
		"amd64 vhdx": `{"version":1,"os":"windows","arch":"amd64","boot":"disk","diskFormat":"vhdx","cpuCount":2,"memorySize":2147483648}`,
	} {
		t.Run(name, func(t *testing.T) {
			homeDir := t.TempDir()
			writeTestImageConfig(t, homeDir, "win", config)
			_, err := Create(homeDir, "win", CreateOptions{Name: "job"})
			if err == nil || !strings.Contains(err.Error(), "not supported on macOS") {
				t.Fatalf("Create = %v", err)
			}
		})
	}
}

func TestRunRejectsWindowsGuestOnMacOS(t *testing.T) {
	homeDir := t.TempDir()
	writeTestImageConfig(t, homeDir, "win", `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":2147483648}`)
	_, err := Run(context.Background(), homeDir, "win", RunOptions{}, nil)
	if err == nil || !strings.Contains(err.Error(), "not supported on macOS") {
		t.Fatalf("Run = %v", err)
	}
}

func TestPrepareRejectsWindowsGuestOnMacOS(t *testing.T) {
	homeDir := t.TempDir()
	writeTestImageConfig(t, homeDir, "win", `{"version":1,"os":"windows","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":2147483648}`)
	err := Prepare(homeDir, "win", PrepareOptions{})
	if err == nil || !strings.Contains(err.Error(), "not supported on macOS") {
		t.Fatalf("Prepare = %v", err)
	}
}
