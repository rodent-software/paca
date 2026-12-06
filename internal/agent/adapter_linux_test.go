//go:build linux

package agent

import (
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/protocol"
)

func readAllLinux(reader io.Reader) <-chan string {
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(reader)
		done <- string(data)
	}()
	return done
}

func TestLinuxAdapterStreamsAndExits(t *testing.T) {
	process, err := NewAdapter().Start(protocol.ExecRequest{
		Command:     []string{"/bin/sh", "-c", "pwd; printf '%s' \"$PACA_AGENT_TEST\"; printf err >&2; exit 3"},
		Cwd:         "/tmp",
		Environment: map[string]string{"PACA_AGENT_TEST": "yes"},
	})
	if err != nil {
		t.Fatal(err)
	}
	stdout := readAllLinux(process.Stdout())
	stderr := readAllLinux(process.Stderr())
	status := process.Wait()
	if status != 3 {
		t.Fatalf("status = %d, want 3", status)
	}
	if got := <-stdout; got != "/tmp\nyes" {
		t.Fatalf("stdout = %q", got)
	}
	if got := <-stderr; got != "err" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestLinuxAdapterStdin(t *testing.T) {
	process, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"cat"}, Stdin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	stdout := readAllLinux(process.Stdout())
	if _, err := io.WriteString(process.Stdin(), "hello stdin"); err != nil {
		t.Fatal(err)
	}
	if err := process.Stdin().Close(); err != nil {
		t.Fatal(err)
	}
	if status := process.Wait(); status != 0 {
		t.Fatalf("status = %d", status)
	}
	if got := <-stdout; got != "hello stdin" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestLinuxAdapterSignalsProcessGroup(t *testing.T) {
	process, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := process.Signal(15); err != nil {
		t.Fatal(err)
	}
	if status := process.Wait(); status != 128+15 {
		t.Fatalf("status = %d, want 143", status)
	}
}

func TestLinuxAdapterUnknownUser(t *testing.T) {
	_, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"/bin/true"},
		User:    "paca-no-such-user",
	})
	if err == nil || !strings.Contains(err.Error(), "no guest user") {
		t.Fatalf("error = %v", err)
	}
}

func TestLinuxAdapterUserSelectionRequiresRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("test process is root")
	}
	_, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"/bin/true"},
		User:    strconv.Itoa(os.Geteuid()),
	})
	if err == nil || !strings.Contains(err.Error(), "requires the agent to run as root") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveLinuxUserRoot(t *testing.T) {
	credential, err := resolveLinuxUser("0")
	if err != nil || credential != nil {
		t.Fatalf("credential = %+v, err = %v", credential, err)
	}
}

func TestResolveLinuxUserCurrent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root; the current-user mapping is not interesting")
	}
	credential, err := resolveLinuxUser(strconv.Itoa(os.Geteuid()))
	if err != nil {
		t.Fatal(err)
	}
	if credential == nil || credential.Uid != uint32(os.Geteuid()) {
		t.Fatalf("credential = %+v", credential)
	}
}
