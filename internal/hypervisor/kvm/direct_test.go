//go:build linux && amd64

package kvm

import (
	"encoding/binary"
	"testing"

	"rodent.software/paca/internal/hypervisor"
)

func TestDirectDeviceLayout(t *testing.T) {
	bases, irqs, diskBase, diskIRQ, err := directDeviceLayout(1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(bases) != 1 || bases[0] != 0xfeb01000 || irqs[0] != 6 {
		t.Fatalf("one share layout = %#x/%d", bases, irqs)
	}
	if diskBase != 0xfeb02000 || diskIRQ != 7 {
		t.Fatalf("disk layout = %#x/%d", diskBase, diskIRQ)
	}
	bases, irqs, diskBase, diskIRQ, err = directDeviceLayout(9, true)
	if err != nil {
		t.Fatal(err)
	}
	if bases[8] != 0xfeb09000 || irqs[8] != 14 || diskBase != 0xfeb0a000 || diskIRQ != 15 {
		t.Fatalf("nine-share layout last=%#x/%d disk=%#x/%d", bases[8], irqs[8], diskBase, diskIRQ)
	}
	if _, _, _, _, err := directDeviceLayout(10, true); err == nil {
		t.Fatal("10 shares plus a disk should exceed the ISA IRQ budget")
	}
}

func TestWriteMPTable(t *testing.T) {
	mem := make([]byte, 2<<20)
	if err := writeMPTable(mem, 4); err != nil {
		t.Fatal(err)
	}
	mpf := mem[mpFloatingAddr : mpFloatingAddr+16]
	if string(mpf[:4]) != "_MP_" {
		t.Fatalf("MP floating signature = %q", mpf[:4])
	}
	if mpf[8] != 1 || mpf[9] != 4 {
		t.Fatalf("MP floating length/spec = %d/%d", mpf[8], mpf[9])
	}
	var sum byte
	for _, b := range mpf {
		sum += b
	}
	if sum != 0 {
		t.Fatalf("MP floating checksum sum = %#x", sum)
	}
	cfgAddr := binary.LittleEndian.Uint32(mpf[4:8])
	cfg := mem[cfgAddr:]
	if string(cfg[:4]) != "PCMP" {
		t.Fatalf("MP config signature = %q", cfg[:4])
	}
	length := int(binary.LittleEndian.Uint16(cfg[4:6]))
	if length <= 44 || length > len(mem)-int(cfgAddr) {
		t.Fatalf("MP config length = %d", length)
	}
	table := cfg[:length]
	sum = 0
	for _, b := range table {
		sum += b
	}
	if sum != 0 {
		t.Fatalf("MP config checksum sum = %#x", sum)
	}
	if got := binary.LittleEndian.Uint32(table[36:40]); got != 0xfee00000 {
		t.Fatalf("local APIC = %#x", got)
	}
	seenCPU := 0
	for off := 44; off+8 <= len(table); {
		switch table[off] {
		case 0:
			seenCPU++
			if table[off+1] != byte(seenCPU-1) {
				t.Fatalf("CPU entry %d apicid = %d", seenCPU-1, table[off+1])
			}
			if seenCPU == 1 && table[off+3] != 3 {
				t.Fatalf("BSP flags = %d", table[off+3])
			}
			if seenCPU > 1 && table[off+3] != 1 {
				t.Fatalf("AP flags = %d", table[off+3])
			}
			off += 20
		case 1:
			off += 8
		case 2, 3, 4:
			off += 8
		default:
			t.Fatalf("unknown MP entry type %d", table[off])
		}
	}
	if seenCPU != 4 {
		t.Fatalf("processor entries = %d, want 4", seenCPU)
	}
}

func hypervisorSpecForTest(cpus int, memory uint64, shares []hypervisor.Share) hypervisor.Spec {
	return hypervisor.Spec{
		Directory:   "/tmp/paca-test",
		CPUCount:    cpus,
		MemoryBytes: memory,
		Shares:      shares,
		Linux:       &hypervisor.LinuxConfig{KernelPath: "/kernel", InitramfsPath: "/initramfs"},
	}
}

func TestDirectNewMachineLimits(t *testing.T) {
	_, err := NewMachine(hypervisorSpecForTest(256, 512<<20, nil))
	if err == nil {
		t.Fatal("256 vCPUs should fail the MP table limit")
	}
	if _, err = NewMachine(hypervisorSpecForTest(2, 5<<30, nil)); err != nil {
		t.Fatalf("5 GiB should be accepted by NewMachine: %v", err)
	}
	_, err = NewMachine(hypervisorSpecForTest(2, maxGuestMemory+1, nil))
	if err == nil {
		t.Fatal("memory above the direct-KVM limit should fail")
	}
}

func TestGuestMemoryLayout(t *testing.T) {
	layout, err := layoutGuestMemory(512 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if layout.lowEnd != 512<<20 || layout.highEnd != 0 || layout.mapEnd != 512<<20 {
		t.Fatalf("512 MiB layout = %+v", layout)
	}
	layout, err = layoutGuestMemory(5 << 30)
	if err != nil {
		t.Fatal(err)
	}
	if layout.lowEnd != 3<<30 || layout.highEnd != 6<<30 || layout.mapEnd != 6<<30 {
		t.Fatalf("5 GiB layout = %+v", layout)
	}
	if _, err := layoutGuestMemory(1 << 20); err == nil {
		t.Fatal("1 MiB should be too small")
	}
}
