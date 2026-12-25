//go:build linux && (amd64 || arm64)

package kvm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"rodent.software/paca/internal/hypervisor"
)

func newTestMachineSpec(dir string) hypervisor.Spec {
	return hypervisor.Spec{
		Directory: dir,
		CPUCount:  1,
		Linux: &hypervisor.LinuxConfig{
			KernelPath:    filepath.Join(dir, "kernel"),
			InitramfsPath: filepath.Join(dir, "initramfs"),
		},
	}
}

func writeTestBootFiles(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "kernel"), make([]byte, 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "initramfs"), make([]byte, 1024), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMachineStartValidationAndCleanup(t *testing.T) {
	t.Run("context already canceled", func(t *testing.T) {
		dir := t.TempDir()
		writeTestBootFiles(t, dir)
		m, err := NewMachine(newTestMachineSpec(filepath.Join(dir, "run")))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := m.Start(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Start with canceled context = %v", err)
		}
		if got := m.State(); got != "stopped" {
			t.Fatalf("state after canceled start = %q", got)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("missing kernel and initramfs", func(t *testing.T) {
		dir := t.TempDir()
		spec := newTestMachineSpec(dir)
		m, err := NewMachine(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "kernel") {
			t.Fatalf("Start without kernel = %v", err)
		}
		if err := os.WriteFile(spec.Linux.KernelPath, make([]byte, 16), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := m.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "initramfs") {
			t.Fatalf("Start without initramfs = %v", err)
		}
		if err := m.Stop(context.Background()); err != nil {
			t.Fatalf("Stop after failed start: %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("run directory is a file", func(t *testing.T) {
		dir := t.TempDir()
		writeTestBootFiles(t, dir)
		runPath := filepath.Join(dir, "run-file")
		if err := os.WriteFile(runPath, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := NewMachine(newTestMachineSpec(runPath))
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Start(context.Background()); err == nil {
			t.Fatal("Start with run directory file unexpectedly succeeded")
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("serial log cannot be created", func(t *testing.T) {
		dir := t.TempDir()
		writeTestBootFiles(t, dir)
		spec := newTestMachineSpec(filepath.Join(dir, "run"))
		spec.SerialLog = dir // existing directory
		m, err := NewMachine(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "serial") {
			t.Fatalf("Start with directory serial log = %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("duplicate share tag closes serial log", func(t *testing.T) {
		dir := t.TempDir()
		writeTestBootFiles(t, dir)
		shareDir := filepath.Join(dir, "share")
		if err := os.Mkdir(shareDir, 0o755); err != nil {
			t.Fatal(err)
		}
		spec := newTestMachineSpec(dir)
		spec.Directory = filepath.Join(dir, "run")
		spec.Shares = []hypervisor.Share{
			{HostPath: shareDir, Tag: "same"},
			{HostPath: shareDir, Tag: "same"},
		}
		m, err := NewMachine(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "duplicate share tag") {
			t.Fatalf("Start with duplicate share tags = %v", err)
		}
		machine := requireMachine(t, m)
		machine.mu.Lock()
		serialFile := machine.serialFile
		machine.mu.Unlock()
		if serialFile != nil {
			t.Fatal("serial file left open after start failure")
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("failure after launch cleans up", func(t *testing.T) {
		dir := t.TempDir()
		writeTestBootFiles(t, dir)
		spec := newTestMachineSpec(dir)
		spec.Directory = filepath.Join(dir, "run")
		// Invalid host kernel content fails in runBareKVM (or open /dev/kvm
		// fails on hosts without KVM) after the goroutine has started.
		if err := os.WriteFile(spec.Linux.KernelPath, make([]byte, 2048), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := NewMachine(spec)
		if err != nil {
			t.Fatal(err)
		}
		startErr := m.Start(context.Background())
		if startErr == nil {
			// A real kernel is not present in this test. If a host somehow
			// accepted it, clean up and fail the test rather than hang.
			_ = m.Stop(context.Background())
			t.Fatal("Start with a zero-filled kernel unexpectedly succeeded")
		}
		machine := requireMachine(t, m)
		machine.mu.Lock()
		started := machine.started
		serialFile := machine.serialFile
		machine.mu.Unlock()
		if started || serialFile != nil {
			t.Fatalf("after failed launch started=%v serialFile=%v", started, serialFile != nil)
		}
		if got := m.State(); got != "stopped" {
			t.Fatalf("state after failed launch = %q", got)
		}
		// Stop/Close must be idempotent and AgentConn/ListenGuest must not
		// report a started machine.
		if err := m.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if _, err := m.AgentConn(context.Background(), 0, time.Millisecond); err == nil {
			t.Fatal("AgentConn after failed start succeeded")
		}
		if _, err := requireGuestAcceptor(t, m).ListenGuest(context.Background(), 1024); err == nil {
			t.Fatal("ListenGuest after failed start succeeded")
		}
	})
}

func TestMachineStopCancelAndRepeatedClose(t *testing.T) {
	t.Run("stop before start is a no-op", func(t *testing.T) {
		dir := t.TempDir()
		m, err := NewMachine(newTestMachineSpec(dir))
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Stop(context.Background()); err != nil {
			t.Fatalf("Stop before Start: %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close before Start: %v", err)
		}
		if _, err := m.AgentConn(context.Background(), 0, time.Second); err == nil {
			t.Fatal("AgentConn before Start succeeded")
		}
		if _, err := requireGuestAcceptor(t, m).ListenGuest(context.Background(), 1024); err == nil {
			t.Fatal("ListenGuest before Start succeeded")
		}
	})

	t.Run("stop cancellation and later completion", func(t *testing.T) {
		m := &machine{
			started: true,
			stopCh:  make(chan struct{}),
			doneCh:  make(chan struct{}),
		}
		ctx, cancel := context.WithCancel(context.Background())
		stopErr := make(chan error, 1)
		go func() { stopErr <- m.Stop(ctx) }()
		select {
		case <-m.stopCh:
		case <-time.After(time.Second):
			t.Fatal("Stop did not close stopCh")
		}
		if got := m.State(); got != "stopped" {
			t.Fatalf("State after Stop request = %q", got)
		}
		cancel()
		select {
		case err := <-stopErr:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Stop with canceled ctx = %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Stop did not return after context cancellation")
		}
		close(m.doneCh)
		if err := m.Stop(context.Background()); err != nil {
			t.Fatalf("Stop after doneCh closed: %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close after doneCh closed: %v", err)
		}
	})

	t.Run("concurrent stop and close", func(t *testing.T) {
		m := &machine{
			started: true,
			stopCh:  make(chan struct{}),
			doneCh:  make(chan struct{}),
		}
		var wg sync.WaitGroup
		errs := make(chan error, 32)
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				errs <- m.Stop(ctx)
			}()
		}
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- m.Close()
			}()
		}
		time.Sleep(10 * time.Millisecond)
		close(m.doneCh)
		wait := make(chan struct{})
		go func() {
			wg.Wait()
			close(wait)
		}()
		select {
		case <-wait:
		case <-time.After(2 * time.Second):
			t.Fatal("concurrent Stop/Close did not return")
		}
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent Stop/Close: %v", err)
			}
		}
	})
}

func TestMachineListenGuestRequiresStart(t *testing.T) {
	dir := t.TempDir()
	m, err := NewMachine(newTestMachineSpec(dir))
	if err != nil {
		t.Fatal(err)
	}
	acceptor, ok := m.(hypervisor.GuestNetworkAcceptor)
	if !ok {
		t.Fatal("machine does not implement GuestNetworkAcceptor")
	}
	if _, err := acceptor.ListenGuest(context.Background(), 1024); err == nil {
		t.Fatal("ListenGuest on unstarted machine succeeded")
	}
}

func requireMachine(t *testing.T, value hypervisor.Machine) *machine {
	t.Helper()
	machine, ok := value.(*machine)
	if !ok {
		t.Fatalf("machine type = %T, want *machine", value)
	}
	return machine
}

func requireGuestAcceptor(t *testing.T, value hypervisor.Machine) hypervisor.GuestNetworkAcceptor {
	t.Helper()
	acceptor, ok := value.(hypervisor.GuestNetworkAcceptor)
	if !ok {
		t.Fatalf("machine type %T does not implement GuestNetworkAcceptor", value)
	}
	return acceptor
}
