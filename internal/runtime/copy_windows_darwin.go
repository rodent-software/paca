//go:build darwin

package runtime

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

func windowsRun(homeDir, name string) bool {
	state, err := run.Find(home.Runs(homeDir), name)
	if err != nil {
		return false
	}
	img, err := image.Load(state.ImageDirectory)
	return err == nil && img.Config.OS == "windows"
}

func copyInWindowsGuest(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not ready", name)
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
	guestPath = windowsGuestPathClean(guestPath)
	if info.IsDir() {
		if err := windowsMkdirGuestDarwin(client, guestPath); err != nil {
			return err
		}
	} else if parent := windowsGuestDir(guestPath); parent != "." {
		if err := windowsMkdirGuestDarwin(client, parent); err != nil {
			return err
		}
	}
	extractDir := guestPath
	if !info.IsDir() {
		extractDir = windowsGuestDir(guestPath)
	}

	reader, writer := io.Pipe()
	tarErr := make(chan error, 1)
	go func() {
		tw := tar.NewWriter(writer)
		writeErr := writeHostTarForWindows(tw, hostPath, guestPath, info)
		closeErr := tw.Close()
		if writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			_ = writer.CloseWithError(writeErr)
		} else {
			_ = writer.Close()
		}
		tarErr <- writeErr
	}()

	var stdout, stderr strings.Builder
	status, execErr := client.Exec(protocol.ExecRequest{
		Command: []string{"tar.exe", "-xf", "-", "-C", extractDir},
	}, control.ExecOptions{
		Stdin:   reader,
		Timeout: timeout,
		OnStdout: func(data []byte) {
			stdout.Write(data)
		},
		OnStderr: func(data []byte) {
			stderr.Write(data)
		},
	})
	_ = reader.Close()
	writeErr := <-tarErr
	if execErr != nil {
		return fmt.Errorf("copy-in: %w", execErr)
	}
	if writeErr != nil {
		return fmt.Errorf("copy-in tar: %w", writeErr)
	}
	if status != 0 {
		return fmt.Errorf("copy-in failed with status %d: %s%s", status, strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()))
	}
	return nil
}

