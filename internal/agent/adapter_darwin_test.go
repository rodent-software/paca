//go:build darwin

package agent

import (
	"io"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/protocol"
)

func readAllAsync(reader io.Reader) <-chan string {
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(reader)
		done <- string(data)
	}()
	return done
}

func TestDarwinAdapterStreamsAndExits(t *testing.T) {
	process, err := NewAdapter().Start(protocol.ExecRequest{
		Command:     []string{"/bin/sh", "-c", "printf out; printf err >&2; exit 3"},
		Environment: map[string]string{"PACA_AGENT_TEST": "yes"},
	})
	if err != nil {
		t.Fatal(err)
	}
	stdout := readAllAsync(process.Stdout())
	stderr := readAllAsync(process.Stderr())
	status := process.Wait()
	if status != 3 {
		t.Fatalf("status = %d, want 3", status)
	}
	if got := <-stdout; got != "out" {
		t.Fatalf("stdout = %q", got)
	}
	if got := <-stderr; got != "err" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestDarwinAdapterStdin(t *testing.T) {
	process, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"cat"}, Stdin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	stdout := readAllAsync(process.Stdout())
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

func TestDarwinAdapterSignalsProcessGroup(t *testing.T) {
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

func TestDarwinAdapterUnknownUser(t *testing.T) {
	_, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"/usr/bin/true"},
		User:    "paca-no-such-user",
	})
	if err == nil || !strings.Contains(err.Error(), "no guest user") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveDarwinUserRoot(t *testing.T) {
	name, err := resolveDarwinUser("0")
	if err != nil || name != "root" {
		t.Fatalf("name = %q, err = %v", name, err)
	}
}
