// Package agent implements Paca's guest-side agent protocol.
//
// The server is shared by all guest operating systems. Platform files provide
// the process adapter and the guest transport.
package agent

import (
	"io"

	"rodent.software/paca/internal/protocol"
)

// Adapter supplies the guest operating system's process semantics.
type Adapter interface {
	Hello() protocol.Hello
	Start(protocol.ExecRequest) (Process, error)
}

// Process is one guest process started by an adapter.
type Process interface {
	PID() int32
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	// Stdin is nil unless the request asked for a stdin channel.
	Stdin() io.WriteCloser
	// Signal delivers a POSIX-style signal number to the process tree. The
	// Windows adapter maps the numbers it can.
	Signal(signal int32) error
	// Wait reaps the process and returns a shell-style exit status.
	Wait() int32
	// Close releases pipes after the process has exited.
	Close() error
}
