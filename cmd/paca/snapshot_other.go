//go:build !windows && !darwin

package main

import "errors"

func snapshotCommand([]string) error {
	return errors.New("snapshots require a Windows host with Hyper-V or an Apple silicon macOS host")
}
