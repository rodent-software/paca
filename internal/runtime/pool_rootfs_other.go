//go:build !windows

package runtime

import "rodent.software/paca/internal/image"

func poolRootfsMode(img image.Image, options CreateOptions, memory int) (string, error) {
	if options.RootfsMode == "disk" {
		return "disk", nil
	}
	return "", nil
}
