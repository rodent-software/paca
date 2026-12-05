package protocol

import (
	"bytes"
	"encoding/json"
	"testing"
)

// These bytes are the shape emitted by the Swift FrameSocket and
// JSONEncoder(outputFormatting: .sortedKeys). They are intentionally kept as
// literals so a change to either encoder is visible as a protocol change.
const swiftHelloPayload = `{"pid":42,"protocolVersion":1,"service":"paca-agent","uid":0}`

func swiftFrame(frameType byte, payload string) []byte {
	length := len(payload) + 1
	return append([]byte{byte(length >> 24), byte(length >> 16), byte(length >> 8), byte(length), frameType}, payload...)
}

func TestSwiftHelloGolden(t *testing.T) {
	raw := swiftFrame(1, swiftHelloPayload)
	conn := NewConn(&bufferRWC{Buffer: bytes.NewBuffer(raw)})
	frame, err := conn.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Type != FrameHello {
		t.Fatalf("type = %s", frame.Type)
	}
	var hello Hello
	if err := json.Unmarshal(frame.Payload, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.ProtocolVersion != 1 || hello.Service != "paca-agent" || hello.PID != 42 || hello.UID != 0 {
		t.Fatalf("hello = %+v", hello)
	}
}

func TestSwiftFrameEncodingGolden(t *testing.T) {
	var buffer bytes.Buffer
	conn := NewConn(&bufferRWC{Buffer: &buffer})
	if err := conn.WriteFrame(Frame{Type: FrameStdout, Payload: []byte("hi")}); err != nil {
		t.Fatal(err)
	}
	want := swiftFrame(3, "hi")
	if !bytes.Equal(buffer.Bytes(), want) {
		t.Fatalf("frame = %x, want %x", buffer.Bytes(), want)
	}
}

type bufferRWC struct {
	*bytes.Buffer
}

func (b *bufferRWC) Close() error { return nil }
