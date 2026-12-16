//go:build linux && amd64

package main

import (
	"encoding/binary"
)

// buildNativeFWCFGFiles constructs the tiny ACPI table set and fw_cfg
// linker/loader script that OVMF needs in order to install tables and boot an
// EFI payload. This is intentionally minimal; real ACPI topology (PCI root
// bridges, TPM, etc.) will replace it in the production direct VMM.
func buildNativeFWCFGFiles(memBytes uint64) map[string][]byte {
	files := make(map[string][]byte)
	align := func(v, a int) int { return (v + a - 1) &^ (a - 1) }

	facs := make([]byte, 64)
	copy(facs[0:], "FACS")
	putLE32(facs[4:], 64)
	facs[8] = 1 // version
	facs[12] = 0

	dsdtBody := []byte{0x10, 0x02, 0x5c} // Scope (\) {}
	dsdt := make([]byte, 36+len(dsdtBody))
	initACPIHeader(dsdt, "DSDT", 2)
	copy(dsdt[36:], dsdtBody)

	fadt := make([]byte, 244)
	initACPIHeader(fadt, "FACP", 3)
	// ACPI 1.0-era fields; pointers are patched by the loader.
	putLE32(fadt[36:], 0)       // FIRMWARE_CTRL -> FACS
	putLE32(fadt[40:], 0)       // DSDT -> DSDT
	fadt[45] = 0                // Preferred_PM_Profile
	putLE16(fadt[46:], 9)       // SCI_INT
	putLE32(fadt[56:], 0x600)   // PM1a_EVT_BLK
	putLE32(fadt[64:], 0x604)   // PM1a_CNT_BLK
	putLE32(fadt[76:], 0x608)   // PM_TMR_BLK
	putLE32(fadt[80:], 0x620)   // GPE0_BLK
	fadt[88] = 4                // PM1_EVT_LEN
	fadt[89] = 2                // PM1_CNT_LEN
	fadt[92] = 4                // PM_TMR_LEN
	fadt[96] = 0x20             // GPE0_BLK_LEN
	putLE16(fadt[102:], 0)      // P_LVL3_LAT
	putLE32(fadt[112:], 0x84a5) // Flags (WBINVD etc.; harmless)
	// Generic address for reset register at 0xcf9.
	fadt[116] = 1 // System I/O
	fadt[117] = 8 // bit width
	fadt[118] = 0
	fadt[119] = 1 // access size
	putLE64(fadt[120:], 0xcf9)
	fadt[128] = 0x0f

	madt := make([]byte, 44+8+12)
	initACPIHeader(madt, "APIC", 3)
	putLE32(madt[36:], 0xfee00000) // Local APIC address
	putLE32(madt[40:], 1)          // PC-AT compatibility
	// Processor Local APIC entry (offset 44, length 8).
	madt[44] = 0
	madt[45] = 8
	madt[46] = 0
	madt[47] = 0
	putLE32(madt[48:], 1)
	// I/O APIC entry (offset 52, length 12).
	madt[52] = 1
	madt[53] = 12
	madt[54] = 0
	madt[55] = 0
	putLE32(madt[56:], 0xfec00000)
	putLE32(madt[60:], 0)

	// Layout of the concatenated ACPI tables blob.
	facsOff := 0
	dsdtOff := align(facsOff+len(facs), 64)
	fadtOff := align(dsdtOff+len(dsdt), 64)
	madtOff := align(fadtOff+len(fadt), 64)
	xsdtOff := align(madtOff+len(madt), 64)
	xsdt := make([]byte, 36+4*8)
	initACPIHeader(xsdt, "XSDT", 1)
	putLE64(xsdt[36:], uint64(facsOff))
	putLE64(xsdt[44:], uint64(dsdtOff))
	putLE64(xsdt[52:], uint64(fadtOff))
	putLE64(xsdt[60:], uint64(madtOff))

	total := xsdtOff + len(xsdt)
	tables := make([]byte, total)
	copy(tables[facsOff:], facs)
	copy(tables[dsdtOff:], dsdt)
	copy(tables[fadtOff:], fadt)
	copy(tables[madtOff:], madt)
	copy(tables[xsdtOff:], xsdt)
	// Relative pointers initially contain offsets within the blob.
	putLE32(tables[fadtOff+36:], uint32(facsOff))
	putLE32(tables[fadtOff+40:], uint32(dsdtOff))

	const tablesName = "etc/acpi/tables"
	var loader []byte
	addLoader := func(entry []byte) { loader = append(loader, entry...) }
	alloc := make([]byte, 128)
	putLE32(alloc[0:], 1) // ALLOCATE
	copy(alloc[4:], tablesName)
	putLE32(alloc[60:], 64)
	alloc[64] = 1 // zone HIGH
	addLoader(alloc)
	addPtr := func(dest, src string, off uint32, size uint8) {
		e := make([]byte, 128)
		putLE32(e[0:], 2) // ADD_POINTER
		copy(e[4:], dest)
		copy(e[60:], src)
		putLE32(e[116:], off)
		e[120] = size
		addLoader(e)
	}
	addChecksum := func(file string, result, start, length uint32) {
		e := make([]byte, 128)
		putLE32(e[0:], 3) // ADD_CHECKSUM
		copy(e[4:], file)
		putLE32(e[60:], result)
		putLE32(e[64:], start)
		putLE32(e[68:], length)
		addLoader(e)
	}
	addPtr(tablesName, tablesName, uint32(fadtOff+36), 4)
	addPtr(tablesName, tablesName, uint32(fadtOff+40), 4)
	addChecksum(tablesName, uint32(fadtOff+9), uint32(fadtOff), uint32(len(fadt)))
	for i := 0; i < 4; i++ {
		addPtr(tablesName, tablesName, uint32(xsdtOff+36+i*8), 8)
	}
	addChecksum(tablesName, uint32(xsdtOff+9), uint32(xsdtOff), uint32(len(xsdt)))
	addChecksum(tablesName, uint32(dsdtOff+9), uint32(dsdtOff), uint32(len(dsdt)))
	addChecksum(tablesName, uint32(madtOff+9), uint32(madtOff), uint32(len(madt)))

	files[tablesName] = tables
	files["etc/table-loader"] = loader
	// QEMU's fw_cfg E820 map format: EFI_E820_ENTRY64 (base, length, type).
	var e820 []byte
	appendE820 := func(base, length uint64, typ uint32) {
		b := make([]byte, 20)
		putLE64(b[0:], base)
		putLE64(b[8:], length)
		putLE32(b[16:], typ)
		e820 = append(e820, b...)
	}
	appendE820(0xfeffc000, 0x4000, 2)
	appendE820(0, memBytes, 1)
	files["etc/e820"] = e820
	files["etc/boot-fail-wait"] = make([]byte, 4)
	return files
}

func initACPIHeader(table []byte, sig string, rev byte) {
	copy(table[0:], sig)
	putLE32(table[4:], uint32(len(table)))
	table[8] = rev
	table[9] = 0 // checksum filled by loader or later
	copy(table[10:], "PACA  ")
	copy(table[16:], "PACA    ")
	putLE32(table[24:], 1)
	copy(table[28:], "PACA")
	putLE32(table[32:], 1)
}

func putLE16(b []byte, v uint16) { binary.LittleEndian.PutUint16(b, v) }
func putLE32(b []byte, v uint32) { binary.LittleEndian.PutUint32(b, v) }
func putLE64(b []byte, v uint64) { binary.LittleEndian.PutUint64(b, v) }
