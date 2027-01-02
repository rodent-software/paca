//go:build linux || darwin

package runtime

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// serveGuestControl creates a fake run directory with a Unix control socket
// and hands each accepted connection to handler in order.
func serveGuestControl(t *testing.T, name string, handler func(index int, conn *protocol.Conn)) (string, string) {
	t.Helper()
	// Unix socket paths are length-limited, so keep the temporary home short
	// instead of using t.TempDir(), which can live under a deep TMPDIR.
	homeDir, err := os.MkdirTemp("/tmp", "paca-copy-")
	if err != nil {
		t.Skipf("short temp dir unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(homeDir) })
	runDir := home.RunDir(homeDir, name)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState(name, "img", t.TempDir(), runDir, 1024)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", state.ControlPath())
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	var wg sync.WaitGroup
	var connections atomic.Int32
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			index := int(connections.Add(1) - 1)
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				handler(index, protocol.NewConn(conn))
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		wg.Wait()
	})
	return homeDir, state.ControlPath()
}

func readExecRequest(t *testing.T, conn *protocol.Conn) (protocol.ExecRequest, []byte) {
	t.Helper()
	var request protocol.ExecRequest
	typ, err := conn.ReadJSON(&request)
	if err != nil || typ != protocol.FrameExec {
		t.Fatalf("exec request = %s %+v, %v", typ, request, err)
	}
	var stdin []byte
	if request.Stdin {
		for {
			frame, err := conn.ReadFrame()
			if err != nil {
				t.Fatalf("read stdin: %v", err)
			}
			switch frame.Type {
			case protocol.FrameStdin:
				stdin = append(stdin, frame.Payload...)
			case protocol.FrameStdinEnd:
				return request, stdin
			default:
				t.Fatalf("unexpected stdin frame %s", frame.Type)
			}
		}
	}
	return request, stdin
}

func writeExecExit(conn *protocol.Conn, status int32) {
	data, _ := json.Marshal(protocol.ExitMessage{Status: status})
	_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameExit, Payload: data})
}

func rawTarSymlink(t *testing.T, name, target string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	tw := tar.NewWriter(&buffer)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: target}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func rawTarReadOnlyRoot(t *testing.T, entries map[string]string, dirs ...string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	tw := tar.NewWriter(&buffer)
	if err := tw.WriteHeader(&tar.Header{Name: ".", Mode: 0o555, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if err := tw.WriteHeader(&tar.Header{Name: dir, Mode: 0o555, Typeflag: tar.TypeDir}); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func rawTar(t *testing.T, entries map[string]string, dirs ...string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	tw := tar.NewWriter(&buffer)
	for _, dir := range dirs {
		if err := tw.WriteHeader(&tar.Header{Name: dir, Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestCopyInLinuxGuestFileAndDirectory(t *testing.T) {
	t.Run("file", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "source.txt")
		if err := os.WriteFile(source, []byte("hello copy-in"), 0o644); err != nil {
			t.Fatal(err)
		}
		var gotCommand string
		homeDir, _ := serveGuestControl(t, "copyin", func(_ int, conn *protocol.Conn) {
			request, stdin := readExecRequest(t, conn)
			if len(request.Command) != 3 || request.Command[0] != "/bin/sh" || request.Command[1] != "-c" {
				t.Errorf("command = %v", request.Command)
			}
			gotCommand = request.Command[2]
			if string(stdin) != "hello copy-in" {
				t.Errorf("stdin = %q", stdin)
			}
			if request.Environment["PATH"] == "" {
				t.Errorf("environment = %v", request.Environment)
			}
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: []byte("ok")})
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStderr, Payload: []byte("note")})
			_ = conn.WriteJSON(protocol.FramePID, protocol.PIDMessage{PID: 12})
			writeExecExit(conn, 0)
		})
		if err := copyInLinuxGuest(homeDir, "copyin", "/tmp/dest dir/out.txt", source, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(gotCommand, "mkdir -p '/tmp/dest dir'") || !strings.Contains(gotCommand, "cat > '/tmp/dest dir/out.txt'") {
			t.Fatalf("guest command = %q", gotCommand)
		}
	})

	t.Run("directory", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "tree")
		if err := os.MkdirAll(filepath.Join(source, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, "sub", "file.txt"), []byte("tree-data"), 0o644); err != nil {
			t.Fatal(err)
		}
		var gotCommand string
		var gotStdin []byte
		homeDir, _ := serveGuestControl(t, "copydir", func(_ int, conn *protocol.Conn) {
			request, stdin := readExecRequest(t, conn)
			gotCommand = request.Command[2]
			gotStdin = stdin
			writeExecExit(conn, 0)
		})
		if err := copyInLinuxGuest(homeDir, "copydir", "/guest/tree", source, 0); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(gotCommand, "tar -xf - -C '/guest/tree'") {
			t.Fatalf("guest command = %q", gotCommand)
		}
		tr := tar.NewReader(bytes.NewReader(gotStdin))
		found := false
		for {
			header, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("tar stream: %v", err)
			}
			if header.Name == "sub/file.txt" || header.Name == "./sub/file.txt" {
				data, err := io.ReadAll(tr)
				if err != nil {
					t.Fatal(err)
				}
				if string(data) != "tree-data" {
					t.Fatalf("tar file = %q", data)
				}
				found = true
			}
		}
		if !found {
			t.Fatal("directory tar stream did not contain sub/file.txt")
		}
	})
}

