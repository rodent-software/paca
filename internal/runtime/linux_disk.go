package runtime

import "rodent.software/paca/internal/image"

// defaultLinuxScratchDiskSize matches the 8 GiB sparse ext4 template shipped
// with the Linux guest assets.
const defaultLinuxScratchDiskSize = uint64(8) << 30

// linuxScratchDiskBytes returns the writable scratch disk size for a Linux
// guest: an explicit runtime override first, then the image's recorded
// resources.disk default, then the 8 GiB scratch-template default.
func linuxScratchDiskBytes(img image.Image, requested uint64) uint64 {
	if requested > 0 {
		return requested
	}
	if img.Config.DiskSize > 0 {
		return img.Config.DiskSize
	}
	return defaultLinuxScratchDiskSize
}
