//go:build linux

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

func TestCreateValidationErrors(t *testing.T) {
	homeDir := t.TempDir()
	for name, tc := range map[string]struct {
		options CreateOptions
		want    string
	}{
		"network":         {CreateOptions{Network: "bridge"}, "network must be none or nat"},
		"policy":          {CreateOptions{Policies: []string{"closed"}}, "--policy requires --network nat"},
		"secret snapshot": {CreateOptions{Secrets: []run.SecretSpec{{ID: "x", Source: "env:X", Target: "/x"}}, Snapshot: "s"}, "--secret cannot be combined with --snapshot"},
		"publish":         {CreateOptions{Publish: []string{"bad"}}, "publish"},
		"rootfs":          {CreateOptions{RootfsMode: "weird"}, "rootfs mode must be memory, disk or copy"},
		"missing image":   {CreateOptions{}, "image \"missing\" is not local"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Create(homeDir, "missing", tc.options)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Create error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRunValidationErrors(t *testing.T) {
	homeDir := t.TempDir()
	for name, tc := range map[string]struct {
		options RunOptions
		want    string
	}{
		"snapshot": {RunOptions{Snapshot: "s"}, "snapshot restore is not supported"},
		"vtpm":     {RunOptions{VTPM: true}, "--vtpm is only supported"},
		"share":    {RunOptions{Shares: []run.Share{{HostPath: "/tmp", Tag: "x", MountPoint: "/x"}}}, "--share is not supported"},
		"rootfs":   {RunOptions{RootfsMode: "weird"}, "rootfs mode must be memory, disk or copy"},
		"network":  {RunOptions{Network: "bridge"}, "network must be none or nat"},
		"policy":   {RunOptions{Policies: []string{"closed"}}, "--policy requires --network nat"},
		"publish":  {RunOptions{Publish: []string{"bad"}}, "publish"},
		"cpu":      {RunOptions{CPUCount: 1 << 20}, "exceeds this host"},
		"memory":   {RunOptions{MemoryMiB: 1}, "below the 128 MiB minimum"},
		"image":    {RunOptions{}, "image \"missing\" is not local"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Run(context.Background(), homeDir, "missing", tc.options, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLifecycleListGCIPAndCopyErrors(t *testing.T) {
	homeDir := t.TempDir()
	entries, states, err := List(homeDir)
	if err != nil || len(entries) != 0 || len(states) != 0 {
		t.Fatalf("empty List = %v, %v, %v", entries, states, err)
	}
	if _, err := IP(homeDir, "missing"); err == nil {
		t.Fatal("IP accepted a missing run")
	}
	if err := Stop(homeDir, "missing", false); err == nil {
		t.Fatal("Stop accepted a missing run")
	}
	if err := Remove(homeDir, "missing", false); err == nil {
		t.Fatal("Remove accepted a missing run")
	}
	if err := Copy(homeDir, "host", "other-host", 0); err == nil {
		t.Fatal("Copy accepted two host paths")
	}
	if err := Copy(homeDir, "missing:/x", filepath.Join(homeDir, "host"), 0); err == nil {
		t.Fatal("Copy out accepted a missing run")
	}
	if err := Copy(homeDir, filepath.Join(homeDir, "host"), "missing:/x", 0); err == nil {
		t.Fatal("Copy in accepted a missing run")
	}
	if err := killDaemon(0); err != nil {
		t.Fatalf("killDaemon(0) = %v", err)
	}
	if err := killDaemon(-1); err != nil {
		t.Fatalf("killDaemon(-1) = %v", err)
	}

	runDir := home.RunDir(homeDir, "dead")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("dead", "img", t.TempDir(), runDir, 1024)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := Stop(homeDir, "dead", false); err != nil {
		t.Fatalf("Stop dead run = %v", err)
	}
	if _, err := IP(homeDir, "dead"); err == nil || !strings.Contains(err.Error(), "no guest address") {
		t.Fatalf("IP without address = %v", err)
	}
	address := "192.168.127.2"
	state.GuestIP = &address
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if got, err := IP(homeDir, "dead"); err != nil || got != address {
		t.Fatalf("IP = %q, %v", got, err)
	}
	if err := GC(homeDir, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(runDir); err != nil {
		t.Fatalf("dry-run GC removed run: %v", err)
	}
	if err := GC(homeDir, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(runDir); !os.IsNotExist(err) {
		t.Fatalf("GC left run behind: %v", err)
	}
}

type fakeMachine struct {
	state   string
	stopped bool
	connErr error
}

func (m *fakeMachine) Start(context.Context) error { return nil }
func (m *fakeMachine) AgentConn(context.Context, uint32, time.Duration) (net.Conn, error) {
	if m.connErr != nil {
		return nil, m.connErr
	}
	return nil, errors.New("no agent")
}
func (m *fakeMachine) State() string { return m.state }
func (m *fakeMachine) Stop(context.Context) error {
	m.stopped = true
	m.state = "stopped"
	return nil
}
func (m *fakeMachine) Close() error { return nil }

type fakeAcceptor struct {
	fakeMachine
}

func (m *fakeAcceptor) ListenGuest(context.Context, uint32) (net.Listener, error) {
	return nil, errors.New("no vsock listener")
}

func TestHandleControlStatusExecAndStop(t *testing.T) {
	homeDir := t.TempDir()
	runDir := home.RunDir(homeDir, "job")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("job", "img", t.TempDir(), runDir, 1024)
	state.PID = 123
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	machine := &fakeMachine{state: "running"}

	call := func(frame protocol.Frame) (protocol.Frame, chan struct{}) {
		t.Helper()
		server, client := net.Pipe()
		shutdown := make(chan struct{}, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			handleControl(server, machine, runDir, context.Background(), func() { shutdown <- struct{}{} })
		}()
		conn := protocol.NewConn(client)
		if err := conn.WriteFrame(frame); err != nil {
			t.Fatal(err)
		}
		reply, err := conn.ReadFrame()
		if err != nil {
			t.Fatalf("read reply for %v: %v", frame.Type, err)
		}
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("handleControl for %v did not return after close", frame.Type)
		}
		return reply, shutdown
	}

	frame, _ := call(protocol.Frame{Type: protocol.FrameStatus})
	if frame.Type != protocol.FrameStatus {
		t.Fatalf("status reply = %v", frame.Type)
	}
	var status protocol.StatusMessage
	if err := json.Unmarshal(frame.Payload, &status); err != nil {
		t.Fatal(err)
	}
	if status.Name != "job" || status.Image != "img" || status.PID != 123 || !status.Running || !status.Ready {
		t.Fatalf("status = %+v", status)
	}

	frame, _ = call(protocol.Frame{Type: protocol.FrameExec, Payload: []byte("{bad")})
	if frame.Type != protocol.FrameError {
		t.Fatalf("bad exec reply = %v", frame.Type)
	}
	frame, _ = call(protocol.Frame{Type: protocol.FrameExec, Payload: []byte(`{"command":["/bin/true"]}`)})
	if frame.Type != protocol.FrameError {
		t.Fatalf("agent failure reply = %v", frame.Type)
	}

	frame, shutdown := call(protocol.Frame{Type: protocol.FrameStop})
	if frame.Type != protocol.FrameExit {
		t.Fatalf("stop reply = %v", frame.Type)
	}
	select {
	case <-shutdown:
	case <-time.After(time.Second):
		t.Fatal("stop did not invoke shutdown")
	}
}

func TestNetworkStartupErrors(t *testing.T) {
	if _, err := startDatagramNetwork(context.Background(), nil, "job", t.TempDir(), "", nil, nil); err == nil {
		t.Fatal("datagram network accepted nil policy")
	}
	if _, err := startLinuxNetwork(context.Background(), &fakeMachine{}, "job", t.TempDir(), nil, nil); err == nil || !strings.Contains(err.Error(), "cannot accept guest vsock") {
		t.Fatalf("non-acceptor network = %v", err)
	}
	machine := &fakeAcceptor{fakeMachine: fakeMachine{state: "running"}}
	if _, err := startLinuxNetwork(context.Background(), machine, "job", t.TempDir(), nil, nil); err == nil || !strings.Contains(err.Error(), "guest network listener") {
		t.Fatalf("listener failure = %v", err)
	}
	if err := (*linuxNetwork)(nil).Close(); err != nil {
		t.Fatalf("nil network close = %v", err)
	}
	var _ hypervisor.Machine = machine
	var _ netpolicy.Policy
}