func TestCopyInLinuxGuestErrors(t *testing.T) {
	t.Run("missing run", func(t *testing.T) {
		if err := copyInLinuxGuest(t.TempDir(), "missing", "/x", t.TempDir(), 0); err == nil {
			t.Fatal("copy-in accepted a missing run")
		}
	})
	t.Run("missing source", func(t *testing.T) {
		homeDir, _ := serveGuestControl(t, "missing-src", func(_ int, conn *protocol.Conn) {
			_, _ = conn.ReadFrame()
		})
		err := copyInLinuxGuest(homeDir, "missing-src", "/x", filepath.Join(t.TempDir(), "nope"), 0)
		if err == nil || !strings.Contains(err.Error(), "no such file or directory") {
			t.Fatalf("missing source error = %v", err)
		}
	})
	t.Run("guest failure", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "source.txt")
		if err := os.WriteFile(source, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		homeDir, _ := serveGuestControl(t, "copy-fail", func(_ int, conn *protocol.Conn) {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 7)
		})
		err := copyInLinuxGuest(homeDir, "copy-fail", "/x", source, time.Second)
		if err == nil || !strings.Contains(err.Error(), "status 7") {
			t.Fatalf("copy-in status error = %v", err)
		}
	})
	t.Run("exec error directory", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "tree")
		if err := os.MkdirAll(source, 0o755); err != nil {
			t.Fatal(err)
		}
		homeDir, _ := serveGuestControl(t, "copy-error", func(_ int, conn *protocol.Conn) {
			_, _ = readExecRequest(t, conn)
			_ = conn.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "guest broke"})
		})
		err := copyInLinuxGuest(homeDir, "copy-error", "/x", source, time.Second)
		if err == nil || !strings.Contains(err.Error(), "guest broke") {
			t.Fatalf("copy-in exec error = %v", err)
		}
	})
	t.Run("guest status directory", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "tree")
		if err := os.MkdirAll(source, 0o755); err != nil {
			t.Fatal(err)
		}
		homeDir, _ := serveGuestControl(t, "copy-dir-status", func(_ int, conn *protocol.Conn) {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 3)
		})
		err := copyInLinuxGuest(homeDir, "copy-dir-status", "/x", source, time.Second)
		if err == nil || !strings.Contains(err.Error(), "status 3") {
			t.Fatalf("copy-in directory status error = %v", err)
		}
	})
}

