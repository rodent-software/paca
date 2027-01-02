//go:build linux || darwin

package agent

import (
	"net"
	"testing"
	"time"

	"rodent.software/paca/internal/protocol"
)

func TestUnixAdapterWaitDoesNotBlockOnGrandchildPipes(t *testing.T) {
	process, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", "sleep 5 & exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = process.Signal(15)
		_ = process.Close()
	})
	start := time.Now()
	if status := process.Wait(); status != 0 {
		t.Fatalf("status = %d, want 0", status)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Wait blocked for %s on a grandchild-held pipe", elapsed)
	}
}

func TestRunSessionGrandchildHeldPipesTimesOut(t *testing.T) {
	process, err := NewAdapter().Start(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", "sleep 5 & exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = process.Signal(15)
		_ = process.Close()
	})
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()
	server := protocol.NewConn(serverConn)
	client := protocol.NewConn(clientConn)

	done := make(chan error, 1)
	go func() {
		done <- runSession(server, process)
		_ = serverConn.Close()
	}()

	start := time.Now()
	exitSeen := false
	for {
		frame, err := client.ReadFrame()
		if err != nil {
			break
		}
		if frame.Type == protocol.FrameExit {
			exitSeen = true
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runSession did not finish after abandoning the output pump")
	}
	if exitSeen {
		t.Fatal("session sent FrameExit after abandoning a stalled pump")
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("runSession took %s", elapsed)
	}
}
