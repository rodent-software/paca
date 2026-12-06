// Package guest speaks Paca's host-side guest agent protocol.
package guest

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

// Client is one guest agent connection. One connection can run one command.
type Client struct {
	raw    net.Conn
	conn   *protocol.Conn
	hello  protocol.Hello
	closed sync.Once
}

// Connect performs the hello handshake on conn.
func Connect(conn net.Conn, timeout time.Duration) (*Client, error) {
	if timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}
	c := protocol.NewConn(conn)
	frame, err := c.ReadFrame()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("agent handshake: %w", err)
	}
	if frame.Type != protocol.FrameHello {
		conn.Close()
		return nil, fmt.Errorf("agent sent %s before hello", frame.Type)
	}
	var hello protocol.Hello
	if err := json.Unmarshal(frame.Payload, &hello); err != nil {
		conn.Close()
		return nil, fmt.Errorf("agent hello: %w", err)
	}
	if hello.ProtocolVersion != protocol.Version {
		conn.Close()
		return nil, fmt.Errorf("agent speaks protocol %d, host speaks %d",
			hello.ProtocolVersion, protocol.Version)
	}
	_ = conn.SetDeadline(time.Time{})
	return &Client{raw: conn, conn: c, hello: hello}, nil
}

// Hello is the agent's handshake.
func (c *Client) Hello() protocol.Hello { return c.hello }

// Dial asks the agent to connect to a loopback TCP port. On success the
// returned connection is the raw agent stream; the caller owns and closes it.
func (c *Client) Dial(port uint16) (net.Conn, error) {
	if port == 0 {
		return nil, errors.New("dial port must be between 1 and 65535")
	}
	if err := c.conn.WriteJSON(protocol.FrameDial, protocol.DialRequest{Port: port}); err != nil {
		return nil, fmt.Errorf("send dial: %w", err)
	}
	frame, err := c.conn.ReadFrame()
	if err != nil {
		return nil, err
	}
	switch frame.Type {
	case protocol.FrameDialOK:
		raw := c.raw
		c.raw = nil
		return raw, nil
	case protocol.FrameError:
		var message protocol.ErrorMessage
		_ = json.Unmarshal(frame.Payload, &message)
		return nil, errors.New(message.Message)
	default:
		return nil, fmt.Errorf("unexpected agent frame %s to dial", frame.Type)
	}
}

// ExecOptions controls one exec.
type ExecOptions struct {
	StdinOpen  bool
	Timeout    time.Duration
	OnExecSent func()
	OnPID      func(int32)
	OnStdout   func([]byte)
	OnStderr   func([]byte)
}

// Exec runs one command and returns its exit status.
func (c *Client) Exec(request protocol.ExecRequest, options ExecOptions) (int32, error) {
	if len(request.Command) == 0 {
		return 0, errors.New("empty command")
	}
	if options.StdinOpen {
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
			var message protocol.PIDMessage
			if err := json.Unmarshal(frame.Payload, &message); err == nil && options.OnPID != nil {
				options.OnPID(message.PID)
			}
		case protocol.FrameExit:
			var message protocol.ExitMessage
			if err := json.Unmarshal(frame.Payload, &message); err != nil {
				return 0, err
			}
			return message.Status, nil
		case protocol.FrameError:
			var message protocol.ErrorMessage
			_ = json.Unmarshal(frame.Payload, &message)
			return 0, errors.New(message.Message)
		default:
			return 0, fmt.Errorf("unexpected agent frame %s", frame.Type)
		}
	}
}

// SendStdin writes one stdin chunk.
func (c *Client) SendStdin(data []byte) error {
	return c.conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdin, Payload: data})
}

// CloseStdin ends the stdin stream.
func (c *Client) CloseStdin() error {
	return c.conn.WriteFrame(protocol.Frame{Type: protocol.FrameStdinEnd})
}

// SendSignal forwards a POSIX-style signal number to the guest process.
func (c *Client) SendSignal(signal int32) error {
	return c.conn.WriteJSON(protocol.FrameSignal, protocol.SignalMessage{Signal: signal})
}

// Close closes the agent connection.
func (c *Client) Close() {
	c.closed.Do(func() {
		if c.raw != nil {
			_ = c.raw.Close()
		}
	})
}

// CopyStdin copies reader into stdin frames until EOF.
func (c *Client) CopyStdin(reader io.Reader) error {
	buffer := make([]byte, 64<<10)
	for {
		n, err := reader.Read(buffer)
		if n > 0 {
			if writeErr := c.SendStdin(buffer[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF {
			return c.CloseStdin()
		}
		if err != nil {
			return err
		}
	}
}