func TestCopyOutLinuxGuestDirectoryAndFile(t *testing.T) {
	t.Run("directory", func(t *testing.T) {
		var statusScript, copyCommand string
		homeDir, _ := serveGuestControl(t, "copyout-dir", func(index int, conn *protocol.Conn) {
			request, _ := readExecRequest(t, conn)
			if index == 0 {
				statusScript = request.Command[2]
				writeExecExit(conn, 0)
				return
			}
			copyCommand = request.Command[2]
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTar(t, map[string]string{"./nested/file.txt": "from-guest"}, "./nested")})
			writeExecExit(conn, 0)
		})
		destination := filepath.Join(t.TempDir(), "out")
		if err := copyOutLinuxGuest(homeDir, "copyout-dir", "/guest/tree", destination, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(statusScript, "test -d '/guest/tree'") {
			t.Fatalf("status script = %q", statusScript)
		}
		if !strings.Contains(copyCommand, "tar -cf - -C '/guest/tree' .") {
			t.Fatalf("copy command = %q", copyCommand)
		}
		data, err := os.ReadFile(filepath.Join(destination, "nested", "file.txt"))
		if err != nil || string(data) != "from-guest" {
			t.Fatalf("copied file = %q, %v", data, err)
		}
	})

	t.Run("file renamed", func(t *testing.T) {
		homeDir, _ := serveGuestControl(t, "copyout-file", func(index int, conn *protocol.Conn) {
			if index == 0 {
				_, _ = readExecRequest(t, conn)
				writeExecExit(conn, 1)
				return
			}
			request, _ := readExecRequest(t, conn)
			if !strings.Contains(request.Command[2], "tar -cf - -C '/guest' 'note.txt'") {
				t.Errorf("copy command = %q", request.Command[2])
			}
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTar(t, map[string]string{"note.txt": "guest-note"})})
			writeExecExit(conn, 0)
		})
		destination := filepath.Join(t.TempDir(), "picked.txt")
		if err := copyOutLinuxGuest(homeDir, "copyout-file", "/guest/note.txt", destination, time.Second); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(destination)
		if err != nil || string(data) != "guest-note" {
			t.Fatalf("copied file = %q, %v", data, err)
		}
	})

	t.Run("file into existing directory", func(t *testing.T) {
		homeDir, _ := serveGuestControl(t, "copyout-existing-dir", func(index int, conn *protocol.Conn) {
			if index == 0 {
				_, _ = readExecRequest(t, conn)
				writeExecExit(conn, 1)
				return
			}
			_, _ = readExecRequest(t, conn)
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTar(t, map[string]string{"note.txt": "in-dir"})})
			writeExecExit(conn, 0)
		})
		destination := t.TempDir()
		if err := copyOutLinuxGuest(homeDir, "copyout-existing-dir", "/guest/note.txt", destination, time.Second); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(destination, "note.txt"))
		if err != nil || string(data) != "in-dir" {
			t.Fatalf("copied file = %q, %v", data, err)
		}
	})
}

func TestCopyOutLinuxGuestErrors(t *testing.T) {
	t.Run("missing run", func(t *testing.T) {
		if err := copyOutLinuxGuest(t.TempDir(), "missing", "/x", filepath.Join(t.TempDir(), "out"), 0); err == nil {
			t.Fatal("copy-out accepted a missing run")
		}
	})
	t.Run("destination parent is a file", func(t *testing.T) {
		homeDir, _ := serveGuestControl(t, "copyout-bad-parent", func(index int, conn *protocol.Conn) {
			if index == 0 {
				_, _ = readExecRequest(t, conn)
				writeExecExit(conn, 1)
			}
		})
		parent := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := copyOutLinuxGuest(homeDir, "copyout-bad-parent", "/guest/a", filepath.Join(parent, "a"), 0); err == nil {
			t.Fatal("copy-out accepted a file as the destination parent")
		}
	})
	t.Run("guest failure", func(t *testing.T) {
		homeDir, _ := serveGuestControl(t, "copyout-fail", func(index int, conn *protocol.Conn) {
			if index == 0 {
				_, _ = readExecRequest(t, conn)
				writeExecExit(conn, 0)
				return
			}
			_, _ = readExecRequest(t, conn)
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTar(t, nil)})
			writeExecExit(conn, 9)
		})
		destination := filepath.Join(t.TempDir(), "out")
		err := copyOutLinuxGuest(homeDir, "copyout-fail", "/guest", destination, 0)
		if err == nil || !strings.Contains(err.Error(), "status 9") {
			t.Fatalf("copy-out status error = %v", err)
		}
	})
	t.Run("exec error", func(t *testing.T) {
		homeDir, _ := serveGuestControl(t, "copyout-exec-error", func(index int, conn *protocol.Conn) {
			if index == 0 {
				_, _ = readExecRequest(t, conn)
				writeExecExit(conn, 0)
				return
			}
			_, _ = readExecRequest(t, conn)
			_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTar(t, nil)})
			_ = conn.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "copy broke"})
		})
		destination := filepath.Join(t.TempDir(), "out")
		err := copyOutLinuxGuest(homeDir, "copyout-exec-error", "/guest", destination, 0)
		if err == nil || !strings.Contains(err.Error(), "copy broke") {
			t.Fatalf("copy-out exec error = %v", err)
		}
	})
}

