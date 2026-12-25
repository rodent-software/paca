package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"reflect"
	"testing"
)

func TestFrameTypeStrings(t *testing.T) {
	cases := map[FrameType]string{
		FrameHello: "hello", FrameExec: "exec", FrameStdout: "stdout",
		FrameStderr: "stderr", FrameExit: "exit", FrameError: "error",
		FramePing: "ping", FramePong: "pong", FrameStop: "stop",
		FrameStatus: "status", FrameSignal: "signal", FrameStdin: "stdin",
		FrameStdinEnd: "stdinEnd", FrameNetwork: "network", FramePID: "pid",
		FrameStarted: "started", FrameStart: "start", FrameDial: "dial",
		FrameDialOK: "dialOK", FrameSnapshot: "snapshot",
		FrameType(250): "frame(250)",
	}
	for typ, want := range cases {
		if got := typ.String(); got != want {
			t.Errorf("FrameType(%d).String() = %q, want %q", typ, got, want)
		}
	}
}

func TestFrameRejectsInvalidLengthAndTruncation(t *testing.T) {
	for name, raw := range map[string][]byte{
		"zero length": {0, 0, 0, 0},
		"too large": func() []byte {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], MaxFrameBytes+1)
			return append(b[:], byte(FrameHello))
		}(),
		"short header": {0, 1},
		"short body":   {0, 0, 0, 3, byte(FrameHello), 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewConn(&bufferRWC{Buffer: bytes.NewBuffer(raw)}).ReadFrame()
			if err == nil {
				t.Fatal("invalid frame was accepted")
			}
		})
	}
}

func TestFrameJSONErrorsAndClose(t *testing.T) {
	var buffer bytes.Buffer
	conn := NewConn(&bufferRWC{Buffer: &buffer})
	if err := conn.WriteJSON(FrameExec, make(chan int)); err == nil {
		t.Fatal("unencodable JSON was accepted")
	}
	if err := conn.WriteFrame(Frame{Type: FrameHello, Payload: []byte("not json")}); err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if _, err := NewConn(&bufferRWC{Buffer: bytes.NewBuffer(buffer.Bytes())}).ReadJSON(&value); err == nil {
		t.Fatal("invalid JSON payload was accepted")
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
}

type shortWriter struct{}

func (shortWriter) Read([]byte) (int, error)  { return 0, io.EOF }
func (shortWriter) Write([]byte) (int, error) { return 0, nil }
func (shortWriter) Close() error              { return nil }

func TestWriteFrameShortWriteIsAnError(t *testing.T) {
	err := NewConn(shortWriter{}).WriteFrame(Frame{Type: FrameHello})
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("WriteFrame error = %v, want io.ErrShortWrite", err)
	}
	if got := reflect.TypeOf(FrameHello).String(); got != "protocol.FrameType" {
		t.Fatalf("unexpected type reflection %s", got)
	}
}
