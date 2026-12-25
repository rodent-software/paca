//go:build linux && amd64

package main

import (
	"encoding/binary"
	"fmt"
)

// Minimal Intel MP 1.4 table so Linux discovers SMP CPUs without ACPI. The
// floating-pointer structure and configuration table live in the top 64 KiB of
// conventional memory, which prepareBoot already marks reserved in E820.
const (
	mpFloatingAddr = 0xf0000
	mpConfigAddr   = 0xf0010
	mpTableLimit   = 0x100000
)

func writeMPTable(mem []byte, cpus int) error {
	if cpus < 1 || cpus > 255 {
		return fmt.Errorf("MP table supports 1-255 CPUs, got %d", cpus)
	}
	const (
		mpHeaderSize = 44
		mpCPUEntry   = 20
		mpIOAPICSize = 8
		mpIntSrcSize = 8
		mpLintSize   = 8
	)
	// One processor entry per CPU, one ISA bus, one IOAPIC, 16 ISA IRQ
	// routes, and ExtINT/NMI LINT entries per CPU.
	size := mpHeaderSize + cpus*mpCPUEntry + 8 + mpIOAPICSize +
		16*mpIntSrcSize + cpus*2*mpLintSize
	if uint64(mpConfigAddr+size) > mpTableLimit || mpFloatingAddr+16 > len(mem) {
		return fmt.Errorf("MP table does not fit in reserved BIOS memory")
	}
	table := mem[mpConfigAddr : mpConfigAddr+size]
	for i := range table {
		table[i] = 0
	}
	copy(table[0:4], "PCMP")
	binary.LittleEndian.PutUint16(table[4:6], uint16(len(table)))
	table[6] = 4 // MP spec 1.4
	copy(table[8:16], "PACA    ")
	copy(table[16:28], "PACA        ")
	binary.LittleEndian.PutUint32(table[28:32], 0)          // OEM table pointer
	binary.LittleEndian.PutUint16(table[32:34], 0)          // OEM table size
	binary.LittleEndian.PutUint16(table[34:36], 0)          // OEM entry count
	binary.LittleEndian.PutUint32(table[36:40], 0xfee00000) // local APIC
	binary.LittleEndian.PutUint32(table[40:44], 0)

	off := mpHeaderSize
	for i := 0; i < cpus; i++ {
		entry := table[off : off+mpCPUEntry]
		entry[0] = 0 // MP_PROCESSOR
		entry[1] = byte(i)
		entry[2] = 0x14 // local APIC version
		entry[3] = 1    // CPU_ENABLED
		if i == 0 {
			entry[3] |= 2 // CPU_BOOTPROCESSOR
		}
		off += mpCPUEntry
	}
	// Bus 0: ISA.
	bus := table[off : off+8]
	bus[0] = 1 // MP_BUS
	bus[1] = 0
	copy(bus[2:8], "ISA")
	off += 8
	// IOAPIC ID 0 at 0xfec00000.
	ioapic := table[off : off+mpIOAPICSize]
	ioapic[0] = 2 // MP_IOAPIC
	ioapic[1] = 0
	ioapic[2] = 0x11 // IOAPIC version
	ioapic[3] = 1    // MPC_APIC_USABLE
	binary.LittleEndian.PutUint32(ioapic[4:8], 0xfec00000)
	off += mpIOAPICSize
	// ISA IRQ 0-15 -> IOAPIC pin 0-15. Flags 0 is "conforms to bus": edge,
	// active-high for ISA. All irqchip device GSIs are in this range.
	for irq := 0; irq < 16; irq++ {
		src := table[off : off+mpIntSrcSize]
		src[0] = 3 // MP_INTSRC
		src[1] = 0 // mp_INT
		binary.LittleEndian.PutUint16(src[2:4], 0)
		src[4] = 0 // source bus 0 (ISA)
		src[5] = byte(irq)
		src[6] = 0 // destination IOAPIC ID
		src[7] = byte(irq)
		off += mpIntSrcSize
	}
	// Local interrupt sources: ExtINT on LINT0 and NMI on LINT1 for each CPU.
	for i := 0; i < cpus; i++ {
		extInt := table[off : off+mpLintSize]
		extInt[0] = 4 // MP_LINTSRC
		extInt[1] = 3 // mp_ExtINT
		extInt[4] = 0
		extInt[5] = 0
		extInt[6] = byte(i)
		extInt[7] = 0 // LINT0
		off += mpLintSize
		nmi := table[off : off+mpLintSize]
		nmi[0] = 4 // MP_LINTSRC
		nmi[1] = 1 // mp_NMI
		nmi[4] = 0
		nmi[5] = 0
		nmi[6] = byte(i)
		nmi[7] = 1 // LINT1
		off += mpLintSize
	}
	table[7] = mpChecksum(table)

	mpf := mem[mpFloatingAddr : mpFloatingAddr+16]
	for i := range mpf {
		mpf[i] = 0
	}
	copy(mpf[0:4], "_MP_")
	binary.LittleEndian.PutUint32(mpf[4:8], mpConfigAddr)
	mpf[8] = 1 // length in 16-byte paragraphs
	mpf[9] = 4 // MP spec version 1.4
	mpf[10] = mpChecksum(mpf)
	return nil
}

func mpChecksum(data []byte) byte {
	var sum byte
	for _, b := range data {
		sum += b
	}
	return -sum
}
