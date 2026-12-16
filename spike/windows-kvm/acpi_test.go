//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestNativeFWCFGFiles(t *testing.T) {
	files := buildNativeFWCFGFiles(512<<20, false)
	for _, name := range []string{"etc/acpi/tables", "etc/table-loader", "etc/e820", "etc/boot-fail-wait"} {
		if _, ok := files[name]; !ok {
			t.Fatalf("missing fw_cfg file %q", name)
		}
	}
	tables := files["etc/acpi/tables"]
	for _, sig := range []string{"FACS", "DSDT", "FACP", "APIC", "MCFG", "XSDT"} {
		found := false
		for i := 0; i+4 <= len(tables); i++ {
			if string(tables[i:i+4]) == sig {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("native ACPI tables do not contain %s", sig)
		}
	}
	loader := files["etc/table-loader"]
	if len(loader) == 0 || len(loader)%128 != 0 {
		t.Fatalf("table-loader length %d is not a positive multiple of 128", len(loader))
	}
	var allocs, ptrs, cksums int
	for i := 0; i < len(loader); i += 128 {
		switch binary.LittleEndian.Uint32(loader[i:]) {
		case 1:
			allocs++
			if got := string(trimNUL(loader[i+4 : i+60])); got != "etc/acpi/tables" {
				t.Errorf("ALLOCATE file = %q", got)
			}
		case 2:
			ptrs++
		case 3:
			cksums++
		default:
			t.Fatalf("unknown loader command %d at entry %d", binary.LittleEndian.Uint32(loader[i:]), i/128)
		}
	}
	if allocs != 1 || ptrs != 7 || cksums != 5 {
		t.Fatalf("loader commands: allocs=%d ptrs=%d cksums=%d", allocs, ptrs, cksums)
	}
	e820 := files["etc/e820"]
	if len(e820) != 60 {
		t.Fatalf("e820 length = %d, want 60", len(e820))
	}
	if got := binary.LittleEndian.Uint64(e820[20:]); got != ecamBase {
		t.Errorf("e820 ECAM base = %#x, want %#x", got, ecamBase)
	}
	if got := binary.LittleEndian.Uint64(e820[28:]); got != 0x10000000 {
		t.Errorf("e820 ECAM length = %#x, want 256 MiB", got)
	}
	if got := binary.LittleEndian.Uint32(e820[36:]); got != 2 {
		t.Errorf("e820 ECAM type = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint64(e820[40:]); got != 0 {
		t.Errorf("e820 RAM base = %#x, want 0", got)
	}
	if got := binary.LittleEndian.Uint64(e820[48:]); got != 512<<20 {
		t.Errorf("e820 RAM length = %#x, want 512 MiB", got)
	}
	if got := binary.LittleEndian.Uint32(e820[56:]); got != 1 {
		t.Errorf("e820 RAM type = %d, want 1", got)
	}
}

func TestNativeACPILoaderSimulated(t *testing.T) {
	// Simulate the OVMF table-loader pass enough to verify that the
	// generated pointers and checksums resolve to valid tables.
	files := buildNativeFWCFGFiles(512<<20, false)
	tables := append([]byte(nil), files["etc/acpi/tables"]...)
	loader := files["etc/table-loader"]
	const base = uint64(0x1fb00000)
	for i := 0; i < len(loader); i += 128 {
		entry := loader[i:]
		switch binary.LittleEndian.Uint32(entry) {
		case 1: // allocate; nothing to mutate in the blob
		case 2:
			off := int(binary.LittleEndian.Uint32(entry[116:]))
			size := int(entry[120])
			switch size {
			case 4:
				binary.LittleEndian.PutUint32(tables[off:], binary.LittleEndian.Uint32(tables[off:])+uint32(base))
			case 8:
				binary.LittleEndian.PutUint64(tables[off:], binary.LittleEndian.Uint64(tables[off:])+base)
			default:
				t.Fatalf("unexpected pointer size %d", size)
			}
		case 3:
			result := int(binary.LittleEndian.Uint32(entry[60:]))
			start := int(binary.LittleEndian.Uint32(entry[64:]))
			length := int(binary.LittleEndian.Uint32(entry[68:]))
			var sum byte
			for _, b := range tables[start : start+length] {
				sum += b
			}
			tables[result] = byte(-int(sum))
		}
	}
	for _, sig := range []string{"DSDT", "FACP", "APIC", "MCFG", "XSDT"} {
		off := -1
		for i := 0; i+4 <= len(tables); i++ {
			if string(tables[i:i+4]) == sig {
				off = i
				break
			}
		}
		if off < 0 {
			t.Fatalf("missing table %s", sig)
		}
		length := int(binary.LittleEndian.Uint32(tables[off+4:]))
		if off+length > len(tables) {
			t.Fatalf("%s length %d exceeds blob", sig, length)
		}
		var sum byte
		for _, b := range tables[off : off+length] {
			sum += b
		}
		if sum != 0 {
			t.Errorf("%s checksum = %#x, want 0", sig, sum)
		}
	}
	fadtOff := -1
	for i := 0; i+4 <= len(tables); i++ {
		if string(tables[i:i+4]) == "FACP" {
			fadtOff = i
			break
		}
	}
	dsdt := uint64(binary.LittleEndian.Uint32(tables[fadtOff+40:]))
	if dsdt <= base || dsdt >= base+uint64(len(tables)) {
		t.Errorf("FADT DSDT pointer %#x is not inside the allocated blob at %#x", dsdt, base)
	}
	off := int(dsdt - base)
	if string(tables[off:off+4]) != "DSDT" {
		t.Errorf("FADT DSDT pointer does not point at DSDT")
	}
}

func TestDSDTContainsPCIRoot(t *testing.T) {
	files := buildNativeFWCFGFiles(512<<20, false)
	tables := files["etc/acpi/tables"]
	for _, needle := range [][]byte{[]byte("PCI0"), []byte("_HID"), []byte("_CRS"), {0x0c, 0x41, 0xd0, 0x0a, 0x08}} {
		if !bytes.Contains(tables, needle) {
			t.Errorf("native ACPI tables do not contain % x", needle)
		}
	}
	mcfg := tables
	off := bytes.Index(mcfg, []byte("MCFG"))
	if off < 0 {
		t.Fatal("missing MCFG")
	}
	if got := binary.LittleEndian.Uint64(mcfg[off+44:]); got != ecamBase {
		t.Errorf("MCFG base = %#x, want %#x", got, ecamBase)
	}
	if mcfg[off+54] != 0 || mcfg[off+55] != 0xff {
		t.Errorf("MCFG bus range = %d..%d, want 0..255", mcfg[off+54], mcfg[off+55])
	}
}

func trimNUL(b []byte) []byte {
	for i, c := range b {
		if c == 0 {
			return b[:i]
		}
	}
	return b
}

func TestDSDTContainsPRTAndS5(t *testing.T) {
	dsdt := buildDSDTBody(false)
	if !bytes.Contains(dsdt, []byte{0x08, '_', 'P', 'R', 'T', 0x12}) {
		t.Fatal("DSDT is missing Name(_PRT, Package(...))")
	}
	for _, entry := range []struct {
		dev uint64
		gsi uint64
	}{
		{4, 16}, {5, 17}, {6, 18},
	} {
		if !bytes.Contains(dsdt, amlInt(entry.dev<<16|0xffff)) {
			t.Errorf("_PRT is missing entry for device %d", entry.dev)
		}
		if !bytes.Contains(dsdt, append(amlInt(0), amlInt(entry.gsi)...)) {
			t.Errorf("_PRT is missing direct GSI %d for device %d", entry.gsi, entry.dev)
		}
	}
	if !bytes.Contains(dsdt, []byte{0x08, '_', 'S', '5', '_', 0x12}) {
		t.Fatal("DSDT is missing Name(_S5_, Package(...))")
	}
}

func TestNativeFWCFGFilesWithTPM(t *testing.T) {
	files := buildNativeFWCFGFiles(512<<20, true)
	tables := files["etc/acpi/tables"]
	off := bytes.Index(tables, []byte("TPM2"))
	if off < 0 {
		t.Fatal("missing TPM2 table")
	}
	if len(tables[off:]) < 76 {
		t.Fatal("TPM2 table truncated")
	}
	if got := binary.LittleEndian.Uint32(tables[off+4:]); got != 76 {
		t.Errorf("TPM2 length = %d, want 76", got)
	}
	if got := binary.LittleEndian.Uint32(tables[off+48:]); got != 6 {
		t.Errorf("TPM2 start method = %d, want 6 (memory mapped)", got)
	}
	if got := binary.LittleEndian.Uint64(tables[off+40:]); got != 0 {
		t.Errorf("TPM2 control address = %#x, want 0 for TIS", got)
	}
	if !bytes.Contains(tables, []byte("MSFT0101")) {
		t.Error("DSDT is missing MSFT0101 TPM device")
	}
	if !bytes.Contains(tables, []byte("TPM_")) {
		t.Error("DSDT is missing TPM_ device name")
	}
	// TPM MMIO window is reserved in E820.
	e820 := files["etc/e820"]
	if len(e820) != 80 {
		t.Fatalf("e820 length = %d, want 80", len(e820))
	}
	found := false
	for i := 0; i+20 <= len(e820); i += 20 {
		base := binary.LittleEndian.Uint64(e820[i:])
		length := binary.LittleEndian.Uint64(e820[i+8:])
		typ := binary.LittleEndian.Uint32(e820[i+16:])
		if base == tpmTISBase && length == tpmTISSize && typ == 2 {
			found = true
		}
	}
	if !found {
		t.Errorf("e820 is missing reserved TPM TIS window %#x/%#x", tpmTISBase, tpmTISSize)
	}
	loader := files["etc/table-loader"]
	var ptrs, cksums int
	for i := 0; i < len(loader); i += 128 {
		switch binary.LittleEndian.Uint32(loader[i:]) {
		case 2:
			ptrs++
		case 3:
			cksums++
		}
	}
	if ptrs != 8 || cksums != 6 {
		t.Fatalf("loader commands with TPM: ptrs=%d cksums=%d, want 8/6", ptrs, cksums)
	}
}
