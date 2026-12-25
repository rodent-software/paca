//go:build linux || darwin || windows

package build

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

// bootstrapBaseCacheVersion is part of every cached base key. Bump it when the
// base layout or the install procedure changes so old entries are not reused.
const bootstrapBaseCacheVersion = "base-v1"

// bootstrapBaseKey derives a stable cache key from the resolved bootstrap
// declaration and any additional inputs such as an embedded guest agent.
func bootstrapBaseKey(kind string, plan pacafile.Plan, extra ...string) string {
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00%s\x00", bootstrapBaseCacheVersion, kind, plan.ScratchDigest.String())
	for _, value := range extra {
		fmt.Fprintf(digest, "%s\x00", value)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// macOSInstalledBaseDir is where the freshly installed, not-yet-prepared macOS
// disk and NVRAM are cached. It is keyed only by the bootstrap inputs, so a
// changed build step or guest agent clones the install instead of reinstalling
// macOS.
func macOSInstalledBaseDir(homeDir string, plan pacafile.Plan) string {
	return filepath.Join(homeDir, "cache", "base", "macos", bootstrapBaseKey("macos-install", plan))
}

// macOSPreparedBaseDir is where an installed macOS base with the guest agent
// and admin account prepared is cached. The agent and guest password are part
// of the key because Prepare installs them into the disk and NVRAM; build step
// changes do not invalidate the prepared base.
func macOSPreparedBaseDir(homeDir string, plan pacafile.Plan, agent []byte, password string) string {
	sum := sha256.Sum256(agent)
	key := bootstrapBaseKey("macos-prepared", plan, hex.EncodeToString(sum[:]), password)
	return filepath.Join(homeDir, "cache", "base", "macos", key)
}

// windowsScratchBaseName returns the hidden local image name for a cached
// unattended Windows install. The agent digest is part of the key because the
// embedded agent is installed into the base by the first-logon script; build
// step changes do not invalidate the install.
func windowsScratchBaseName(plan pacafile.Plan, agent []byte) string {
	sum := sha256.Sum256(agent)
	key := bootstrapBaseKey("windows", plan, hex.EncodeToString(sum[:]))
	return ".paca-base-windows-" + key[:32]
}

// validCachedMacOSImage reports whether dir holds a complete macOS disk and
// NVRAM pair with the identity fields needed to boot it.
func validCachedMacOSImage(dir string) (image.Image, bool) {
	img, err := image.Load(dir)
	if err != nil {
		return image.Image{}, false
	}
	if img.Config.OS != "darwin" || img.Config.Arch != "arm64" || img.Config.Boot != "disk" {
		return image.Image{}, false
	}
	if img.Config.DiskFormat != "" && img.Config.DiskFormat != "raw" {
		return image.Image{}, false
	}
	if img.Config.HardwareModel == "" || img.Config.ECID == "" {
		return image.Image{}, false
	}
	disk, err := os.Stat(img.DiskPath())
	if err != nil || !disk.Mode().IsRegular() || disk.Size() <= 0 {
		return image.Image{}, false
	}
	nvram, err := os.Stat(filepath.Join(dir, "nvram.bin"))
	if err != nil || !nvram.Mode().IsRegular() || nvram.Size() <= 0 {
		return image.Image{}, false
	}
	return img, true
}

// validCachedMacOSInstall reports whether dir holds a complete installed macOS
// base that can be cloned and prepared with the current guest agent.
func validCachedMacOSInstall(dir string) bool {
	img, ok := validCachedMacOSImage(dir)
	return ok && img.Agent == nil
}

// validCachedMacOSPreparedBase reports whether dir holds a complete macOS base
// with the guest agent already installed.
func validCachedMacOSPreparedBase(dir string) bool {
	img, ok := validCachedMacOSImage(dir)
	if !ok || img.Agent == nil {
		return false
	}
	return img.Agent.GuestOS == "darwin" && img.Agent.AgentPath != ""
}

// validCachedWindowsBase reports whether dir holds a complete installed and
// agent-prepared Windows base.
func validCachedWindowsBase(dir string) bool {
	img, err := image.Load(dir)
	if err != nil {
		return false
	}
	if img.Config.OS != "windows" || img.Config.Arch == "" || img.Config.Boot != "disk" {
		return false
	}
	if img.Config.DiskFormat != "vhdx" {
		return false
	}
	if img.Agent == nil || img.Agent.GuestOS != "windows" || img.Agent.AgentPath == "" {
		return false
	}
	disk, err := os.Stat(img.DiskPath())
	return err == nil && disk.Mode().IsRegular() && disk.Size() > 0
}
