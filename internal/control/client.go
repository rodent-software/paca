// Package control implements the local Unix-socket control channel for a run.
package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"rodent.software/paca/internal/protocol"
)

// Client talks to one VM host daemon.
type Client struct {
	raw  net.Conn
	conn *protocol.Conn
	once sync.Once
	mu   sync.Mutex
}

// Dial connects to a run's control socket.
func Dial(path string, timeout time.Duration) (*Client, error) {
	raw, err := net.DialTimeout("unix", path, timeout)
	if err != nil {
		return nil, err
	}
	return &Client{raw: raw, conn: protocol.NewConn(raw)}, nil
}

// Status requests the daemon's current state.
func (c *Client) Status(timeout time.Duration) (protocol.StatusMessage, error) {
	if timeout > 0 {
		_ = c.raw.SetDeadline(time.Now().Add(timeout))
	}
	if err := c.conn.WriteFrame(protocol.Frame{Type: protocol.FrameStatus}); err != nil {
		return protocol.StatusMessage{}, err
	}
	var status protocol.StatusMessage
	typ, err := c.conn.ReadJSON(&status)
	if err != nil {
		return status, err
	}
	if typ != protocol.FrameStatus {
		return status, fmt.Errorf("control answered %s to status", typ)
	}
	_ = c.raw.SetDeadline(time.Time{})
	return status, nil
}

// Stop asks the daemon to stop the VM and exit.
func (c *Client) Stop(timeout time.Duration) error {
	if timeout > 0 {
		_ = c.raw.SetDeadline(time.Now().Add(timeout))
	}
	if err := c.conn.WriteFrame(protocol.Frame{Type: protocol.FrameStop}); err != nil {
		return err
	}
	for {
		frame, err := c.conn.ReadFrame()
		if err != nil {
			return nil //nolint:nilerr // the daemon may close the socket as it exits after FrameStop
		}
		switch frame.Type {
		case protocol.FrameExit:
			return nil
		case protocol.FrameError:
			var message protocol.ErrorMessage
			_ = json.Unmarshal(frame.Payload, &message)
			return errors.New(message.Message)
		}
	}
}

// Snapshot asks a Windows VM host to pause the guest, save HCS state to
// statePath, and stop so the run disk is released.
func (c *Client) Snapshot(statePath string, timeout time.Duration) error {
	if timeout > 0 {
		_ = c.raw.SetDeadline(time.Now().Add(timeout))
	}
	if err := c.conn.WriteJSON(protocol.FrameSnapshot, protocol.SnapshotMessage{StatePath: statePath}); err != nil {
		return err
	}
	for {
		frame, err := c.conn.ReadFrame()
		if err != nil {
			return err
		}
		switch frame.Type {
		case protocol.FrameExit:
			return nil
		case protocol.FrameError:
			var message protocol.ErrorMessage
			_ = json.Unmarshal(frame.Payload, &message)
			return errors.New(message.Message)
		}
	}
}

// ExecOptions controls one control-channel exec.
type ExecOptions struct {
	Stdin      io.Reader
	Timeout    time.Duration
	OnPID      func(int32)
	OnStdout   func([]byte)
	OnStderr   func([]byte)
	OnExecSent func()
}

// Exec runs a command in the VM through the daemon.
func (c *Client) Exec(request protocol.ExecRequest, options ExecOptions) (int32, error) {
	if len(request.Command) == 0 {
		return 0, errors.New("empty command")
	}
	if options.Stdin != nil {
		request.Stdin = true
	}
	if options.Timeout > 0 {
		_ = c.raw.SetReadDeadline(time.Now().Add(options.Timeout))
	}
	if err := c.conn.WriteJSON(protocol.FrameExec, request); err != nil {
		return 0, fmt.Errorf("send exec: %w", err)
	}
	if options.OnExecSent != nil {
		options.OnExecSent()
	}
	if options.Stdin != nil {
		go func() {
			buffer := make([]byte, 64<<10)
			for {
				n, err := options.Stdin.Read(buffer)
				if n > 0 {
					if writeErr := c.writeFrame(protocol.Frame{Type: protocol.FrameStdin, Payload: buffer[:n]}); writeErr != nil {
						return
					}
				}
				if err == io.EOF {
					_ = c.writeFrame(protocol.Frame{Type: protocol.FrameStdinEnd})
					return
				}
				if err != nil {
					return
				}
			}
		}()
	}
	for {
		frame, err := c.conn.ReadFrame()
		if err != nil {
			return 0, err
		}
		switch frame.Type {
		case protocol.FrameStdout:
			if options.OnStdout != nil {
				options.OnStdout(frame.Payload)
			}
		case protocol.FrameStderr:
			if options.OnStderr != nil {
				options.OnStderr(frame.Payload)
			}
		case protocol.FramePID:
			var pid protocol.PIDMessage
			if err := json.Unmarshal(frame.Payload, &pid); err == nil && options.OnPID != nil {
				options.OnPID(pid.PID)
			}
		case protocol.FrameExit:
			var exit protocol.ExitMessage
			if err := json.Unmarshal(frame.Payload, &exit); err != nil {
				return 0, err
			}
			return exit.Status, nil
		case protocol.FrameError:
			var message protocol.ErrorMessage
			_ = json.Unmarshal(frame.Payload, &message)
			return 0, errors.New(message.Message)
		}
	}
}

// SendSignal forwards a signal while an exec is running.
func (c *Client) SendSignal(signal int32) error {
	return c.writeFrame(protocol.Frame{Type: protocol.FrameSignal, Payload: mustJSON(protocol.SignalMessage{Signal: signal})})
}

// SendStdin forwards one stdin chunk while an exec is running.
func (c *Client) SendStdin(data []byte) error {
	return c.writeFrame(protocol.Frame{Type: protocol.FrameStdin, Payload: data})
}

// CloseStdin ends the exec stdin stream.
func (c *Client) CloseStdin() error {
	return c.writeFrame(protocol.Frame{Type: protocol.FrameStdinEnd})
}

func (c *Client) writeFrame(frame protocol.Frame) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.WriteFrame(frame)
}

func (c *Client) Close() {
	c.once.Do(func() {
		if c.raw != nil {
			_ = c.raw.Close()
		}
	})
}

func mustJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}
