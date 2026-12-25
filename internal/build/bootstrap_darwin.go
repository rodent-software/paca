//go:build darwin

package build

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"rodent.software/paca/internal/agentbin"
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
	diskSize, err := macOSScratchDiskSize(plan)
	if err != nil {
		return scratchBase{}, err
	}
	cpu, memory, err := macOSScratchResources(plan)
	if err != nil {
		return scratchBase{}, err
	}
	agent, err := agentbin.Darwin.Binary()
	if err != nil {
		return scratchBase{}, fmt.Errorf("no embedded Darwin agent for scratch bootstrap: %w", err)
	}
	if len(agent) == 0 {
		return scratchBase{}, fmt.Errorf("embedded Darwin agent is empty")
	}
	password := os.Getenv("PACA_GUEST_PASSWORD")
	if password == "" {
		password = "admin"
	}
	baseDir := macOSInstalledBaseDir(homeDir, plan)
	preparedDir := macOSPreparedBaseDir(homeDir, plan, agent, password)
	name := ".paca-scratch-" + suffix
	dir := home.ImageDir(homeDir, name)
	cleanup := func() { _ = os.RemoveAll(dir) }
	if validCachedMacOSPreparedBase(preparedDir) {
		fmt.Fprintln(log, "paca: using cached prepared macOS base")
		if err := runtime.CloneImageDirectory(preparedDir, dir); err != nil {
			cleanup()
			return scratchBase{}, fmt.Errorf("clone cached prepared macOS base: %w", err)
		}
		return scratchBase{
			Name:    name,
			Dir:     dir,
			Digest:  plan.ScratchDigest,
			Cleanup: cleanup,
		}, nil
	}
	if !validCachedMacOSInstall(baseDir) {
		source, err := resolveBootstrapSource(ctx, homeDir, plan.File.Bootstrap.MacOS.RestoreImage, "macOS restore image", log)
		if err != nil {
			return scratchBase{}, err
		}
		if err := os.MkdirAll(filepath.Dir(baseDir), 0o755); err != nil {
			return scratchBase{}, err
		}
		fmt.Fprintf(log, "paca: installing macOS from %s into cached base (%s disk)\n", source, formatBytes(diskSize))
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
		tmpDir := filepath.Join(filepath.Dir(baseDir), fmt.Sprintf(".install-%d", time.Now().UnixNano()))
		err = runtime.InstallMacOSBase(tmpDir, runtime.MacOSInstallOptions{
			RestoreImagePath: source,
			DiskSizeBytes:    diskSize,
			CPUCount:         cpu,
			MemoryBytes:      memory,
			Context:          ctx,
		})
		close(done)
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return scratchBase{}, err
		}
		if err := os.Rename(tmpDir, baseDir); err != nil {
			_ = os.RemoveAll(tmpDir)
			if !validCachedMacOSInstall(baseDir) {
				return scratchBase{}, fmt.Errorf("cache installed macOS base: %w", err)
			}
		} else {
			fmt.Fprintf(log, "paca: macOS installed base cached in %s\n", time.Since(start).Round(time.Second))
		}
	} else {
		fmt.Fprintln(log, "paca: using cached installed macOS base")
	}
	if err := runtime.CloneImageDirectory(baseDir, dir); err != nil {
		cleanup()
		return scratchBase{}, fmt.Errorf("clone cached macOS installed base: %w", err)
	}
	prepareStart := time.Now()
	if err := runtime.Prepare(homeDir, name, runtime.PrepareOptions{Password: password, Fresh: true, Context: ctx}); err != nil {
		cleanup()
		return scratchBase{}, fmt.Errorf("prepare freshly installed macOS image: %w", err)
	}
	fmt.Fprintf(log, "paca: macOS scratch image prepared in %s\n", time.Since(prepareStart).Round(time.Second))
	if err := cacheMacOSPreparedBase(dir, preparedDir, log); err != nil {
		cleanup()
		return scratchBase{}, err
	}
	return scratchBase{
		Name:    name,
		Dir:     dir,
		Digest:  plan.ScratchDigest,
		Cleanup: cleanup,
	}, nil
}

// cacheMacOSPreparedBase clones a prepared scratch image into the prepared
// base cache. A concurrent builder may have populated the cache first, in
// which case its copy is kept.
func cacheMacOSPreparedBase(dir, preparedDir string, log io.Writer) error {
	if validCachedMacOSPreparedBase(preparedDir) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(preparedDir), 0o755); err != nil {
		return fmt.Errorf("cache prepared macOS base: %w", err)
	}
	tmpDir := filepath.Join(filepath.Dir(preparedDir), fmt.Sprintf(".prepare-%d", time.Now().UnixNano()))
	cleanup := func() { _ = os.RemoveAll(tmpDir) }
	start := time.Now()
	if err := runtime.CloneImageDirectory(dir, tmpDir); err != nil {
		cleanup()
		return fmt.Errorf("cache prepared macOS base: %w", err)
	}
	if !validCachedMacOSPreparedBase(tmpDir) {
		cleanup()
		return fmt.Errorf("cache prepared macOS base: cloned image is incomplete")
	}
	if err := os.Rename(tmpDir, preparedDir); err != nil {
		if validCachedMacOSPreparedBase(preparedDir) {
			cleanup()
			return nil
		}
		if removeErr := os.RemoveAll(preparedDir); removeErr != nil {
			cleanup()
			return fmt.Errorf("cache prepared macOS base: %w", removeErr)
		}
		if retryErr := os.Rename(tmpDir, preparedDir); retryErr != nil {
			cleanup()
			if validCachedMacOSPreparedBase(preparedDir) {
				return nil
			}
			return fmt.Errorf("cache prepared macOS base: %w", retryErr)
		}
	}
	if log != nil {
		fmt.Fprintf(log, "paca: macOS prepared base cached in %s\n", time.Since(start).Round(time.Second))
	}
	return nil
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
