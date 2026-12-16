//go:build darwin

package runtime

import (
	"context"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
)

// Run boots a Linux rootfs image or a Windows arm64 disk image on macOS VZ and
// runs one command. macOS disk images use create/exec instead.
func Run(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if target != "" {
		if img, err := image.Load(home.ImageDir(homeDir, target)); err == nil && img.Config.OS == "windows" {
			return runWindowsVZ(ctx, homeDir, target, options, command)
		}
	}
	return runLinux(ctx, homeDir, target, options, command)
}
