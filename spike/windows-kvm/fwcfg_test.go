//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestFWCFGDirectoryAndItems(t *testing.T) {
	fw, err := newFWCFG(config{memMB: 512, cpus: 1, cmdline: "test-cmdline"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fw.selectItem(fwcfgKeyID)
	if got := fw.readByte(); got != 1 {
		t.Fatalf("ID low byte = %d, want 1 (no DMA bit)", got)
	}
	fw.selectItem(fwcfgKeyNumCPUs)
	if got := binary.LittleEndian.Uint16([]byte{fw.readByte(), fw.readByte()}); got != 1 {
		t.Fatalf("nb_cpus = %d, want 1", got)
	}
	fw.selectItem(fwcfgKeyFileDir)
	var countBuf [4]byte
	for i := range countBuf {
		countBuf[i] = fw.readByte()
	}
	count := binary.BigEndian.Uint32(countBuf[:])
	if count == 0 {
		t.Fatal("fw_cfg file directory is empty")
	}
	found := false
	for i := uint32(0); i < count; i++ {
		var ent [64]byte
		for j := range ent {
			ent[j] = fw.readByte()
		}
		size := binary.BigEndian.Uint32(ent[0:4])
		sel := binary.BigEndian.Uint16(ent[4:6])
		_ = size
		name := ent[8:]
		if idx := bytes.IndexByte(name, 0); idx >= 0 {
			name = name[:idx]
		}
		if string(name) == "etc/boot/kernel" && sel != 0 {
			// No kernel was configured, so this entry should not exist.
			t.Fatal("unexpected kernel file without -kernel")
		}
		if string(name) == "etc/table-loader" {
			found = true
			if sel < fwcfgKeyFileFirst {
				t.Errorf("table-loader select key %#x is below file key range", sel)
			}
		}
	}
	if !found {
		t.Fatal("etc/table-loader missing from fw_cfg directory")
	}
}
