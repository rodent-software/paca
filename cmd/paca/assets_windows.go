//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"rodent.software/paca/internal/linuxhcs"
)

func assetsCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: paca assets install-linux [--home <path>] [--force] [--repo <url>]")
	}
	switch args[0] {
	case "install-linux":
		return assetsInstallLinux(args[1:])
	default:
		return fmt.Errorf("unknown assets command %q", args[0])
	}
}

func assetsInstallLinux(args []string) error {
	var (
		flagHome string
		force    bool
		repo     string
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--force":
			force = true
		case args[i] == "--repo":
			if err := nextValue(args, &i, "--repo"); err != nil {
				return err
			}
			repo = args[i]
		case strings.HasPrefix(args[i], "--repo="):
			repo = strings.TrimPrefix(args[i], "--repo=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			return errors.New("usage: paca assets install-linux [--home <path>] [--force] [--repo <url>]")
		}
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		return err
	}
	assets, err := linuxhcs.Install(context.Background(), dir, linuxhcs.InstallOptions{
		RepoURL: repo,
		Force:   force,
		Log:     func(message string) { fmt.Fprintln(os.Stderr, "paca:", message) },
	})
	if err != nil {
		return err
	}
	fmt.Printf("installed Linux HCS assets\nkernel     %s\ninitramfs  %s\n", assets.KernelPath, assets.InitramfsPath)
	return nil
}
