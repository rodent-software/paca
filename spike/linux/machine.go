//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"rodent.software/paca/internal/guest"
)

const readyBanner = "PACA_GUEST_READY\n"

// stream is what the guest connection has to support: byte I/O plus a
// deadline. Both *os.File (AF_VSOCK) and net.Conn (Unix socket) satisfy it.
type stream interface {
	io.Reader
	io.Writer
	io.Closer
	SetDeadline(time.Time) error
}

type connectFunc func(context.Context) (stream, error)

// machine is one running hypervisor process and the way to reach its guest.
type machine struct {
	engine     string
	cmd        *exec.Cmd
	started    time.Time
	done       chan struct{}
	waitErr    error
	connect    connectFunc
	cleanup    []func()
	serialPath string
}

func startProcess(engine string, cmd *exec.Cmd, connect connectFunc) (*machine, error) {
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return newMachine(engine, cmd, started, connect), nil
}

func newMachine(engine string, cmd *exec.Cmd, started time.Time, connect connectFunc) *machine {
	m := &machine{
		engine:  engine,
		cmd:     cmd,
		started: started,
		done:    make(chan struct{}),
		connect: connect,
	}
	go func() {
		m.waitErr = cmd.Wait()
		close(m.done)
	}()
	return m
}

func (m *machine) close() {
	stopProcess(m.cmd, m.done)
	for _, fn := range m.cleanup {
		fn()
	}
	m.cleanup = nil
}

// waitReady connects until the guest writes its ready banner. Boot latency is
// measured from hypervisor start to the banner; the caller then runs a command
// so the reported boot time includes a working shell.
func (m *machine) waitReady(ctx context.Context, timeout time.Duration) (stream, float64, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		select {
		case <-m.done:
			return nil, 0, fmt.Errorf("%s exited before the guest was ready: %v", m.engine, m.waitErr)
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		default:
		}

		conn, err := m.connect(ctx)
		if err == nil {
			remaining := time.Until(deadline)
			attempt := 5 * time.Second
			if remaining < attempt {
				attempt = remaining
			}
			var wrapped stream
			if wrapped, err = readBanner(conn, attempt); err == nil {
				return wrapped, float64(time.Since(m.started).Milliseconds()), nil
			}
			conn.Close()
		}
		last = err

		if time.Now().After(deadline) {
			return nil, 0, fmt.Errorf("guest not ready after %s: %w", timeout, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// readBanner reads the guest ready line. Cloud Hypervisor and Firecracker
// first send an "OK <host-port>" line for the CONNECT request; QEMU has no
// such line. The returned stream keeps any bytes buffered after the banner.
func readBanner(conn stream, timeout time.Duration) (stream, error) {
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	defer conn.SetDeadline(time.Time{})

	br := bufio.NewReader(conn)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		switch {
		case line == readyBanner:
			return &bufferedStream{stream: conn, reader: br}, nil
		case strings.HasPrefix(line, "OK "):
			continue
		default:
			return nil, fmt.Errorf("unexpected guest banner %q", line)
		}
	}
}

type bufferedStream struct {
	stream
	reader *bufio.Reader
}

func (b *bufferedStream) Read(p []byte) (int, error) {
	return b.reader.Read(p)
}

func (b *bufferedStream) LocalAddr() net.Addr {
	if conn, ok := b.stream.(net.Conn); ok {
		return conn.LocalAddr()
	}
	return vsockAddr{}
}

func (b *bufferedStream) RemoteAddr() net.Addr {
	if conn, ok := b.stream.(net.Conn); ok {
		return conn.RemoteAddr()
	}
	return vsockAddr{}
}

func (b *bufferedStream) SetReadDeadline(t time.Time) error {
	return b.stream.SetDeadline(t)
}

func (b *bufferedStream) SetWriteDeadline(t time.Time) error {
	return b.stream.SetDeadline(t)
}

// runCommand writes a shell command and waits for a nonce sentinel carrying
// the exit status. The connection is a shell on the guest; the sentinel is a
// separate line so a command with its own status still reports correctly.
func runCommand(conn stream, command string, timeout time.Duration) (string, int, time.Duration, error) {
	nonce := strconv.FormatInt(time.Now().UnixNano(), 16)
	marker := "__PACA_" + nonce + "_EXIT:"
	script := command + "\nprintf '\\n" + marker + "%d__\\n' \"$?\"\n"

	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return "", 0, 0, err
	}
	defer conn.SetDeadline(time.Time{})

	start := time.Now()
	if _, err := io.WriteString(conn, script); err != nil {
		return "", 0, 0, err
	}

	var buf bytes.Buffer
	chunk := make([]byte, 32*1024)
	for {
		n, err := conn.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			if out, status, ok := parseSentinel(buf.Bytes(), marker); ok {
				return out, status, time.Since(start), nil
			}
		}
		if err != nil {
			return buf.String(), 0, time.Since(start), err
		}
	}
}

