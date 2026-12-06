//go:build !darwin

// Package macossnapshot contains the macOS step-cache snapshot adapter.
package macossnapshot

import (
	"context"
	"errors"

	"rodent.software/paca/internal/artifact"
)

// Snapshotter is a placeholder on hosts that cannot run macOS guests.
type Snapshotter struct{}

// New is not available outside macOS hosts.
func New(artifact.Store, string, func(string)) *Snapshotter { return &Snapshotter{} }

// Snapshot is not available outside macOS hosts.
func (*Snapshotter) Snapshot(context.Context, string) (artifact.Digest, error) {
	return "", errors.New("macOS snapshots require an Apple silicon host")
}

// Restore is not available outside macOS hosts.
func (*Snapshotter) Restore(context.Context, artifact.Digest, string) error {
	return errors.New("macOS snapshots require an Apple silicon host")
}