func TestCopyOutLinuxGuestStallTimeoutCleansPartialTree(t *testing.T) {
	guestClosed := make(chan struct{}, 1)
	homeDir, _ := serveGuestControl(t, "copyout-stall", func(index int, conn *protocol.Conn) {
		if index == 0 {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 0)
			return
		}
		_, _ = readExecRequest(t, conn)
		// Send a valid first chunk, then stop making progress without sending
		// an exit frame, as a wedged guest stream would.
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTar(t, map[string]string{"./partial.txt": "partial"})})
		for {
			if _, err := conn.ReadFrame(); err != nil {
				guestClosed <- struct{}{}
				return
			}
		}
	})
	destination := filepath.Join(t.TempDir(), "out")
	start := time.Now()
	err := copyOutLinuxGuest(homeDir, "copyout-stall", "/guest/tree", destination, 150*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("stalled copy-out error = %v, want timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("stalled copy-out took %s", elapsed)
	}
	if _, statErr := os.Stat(destination); !os.IsNotExist(statErr) {
		t.Fatalf("partial destination left behind: %v", statErr)
	}
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(destination), ".paca-copy-*")); len(matches) != 0 {
		t.Fatalf("staging directories left behind: %v", matches)
	}
	select {
	case <-guestClosed:
	case <-time.After(time.Second):
		t.Fatal("control connection was not closed on timeout")
	}
}

func TestCopyOutLinuxGuestBackpressuredHostTarTimesOut(t *testing.T) {
	binDir := t.TempDir()
	pidPath := filepath.Join(t.TempDir(), "tar.pid")
	t.Setenv("PACA_TEST_TAR_PID", pidPath)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	script := "#!/bin/sh\nprintf '%s\\n' \"$$\" > \"$PACA_TEST_TAR_PID\"\nexec sleep 30\n"
	if err := os.WriteFile(filepath.Join(binDir, "tar"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	homeDir, _ := serveGuestControl(t, "copyout-backpressure", func(index int, conn *protocol.Conn) {
		if index == 0 {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 0)
			return
		}
		_, _ = readExecRequest(t, conn)
		payload := bytes.Repeat([]byte("x"), 32<<10)
		for i := 0; i < 256; i++ {
			if err := conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: payload}); err != nil {
				return
			}
		}
		for {
			if _, err := conn.ReadFrame(); err != nil {
				return
			}
		}
	})
	destination := filepath.Join(t.TempDir(), "out")
	start := time.Now()
	err := copyOutLinuxGuest(homeDir, "copyout-backpressure", "/guest/tree", destination, 250*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("backpressured copy-out error = %v, want timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("backpressured copy-out took %s", elapsed)
	}
	if _, statErr := os.Stat(destination); !os.IsNotExist(statErr) {
		t.Fatalf("partial destination left behind: %v", statErr)
	}
	data, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("fake tar pid: %v", err)
	}
	pid := strings.TrimSpace(string(data))
	if pid == "" {
		t.Fatal("fake tar did not record its pid")
	}
	pidInt, err := strconv.Atoi(pid)
	if err != nil {
		t.Fatalf("fake tar pid %q: %v", pid, err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		proc, findErr := os.FindProcess(pidInt)
		if findErr == nil && proc.Signal(syscall.Signal(0)) != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake tar process %d was not killed", pidInt)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCopyOutLinuxGuestReadOnlySourceMergesIntoExistingDirectory(t *testing.T) {
	homeDir, _ := serveGuestControl(t, "copyout-readonly-merge", func(index int, conn *protocol.Conn) {
		if index == 0 {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 0)
			return
		}
		_, _ = readExecRequest(t, conn)
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTarReadOnlyRoot(t,
			map[string]string{"./sub/new.txt": "new", "./top.txt": "top"},
			"./sub")})
		writeExecExit(conn, 0)
	})
	destination := t.TempDir()
	if err := os.MkdirAll(filepath.Join(destination, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyOutLinuxGuest(homeDir, "copyout-readonly-merge", "/guest/tree", destination, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"keep.txt": "keep", "top.txt": "top", "sub/new.txt": "new",
	} {
		data, err := os.ReadFile(filepath.Join(destination, path))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v; want %q", path, data, err, want)
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(destination, ".paca-copy-*")); len(matches) != 0 {
		t.Fatalf("staging directories left behind: %v", matches)
	}
}

func TestCopyOutLinuxGuestNewDirectoryPreservesReadOnlyMode(t *testing.T) {
	homeDir, _ := serveGuestControl(t, "copyout-readonly-new", func(index int, conn *protocol.Conn) {
		if index == 0 {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 0)
			return
		}
		_, _ = readExecRequest(t, conn)
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTarReadOnlyRoot(t,
			map[string]string{"./file.txt": "body"})})
		writeExecExit(conn, 0)
	})
	parent := t.TempDir()
	destination := filepath.Join(parent, "out")
	t.Cleanup(func() { _ = os.Chmod(destination, 0o755) })
	if err := copyOutLinuxGuest(homeDir, "copyout-readonly-new", "/guest/tree", destination, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o555 {
		t.Fatalf("destination mode = %o, want 555", info.Mode().Perm())
	}
	data, err := os.ReadFile(filepath.Join(destination, "file.txt"))
	if err != nil || string(data) != "body" {
		t.Fatalf("copied file = %q, %v", data, err)
	}
	if matches, _ := filepath.Glob(filepath.Join(parent, ".paca-copy-*")); len(matches) != 0 {
		t.Fatalf("staging directories left behind: %v", matches)
	}
}

