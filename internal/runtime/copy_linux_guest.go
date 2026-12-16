//go:build linux || darwin

package runtime

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/protocol"
)

// copyInLinuxGuest copies a host file or tree into a Linux run. The guest
// uses portable POSIX tools; the host uses tar (or streams a plain file).
func copyInLinuxGuest(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	info, err := os.Stat(hostPath)
	if err != nil {
		return fmt.Errorf("no such file or directory: %s", hostPath)
	}
	if timeout <= 0 {
		timeout = time.Hour
	}
	var command string
	var input io.Reader
	var tar *exec.Cmd
	tarPath, err := hostTar()
	if err != nil {
		return err
	}
	if info.IsDir() {
		tar = exec.Command(tarPath, "-C", hostPath, "-cf", "-", ".")
		tar.Stderr = os.Stderr
		stdout, err := tar.StdoutPipe()
		if err != nil {
			return err
		}
		if err := tar.Start(); err != nil {
			return err
		}
		input = stdout
		command = "mkdir -p " + shellQuote(guestPath) + " && tar -xf - -C " + shellQuote(guestPath)
	} else {
		file, err := os.Open(hostPath)
		if err != nil {
			return err
		}
		defer file.Close()
		input = file
		destination := filepath.Clean(guestPath)
		command = "mkdir -p " + shellQuote(filepath.Dir(destination)) + " && exec cat > " + shellQuote(destination)
	}
	status, err := client.Exec(protocol.ExecRequest{
		Command:     []string{"/bin/sh", "-c", command},
		Environment: guestEnvironment(),
	}, control.ExecOptions{
		Stdin: input, Timeout: timeout,
		OnStdout: func(data []byte) { _, _ = os.Stdout.Write(data) },
		OnStderr: func(data []byte) { _, _ = os.Stderr.Write(data) },
	})
	if tar != nil {
		if err != nil || status != 0 {
			if tar.Process != nil {
				_ = tar.Process.Kill()
			}
		}
		_ = tar.Wait()
	}
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("copy-in failed with status %d", status)
	}
	return nil
}

func copyOutLinuxGuest(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	statusClient, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	isDir := execStatus(statusClient, "test -d "+shellQuote(guestPath)) == 0
	statusClient.Close()
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	parent, base := filepath.Dir(guestPath), filepath.Base(guestPath)
	command := []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(guestPath) + " ."}
	if !isDir {
		command = []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(parent) + " " + shellQuote(base)}
	}
	extractDir, renameFrom, err := copyOutDirectory(hostPath, base, isDir)
	if err != nil {
		return err
	}
	tarPath, err := hostTar()
	if err != nil {
		return err
	}
	tar := exec.Command(tarPath, "-xf", "-", "-C", extractDir)
	stdin, err := tar.StdinPipe()
	if err != nil {
		return err
	}
	tar.Stderr = os.Stderr
	if err := tar.Start(); err != nil {
		return err
	}
	status, execErr := client.Exec(protocol.ExecRequest{
		Command:     command,
		Environment: guestEnvironment(),
	}, control.ExecOptions{
		Timeout: timeout,
		OnStdout: func(data []byte) {
			_, _ = stdin.Write(data)
		},
		OnStderr: func(data []byte) { _, _ = os.Stderr.Write(data) },
	})
	_ = stdin.Close()
	waitErr := tar.Wait()
	if execErr != nil {
		return execErr
	}
	if status != 0 {
		return fmt.Errorf("copy-out failed with status %d", status)
	}
	if waitErr != nil {
		return waitErr
	}
	if renameFrom != "" {
		if err := os.Rename(renameFrom, hostPath); err != nil {
			return fmt.Errorf("copy-out destination: %w", err)
		}
	}
	return nil
}
