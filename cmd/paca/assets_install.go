package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"rodent.software/paca/internal/linuxassets"
)

func installLinuxAssets(dir string, opts assetsOptions) error {
	result, err := linuxassets.Install(context.Background(), dir, linuxassets.Options{
		Version: opts.Version,
		Channel: opts.Channel,
		Arch:    runtime.GOARCH,
		BaseURL: opts.BaseURL,
		Force:   opts.Force,
		Log:     func(message string) { fmt.Fprintln(os.Stderr, "paca:", message) },
	})
	if err != nil {
		return err
	}
	if !result.Changed {
		fmt.Fprintf(os.Stderr, "paca: Linux guest assets already installed under %s (use --force to replace them)\n", result.Dir)
	}
	printInstalledLinuxAssets(result.Dir, runtime.GOARCH)
	return nil
}

func printInstalledLinuxAssets(assetDir, arch string) {
	if runtime.GOOS == "windows" {
		fmt.Printf("installed Linux guest assets\nkernel     %s\ninitramfs  %s\n",
			filepath.Join(assetDir, linuxassets.KernelVmlinuz),
			filepath.Join(assetDir, linuxassets.InitramfsHCS))
		return
	}
	kernel := filepath.Join(assetDir, linuxassets.KernelVmlinuz)
	if arch == "arm64" {
		if _, err := os.Stat(filepath.Join(assetDir, linuxassets.KernelImage)); err == nil {
			kernel = filepath.Join(assetDir, linuxassets.KernelImage)
		}
	}
	fmt.Printf("installed Linux guest assets\nkernel     %s\ninitramfs  %s\nnetwork    %s\nscratch    %s\n",
		kernel,
		filepath.Join(assetDir, linuxassets.Initramfs),
		filepath.Join(assetDir, linuxassets.InitramfsNet),
		filepath.Join(assetDir, linuxassets.Scratch))
}
