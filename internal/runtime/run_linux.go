//go:build linux

package runtime

import (
	"context"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
)

// Run boots a Linux rootfs image or a Windows amd64 disk image on Linux KVM and
// runs one command.
func Run(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if target != "" {
		if img, err := image.Load(home.ImageDir(homeDir, target)); err == nil && img.Config.OS == "windows" {
			return runKVMWindowsGuest(ctx, homeDir, target, options, command)
		}
	}
	return runLinux(ctx, homeDir, target, options, command)
}
