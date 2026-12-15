//go:build !windows

package main

import "errors"

func assetsCommand(args []string) error {
	return errors.New("Linux HCS assets are only used on Windows; Linux and macOS hosts use scripts/build-linux-guest.sh and scripts/install-linux-assets.sh")
}
