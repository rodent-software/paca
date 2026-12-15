//go:build !windows

package main

import "errors"

func snapshotCommand([]string) error {
	return errors.New("snapshots require a Windows host with Hyper-V")
}
