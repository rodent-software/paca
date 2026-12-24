//go:build darwin

package runtime

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// macOS treats VirtioFS mounts as network volumes. A headless launchd job
// cannot answer the TCC network-volume prompt, so every read or write from the
// guest agent to a virtiofs mount fails with EPERM. Instead of exporting shares
// over virtiofs, copy their contents into guest-local directories before the
// run is handed to the caller and copy writable shares back before the guest
// stops.
func syncDarwinSharesIn(homeDir, name string, shares []run.Share) error {
	for _, share := range shares {
		if share.HostPath == "" || share.MountPoint == "" || share.MountPoint == "/" {
			continue
		}
		info, err := os.Stat(share.HostPath)
		if err != nil {
			return fmt.Errorf("share %s host path: %w", share.MountPoint, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("share %s host path %s is not a directory", share.MountPoint, share.HostPath)
		}
		mountScript := fmt.Sprintf(`set -eu
if /sbin/mount | /usr/bin/grep -Fq %s; then exit 0; fi
/bin/mkdir -p %s
/sbin/mount_tmpfs -s 8g %s
`, shellQuote(" on "+share.MountPoint+" ("), shellQuote(share.MountPoint), shellQuote(share.MountPoint))
		if err := execDarwinRun(homeDir, name, mountScript, 60*time.Second); err != nil {
			return fmt.Errorf("prepare share %s mountpoint: %w", share.MountPoint, err)
		}
		if err := copyIn(homeDir, name, share.MountPoint, share.HostPath, 10*time.Minute); err != nil {
			return fmt.Errorf("copy share %s into guest: %w", share.MountPoint, err)
		}
		mode := "a+rwX"
		if share.ReadOnly {
			mode = "a+rX"
		}
		if err := execDarwinRun(homeDir, name,
			fmt.Sprintf("/bin/chmod -R %s %s", mode, shellQuote(share.MountPoint)), 60*time.Second); err != nil {
			return fmt.Errorf("prepare share %s permissions: %w", share.MountPoint, err)
		}
	}
	return nil
}

func syncDarwinSharesOut(homeDir, name string, state run.State) error {
	for _, share := range state.Shares {
		if share.ReadOnly || share.HostPath == "" || share.MountPoint == "" || share.MountPoint == "/" {
			continue
		}
		// The run directory is written on the host before start and is not a
		// cache: copying it back would only overwrite the host files.
		if share.MountPoint == "/run/vole" || share.MountPoint == "/workspace" {
			continue
		}
		if err := copyOut(homeDir, name, share.MountPoint, share.HostPath, 10*time.Minute); err != nil {
			return fmt.Errorf("copy share %s out of guest: %w", share.MountPoint, err)
		}
	}
	return nil
}

func execDarwinRun(homeDir, name, script string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	var output strings.Builder
	status, err := client.Exec(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", script},
	}, control.ExecOptions{
		Timeout:  timeout,
		OnStdout: func(data []byte) { output.Write(data) },
		OnStderr: func(data []byte) { output.Write(data) },
	})
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("exit status %d: %s", status, strings.TrimSpace(output.String()))
	}
	return nil
}

func installDarwinSecrets(homeDir, name string, mounts []secretMount) error {
	if len(mounts) == 0 {
		return nil
	}
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	for _, mount := range mounts {
		data, err := os.ReadFile(filepath.Join(mount.HostDir, mount.FileName))
		if err != nil {
			return fmt.Errorf("secret %q: %w", mount.ID, err)
		}
		parent := path.Dir(mount.Target)
		tmp := mount.Target + ".paca-secret"
		script := fmt.Sprintf(`set -e
umask 077
/bin/mkdir -p %s
/bin/cat > %s
/bin/chmod 0444 %s
/bin/mv -f %s %s
`, shellQuote(parent), shellQuote(tmp), shellQuote(tmp), shellQuote(tmp), shellQuote(mount.Target))
		var output strings.Builder
		status, err := client.Exec(protocol.ExecRequest{
			Command: []string{"/bin/sh", "-c", script},
		}, control.ExecOptions{
			Stdin:    bytes.NewReader(data),
			Timeout:  60 * time.Second,
			OnStdout: func(data []byte) { output.Write(data) },
			OnStderr: func(data []byte) { output.Write(data) },
		})
		if err != nil {
			return fmt.Errorf("secret %q: %w", mount.ID, err)
		}
		if status != 0 {
			return fmt.Errorf("secret %q: guest exit status %d: %s",
				mount.ID, status, strings.TrimSpace(output.String()))
		}
	}
	return nil
}
