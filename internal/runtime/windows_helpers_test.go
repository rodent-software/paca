//go:build windows

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/home"
)

func writeTestWindowsImage(t *testing.T, homeDir, name string) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{
		"config.json": `{"version":1,"os":"windows","arch":"amd64","cpuCount":2,"memorySize":4294967296,"diskFormat":"vhdx","boot":"disk"}`,
		"agent.json":  `{"protocolVersion":1,"port":8080,"guestOS":"windows"}`,
		"disk.vhdx":   "disk",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