func parseSentinel(b []byte, marker string) (string, int, bool) {
	i := bytes.Index(b, []byte(marker))
	if i < 0 {
		return "", 0, false
	}
	rest := b[i+len(marker):]
	j := bytes.Index(rest, []byte("__"))
	if j < 0 {
		return "", 0, false
	}
	status, err := strconv.Atoi(string(rest[:j]))
	if err != nil {
		return "", 0, false
	}
	out := strings.TrimSuffix(string(b[:i]), "\n")
	return out, status, true
}

func startEngine(ctx context.Context, opt options, dir string) (*machine, error) {
	fsSock := opt.fsSocket
	var fsProc *childProcess
	if fsSock == "" && opt.share != "" {
		fsSock = filepath.Join(dir, "virtiofsd.sock")
		p, err := startVirtioFSD(resolveVirtioFSD(opt.virtiofsd), opt.share, fsSock, filepath.Join(dir, "virtiofsd.log"))
		if err != nil {
			return nil, err
		}
		fsProc = p
	}

	var m *machine
	var err error
	switch opt.engine {
	case "qemu":
		m, err = startQEMU(opt, dir, fsSock)
	case "cloud-hypervisor":
		m, err = startCloudHypervisor(opt, dir, fsSock)
	case "firecracker":
		m, err = startFirecracker(opt, dir)
	default:
		err = fmt.Errorf("unknown engine %q", opt.engine)
	}
	if err != nil {
		if fsProc != nil {
			fsProc.stop()
		}
		return nil, err
	}
	if fsProc != nil {
		m.cleanup = append(m.cleanup, fsProc.stop)
	}
	return m, nil
}

func kernelCmdline(opt options) string {
	parts := []string{
		"console=ttyS0",
		"panic=-1",
		"rdinit=/init",
		fmt.Sprintf("paca.vsock_port=%d", opt.vsockPort),
	}
	if opt.share != "" || opt.fsSocket != "" {
		parts = append(parts, "paca.share_tag=paca-root")
	}
	if opt.agentMode {
		parts = append(parts, "paca.agent=1")
	}
	return strings.Join(parts, " ")
}

type childProcess struct {
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
	log     *os.File
}

// resolveVirtioFSD accepts a bare name or a path. Some distributions install
// the daemon outside PATH (/usr/libexec/virtiofsd on Ubuntu).
func resolveVirtioFSD(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, p := range []string{"/usr/libexec/virtiofsd", "/usr/lib/qemu/virtiofsd"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return name
}

func startVirtioFSD(binary, sharedDir, sock, logPath string) (*childProcess, error) {
	_ = os.Remove(sock)

	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}

	cmd := exec.Command(binary,
		"--socket-path", sock,
		"--shared-dir", sharedDir,
		"--cache=auto",
		"--sandbox=none",
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start virtiofsd: %w", err)
	}

	p := &childProcess{cmd: cmd, done: make(chan struct{}), log: logFile}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			return p, nil
		}
		select {
		case <-p.done:
			err := fmt.Errorf("virtiofsd exited: %v", p.waitErr)
			p.stop()
			return nil, err
		default:
		}
		if time.Now().After(deadline) {
			p.stop()
			return nil, fmt.Errorf("virtiofsd socket %s did not appear", sock)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *childProcess) stop() {
	if p == nil {
		return
	}
	stopProcess(p.cmd, p.done)
	if p.log != nil {
		p.log.Close()
		p.log = nil
	}
}

// stopProcess asks politely, then kills. It waits for the Wait goroutine so a
// temp directory is not removed while the process still has files open.
func stopProcess(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(2 * time.Second):
	}
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func (m *machine) waitAgent(ctx context.Context, timeout time.Duration) (*guest.Client, float64, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		select {
		case <-m.done:
			return nil, 0, fmt.Errorf("%s exited before the agent was ready: %v", m.engine, m.waitErr)
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		default:
		}

		conn, err := m.connect(ctx)
		if err == nil {
			if _, ok := conn.(net.Conn); !ok {
				conn.Close()
				last = fmt.Errorf("guest connection does not implement net.Conn")
			} else if stripped, err := stripUnixVsockOK(conn); err != nil {
				conn.Close()
				last = err
			} else if client, err := guest.Connect(stripped, 5*time.Second); err == nil {
				return client, float64(time.Since(m.started)) / float64(time.Millisecond), nil
			} else {
				conn.Close()
				last = err
			}
		} else {
			last = err
		}

		if time.Now().After(deadline) {
			return nil, 0, fmt.Errorf("agent not ready after %s: %w", timeout, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func openLog(path string) (*os.File, error) {
	return os.Create(path)
}

func readTail(path string, lines int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	all := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}
