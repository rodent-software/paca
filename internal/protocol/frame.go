// Package protocol implements the Paca host/guest frame protocol.
package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

const (
	Version       = 1
	DefaultPort   = 8080
	MaxFrameBytes = 16 << 20
)

// FrameType is the one-byte frame discriminator.
type FrameType uint8

const (
	FrameHello    FrameType = 1
	FrameExec     FrameType = 2
	FrameStdout   FrameType = 3
	FrameStderr   FrameType = 4
	FrameExit     FrameType = 5
	FrameError    FrameType = 6
	FramePing     FrameType = 7
	FramePong     FrameType = 8
	FrameStop     FrameType = 9
	FrameStatus   FrameType = 10
	FrameSignal   FrameType = 11
	FrameStdin    FrameType = 12
	FrameStdinEnd FrameType = 13
	FrameNetwork  FrameType = 14
	FramePID      FrameType = 15
	FrameStarted  FrameType = 16
	FrameStart    FrameType = 17
	FrameDial     FrameType = 18
	FrameDialOK   FrameType = 19
	FrameSnapshot FrameType = 20
)

func (t FrameType) String() string {
	switch t {
	case FrameHello:
		return "hello"
	case FrameExec:
		return "exec"
	case FrameStdout:
		return "stdout"
	case FrameStderr:
		return "stderr"
	case FrameExit:
		return "exit"
	case FrameError:
		return "error"
	case FramePing:
		return "ping"
	case FramePong:
		return "pong"
	case FrameStop:
		return "stop"
	case FrameStatus:
		return "status"
	case FrameSignal:
		return "signal"
	case FrameStdin:
		return "stdin"
	case FrameStdinEnd:
		return "stdinEnd"
	case FrameNetwork:
		return "network"
	case FramePID:
		return "pid"
	case FrameStarted:
		return "started"
	case FrameStart:
		return "start"
	case FrameDial:
		return "dial"
	case FrameDialOK:
		return "dialOK"
	case FrameSnapshot:
		return "snapshot"
	default:
		return fmt.Sprintf("frame(%d)", uint8(t))
	}
}

// Frame is one length-prefixed message.
type Frame struct {
	Type    FrameType
	Payload []byte
}

// Conn reads and writes frames over a stream. Reads must be single-threaded;
// writes are serialized.
type Conn struct {
	rwc io.ReadWriteCloser
	mu  sync.Mutex
}

func NewConn(rwc io.ReadWriteCloser) *Conn { return &Conn{rwc: rwc} }

func (c *Conn) Close() error { return c.rwc.Close() }

func (c *Conn) ReadFrame() (Frame, error) {
	var header [4]byte
	if _, err := io.ReadFull(c.rwc, header[:]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length < 1 {
		return Frame{}, errors.New("invalid frame length 0")
	}
	if length > MaxFrameBytes {
		return Frame{}, fmt.Errorf("frame too large: %d bytes", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(c.rwc, body); err != nil {
		return Frame{}, err
	}
	return Frame{Type: FrameType(body[0]), Payload: body[1:]}, nil
}

func (c *Conn) WriteFrame(frame Frame) error {
	if len(frame.Payload)+1 > MaxFrameBytes {
		return fmt.Errorf("frame too large: %d bytes", len(frame.Payload)+1)
	}
	packet := make([]byte, 5+len(frame.Payload))
	binary.BigEndian.PutUint32(packet, uint32(len(frame.Payload)+1))
	packet[4] = byte(frame.Type)
	copy(packet[5:], frame.Payload)
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(packet) > 0 {
		n, err := c.rwc.Write(packet)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		packet = packet[n:]
	}
	return nil
}

func (c *Conn) WriteJSON(t FrameType, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.WriteFrame(Frame{Type: t, Payload: payload})
}

func (c *Conn) ReadJSON(value any) (FrameType, error) {
	frame, err := c.ReadFrame()
	if err != nil {
		return 0, err
	}
	if err := json.Unmarshal(frame.Payload, value); err != nil {
		return frame.Type, err
	}
	return frame.Type, nil
}
