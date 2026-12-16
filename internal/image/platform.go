package image

import "fmt"

// ValidateGuestPlatform checks that a guest image can run on a host/backend
// cell before a VM is created. Artifacts themselves stay host-neutral and
// portable; this is the refusal boundary at boot time.
//
// The supported cells are:
//   - linux/<host arch> rootfs on linux/KVM and macOS/VZ (matching host arch);
//     linux/amd64 rootfs on windows/HCS
//   - darwin/arm64 raw disk on darwin/arm64 VZ
//   - windows/amd64 vhdx on windows/HCS
//   - windows/amd64 raw or vhdx on linux/amd64 KVM
//   - windows/arm64 raw disk (plus EFI variable store) on darwin/arm64 VZ
func ValidateGuestPlatform(config Config, hostOS, hostArch, backend string) error {
	platform := fmt.Sprintf("%s/%s", config.OS, config.Arch)
	format := config.EffectiveDiskFormat()
	switch config.OS {
	case "linux":
		if config.Boot != "rootfs" && format != "rootfs" {
			return fmt.Errorf("%s is a Linux %s image; Linux guests require a rootfs image", platform, format)
		}
		if config.Arch == "" {
			return fmt.Errorf("%s has no guest architecture in its config", platform)
		}
		switch hostOS {
		case "darwin":
			if backend != "vz" {
				return fmt.Errorf("%s requires the vz backend on macOS, got %q", platform, backend)
			}
			if config.Arch != hostArch {
				return fmt.Errorf("%s guest cannot run on this darwin/%s host (emulation is not supported)", platform, hostArch)
			}
		case "windows":
			if backend != "hcs" {
				return fmt.Errorf("%s requires the hcs backend on Windows, got %q", platform, backend)
			}
			if hostArch != "amd64" || config.Arch != "amd64" {
				return fmt.Errorf("Linux guests on Windows HCS are amd64 only, guest is %s and host is %s", config.Arch, hostArch)
			}
		case "linux":
			if backend != "kvm" {
				return fmt.Errorf("%s requires the kvm backend on Linux, got %q", platform, backend)
			}
			if config.Arch != hostArch {
				return fmt.Errorf("%s guest cannot run on this linux/%s host (emulation is not supported)", platform, hostArch)
			}
		default:
			return fmt.Errorf("%s is not supported on %s/%s", platform, hostOS, hostArch)
		}
		return nil

	case "darwin":
		if backend != "vz" || hostOS != "darwin" {
			return fmt.Errorf("%s macOS disk images run only on Apple silicon through the macOS vz backend", platform)
		}
		if hostArch != "arm64" {
			return fmt.Errorf("%s: macOS guests run only on Apple silicon, host is darwin/%s", platform, hostArch)
		}
		if config.Arch != "arm64" {
			return fmt.Errorf("%s: macOS guests must be darwin/arm64", platform)
		}
		if format != "raw" {
			return fmt.Errorf("%s: macOS disk images require a raw disk, got %q", platform, format)
		}
		if config.VTPM {
			return fmt.Errorf("%s: vTPM is not supported for macOS guests", platform)
		}
		return nil

	case "windows":
		if config.Boot != "" && config.Boot != "disk" {
			return fmt.Errorf("%s has boot %q; Windows guests require boot disk", platform, config.Boot)
		}
		if config.Arch == "" {
			return fmt.Errorf("%s has no guest architecture in its config", platform)
		}
		if config.VTPM && !((hostOS == "windows" && backend == "hcs") || (hostOS == "linux" && backend == "kvm")) {
			if hostOS == "darwin" && backend == "vz" {
				return fmt.Errorf("%s requires a vTPM, but vTPM is not available in Virtualization.framework on macOS", platform)
			}
			return fmt.Errorf("%s requires a vTPM, but vTPM is only supported for Windows guests on Windows Hyper-V/HCS or Linux KVM", platform)
		}
		switch {
		case hostOS == "windows" && backend == "hcs":
			if hostArch != "amd64" || config.Arch != "amd64" {
				return fmt.Errorf("%s: Windows guests on Hyper-V/HCS are amd64 only, host is windows/%s", platform, hostArch)
			}
			if format != "vhdx" {
				return fmt.Errorf("%s has disk format %q; Windows guests on Hyper-V/HCS require vhdx", platform, format)
			}
			return nil
		case hostOS == "linux" && backend == "kvm":
			if hostArch != "amd64" {
				return fmt.Errorf("%s: Windows guests on Linux KVM require a linux/amd64 host, got linux/%s", platform, hostArch)
			}
			if config.Arch != "amd64" {
				return fmt.Errorf("%s: Windows guests on Linux KVM require a windows/amd64 image, got windows/%s", platform, config.Arch)
			}
			if format != "raw" && format != "vhdx" {
				return fmt.Errorf("%s has disk format %q; Windows guests on Linux KVM require raw or vhdx", platform, format)
			}
			return nil
		case hostOS == "darwin" && backend == "vz":
			if hostArch != "arm64" {
				return fmt.Errorf("%s: Windows guests on macOS VZ require Apple silicon, host is darwin/%s", platform, hostArch)
			}
			if config.Arch != "arm64" {
				return fmt.Errorf("%s: macOS VZ runs only windows/arm64 guests", platform)
			}
			if format != "raw" {
				return fmt.Errorf("%s has disk format %q; Windows VHDX images are for Windows Hyper-V/HCS, while macOS VZ requires a raw disk (diskFormat: raw)", platform, format)
			}
			return nil
		default:
			return fmt.Errorf("%s is not supported on %s/%s (%s)", platform, hostOS, hostArch, backend)
		}
	default:
		return fmt.Errorf("unsupported guest OS %q", config.OS)
	}
}
