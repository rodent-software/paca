package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// ImportReference is the source.json reference recorded by Import. Images with
// this source are local bases rather than cached copies of a stored artifact,
// so image pruning preserves them.
const ImportReference = "import"

// ImportOptions describe a local image import. It is the replacement for
// pulling stock OCI images: the caller supplies a rootfs tree/tar or a disk
// and NVRAM.
type ImportOptions struct {
	Name          string
	OS            string
	Arch          string
	Boot          string
	DiskFormat    string
	RootfsDir     string
	RootfsTar     string
	Disk          string
	NVRAM         string
	CPUCount      int
	MemoryMiB     int
	DiskSize      uint64
	ECID          string
	HardwareModel string
	VTPM          bool
	Force         bool
}

// Import creates a local Paca image directory from local content.
func Import(homeDir string, options ImportOptions) (Image, error) {
	if options.Name == "" {
		return Image{}, errors.New("image name is required")
	}
	if options.OS == "" {
		options.OS = "linux"
	}
	if options.Arch == "" {
		options.Arch = "amd64"
	}
	if options.Boot == "" {
		if options.RootfsDir != "" || options.RootfsTar != "" {
			options.Boot = "rootfs"
		} else {
			options.Boot = "disk"
		}
	}
	if options.Boot != "rootfs" && options.Boot != "disk" {
		return Image{}, fmt.Errorf("boot must be rootfs or disk, got %q", options.Boot)
	}
	if options.Boot == "rootfs" && options.OS != "linux" {
		return Image{}, fmt.Errorf("rootfs import is only valid for Linux, got %s", options.OS)
	}
	if options.VTPM && options.OS != "windows" {
		return Image{}, fmt.Errorf("--vtpm is only supported for Windows images, got %s", options.OS)
	}
	if options.Boot == "rootfs" && options.RootfsDir == "" && options.RootfsTar == "" {
		return Image{}, errors.New("rootfs import needs --rootfs or --rootfs-tar")
	}
	if options.Boot == "disk" && options.Disk == "" {
		return Image{}, errors.New("disk import needs --disk")
	}
	if options.CPUCount <= 0 {
		options.CPUCount = 2
	}
	if options.MemoryMiB <= 0 {
		options.MemoryMiB = 2048
	}
	if options.Boot == "rootfs" {
		options.DiskFormat = "rootfs"
	} else if options.DiskFormat == "" {
		if options.OS == "windows" {
			options.DiskFormat = "vhdx"
		} else {
			options.DiskFormat = "raw"
		}
	}
	if options.Boot == "disk" && options.DiskFormat != "raw" && options.DiskFormat != "vhdx" {
		return Image{}, fmt.Errorf("disk format must be raw or vhdx, got %q", options.DiskFormat)
	}
	if options.OS == "windows" && options.DiskFormat == "raw" {
		return Image{}, errors.New("windows guests require VHDX disks for Hyper-V/HCS; raw Windows disks are not supported")
	}

	target := filepath.Join(homeDir, "vms", options.Name)
	if existing, err := os.ReadDir(target); err == nil {
		if len(existing) > 0 && !options.Force {
			return Image{}, fmt.Errorf("%s already exists (use --force to replace it)", target)
		}
		if len(existing) == 0 || options.Force {
			if err := os.RemoveAll(target); err != nil {
				return Image{}, err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Image{}, err
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Image{}, err
	}
	tmp, err := os.MkdirTemp(parent, "."+options.Name+".import-")
	if err != nil {
		return Image{}, err
	}
	defer os.RemoveAll(tmp)

	config := Config{
		Version:       1,
		OS:            options.OS,
		Arch:          options.Arch,
		Boot:          options.Boot,
		CPUCount:      options.CPUCount,
		MemorySize:    uint64(options.MemoryMiB) << 20,
		DiskSize:      options.DiskSize,
		MACAddress:    "02:00:00:00:00:01",
		DiskFormat:    options.DiskFormat,
		VTPM:          options.VTPM,
		ECID:          options.ECID,
		HardwareModel: options.HardwareModel,
	}
	if options.Boot == "rootfs" {
		if runtime.GOOS == "windows" {
			if options.RootfsDir != "" {
				return Image{}, errors.New("importing a Linux rootfs directory on Windows would lose symlinks and POSIX modes; use --rootfs-tar or build the image inside a guest")
			}
			layerDir := filepath.Join(tmp, RootfsLayersDirectory)
			if err := os.MkdirAll(layerDir, 0o755); err != nil {
				return Image{}, err
			}
			layerPath := filepath.Join(layerDir, "0000.tar.gz")
			if err := rootfsImportError("tar", normalizeRootfsTarFile(options.RootfsTar, layerPath)); err != nil {
				return Image{}, err
			}
		} else {
			rootfs := filepath.Join(tmp, "rootfs")
			if err := os.MkdirAll(rootfs, 0o755); err != nil {
				return Image{}, err
			}
			if options.RootfsDir != "" {
				if err := copyTree(options.RootfsDir, rootfs); err != nil {
					return Image{}, err
				}
			}
			if options.RootfsTar != "" {
				if err := rootfsImportError("tar", extractRootfsFile(options.RootfsTar, rootfs)); err != nil {
					return Image{}, err
				}
			}
			if err := ensureRootfsDirs(rootfs); err != nil {
				return Image{}, err
			}
		}
	} else {
		name := "disk.img"
		if options.DiskFormat == "vhdx" {
			name = "disk.vhdx"
		}
		if err := copyFile(options.Disk, filepath.Join(tmp, name)); err != nil {
			return Image{}, err
		}
		if options.NVRAM != "" {
			if err := copyFile(options.NVRAM, filepath.Join(tmp, "nvram.bin")); err != nil {
				return Image{}, err
			}
		}
	}
	configData, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return Image{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "config.json"), configData, 0o644); err != nil {
		return Image{}, err
	}
	sourceData, err := json.MarshalIndent(Source{
		Name:        options.Name,
		Reference:   ImportReference,
		AssembledAt: time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return Image{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "source.json"), sourceData, 0o644); err != nil {
		return Image{}, err
	}
	if err := os.Rename(tmp, target); err != nil {
		return Image{}, err
	}
	return Load(target)
}

func copyTree(source, destination string) error {
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", source)
	}
	return filepath.Walk(source, func(current string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		target := filepath.Join(destination, relative)
		switch {
		case info.IsDir():
			if err := os.MkdirAll(target, info.Mode().Perm()); err != nil {
				return err
			}
			return copyTreeModes(target, info)
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(current)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			if err := copyFile(current, target); err != nil {
				return err
			}
			return copyTreeModes(target, info)
		default:
			return fmt.Errorf("%s: unsupported file type", current)
		}
	})
}

func copyFile(source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
