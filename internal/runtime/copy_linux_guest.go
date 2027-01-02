//go:build linux || darwin

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

const (
	defaultCopyOutTimeout = time.Hour
	copyOutStallTimeout   = 60 * time.Second
	copyOutLogLimit       = 64 << 10
)

// copyOutLog records a bounded diagnostic output stream. Copy-out must never
// block on the host's stderr pipe while it is also draining the control stream.
type copyOutLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *copyOutLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if remaining := copyOutLogLimit - l.buf.Len(); remaining > 0 {
		chunk := data
		if len(chunk) > remaining {
			chunk = chunk[:remaining]
		}
		_, _ = l.buf.Write(chunk)
	}
	return len(data), nil
}

func (l *copyOutLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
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
	parent, base := filepath.Dir(guestPath), filepath.Base(guestPath)
	command := []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(guestPath) + " ."}
	if !isDir {
		command = []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(parent) + " " + shellQuote(base)}
	}
	if timeout <= 0 {
		timeout = defaultCopyOutTimeout
	}

	hostInfo, statErr := os.Stat(hostPath)
	hostExisted := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	extractDir, renameFrom, err := copyOutDirectory(hostPath, base, isDir)
	if err != nil {
		return err
	}

	// Extract into a private staging directory and only install it at the
	// destination after the guest stream and host tar both complete. This keeps
	// a failed or timed-out copy from leaving a partial tree behind.
	var stageParent, target string
	var merge, removeEmptyDest bool
	switch {
	case isDir && hostExisted:
		if !hostInfo.IsDir() {
			return fmt.Errorf("copy-out destination %s is not a directory", hostPath)
		}
		stageParent = hostPath
		target = hostPath
		merge = true
	case isDir:
		stageParent = filepath.Dir(hostPath)
		target = hostPath
		removeEmptyDest = true
	case renameFrom == "":
		stageParent = extractDir
		target = filepath.Join(extractDir, base)
	default:
		stageParent = extractDir
		target = hostPath
	}

	stage, err := os.MkdirTemp(stageParent, ".paca-copy-*")
	if err != nil {
		if removeEmptyDest {
			_ = os.Remove(hostPath)
		}
		return err
	}
	committed := false
	defer func() {
		removeStagingTree(stage)
		if !committed && removeEmptyDest {
			_ = os.Remove(hostPath)
		}
	}()

	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	tarPath, err := hostTar()
	if err != nil {
		return err
	}
	tar := exec.Command(tarPath, "-xf", "-", "-C", stage)
	stdin, err := tar.StdinPipe()
	if err != nil {
		return err
	}
	var hostTarLog copyOutLog
	tar.Stderr = &hostTarLog
	if err := tar.Start(); err != nil {
		return err
	}
	tarCh := make(chan error, 1)
	go func() { tarCh <- tar.Wait() }()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var stalled atomic.Bool
	var timerMu sync.Mutex
	timerStopped := false
	var stallTimer *time.Timer
	if timeout > copyOutStallTimeout {
		stallTimer = time.AfterFunc(copyOutStallTimeout, func() {
			stalled.Store(true)
			cancel()
		})
	}
	resetTimer := func() {
		if stallTimer == nil {
			return
		}
		timerMu.Lock()
		if !timerStopped {
			stallTimer.Reset(copyOutStallTimeout)
		}
		timerMu.Unlock()
	}
	stopTimer := func() {
		timerMu.Lock()
		timerStopped = true
		if stallTimer != nil {
			stallTimer.Stop()
		}
		timerMu.Unlock()
	}
	defer stopTimer()

	// Copying into the host tar's stdin happens on its own goroutine. The
	// callback only enqueues chunks, so control reads keep making progress and
	// cancellation can interrupt either side even when tar stops consuming.
	chunks := make(chan []byte, 64)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer stdin.Close()
		writeBroken := false
		for {
			select {
			case <-ctx.Done():
				return
			case data, ok := <-chunks:
				if !ok {
					return
				}
				if writeBroken {
					continue
				}
				if _, err := stdin.Write(data); err != nil {
					writeBroken = true
					continue
				}
				resetTimer()
			}
		}
	}()

	var guestStderr copyOutLog
	type execResult struct {
		status int32
		err    error
	}
	execCh := make(chan execResult, 1)
	go func() {
		status, err := client.Exec(protocol.ExecRequest{
			Command:     command,
			Environment: guestEnvironment(),
		}, control.ExecOptions{
			Timeout: timeout,
			OnStdout: func(data []byte) {
				select {
				case chunks <- data:
					resetTimer()
				case <-ctx.Done():
				}
			},
			OnStderr: func(data []byte) {
				_, _ = guestStderr.Write(data)
				resetTimer()
			},
		})
		execCh <- execResult{status: status, err: err}
	}()

	var (
		execDone, tarDone, writerDoneOK, chunksClosed bool
		execRes                                       execResult
		tarErr                                        error
		failure                                       error
		aborted                                       bool
	)
	abort := func(cause error) {
		if failure == nil && cause != nil {
			failure = cause
		}
		if aborted {
			return
		}
		aborted = true
		cancel()
		if tar.Process != nil {
			_ = tar.Process.Kill()
		}
		client.Close()
	}

	ctxDone := ctx.Done()
	writerCh := writerDone
	for !execDone || !tarDone || !writerDoneOK {
		select {
		case <-ctxDone:
			ctxDone = nil
			if failure == nil {
				switch {
				case stalled.Load():
					failure = fmt.Errorf("copy-out stalled: no progress for %s (timeout %s)", copyOutStallTimeout, timeout)
				case errors.Is(ctx.Err(), context.DeadlineExceeded):
					failure = fmt.Errorf("copy-out timeout after %s: %w", timeout, ctx.Err())
				default:
					failure = fmt.Errorf("copy-out canceled: %w", ctx.Err())
				}
			}
			abort(failure)
		case res := <-execCh:
			execDone = true
			execRes = res
			if !chunksClosed {
				close(chunks)
				chunksClosed = true
			}
			if res.err != nil {
				abort(res.err)
			} else if res.status != 0 {
				abort(fmt.Errorf("copy-out failed with status %d", res.status))
			}
		case err := <-tarCh:
			tarDone = true
			tarErr = err
			if err != nil {
				abort(fmt.Errorf("copy-out extract: %w", err))
			}
		case <-writerCh:
			writerDoneOK = true
			writerCh = nil
		}
	}
	stopTimer()

	if failure == nil {
		switch {
		case execRes.err != nil:
			failure = execRes.err
		case execRes.status != 0:
			failure = fmt.Errorf("copy-out failed with status %d", execRes.status)
		case tarErr != nil:
			failure = fmt.Errorf("copy-out extract: %w", tarErr)
		}
	}
	if failure != nil {
		if text := strings.TrimSpace(guestStderr.String()); text != "" {
			failure = fmt.Errorf("%w: guest: %s", failure, text)
		}
		if text := strings.TrimSpace(hostTarLog.String()); text != "" {
			failure = fmt.Errorf("%w: tar: %s", failure, text)
		}
		return failure
	}
	if text := hostTarLog.String(); text != "" {
		_, _ = os.Stderr.WriteString(text)
	}
	if text := guestStderr.String(); text != "" {
		_, _ = os.Stderr.WriteString(text)
	}
	if err := commitCopyOutStage(stage, target, isDir, merge, removeEmptyDest, base); err != nil {
		return err
	}
	committed = true
	return nil
}

