//go:build windows

package main

import (
	"time"

	"rodent.software/paca/internal/build"
	"rodent.software/paca/internal/runtime"
)

func runExec(dir, name string, options runtime.ExecOptions) (int32, error) {
	return runtime.Exec(dir, name, options)
}

func cleanupPlatformGC(homeDir string, dryRun bool) error {
	return build.CleanupWindowsBuildCache(homeDir, dryRun)
}

func runVMHost(runDir string, boot time.Duration, parentPID int32) error {
	return runtime.Daemon(runDir, boot, parentPID)
}
