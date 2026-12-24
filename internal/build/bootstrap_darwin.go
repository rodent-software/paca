//go:build darwin

package build

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

const defaultMacOSScratchDiskSize = uint64(64) << 30

// macOSScratchDiskSize returns the requested disk size for a macOS scratch
// bootstrap, defaulting to 64 GiB.
func macOSScratchDiskSize(plan pacafile.Plan) (uint64, error) {
	if plan.File.Bootstrap == nil || plan.File.Bootstrap.MacOS == nil {
		return 0, fmt.Errorf("Pacafile has no bootstrap.macos")
	}
	value := plan.File.Bootstrap.MacOS.DiskSize
	if value == "" {
		return defaultMacOSScratchDiskSize, nil
	}
	size, err := pacafile.ParseSizeBytes(value)
	if err != nil {
		return 0, fmt.Errorf("bootstrap.macos.diskSize: %w", err)
	}
	return size, nil
}

// macOSScratchResources returns the CPU and memory requested for the scratch
// install. The installer bridge raises these to the restore image's minimums.
func macOSScratchResources(plan pacafile.Plan) (int, uint64, error) {
	cpu := plan.File.Resources.CPU
	if cpu <= 0 {
		cpu = 4
	}
	memoryMiB, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
	if err != nil {
		return 0, 0, fmt.Errorf("resources.memory: %w", err)
	}
	if memoryMiB <= 0 {
		return cpu, 4 << 30, nil
	}
	return cpu, uint64(memoryMiB) << 20, nil
}

func scratchMacOSBase(ctx context.Context, plan pacafile.Plan, homeDir, suffix string, log io.Writer) (scratchBase, error) {
	if plan.File.Bootstrap == nil || plan.File.Bootstrap.MacOS == nil {
		return scratchBase{}, fmt.Errorf("Pacafile has no bootstrap.macos")
	}
	if log == nil {
		log = io.Discard
	}
	source, err := resolveBootstrapSource(ctx, homeDir, plan.File.Bootstrap.MacOS.RestoreImage, "macOS restore image", log)
	if err != nil {
		return scratchBase{}, err
	}
	diskSize, err := macOSScratchDiskSize(plan)
	if err != nil {
		return scratchBase{}, err
	}
	cpu, memory, err := macOSScratchResources(plan)
	if err != nil {
		return scratchBase{}, err
	}
	name := ".paca-scratch-" + suffix
	dir := home.ImageDir(homeDir, name)
	cleanup := func() { _ = os.RemoveAll(dir) }
	fmt.Fprintf(log, "paca: installing macOS from %s into %s (%s disk)\n", source, name, formatBytes(diskSize))
	start := time.Now()
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				fmt.Fprintf(log, "paca: macOS scratch bootstrap still running (%s elapsed)\n", time.Since(start).Round(time.Second))
			}
		}
	}()
	err = runtime.BootstrapMacOS(homeDir, name, runtime.MacOSBootstrapOptions{
		RestoreImagePath: source,
		DiskSizeBytes:    diskSize,
		CPUCount:         cpu,
		MemoryBytes:      memory,
		Context:          ctx,
	})
	close(done)
	if err != nil {
		cleanup()
		return scratchBase{}, err
	}
	fmt.Fprintf(log, "paca: macOS scratch bootstrap finished in %s\n", time.Since(start).Round(time.Second))
	return scratchBase{
		Name:    name,
		Dir:     dir,
		Digest:  plan.ScratchDigest,
		Cleanup: cleanup,
	}, nil
}

func formatBytes(bytes uint64) string {
	const gib = uint64(1) << 30
	if bytes >= gib && bytes%gib == 0 {
		return fmt.Sprintf("%dGiB", bytes/gib)
	}
	if bytes >= gib {
		return fmt.Sprintf("%.1fGiB", float64(bytes)/float64(gib))
	}
	return fmt.Sprintf("%d bytes", bytes)
}
