//go:build darwin

package macossnapshot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/runtime"
)

// Snapshotter stores a macOS build guest's disk and NVRAM as a Paca image
// artifact. It shuts the guest down cleanly before reading the disk and boots
// the same run again afterwards so the build can continue.
type Snapshotter struct {
	Store   artifact.Store
	HomeDir string
	Log     func(string)
	Stop    func(runDir string) error
	Start   func(runDir string) error
}

var _ cache.Snapshotter = (*Snapshotter)(nil)

// New returns the macOS adapter. Stop and Start default to the runtime
// lifecycle and may be replaced by tests.
func New(store artifact.Store, homeDir string, log func(string)) *Snapshotter {
	if log == nil {
		log = func(string) {}
	}
	return &Snapshotter{
		Store:   store,
		HomeDir: homeDir,
		Log:     log,
		Stop: func(runDir string) error {
			return runtime.Shutdown(homeDir, filepath.Base(runDir))
		},
		Start: func(runDir string) error {
			return runtime.Start(homeDir, filepath.Base(runDir))
		},
	}
}

// Snapshot cleanly stops the guest, writes disk.img and nvram.bin as a Paca
// artifact, then starts the run again.
func (s *Snapshotter) Snapshot(ctx context.Context, runDir string) (artifact.Digest, error) {
	if s.Store == nil {
		return "", errors.New("macOS snapshotter has no artifact store")
	}
	if s.Stop == nil || s.Start == nil {
		return "", errors.New("macOS snapshotter has no run stop/start hooks")
	}
	if err := s.Stop(runDir); err != nil {
		return "", fmt.Errorf("stop build guest: %w", err)
	}
	img, err := image.Load(runDir)
	if err != nil {
		return "", fmt.Errorf("load build guest: %w", err)
	}
	if img.IsRootfs() {
		return "", fmt.Errorf("build guest %s is not a disk image", runDir)
	}
	// The MAC address is allocated per run name. It is not part of the disk
	// state, and including it would make snapshots of identical disks differ.
	config := img.Config
	config.MACAddress = ""
	digest, err := image.SaveWithOptions(ctx, img, artifact.Reference{}, s.Store, image.SaveOptions{
		Log:    s.Log,
		Config: &config,
		Annotations: map[string]string{
			"org.paca.reference": "paca://local/cache/snapshot",
			"org.paca.snapshot":  "step-cache",
		},
	})
	if err != nil {
		return "", fmt.Errorf("save build snapshot: %w", err)
	}
	if err := s.Start(runDir); err != nil {
		return "", fmt.Errorf("restart build guest: %w", err)
	}
	return digest, nil
}

// Restore replaces the run's disk and NVRAM from a cached snapshot and boots
// it. The run's config, agent marker and run state are left in place: the key
// already ties the snapshot to the base image and builder.
func (s *Snapshotter) Restore(ctx context.Context, snapshot artifact.Digest, runDir string) error {
	if s.Store == nil {
		return errors.New("macOS snapshotter has no artifact store")
	}
	if s.Stop == nil || s.Start == nil {
		return errors.New("macOS snapshotter has no run stop/start hooks")
	}
	manifest, err := s.Store.GetManifest(ctx, snapshot)
	if err != nil {
		return fmt.Errorf("load cache snapshot %s: %w", snapshot, err)
	}
	if err := s.Stop(runDir); err != nil {
		return fmt.Errorf("stop build guest: %w", err)
	}
	// Drop the old guest disk before materializing the snapshot. A macOS disk
	// can be tens of GiB and keeping both copies would double the peak space.
	for _, name := range []string{"disk.img", "nvram.bin"} {
		if err := os.Remove(filepath.Join(runDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("replace %s: %w", name, err)
		}
	}
	temp, err := os.MkdirTemp(filepath.Dir(runDir), "."+filepath.Base(runDir)+".restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if _, err := image.Materialize(ctx, manifest, filepath.Base(runDir), temp, true, s.Store, s.Log); err != nil {
		return fmt.Errorf("materialize cache snapshot: %w", err)
	}
	for _, name := range []string{"disk.img", "nvram.bin"} {
		if err := replaceFile(filepath.Join(temp, name), filepath.Join(runDir, name)); err != nil {
			return fmt.Errorf("restore %s: %w", name, err)
		}
	}
	if err := s.Start(runDir); err != nil {
		return fmt.Errorf("restart build guest: %w", err)
	}
	return nil
}

func replaceFile(source, target string) error {
	if _, err := os.Stat(source); err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(source, target)
}