func TestCopyOutLinuxGuestFileSymlink(t *testing.T) {
	homeDir, _ := serveGuestControl(t, "copyout-symlink", func(index int, conn *protocol.Conn) {
		if index == 0 {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 1)
			return
		}
		request, _ := readExecRequest(t, conn)
		if !strings.Contains(request.Command[2], "'link.txt'") {
			t.Errorf("copy command = %q", request.Command[2])
		}
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTarSymlink(t, "link.txt", "missing/relative-target")})
		writeExecExit(conn, 0)
	})
	parent := t.TempDir()
	destination := filepath.Join(parent, "link.txt")
	if err := copyOutLinuxGuest(homeDir, "copyout-symlink", "/guest/link.txt", destination, time.Second); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("destination mode = %v, want symlink", info.Mode())
	}
	target, err := os.Readlink(destination)
	if err != nil || target != "missing/relative-target" {
		t.Fatalf("symlink target = %q, %v", target, err)
	}
	if matches, _ := filepath.Glob(filepath.Join(parent, ".paca-copy-*")); len(matches) != 0 {
		t.Fatalf("staging directories left behind: %v", matches)
	}
}

func TestCopyOutLinuxGuestMergesIntoExistingDirectory(t *testing.T) {
	homeDir, _ := serveGuestControl(t, "copyout-merge", func(index int, conn *protocol.Conn) {
		if index == 0 {
			_, _ = readExecRequest(t, conn)
			writeExecExit(conn, 0)
			return
		}
		_, _ = readExecRequest(t, conn)
		_ = conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: rawTar(t,
			map[string]string{"./sub/new.txt": "new", "./top.txt": "top"},
			"./sub")})
		writeExecExit(conn, 0)
	})
	destination := t.TempDir()
	if err := os.MkdirAll(filepath.Join(destination, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "sub", "old.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyOutLinuxGuest(homeDir, "copyout-merge", "/guest/tree", destination, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"keep.txt": "keep", "top.txt": "top", "sub/new.txt": "new", "sub/old.txt": "old",
	} {
		data, err := os.ReadFile(filepath.Join(destination, path))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v; want %q", path, data, err, want)
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(destination, ".paca-copy-*")); len(matches) != 0 {
		t.Fatalf("staging directories left behind: %v", matches)
	}
}

func TestCopyOutDirectoryValidation(t *testing.T) {
	if _, _, err := copyOutDirectory(filepath.Join(t.TempDir(), "out"), "", false); err == nil {
		t.Fatal("copyOutDirectory accepted an empty guest basename")
	}
	if dir, rename, err := copyOutDirectory(t.TempDir(), "x", false); err != nil || rename != "" || dir == "" {
		t.Fatalf("copyOutDirectory existing directory = %q, %q, %v", dir, rename, err)
	}
}
