//go:build linux

package guestinit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// plan9ShareSpec is the host-written descriptor for one extra Plan9 share
// exposed to the guest (for `paca create --share`). The transport share
// itself is described on the kernel command line.
type plan9ShareSpec struct {
	Tag        string `json:"tag"`
	Port       int    `json:"port"`
	MountPoint string `json:"mountPoint"`
	ReadOnly   bool   `json:"readOnly"`
}

type plan9ShareSpecFile struct {
	Shares []plan9ShareSpec `json:"shares"`
}

const plan9ShareSpecName = "paca-shares.json"

func mountArchivedShares(transportShare, root string) error {
	data, err := os.ReadFile(filepath.Join(transportShare, plan9ShareSpecName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", plan9ShareSpecName, err)
	}
	var specs plan9ShareSpecFile
	if err := json.Unmarshal(data, &specs); err != nil {
		return fmt.Errorf("decode %s: %w", plan9ShareSpecName, err)
	}
	for _, spec := range specs.Shares {
		clean, err := cleanGuestMountPoint(spec.MountPoint)
		if err != nil {
			return fmt.Errorf("share %s: %w", spec.Tag, err)
		}
		if spec.Tag == "" || spec.Port <= 0 {
			return fmt.Errorf("share %s: missing tag or Plan9 port", spec.MountPoint)
		}
		target := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("share %s: create %s: %w", spec.Tag, clean, err)
		}
		if _, err := mountPlan9ShareAt(spec.Tag, spec.Port, spec.ReadOnly, target, false); err != nil {
			return err
		}
	}
	return nil
}

func cleanGuestMountPoint(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || !strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("guest mount path must be an absolute path: %q", value)
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return "", fmt.Errorf("guest mount path must not contain '..': %q", value)
		}
	}
	cleaned := path.Clean(value)
	if cleaned == "/" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("guest mount path is not allowed: %q", value)
	}
	for _, reserved := range []string{"/proc", "/sys", "/dev", "/run"} {
		if cleaned == reserved || strings.HasPrefix(cleaned, reserved+"/") {
			return "", fmt.Errorf("guest mount path %s is reserved", cleaned)
		}
	}
	return cleaned, nil
}
