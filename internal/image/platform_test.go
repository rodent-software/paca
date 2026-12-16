package image

import (
	"strings"
	"testing"

	"rodent.software/paca/artifact"
)

func TestValidateGuestPlatformMatrix(t *testing.T) {
	windowsRawArm64 := Config{OS: "windows", Arch: "arm64", Boot: "disk", DiskFormat: "raw"}
	windowsVHDXAmd64 := Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "vhdx"}
	windowsRawAmd64 := Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "raw"}
	windowsVTPM := Config{OS: "windows", Arch: "arm64", Boot: "disk", DiskFormat: "raw", VTPM: true}

	for _, test := range []struct {
		name     string
		config   Config
		hostOS   string
		hostArch string
		backend  string
		wantErr  string
	}{
		{"windows arm64 raw on Apple silicon VZ", windowsRawArm64, "darwin", "arm64", "vz", ""},
		{"windows arm64 raw on Intel VZ", windowsRawArm64, "darwin", "amd64", "vz", "Apple silicon"},
		{"windows amd64 raw on Apple silicon VZ", windowsRawAmd64, "darwin", "arm64", "vz", "windows/arm64"},
		{"windows amd64 vhdx on Apple silicon VZ", windowsVHDXAmd64, "darwin", "arm64", "vz", "windows/arm64"},
		{"windows arm64 vhdx on Apple silicon VZ", Config{OS: "windows", Arch: "arm64", Boot: "disk", DiskFormat: "vhdx"}, "darwin", "arm64", "vz", "VHDX"},
		{"windows arm64 vTPM on Apple silicon VZ", windowsVTPM, "darwin", "arm64", "vz", "vTPM is not available"},
		{"windows amd64 vhdx on Windows HCS", windowsVHDXAmd64, "windows", "amd64", "hcs", ""},
		{"windows arm64 vhdx on Windows HCS", Config{OS: "windows", Arch: "arm64", Boot: "disk", DiskFormat: "vhdx"}, "windows", "amd64", "hcs", "amd64 only"},
		{"windows raw on Windows HCS", windowsRawAmd64, "windows", "amd64", "hcs", "require vhdx"},
		{"windows vhdx on Windows VZ", windowsVHDXAmd64, "windows", "amd64", "vz", "not supported"},
		{"windows vhdx on Linux KVM", windowsVHDXAmd64, "linux", "amd64", "kvm", ""},
		{"windows raw on Linux KVM", windowsRawAmd64, "linux", "amd64", "kvm", ""},
		{"windows raw on linux/arm64 KVM", windowsRawAmd64, "linux", "arm64", "kvm", "linux/amd64"},
		{"windows arm64 on Linux KVM", Config{OS: "windows", Arch: "arm64", Boot: "disk", DiskFormat: "raw"}, "linux", "amd64", "kvm", "windows/amd64"},
		{"windows qcow2 on Linux KVM", Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "qcow2"}, "linux", "amd64", "kvm", "raw or vhdx"},
		{"windows vhdx on Linux HCS", windowsVHDXAmd64, "linux", "amd64", "hcs", "not supported"},
		{"windows amd64 vTPM+vhdx on Linux KVM", Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "vhdx", VTPM: true}, "linux", "amd64", "kvm", ""},
		{"darwin arm64 raw on Apple silicon VZ", Config{OS: "darwin", Arch: "arm64", Boot: "disk", DiskFormat: "raw"}, "darwin", "arm64", "vz", ""},
		{"darwin arm64 raw on Intel VZ", Config{OS: "darwin", Arch: "arm64", Boot: "disk", DiskFormat: "raw"}, "darwin", "amd64", "vz", "Apple silicon"},
		{"darwin vTPM on VZ", Config{OS: "darwin", Arch: "arm64", Boot: "disk", DiskFormat: "raw", VTPM: true}, "darwin", "arm64", "vz", "vTPM"},
		{"linux arm64 rootfs on Apple silicon VZ", Config{OS: "linux", Arch: "arm64", Boot: "rootfs", DiskFormat: "rootfs"}, "darwin", "arm64", "vz", ""},
		{"linux amd64 rootfs on Intel VZ", Config{OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs"}, "darwin", "amd64", "vz", ""},
		{"linux amd64 rootfs on arm64 VZ", Config{OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs"}, "darwin", "arm64", "vz", "emulation"},
		{"linux amd64 rootfs on amd64 KVM", Config{OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs"}, "linux", "amd64", "kvm", ""},
		{"linux amd64 rootfs on arm64 KVM", Config{OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs"}, "linux", "arm64", "kvm", "emulation"},
		{"linux amd64 rootfs on Windows HCS", Config{OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs"}, "windows", "amd64", "hcs", ""},
		{"linux arm64 rootfs on Windows HCS", Config{OS: "linux", Arch: "arm64", Boot: "rootfs", DiskFormat: "rootfs"}, "windows", "amd64", "hcs", "amd64 only"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateGuestPlatform(test.config, test.hostOS, test.hostArch, test.backend)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateGuestPlatform = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("ValidateGuestPlatform = %v, want error containing %q", err, test.wantErr)
			}
		})
	}
}

func TestWindowsRawDiskArtifactStaysPortable(t *testing.T) {
	if got := (artifact.Config{OS: "windows", Arch: "arm64", DiskFormat: "raw"}).EffectiveDiskFormat(); got != "raw" {
		t.Fatalf("raw windows format = %q", got)
	}
	if got := (artifact.Config{OS: "windows", Arch: "amd64"}).EffectiveDiskFormat(); got != "vhdx" {
		t.Fatalf("legacy windows format = %q", got)
	}
	if got := Driver(Config{OS: "windows", Arch: "amd64", DiskFormat: "vhdx"}); got != "hyperv" {
		t.Fatalf("vhdx driver = %q", got)
	}
	if got := Driver(Config{OS: "windows", Arch: "arm64", DiskFormat: "raw"}); got != "vz" {
		t.Fatalf("raw windows/arm64 driver = %q", got)
	}
	if got := Driver(Config{OS: "windows", Arch: "amd64", DiskFormat: "raw"}); got != "kvm" {
		t.Fatalf("raw windows/amd64 driver = %q", got)
	}
}
