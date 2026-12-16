//go:build linux && amd64

package main

import (
	"bytes"
	"reflect"
	"testing"
)

func TestVsockHeaderRoundTrip(t *testing.T) {
	want := vsockHeader{
		SrcCID:   vsockHostCID,
		DstCID:   7,
		SrcPort:  0x40000001,
		DstPort:  1024,
		Len:      123,
		Type:     vsockTypeStream,
		Op:       vsockOpRW,
		Flags:    0,
		BufAlloc: 256 * 1024,
		FwdCnt:   456,
	}
	raw := want.append(nil)
	if len(raw) != vsockHeaderSz {
		t.Fatalf("header size = %d, want %d", len(raw), vsockHeaderSz)
	}
	got, err := decodeVsockHeader(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("decoded %+v, want %+v", got, want)
	}
}

func TestSplitCommand(t *testing.T) {
	got := splitCommand(`/bin/sh -c 'echo hi > /scratch-test' "a b" c\ d`)
	want := []string{"/bin/sh", "-c", "echo hi > /scratch-test", "a b", "c d"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitCommand = %#v, want %#v", got, want)
	}
}

func TestPutUintLE(t *testing.T) {
	buf := []byte{0xaa, 0xbb, 0xcc, 0xdd}
	putUintLE(buf, 0x11223344)
	if !bytes.Equal(buf, []byte{0x44, 0x33, 0x22, 0x11}) {
		t.Fatalf("putUintLE = %x", buf)
	}
	if got := getUintLE(buf); got != 0x11223344 {
		t.Fatalf("getUintLE = %#x", got)
	}
}
