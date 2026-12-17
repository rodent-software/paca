//go:build linux && (amd64 || arm64)

package kvm

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestBuildArm64DTB(t *testing.T) {
	initrdStart := uint64(arm64RAMBase + 64<<20)
	initrdEnd := initrdStart + 4<<20
	dtb, err := buildArm64DTB(arm64DTBConfig{
		MemoryBase:    arm64RAMBase,
		MemoryBytes:   512 << 20,
		CPUs:          2,
		Cmdline:       "console=ttyAMA0 rdinit=/init",
		InitrdStart:   initrdStart,
		InitrdEnd:     initrdEnd,
		GICDistBase:   arm64GICDistBase,
		GICRedistBase: arm64GICRedistBase,
		UARTBase:      arm64UARTBase,
		Virtio: []arm64VirtioNode{
			{Base: arm64VirtioBase, IRQ: 5},
			{Base: arm64VirtioBase + 0x1000, IRQ: 6},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dtb) < fdtHeaderSize+fdtMemRsvMapSize || len(dtb)%4 != 0 {
		t.Fatalf("dtb size = %d", len(dtb))
	}
	if got := binary.BigEndian.Uint32(dtb[0:4]); got != fdtMagic {
		t.Fatalf("magic = %#x", got)
	}
	if got := binary.BigEndian.Uint32(dtb[4:8]); int(got) != len(dtb) {
		t.Fatalf("totalsize = %d, len = %d", got, len(dtb))
	}
	offStruct := binary.BigEndian.Uint32(dtb[8:12])
	offStrings := binary.BigEndian.Uint32(dtb[12:16])
	offRsv := binary.BigEndian.Uint32(dtb[16:20])
	if offRsv != fdtHeaderSize || offStruct != fdtHeaderSize+fdtMemRsvMapSize {
		t.Fatalf("offsets rsv=%d struct=%d", offRsv, offStruct)
	}
	if binary.BigEndian.Uint32(dtb[20:24]) != fdtVersion || binary.BigEndian.Uint32(dtb[24:28]) != fdtLastCompVersion {
		t.Fatal("unexpected FDT version")
	}
	if offStrings <= offStruct || offStrings >= uint32(len(dtb)) {
		t.Fatalf("strings offset = %d", offStrings)
	}
	for i := 0; i < 16; i++ {
		if dtb[offRsv+uint32(i)] != 0 {
			t.Fatal("reserve map terminator is not zero")
		}
	}
	// Walk the flattened tree and collect (path, prop) for the assertions below.
	props := map[string][]byte{}
	var stack []string
	p := int(offStruct)
	for p+4 <= len(dtb) {
		token := binary.BigEndian.Uint32(dtb[p:])
		p += 4
		switch token {
		case fdtBeginNode:
			end := bytes.IndexByte(dtb[p:], 0)
			if end < 0 {
				t.Fatal("unterminated node name")
			}
			name := string(dtb[p : p+end])
			p += end + 1
			p = (p + 3) &^ 3
			stack = append(stack, name)
		case fdtEndNode:
			if len(stack) == 0 {
				t.Fatal("end node underflow")
			}
			stack = stack[:len(stack)-1]
		case fdtProp:
			if p+8 > len(dtb) {
				t.Fatal("truncated property header")
			}
			n := int(binary.BigEndian.Uint32(dtb[p:]))
			nameOff := int(binary.BigEndian.Uint32(dtb[p+4:]))
			p += 8
			if p+n > len(dtb) || int(offStrings)+nameOff >= len(dtb) {
				t.Fatal("truncated property")
			}
			nameEnd := bytes.IndexByte(dtb[int(offStrings)+nameOff:], 0)
			if nameEnd < 0 {
				t.Fatal("unterminated property name")
			}
			name := string(dtb[int(offStrings)+nameOff : int(offStrings)+nameOff+nameEnd])
			path := "/" + joinPath(stack)
			props[path+"/"+name] = append([]byte(nil), dtb[p:p+n]...)
			p += (n + 3) &^ 3
		case fdtEnd:
			goto done
		default:
			t.Fatalf("unexpected FDT token %d at %d", token, p-4)
		}
	}
done:
	if len(stack) != 0 {
		t.Fatalf("unclosed nodes: %v", stack)
	}
	checkString := func(path, want string) {
		t.Helper()
		got, ok := props[path]
		if !ok {
			t.Fatalf("missing property %s", path)
		}
		if string(bytes.TrimSuffix(got, []byte{0})) != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	checkU32 := func(path string, want ...uint32) {
		t.Helper()
		got, ok := props[path]
		if !ok {
			t.Fatalf("missing property %s", path)
		}
		wantBytes := be32s(want...)
		if !bytes.Equal(got, wantBytes) {
			t.Fatalf("%s = %x, want %x", path, got, wantBytes)
		}
	}
	checkString("/chosen/bootargs", "console=ttyAMA0 rdinit=/init")
	checkString("/chosen/stdout-path", "/pl011@9000000")
	if got := props["/chosen/linux,initrd-start"]; !bytes.Equal(got, be64Cells(initrdStart)) {
		t.Fatalf("initrd-start = %x", got)
	}
	if got := props["/chosen/linux,initrd-end"]; !bytes.Equal(got, be64Cells(initrdEnd)) {
		t.Fatalf("initrd-end = %x", got)
	}
	checkU32("/memory@40000000/reg", 0, arm64RAMBase, 0, 512<<20)
	checkU32("/cpus/cpu@0/reg", 0)
	checkU32("/cpus/cpu@1/reg", 1)
	checkString("/cpus/cpu@1/enable-method", "psci")
	checkString("/psci/method", "hvc")
	checkU32("/intc@8000000/reg",
		0, arm64GICDistBase, 0, 0x10000,
		0, arm64GICRedistBase, 0, 2*fdtRedistSize,
	)
	checkU32("/intc@8000000/interrupts", 1, fdtGICMaintenancePPI, 4)
	checkU32("/timer/interrupts", 1, 13, 4, 1, 14, 4, 1, 11, 4, 1, 10, 4)
	checkU32("/pl011@9000000/reg", 0, arm64UARTBase, 0, 0x1000)
	checkU32("/pl011@9000000/interrupts", 0, 1, 4)
	checkU32("/pl011@9000000/clocks", fdtClockPhandle, fdtClockPhandle)
	checkU32("/virtio_mmio@a000000/interrupts", 0, 5, 1)
	checkU32("/virtio_mmio@a001000/reg", 0, arm64VirtioBase+0x1000, 0, 0x1000)
}

func TestArm64GICRedistRegionEncoding(t *testing.T) {
	got := arm64GICRedistRegion(2, 0x080a0000)
	want := uint64(2)<<52 | 0x080a0000
	if got != want {
		t.Fatalf("redist region = %#x, want %#x", got, want)
	}
	// Only the base bits [51:16] belong in the attribute; upper address bits
	// must not leak into the count field.
	got = arm64GICRedistRegion(1, 0x001f000000000000)
	if got>>52 != 1 {
		t.Fatalf("count field leaked from base: %#x", got)
	}
}

func TestArm64DTBHighCPUNodeNameUsesMPIDR(t *testing.T) {
	dtb, err := buildArm64DTB(arm64DTBConfig{
		MemoryBase:    arm64RAMBase,
		MemoryBytes:   512 << 20,
		CPUs:          17,
		GICDistBase:   arm64GICDistBase,
		GICRedistBase: arm64GICRedistBase,
		UARTBase:      arm64UARTBase,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(dtb, []byte("cpu@100\x00")) {
		t.Fatal("DTB is missing the cpu@100 node for vCPU 16")
	}
}

func joinPath(stack []string) string {
	var out []byte
	for _, part := range stack {
		if part == "" {
			continue
		}
		if len(out) > 0 {
			out = append(out, '/')
		}
		out = append(out, part...)
	}
	return string(out)
}
