// Package home resolves Paca's state directory.
package home

import (
	"os"
	"path/filepath"
	"runtime"
)

// Dir returns $PACA_HOME, or the platform default.
func Dir() (string, error) {
	if value := os.Getenv("PACA_HOME"); value != "" {
		return filepath.Abs(value)
	}
	if runtime.GOOS == "windows" {
		if value := os.Getenv("ProgramData"); value != "" {
			return filepath.Join(value, "Paca"), nil
		}
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(userHome, ".paca"), nil
}

func VMs(dir string) string   { return filepath.Join(dir, "vms") }
func Runs(dir string) string  { return filepath.Join(dir, "runs") }
func Store(dir string) string { return filepath.Join(dir, "store") }
func AuditNetwork(dir string) string {
	return filepath.Join(dir, "audit", "network")
}

// ImageDir returns <home>/vms/<name>.
func ImageDir(home, name string) string { return filepath.Join(VMs(home), name) }

// RunDir returns <home>/runs/<name>.
func RunDir(home, name string) string { return filepath.Join(Runs(home), name) }
