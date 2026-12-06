package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"rodent.software/paca/internal/protocol"
)

// Server serves the Paca frame protocol on accepted guest connections.
type Server struct {
	Adapter Adapter
	Logger  *log.Logger
}

// ListenAndServe accepts connections until the listener fails or the context
// is cancelled. When once is true it serves at most one connection.
func (s *Server) ListenAndServe(ctx context.Context, listener net.Listener, once bool) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return ctx.Err()
			}
			s.logf("accept: %v", err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		if once {
			s.Serve(conn)
			return nil
		}
		go s.Serve(conn)
	}
}

// Serve handles one guest connection: hello, then one exec or ping request.
func (s *Server) Serve(conn net.Conn) {
	defer conn.Close()
	c := protocol.NewConn(conn)
	if err := c.WriteJSON(protocol.FrameHello, s.Adapter.Hello()); err != nil {
		s.logf("write hello: %v", err)
		return
	}
	frame, err := c.ReadFrame()
	if err != nil {
		s.logf("read request: %v", err)
		return
	}
	switch frame.Type {
	case protocol.FramePing:
		if err := c.WriteFrame(protocol.Frame{Type: protocol.FramePong}); err != nil {
			s.logf("write pong: %v", err)
		}
	case protocol.FrameExec:
		var request protocol.ExecRequest
		if err := json.Unmarshal(frame.Payload, &request); err != nil {
			s.writeError(c, fmt.Errorf("decode exec request: %w", err))
			return
		}
		if err := s.execute(c, request); err != nil {
			s.logf("exec: %v", err)
			s.writeError(c, err)
			return
		}
	default:
		s.writeError(c, fmt.Errorf("expected an exec or ping frame, got %s", frame.Type))
	}
}

func (s *Server) execute(c *protocol.Conn, request protocol.ExecRequest) error {
	if len(request.Command) == 0 {
		return errors.New("empty command")
	}
	process, err := s.Adapter.Start(request)
	if err != nil {
		return err
	}
	defer process.Close()
	s.logf("exec pid=%d", process.PID())
	if err := c.WriteJSON(protocol.FramePID, protocol.PIDMessage{PID: process.PID()}); err != nil {
		_ = process.Signal(15)
		return fmt.Errorf("write pid: %w", err)
	}
	return runSession(c, process)
}

func (s *Server) writeError(c *protocol.Conn, err error) {
	if writeErr := c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()}); writeErr != nil {
		s.logf("write error frame: %v", writeErr)
	}
}

func (s *Server) logf(format string, args ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, args...)
	}
}
