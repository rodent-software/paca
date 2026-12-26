//go:build darwin

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor/vz"
	"rodent.software/paca/internal/image"
)

const defaultMacOSScratchDiskSize = uint64(64) << 30

// MacOSBootstrapOptions configure creating a prepared macOS image from an
// Apple restore image (IPSW) with Virtualization.framework.
type MacOSBootstrapOptions struct {
	RestoreImagePath string
	DiskSizeBytes    uint64
	CPUCount         int
	MemoryBytes      uint64
	Password         string
	FullName         string
	Timeout          time.Duration
	Context          context.Context
}

// MacOSInstallOptions configure installing macOS into a fresh image directory
// without provisioning the guest agent yet.
type MacOSInstallOptions struct {
	RestoreImagePath string
	DiskSizeBytes    uint64
	CPUCount         int
	MemoryBytes      uint64
	Context          context.Context
}

// InstallMacOSBase installs macOS from an IPSW into a new image directory.
// It creates the sparse disk, NVRAM and config.json, but does not boot the
// installed system or install the guest agent; Prepare does that.
func InstallMacOSBase(imageDir string, options MacOSInstallOptions) error {
	if options.RestoreImagePath == "" {
		return errors.New("macOS restore image path is required")
	}
	if options.DiskSizeBytes == 0 {
		options.DiskSizeBytes = defaultMacOSScratchDiskSize
	}
	ctx := options.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if info, err := os.Stat(imageDir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("image path %s is not a directory", imageDir)
		}
		entries, readErr := os.ReadDir(imageDir)
		if readErr != nil {
			return readErr
		}
		if len(entries) > 0 {
			return fmt.Errorf("image %s already exists", filepath.Base(imageDir))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(imageDir, 0o755); err != nil {
		return err
	}
	succeeded := false
	defer func() {
		if !succeeded {
			_ = os.RemoveAll(imageDir)
		}
	}()

	diskPath := filepath.Join(imageDir, "disk.img")
	if err := createSparseRawDisk(diskPath, options.DiskSizeBytes); err != nil {
		return fmt.Errorf("create macOS scratch disk: %w", err)
	}
	nvramPath := filepath.Join(imageDir, "nvram.bin")
	_ = os.Remove(nvramPath)
	result, err := vz.InstallMacOS(ctx, vz.InstallMacOSOptions{
		RestoreImagePath: options.RestoreImagePath,
		DiskPath:         diskPath,
		NVRAMPath:        nvramPath,
		CPUCount:         uint(options.CPUCount),
		MemoryBytes:      options.MemoryBytes,
	})
	if err != nil {
		return fmt.Errorf("install macOS from %s: %w", options.RestoreImagePath, err)
	}
	config := newMacOSScratchConfig(result)
	config.DiskSize = options.DiskSizeBytes
	configBytes, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(imageDir, "config.json"), configBytes, 0o644); err != nil {
		return err
	}
	succeeded = true
	return nil
}

// CloneImageDirectory clones an image directory into a new directory, using an
// APFS clone when the filesystem supports it.
func CloneImageDirectory(source, destination string) error {
	return cloneImage(source, destination)
}

// BootstrapMacOS creates a new image directory from an IPSW, installs macOS
// into its sparse raw disk and NVRAM, boots once with guest provisioning to
// install the Darwin guest agent, and promotes the cleanly shut down disk.
func BootstrapMacOS(homeDir, imageName string, options MacOSBootstrapOptions) error {
	imageDir := home.ImageDir(homeDir, imageName)
	if err := InstallMacOSBase(imageDir, MacOSInstallOptions{
		RestoreImagePath: options.RestoreImagePath,
		DiskSizeBytes:    options.DiskSizeBytes,
		CPUCount:         options.CPUCount,
		MemoryBytes:      options.MemoryBytes,
		Context:          options.Context,
	}); err != nil {
		return err
	}
	if err := Prepare(homeDir, imageName, PrepareOptions{
		Password: options.Password,
		FullName: options.FullName,
		Timeout:  options.Timeout,
		Fresh:    true,
		Context:  options.Context,
	}); err != nil {
		_ = os.RemoveAll(imageDir)
		return fmt.Errorf("prepare freshly installed macOS image: %w", err)
	}
	return nil
}

func newMacOSScratchConfig(result vz.InstallMacOSResult) image.Config {
	return image.Config{
		Version:       1,
		OS:            "darwin",
		Arch:          "arm64",
		Boot:          "disk",
		DiskFormat:    "raw",
		CPUCount:      int(result.CPUCount),
		MemorySize:    result.MemoryBytes,
		MACAddress:    "02:00:00:00:00:01",
		HardwareModel: result.HardwareModel,
		ECID:          result.ECID,
	}
}

func createSparseRawDisk(path string, size uint64) error {
	if size == 0 {
		return errors.New("disk size must be greater than zero")
	}
	if size > uint64(^uint64(0)>>1) {
		return fmt.Errorf("disk size %d is too large", size)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err := file.Truncate(int64(size)); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