type stagedDir struct {
	path string
	mode os.FileMode
}

// makeStagingTreeWritable makes every staged directory owner-accessible so
// merge and cleanup can move entries out of read-only guest directories.
func makeStagingTreeWritable(root string) ([]stagedDir, error) {
	var changed []stagedDir
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		if mode.Perm()|0o700 == mode.Perm() {
			return nil
		}
		changed = append(changed, stagedDir{path: path, mode: mode})
		return os.Chmod(path, mode|0o700)
	})
	return changed, err
}

func restoreStagedDirModes(saved []stagedDir) error {
	for i := len(saved) - 1; i >= 0; i-- {
		if err := os.Chmod(saved[i].path, saved[i].mode); err != nil {
			return err
		}
	}
	return nil
}

func restoreMovedDirModes(stage, destination string, saved []stagedDir) error {
	for i := len(saved) - 1; i >= 0; i-- {
		dir := saved[i]
		if dir.path == stage {
			continue
		}
		if _, err := os.Lstat(dir.path); err == nil {
			// The directory merged into an existing destination directory,
			// which keeps its own metadata.
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		rel, err := filepath.Rel(stage, dir.path)
		if err != nil {
			return err
		}
		targetPath := filepath.Join(destination, rel)
		info, err := os.Lstat(targetPath)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			continue
		}
		if err := os.Chmod(targetPath, dir.mode); err != nil {
			return err
		}
	}
	return nil
}

func removeStagingTree(root string) {
	_, _ = makeStagingTreeWritable(root)
	_ = os.RemoveAll(root)
}

func commitCopyOutStage(stage, target string, isDir, merge, removeEmptyDest bool, guestBase string) error {
	if !isDir {
		source := filepath.Join(stage, guestBase)
		if _, err := os.Lstat(source); err != nil {
			return fmt.Errorf("copy-out extract: %w", err)
		}
		if err := os.Rename(source, target); err != nil {
			return fmt.Errorf("copy-out destination: %w", err)
		}
		return nil
	}
	changedDirs, err := makeStagingTreeWritable(stage)
	if err != nil {
		return fmt.Errorf("copy-out staging: %w", err)
	}
	if removeEmptyDest {
		if err := restoreStagedDirModes(changedDirs); err != nil {
			return fmt.Errorf("copy-out staging: %w", err)
		}
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("copy-out destination: %w", err)
		}
		if err := os.Rename(stage, target); err != nil {
			return fmt.Errorf("copy-out destination: %w", err)
		}
		return nil
	}
	if merge {
		if err := mergeCopyOutStage(stage, target); err != nil {
			return fmt.Errorf("copy-out destination: %w", err)
		}
		if err := restoreMovedDirModes(stage, target, changedDirs); err != nil {
			return fmt.Errorf("copy-out staging: %w", err)
		}
		return nil
	}
	return errors.New("copy-out destination has an unsupported state")
}

func mergeCopyOutStage(stage, destination string) error {
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		from := filepath.Join(stage, entry.Name())
		to := filepath.Join(destination, entry.Name())
		fromInfo, err := os.Lstat(from)
		if err != nil {
			return err
		}
		toInfo, toErr := os.Lstat(to)
		if toErr == nil && fromInfo.IsDir() && toInfo.IsDir() {
			if err := mergeCopyOutStage(from, to); err != nil {
				return err
			}
			continue
		}
		if toErr == nil {
			if err := os.RemoveAll(to); err != nil {
				return err
			}
		} else if !errors.Is(toErr, os.ErrNotExist) {
			return toErr
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
	}
	return nil
}
