//go:build linux

package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

// Commit creates a new local image from a stopped writable rootfs run. Memory
// and scratch-overlay runs cannot be committed because their writes are not
// visible on the host.
func Commit(homeDir, runName, imageName string, force bool) error {
	state, err := Find(homeDir, runName)
	if err != nil {
		return err
	}
	if state.IsAlive() {
		if err := Stop(homeDir, runName, false); err != nil {
			return err
		}
		state, err = Find(homeDir, runName)
		if err != nil {
			return err
		}
	}
	if !run.ValidName(imageName) {
		return fmt.Errorf("invalid image name %q", imageName)
	}
	img, err := image.Load(state.RunDirectory)
	if err != nil {
		return err
	}
	if !img.IsRootfs() {
		return fmt.Errorf("%s is not a Linux rootfs run", runName)
	}
	var root string
	for _, share := range state.Shares {
		if share.Tag == "paca-root" {
			root = share.HostPath
			if share.ReadOnly {
				return errors.New("commit requires a writable run; create it with --rootfs copy")
			}
			break
		}
	}
	if root == "" {
		return errors.New("run has no writable rootfs share")
	}
	if _, err := os.Stat(root); err != nil {
		return err
	}
	imported, err := image.Import(homeDir, image.ImportOptions{
		Name:      imageName,
		OS:        img.Config.OS,
		Arch:      img.Config.Arch,
		Boot:      "rootfs",
		RootfsDir: root,
		CPUCount:  img.Config.CPUCount,
		MemoryMiB: int(img.Config.MemorySize >> 20),
		Force:     force,
	})
	if err != nil {
		return err
	}
	for _, name := range []string{"config.json", "agent.json"} {
		data, err := os.ReadFile(filepath.Join(state.RunDirectory, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(imported.Dir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
