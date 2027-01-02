package agent

import (
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"rodent.software/paca/internal/protocol"
)

type session struct {
	conn     *protocol.Conn
	process  Process
	finished atomic.Bool
	closed   atomic.Bool
	broken   atomic.Bool

	stdinOnce sync.Once
}

// runSession streams one process and returns after its exit frame is written.
// The caller owns closing the connection.
func runSession(conn *protocol.Conn, process Process) error {
	s := &session{conn: conn, process: process}
	stdin := process.Stdin()
	closeStdin := func() {
		if stdin != nil {
			s.stdinOnce.Do(func() { _ = stdin.Close() })
		}
	}
	defer closeStdin()

	var pumps sync.WaitGroup
	for _, output := range []struct {
		reader io.ReadCloser
		frame  protocol.FrameType
	}{
		{process.Stdout(), protocol.FrameStdout},
		{process.Stderr(), protocol.FrameStderr},
	} {
		if output.reader == nil {
			continue
		}
		pumps.Add(1)
		go func(reader io.ReadCloser, frame protocol.FrameType) {
			defer pumps.Done()
			s.pump(reader, frame)
		}(output.reader, output.frame)
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		s.readFrames(stdin, closeStdin)
	}()

	status := process.Wait()
	s.finished.Store(true)
	closeStdin()

	// A grandchild can hold the output pipes open after the command exits.
	// Give the pumps a short flush window, then close the pipes. Do not send an
	// exit frame after abandoning a pump: it could overtake a pending stdout
	// frame and leave the host with a truncated stream.
	if !waitGroupTimeout(&pumps, 2*time.Second) {
		_ = process.Close()
		s.broken.Store(true)
	}
	if !s.broken.Load() {
		if err := conn.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: status}); err != nil {
			return err
		}
	}
	// Do not close the connection while the host may still be writing stdin
	// frames. On HvSocket (and TCP), closing a socket with unread data resets
	// it and can discard the FrameExit the host has not read yet. The host
	// closes after reading FrameExit; wait briefly for that or for the reader
	// to drain the remaining frames.
	select {
	case <-readDone:
	case <-time.After(250 * time.Millisecond):
	}
	s.closed.Store(true)
	return nil
}

func (s *session) pump(reader io.ReadCloser, frame protocol.FrameType) {
	// Closing the read end unblocks the exec copy goroutine when the pump stops
	// on a connection error; otherwise cmd.Wait can wait forever for a pipe that
	// nobody is draining.
	defer reader.Close()
	buffer := make([]byte, 64<<10)
	for {
		n, err := reader.Read(buffer)
		if n > 0 && !s.closed.Load() {
			if writeErr := s.conn.WriteFrame(protocol.Frame{Type: frame, Payload: append([]byte(nil), buffer[:n]...)}); writeErr != nil {
				if s.finished.Load() || s.closed.Load() {
					return
				}
				s.broken.Store(true)
				_ = s.process.Signal(15)
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *session) readFrames(stdin io.WriteCloser, closeStdin func()) {
	for {
		frame, err := s.conn.ReadFrame()
		if err != nil {
			if s.finished.Load() || s.closed.Load() {
				return
			}
			s.broken.Store(true)
			_ = s.process.Signal(15)
			closeStdin()
			return
		}
		switch frame.Type {
		case protocol.FrameStdin:
			if stdin != nil {
				if _, err := stdin.Write(frame.Payload); err != nil {
					closeStdin()
				}
			}
		case protocol.FrameStdinEnd:
			closeStdin()
		case protocol.FrameSignal:
			var message protocol.SignalMessage
			if err := json.Unmarshal(frame.Payload, &message); err == nil {
				_ = s.process.Signal(message.Signal)
			}
		case protocol.FramePing:
			_ = s.conn.WriteFrame(protocol.Frame{Type: protocol.FramePong})
		}
	}
}

func waitGroupTimeout(group *sync.WaitGroup, timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		group.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
