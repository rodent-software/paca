//go:build windows

package main

import (
	"fmt"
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

func platformSessionCommand(command string, args []string) error {
	switch command {
	case "pool":
		return poolCommand(args)
	case "__poolfill":
		return poolFillCommand(args)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func runVMHost(runDir string, boot time.Duration, parentPID int32) error {
	return runtime.Daemon(runDir, boot, parentPID)
}
