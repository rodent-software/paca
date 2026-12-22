package runtime

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"rodent.software/paca/internal/linuxassets"
)

// ensureLinuxGuestAssets provisions the version-matched kernel/initramfs
// bundle before a Linux guest starts. Explicit --kernel and --initramfs
// overrides skip the fetch.
func ensureLinuxGuestAssets(ctx context.Context, homeDir, kernelFlag, initramfsFlag string, log func(string)) error {
	hasKernel := kernelFlag != "" || os.Getenv("PACA_LINUX_KERNEL") != ""
	hasInitramfs := initramfsFlag != "" || os.Getenv("PACA_LINUX_INITRAMFS") != "" || os.Getenv("PACA_LINUX_INITRAMFS_NET") != ""
	if hasKernel && hasInitramfs {
		return nil
	}
	if log == nil {
		log = func(message string) { fmt.Fprintln(os.Stderr, "paca:", message) }
	}
	return linuxassets.Ensure(ctx, homeDir, linuxassets.EnsureOptions{
		Arch: runtime.GOARCH,
		Log:  log,
	})
}
