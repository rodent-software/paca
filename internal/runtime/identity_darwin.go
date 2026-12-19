//go:build darwin

package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func lockFile(file *os.File) (func(), error) {
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != nil {
		return nil, err
	}
	return func() { _ = unix.Flock(int(file.Fd()), unix.LOCK_UN) }, nil
}

func imageFingerprintFiles(string) []string { return []string{"disk.img", "nvram.bin"} }

func writeImageHostFingerprint(w io.Writer) {
	model, _ := unix.Sysctl("hw.model")
	build, _ := unix.Sysctl("kern.osversion")
	fmt.Fprintf(w, "paca-image-v1\x00%s\x00%s\x00%s\x00", model, build, HostCapabilities().Arch)
}

func hostIdentity() string {
	model, _ := unix.Sysctl("hw.model")
	build, _ := unix.Sysctl("kern.osversion")
	return model + "\x00" + build
}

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

func cleanupOrphanSnapshots(homeDir string, dryRun bool) error {
	if dryRun {
		return nil
	}
	return CleanupOrphanMacOSSnapshots(homeDir)
}
