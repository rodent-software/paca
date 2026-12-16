//go:build windows

package runtime

import "rodent.software/paca/internal/image"

// poolRootfsMode records the effective rootfs mode in the pool profile. An
// unspecified Linux mode may be promoted to disk when the image layers do not
// fit the memory tmpfs, so the profile must agree with the boot that follows.
func poolRootfsMode(img image.Image, options CreateOptions, memory int) (string, error) {
	if img.Config.OS != "linux" {
		if options.RootfsMode == "disk" {
			return "disk", nil
		}
		return "", nil
	}
	mode, err := linuxWindowsRootfsMode(img, options.RootfsMode, memory)
	if err != nil {
		return "", err
	}
	if mode == "disk" {
		return "disk", nil
	}
	return "", nil
}
