//go:build linux

package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

// commitRootfsArchive is the guest-side export for a rootfs run whose writes
// are not visible on the host. The tmpfs mounts and the archive itself are
// excluded; image.Import puts the tmp mount points back afterwards.
const commitRootfsArchive = "tar -cf /paca-rootfs.tar" +
	" --exclude=./proc --exclude=./sys --exclude=./dev" +
	" --exclude=./run --exclude=./tmp --exclude=./var/tmp" +
	" --exclude=./paca-rootfs.tar -C / ."

// Commit creates a new local image from a rootfs run.
//
// A --rootfs copy run keeps its merged tree on the host, so the import reads
// that directory after the run stops. Memory and disk runs keep their writes in
// the guest, so the rootfs is exported through the agent while the run is still
// alive; a stopped one cannot be committed.
func Commit(homeDir, runName, imageName string, force bool) error {
	state, err := Find(homeDir, runName)
	if err != nil {
		return err
	}
	if !run.ValidName(imageName) {
		return fmt.Errorf("invalid image name %q", imageName)
	}
	img, err := image.Load(state.RunDirectory)
	if err != nil {
		return err
	}
	if img.Config.OS == "windows" {
		return commitKVMWindows(homeDir, state, img, imageName, force)
	}
	if !img.IsRootfs() {
		return fmt.Errorf("%s is not a Linux rootfs run", runName)
	}
	options := image.ImportOptions{
		Name:      imageName,
		OS:        img.Config.OS,
		Arch:      img.Config.Arch,
		Boot:      "rootfs",
		CPUCount:  img.Config.CPUCount,
		MemoryMiB: int(img.Config.MemorySize >> 20),
		Force:     force,
	}
	root, _ := rootfsShare(state)
	switch {
	case root != "":
		if state.IsAlive() {
			if err := Stop(homeDir, runName, false); err != nil {
				return err
			}
		}
		options.RootfsDir = root
	case state.IsAlive() && state.IsReady():
		tarPath, cleanup, err := exportRootfs(homeDir, state)
		if err != nil {
			return err
		}
		defer cleanup()
		if err := Stop(homeDir, runName, false); err != nil {
			return err
		}
		options.RootfsTar = tarPath
	case state.IsAlive():
		return fmt.Errorf("run %q is still booting; wait for its agent before committing", runName)
	default:
		return fmt.Errorf(
			"run %q has no host-visible rootfs; commit it while it is running or create it with --rootfs copy",
			runName)
	}
	imported, err := image.Import(homeDir, options)
	if err != nil {
		return err
	}
	copyRunConfig(state.RunDirectory, imported.Dir)
	return nil
}

// rootfsShare returns the writable --rootfs copy share, when the run has one. A
// disk or memory run also has a paca-root share, but it is the read-only base
// the guest's overlay is layered on, not the merged rootfs.
func rootfsShare(state run.State) (string, bool) {
	for _, share := range state.Shares {
		if share.Tag == "paca-root" {
			if share.ReadOnly {
				return "", true
			}
			return share.HostPath, false
		}
	}
	return "", false
}

// exportRootfs streams a live guest's merged rootfs into a temporary tar. The
// caller owns cleanup, which runs after the import.
func exportRootfs(homeDir string, state run.State) (string, func(), error) {
	dir, err := os.MkdirTemp(homeDir, ".commit-"+state.Name+"-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	var stderr bytes.Buffer
	status, err := Exec(homeDir, state.Name, ExecOptions{
		Command: []string{"/bin/sh", "-c", commitRootfsArchive},
		Cwd:     "/",
		User:    "root",
		Timeout: time.Hour,
		Stdout:  io.Discard,
		Stderr:  &stderr,
	})
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("export rootfs: %w", err)
	}
	if status != 0 {
		cleanup()
		return "", nil, fmt.Errorf("export rootfs: exit status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	if err := Copy(homeDir, state.Name+":/paca-rootfs.tar", dir, time.Hour); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("copy rootfs archive: %w", err)
	}
	tarPath := filepath.Join(dir, "paca-rootfs.tar")
	if info, err := os.Stat(tarPath); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("copy rootfs archive: %w", err)
	} else if info.Size() == 0 {
		cleanup()
		return "", nil, errors.New("copy rootfs archive: the guest wrote an empty archive")
	}
	return tarPath, cleanup, nil
}

// copyRunConfig carries the image config and agent marker into the committed
// image. The exported rootfs does not contain either file, and a committed
// image must keep the base's process defaults and its guest agent.
func copyRunConfig(runDir, imageDir string) {
	for _, name := range []string{"config.json", "agent.json"} {
		data, err := os.ReadFile(filepath.Join(runDir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(imageDir, name), data, 0o644)
	}
}