func windowsMkdirGuestDarwin(client *control.Client, dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	script := "New-Item -ItemType Directory -Force -Path '" + windowsPSQuote(dir) + "' | Out-Null"
	var stderr strings.Builder
	status, err := client.Exec(protocol.ExecRequest{
		Command: []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script},
	}, control.ExecOptions{
		Timeout:  60 * time.Second,
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	if err != nil {
		return fmt.Errorf("prepare guest directory %s: %w", dir, err)
	}
	if status != 0 {
		return fmt.Errorf("prepare guest directory %s failed: %s", dir, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func writeHostTarForWindows(tw *tar.Writer, hostPath, guestPath string, info os.FileInfo) error {
	addFile := func(path, name string) error {
		fileInfo, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !fileInfo.Mode().IsRegular() {
			return nil
		}
		header, err := tar.FileInfoHeader(fileInfo, "")
		if err != nil {
			return err
		}
		header.Name = name
		header.ModTime = time.Unix(0, 0)
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(tw, file)
		return err
	}
	if !info.IsDir() {
		return addFile(hostPath, windowsGuestBase(guestPath))
	}
	return filepath.WalkDir(hostPath, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(hostPath, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		name := filepath.ToSlash(relative)
		if entry.IsDir() {
			dirInfo, err := entry.Info()
			if err != nil {
				return err
			}
			header, err := tar.FileInfoHeader(dirInfo, "")
			if err != nil {
				return err
			}
			header.Name = name + "/"
			header.ModTime = time.Unix(0, 0)
			return tw.WriteHeader(header)
		}
		return addFile(current, name)
	})
}

func copyOutWindowsGuest(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not ready", name)
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	if timeout <= 0 {
		timeout = time.Hour
	}
	guestPath = windowsGuestPathClean(guestPath)
	var kindOut strings.Builder
	probe := "if (Test-Path -LiteralPath '" + windowsPSQuote(guestPath) + "' -PathType Container) { 'dir' } elseif (Test-Path -LiteralPath '" + windowsPSQuote(guestPath) + "') { 'file' } else { 'missing' }"
	status, err := client.Exec(protocol.ExecRequest{
		Command: []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", probe},
	}, control.ExecOptions{Timeout: 60 * time.Second, OnStdout: func(data []byte) { kindOut.Write(data) }})
	if err != nil {
		return fmt.Errorf("inspect guest path: %w", err)
	}
	if status != 0 {
		return fmt.Errorf("inspect guest path %s failed with status %d", guestPath, status)
	}
	kind := strings.TrimSpace(kindOut.String())
	if kind == "missing" {
		return fmt.Errorf("guest path does not exist: %s", guestPath)
	}
	isDir := kind == "dir"
	parent := windowsGuestDir(guestPath)
	base := windowsGuestBase(guestPath)
	command := []string{"tar.exe", "-cf", "-", "-C", guestPath, "."}
	if !isDir {
		command = []string{"tar.exe", "-cf", "-", "-C", parent, base}
	}
	existingIsDir := false
	if info, err := os.Stat(hostPath); err == nil && info.IsDir() {
		existingIsDir = true
	}
	if isDir {
		if err := os.MkdirAll(hostPath, 0o755); err != nil {
			return err
		}
	} else if !existingIsDir {
		if err := os.MkdirAll(filepath.Dir(hostPath), 0o755); err != nil {
			return err
		}
	}
	reader, writer := io.Pipe()
	extractErr := make(chan error, 1)
	go func() {
		err := extractWindowsGuestTar(reader, hostPath, isDir, existingIsDir)
		if err != nil {
			_ = reader.CloseWithError(err)
		} else {
			_ = reader.Close()
		}
		extractErr <- err
	}()
	var stderr strings.Builder
	status, execErr := client.Exec(protocol.ExecRequest{Command: command}, control.ExecOptions{
		Timeout: timeout,
		OnStdout: func(data []byte) {
			_, _ = writer.Write(data)
		},
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	_ = writer.Close()
	waitErr := <-extractErr
	if execErr != nil {
		_ = reader.Close()
		return fmt.Errorf("copy-out: %w", execErr)
	}
	if status != 0 {
		_ = reader.Close()
		return fmt.Errorf("copy-out failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	if waitErr != nil {
		return fmt.Errorf("copy-out extract: %w", waitErr)
	}
	return nil
}

func extractWindowsGuestTar(reader io.Reader, hostPath string, isDir, existingIsDir bool) error {
	tr := tar.NewReader(reader)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.ReplaceAll(filepath.ToSlash(header.Name), "\\", "/")
		name = strings.TrimPrefix(name, "./")
		name = strings.TrimSuffix(name, "/")
		if name == "" || name == "." {
			continue
		}
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
			return fmt.Errorf("unsafe archive path %q", header.Name)
		}
		var target string
		if isDir {
			target = filepath.Join(hostPath, filepath.FromSlash(name))
		} else if existingIsDir {
			target = filepath.Join(hostPath, filepath.Base(name))
		} else {
			target = hostPath
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if isDir {
				if err := os.MkdirAll(target, 0o755); err != nil {
					return err
				}
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
}

func windowsGuestPathClean(value string) string {
	value = strings.ReplaceAll(strings.TrimSpace(value), "/", `\`)
	if len(value) > 3 {
		value = strings.TrimRight(value, `\`)
	}
	return value
}

func windowsGuestDir(value string) string {
	index := strings.LastIndexAny(value, `\/`)
	if index < 0 {
		return "."
	}
	dir := value[:index]
	if dir == "" {
		return "."
	}
	if len(dir) == 2 && dir[1] == ':' {
		return dir + `\`
	}
	return dir
}

func windowsGuestBase(value string) string {
	index := strings.LastIndexAny(value, `\/`)
	if index < 0 {
		return value
	}
	if index == len(value)-1 {
		return ""
	}
	return value[index+1:]
}
