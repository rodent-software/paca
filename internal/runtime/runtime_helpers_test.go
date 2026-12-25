//go:build linux || darwin

package runtime

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

func TestLogTailAndWaitReady(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vmhost.log")
	if got := logTail(path, 100); got != "" {
		t.Fatalf("missing log tail = %q", got)
	}
	if err := os.WriteFile(path, []byte("0123456789abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := logTail(path, 6); got != "abcdef" {
		t.Fatalf("logTail = %q", got)
	}
	if got := logTail(path, 100); got != "0123456789abcdef" {
		t.Fatalf("short logTail = %q", got)
	}
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, run.ReadyName), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := waitReady(runDir, time.Second); err != nil {
		t.Fatalf("ready run: %v", err)
	}
	missing := filepath.Join(dir, "not-ready")
	err := waitReady(missing, 20*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not become ready") {
		t.Fatalf("timeout waitReady = %v", err)
	}
	dead := t.TempDir()
	state := run.NewState("dead", "img", "/img", dead, 8080)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	err = waitReady(dead, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "exited during boot") {
		t.Fatalf("dead waitReady = %v", err)
	}
}

func TestStatePortAndPrepareLinuxExecEnvironment(t *testing.T) {
	if got := statePort(t.TempDir()); got != protocol.DefaultPort {
		t.Fatalf("default statePort = %d", got)
	}
	homeDir := t.TempDir()
	imageDir := home.ImageDir(homeDir, "linux")
	if err := os.MkdirAll(imageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "config.json"), []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runDir := home.RunDir(homeDir, "job")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("job", "linux", imageDir, runDir, 9090)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if got := statePort(runDir); got != 9090 {
		t.Fatalf("statePort = %d, want 9090", got)
	}
	request := protocol.ExecRequest{}
	prepareLinuxExecEnvironment(runDir, &request)
	if request.Environment == nil || !strings.Contains(request.Environment["PATH"], "/bin") {
		t.Fatalf("prepareLinuxExecEnvironment nil env = %v", request.Environment)
	}
	request = protocol.ExecRequest{Environment: map[string]string{"FOO": "bar"}}
	prepareLinuxExecEnvironment(runDir, &request)
	if request.Environment["FOO"] != "bar" || !strings.Contains(request.Environment["PATH"], "/bin") {
		t.Fatalf("prepareLinuxExecEnvironment partial env = %v", request.Environment)
	}
	request = protocol.ExecRequest{Environment: map[string]string{"PATH": "/custom"}}
	prepareLinuxExecEnvironment(runDir, &request)
	if request.Environment["PATH"] != "/custom" {
		t.Fatalf("existing PATH changed: %v", request.Environment)
	}
	// A missing run is a no-op rather than a panic or a mutation.
	request = protocol.ExecRequest{}
	prepareLinuxExecEnvironment(filepath.Join(homeDir, "missing"), &request)
	if request.Environment != nil {
		t.Fatalf("missing run changed environment: %v", request.Environment)
	}
}

func TestParsePublishAndAgentForwards(t *testing.T) {
	for input, want := range map[string]struct {
		host  int
		guest uint16
	}{
		"8080:80": {8080, 80},
		"1:65535": {1, 65535},
	} {
		host, guest, err := parsePublish(input)
		if err != nil || host != want.host || guest != want.guest {
			t.Errorf("parsePublish(%q) = %d %d %v", input, host, guest, err)
		}
	}
	for _, bad := range []string{"", "8080", "0:80", "65536:80", "80:0", "80:65536", "x:80", "80:y"} {
		if _, _, err := parsePublish(bad); err == nil {
			t.Errorf("parsePublish(%q) accepted", bad)
		}
	}
	if err := validatePublish([]string{"8080:80", "8081:81"}); err != nil {
		t.Fatalf("validatePublish = %v", err)
	}
	if err := validatePublish([]string{"bad"}); err == nil {
		t.Fatal("validatePublish accepted a bad mapping")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	forwards, err := startAgentForwards(ctx, nil, 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if forwards == nil {
		t.Fatal("nil forwards")
	}
	if err := forwards.Close(); err != nil {
		t.Fatal(err)
	}
	if err := forwards.Close(); err != nil {
		t.Fatalf("second close = %v", err)
	}
	if _, err := startAgentForwards(ctx, nil, 0, []string{"bad"}, nil); err == nil {
		t.Fatal("bad publish accepted")
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tcpAddr, ok := probe.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address type %T", probe.Addr())
	}
	port := tcpAddr.Port
	_ = probe.Close()
	var logged []string
	// Start with a real free port and no machine: nothing dials until a client
	// connects, so creating and closing the listener is safe.
	forwards, err = startAgentForwards(ctx, nil, 0, []string{itoa(port) + ":8080"}, func(msg string) { logged = append(logged, msg) })
	if err != nil {
		t.Fatal(err)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "forward 127.0.0.1:") {
		t.Fatalf("forward log = %v", logged)
	}
	if err := forwards.Close(); err != nil {
		t.Fatal(err)
	}
	// track/untrack/close semantics are exercised directly.
	cancel2, cancelFn := context.WithCancel(context.Background())
	defer cancelFn()
	f := &agentForwards{ctx: cancel2, cancel: cancelFn, conns: map[net.Conn]struct{}{}}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if !f.track(a) || len(f.conns) != 1 {
		t.Fatalf("track state = %v", f.conns)
	}
	f.untrack(a)
	if len(f.conns) != 0 {
		t.Fatalf("untrack left %v", f.conns)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if f.track(a) {
		t.Fatal("track accepted after close")
	}
	var nilForwards *agentForwards
	if err := nilForwards.Close(); err != nil {
		t.Fatalf("nil Close = %v", err)
	}
	if err := (*agentForwards)(nil).Close(); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
