//go:build windows

package main

import (
	"context"
	"fmt"
	"os"

	"rodent.software/paca/internal/linuxhcs"
)

func installLinuxAssets(dir string, opts assetsOptions) error {
	assets, err := linuxhcs.Install(context.Background(), dir, linuxhcs.InstallOptions{
		RepoURL: opts.Repo,
		Force:   opts.Force,
		Log:     func(message string) { fmt.Fprintln(os.Stderr, "paca:", message) },
	})
	if err != nil {
		return err
	}
	fmt.Printf("installed Linux HCS assets\nkernel     %s\ninitramfs  %s\n", assets.KernelPath, assets.InitramfsPath)
	return nil
}
