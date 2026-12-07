//go:build !darwin

// Package macossnapshot contains the macOS step-cache snapshot adapter.
package macossnapshot

import (
	"context"
	"errors"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/cache"
)

// Snapshotter is a placeholder on hosts that cannot run macOS guests.
type Snapshotter struct{}

var _ cache.ParentSnapshotter = (*Snapshotter)(nil)

// New is not available outside macOS hosts.
func New(string, string, func(string)) *Snapshotter { return &Snapshotter{} }

// Snapshot is not available outside macOS hosts.
func (*Snapshotter) Snapshot(context.Context, string) (artifact.Digest, error) {
	return "", errors.New("macOS snapshots require an Apple silicon host")
}

// SnapshotChild is not available outside macOS hosts.
func (*Snapshotter) SnapshotChild(context.Context, string, artifact.Digest) (artifact.Digest, error) {
	return "", errors.New("macOS snapshots require an Apple silicon host")
}

// Restore is not available outside macOS hosts.
func (*Snapshotter) Restore(context.Context, artifact.Digest, string) error {
	return errors.New("macOS snapshots require an Apple silicon host")
}
