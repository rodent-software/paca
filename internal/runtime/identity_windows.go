//go:build windows

package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows"
)

func lockFile(file *os.File) (func(), error) {
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &overlapped); err != nil {
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlapped)
	}, nil
}

func imageFingerprintFiles(imageDir string) []string {
	if _, err := os.Stat(filepath.Join(imageDir, "disk.vhdx")); err == nil {
		return []string{"disk.vhdx"}
	}
	entries, err := os.ReadDir(filepath.Join(imageDir, "rootfs-layers"))
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".tar.gz") {
			names = append(names, filepath.ToSlash(filepath.Join("rootfs-layers", entry.Name())))
		}
	}
	sort.Strings(names)
	return names
}

func writeImageHostFingerprint(w io.Writer) {
	version := windows.RtlGetVersion()
	fmt.Fprintf(w, "paca-image-v1\x00windows\x00%d.%d.%d\x00%s\x00",
		version.MajorVersion, version.MinorVersion, version.BuildNumber, HostCapabilities().Arch)
}

func windowsHostIdentity() string {
	version := windows.RtlGetVersion()
	return fmt.Sprintf("windows\x00%d.%d.%d", version.MajorVersion, version.MinorVersion, version.BuildNumber)
}

// WindowsHostIdentity identifies the Windows host build for host-local
// snapshot and build-cache validation.
func WindowsHostIdentity() string { return windowsHostIdentity() }

// ImageFingerprint identifies an image and host configuration for host-local
// snapshot and build-cache validation. A changed base disk, agent, config or
// host build invalidates it.
func ImageFingerprint(imageDir string) (string, error) {
	digest := sha256.New()
	writeImageHostFingerprint(digest)
	for _, name := range []string{"config.json", "agent.json", "source.json", "manifest.json"} {
		data, err := os.ReadFile(filepath.Join(imageDir, name))
		if err == nil {
			fmt.Fprintf(digest, "%s\x00%s\x00", name, data)
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	for _, name := range imageFingerprintFiles(imageDir) {
		info, err := os.Stat(filepath.Join(imageDir, name))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(digest, "%s\x00%d\x00%d\x00", name, info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
