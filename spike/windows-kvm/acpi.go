//go:build linux && amd64

package main

import (
	"encoding/binary"
)

const ecamBase = uint64(0xe0000000)

// buildNativeFWCFGFiles constructs the ACPI table set and fw_cfg
// linker/loader script that OVMF needs in order to install tables and boot an
// EFI payload. The set is deliberately small but includes the PCI root bridge
// and MCFG entry needed for Linux and Windows to enumerate PCI devices.
func buildNativeFWCFGFiles(memBytes uint64, tpmEnabled bool) map[string][]byte {
	files := make(map[string][]byte)
	align := func(v, a int) int { return (v + a - 1) &^ (a - 1) }

	facs := make([]byte, 64)
	copy(facs[0:], "FACS")
	putLE32(facs[4:], 64)
	facs[8] = 1 // version
	facs[12] = 0

	dsdtBody := buildDSDTBody(tpmEnabled)
	dsdt := make([]byte, 36+len(dsdtBody))
	initACPIHeader(dsdt, "DSDT", 2)
	copy(dsdt[36:], dsdtBody)

	fadt := make([]byte, 244)
	initACPIHeader(fadt, "FACP", 3)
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
	fadt[90] = 0                // PM2_CNT_LEN
	fadt[91] = 4                // PM_TMR_LEN
	fadt[92] = 0x20             // GPE0_BLK_LEN
	fadt[93] = 0                // GPE1_BLK_LEN
	putLE16(fadt[96:], 0)       // P_LVL2_LAT
	putLE16(fadt[98:], 0)       // P_LVL3_LAT
	fadt[108] = 0x32            // CENTURY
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

	mcfg := make([]byte, 60)
	initACPIHeader(mcfg, "MCFG", 1)
	// Allocation entry starts at offset 44: base(8), segment(2), start(1),
	// end(1), reserved(4).
	putLE64(mcfg[44:], ecamBase)
	putLE16(mcfg[52:], 0)
	mcfg[54] = 0
	mcfg[55] = 0xff
	putLE32(mcfg[56:], 0)

	// Layout of the concatenated ACPI tables blob.
	facsOff := 0
	dsdtOff := align(facsOff+len(facs), 64)
	fadtOff := align(dsdtOff+len(dsdt), 64)
	madtOff := align(fadtOff+len(fadt), 64)
	mcfgOff := align(madtOff+len(madt), 64)
	var tpm2 []byte
	tpm2Off := 0
	if tpmEnabled {
		tpm2 = make([]byte, 76)
		initACPIHeader(tpm2, "TPM2", 4)
		putLE16(tpm2[36:], 0) // platform class: client
		putLE16(tpm2[38:], 0)
		putLE64(tpm2[40:], 0) // TIS MMIO uses control address 0
		putLE32(tpm2[48:], 6) // ACPI_TPM2_MEMORY_MAPPED
		tpm2Off = align(mcfgOff+len(mcfg), 64)
	}
	xsdtEntries := 5
	if tpmEnabled {
		xsdtEntries++
	}
	xsdtBase := mcfgOff + len(mcfg)
	if tpmEnabled {
		xsdtBase = tpm2Off + len(tpm2)
	}
	xsdtOff := align(xsdtBase, 64)
	xsdt := make([]byte, 36+xsdtEntries*8)
	initACPIHeader(xsdt, "XSDT", 1)
	putLE64(xsdt[36:], uint64(facsOff))
	putLE64(xsdt[44:], uint64(dsdtOff))
	putLE64(xsdt[52:], uint64(fadtOff))
	putLE64(xsdt[60:], uint64(madtOff))
	putLE64(xsdt[68:], uint64(mcfgOff))
	if tpmEnabled {
		putLE64(xsdt[76:], uint64(tpm2Off))
	}

	total := xsdtOff + len(xsdt)
	tables := make([]byte, total)
	copy(tables[facsOff:], facs)
	copy(tables[dsdtOff:], dsdt)
	copy(tables[fadtOff:], fadt)
	copy(tables[madtOff:], madt)
	copy(tables[mcfgOff:], mcfg)
	if tpmEnabled {
		copy(tables[tpm2Off:], tpm2)
	}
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
	for i := 0; i < xsdtEntries; i++ {
		addPtr(tablesName, tablesName, uint32(xsdtOff+36+i*8), 8)
	}
	addChecksum(tablesName, uint32(xsdtOff+9), uint32(xsdtOff), uint32(len(xsdt)))
	addChecksum(tablesName, uint32(dsdtOff+9), uint32(dsdtOff), uint32(len(dsdt)))
	addChecksum(tablesName, uint32(madtOff+9), uint32(madtOff), uint32(len(madt)))
	addChecksum(tablesName, uint32(mcfgOff+9), uint32(mcfgOff), uint32(len(mcfg)))
	if tpmEnabled {
		addChecksum(tablesName, uint32(tpm2Off+9), uint32(tpm2Off), uint32(len(tpm2)))
	}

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
	appendE820(ecamBase, 0x10000000, 2)
	if tpmEnabled {
		appendE820(tpmTISBase, tpmTISSize, 2)
	}
	appendE820(0, memBytes, 1)
	files["etc/e820"] = e820
	files["etc/boot-fail-wait"] = make([]byte, 4)
	return files
}

// buildDSDTBody emits a minimal DSDT with an ACPI PCI root bridge (PCI0) and
// its resource windows. The AML is built by hand because Paca has no ASL
// compiler dependency.
func buildDSDTBody(tpmEnabled bool) []byte {
	crs := pciRootCRS()
	var pci0 []byte
	pci0 = append(pci0, amlNameEisaID("_HID", 0x080AD041)...) // PNP0A08
	pci0 = append(pci0, amlNameEisaID("_CID", 0x030AD041)...) // PNP0A03
	pci0 = append(pci0, amlNameZero("_UID")...)
	pci0 = append(pci0, amlNameBuffer("_CRS", crs)...)
	// _PRT: slot 4/5/6 INTA -> direct GSIs 16/17/18. This matches the
	// legacy INTx routing of the spike's virtio PCI devices and lets the
	// guest resolve interrupt routing when MSI-X is not enabled.
	var prtEntries [][]byte
	for dev := uint64(4); dev <= 6; dev++ {
		prtEntries = append(prtEntries, amlPackage(
			amlInt(dev<<16|0xffff),
			amlInt(0), // INTA
			amlInt(0), // direct GSI source
			amlInt(16+(dev-4)),
		))
	}
	pci0 = append(pci0, amlNamePackage("_PRT", prtEntries...)...)
	device := amlOpPkg([]byte{0x5b, 0x82}, append(amlName("PCI0"), pci0...))
	sbBody := append([]byte(nil), device...)
	if tpmEnabled {
		sbBody = append(sbBody, tpmDSDTDevice()...)
	}
	root := amlOpPkg([]byte{0x10}, append(amlName("_SB_"), sbBody...))
	// ACPI S5 sleep state: SLP_TYPa = SLP_TYPb = 0.
	root = append(root, amlNamePackage("_S5_", amlInt(0), amlInt(0))...)
	return root
}

// pciRootCRS returns an ACPI resource template for the Q35 PCI root bridge.
// Windows and Linux assign device BARs inside these windows.
func pciRootCRS() []byte {
	var b []byte
	// WordBusNumber: bus 0..255, length 256.
	b = append(b, 0x88, 0x0d, 0x00)
	b = append(b, 0x02, 0x0c, 0x00) // bus number, general flags, type flags
	b = append(b, 0x00, 0x00)       // granularity
	b = append(b, 0x00, 0x00)       // min
	b = append(b, 0xff, 0x00)       // max 0xff
	b = append(b, 0x00, 0x00)       // translation
	b = append(b, 0x00, 0x01)       // length 0x100
	// Small I/O descriptor for the PCI config mechanism ports 0xcf8..0xcf8.
	b = append(b, 0x47, 0x01, 0xf8, 0x0c, 0xf8, 0x0c, 0x01, 0x08)
	// Word I/O windows 0..0xcf7 and 0xd00..0xffff.
	b = appendWordIO(b, 0x0000, 0x0cf7, 0x0cf8)
	b = appendWordIO(b, 0x0d00, 0xffff, 0xf300)
	// DWordMemory: PCI MMIO window 0x80000000..0xdfffffff (length 0x60000000).
	b = appendDWordMemory(b, 0x80000000, 0xdfffffff, 0x60000000, 0x01)
	// QWordMemory: prefetchable 64-bit window 0x100000000..0x8ffffffff.
	b = appendQWordMemory(b, 0x100000000, 0x8ffffffff, 0x800000000)
	// EndTag with zero checksum.
	b = append(b, 0x79, 0x00)
	return b
}

func tpmDSDTDevice() []byte {
	// Memory32Fixed descriptor: read/write, base 0x90000000, length 0x5000.
	base, size := tpmTISBase, tpmTISSize
	crs := []byte{
		0x86, 0x09, 0x01,
		byte(base), byte(base >> 8), byte(base >> 16), byte(base >> 24),
		byte(size), byte(size >> 8), byte(size >> 16), byte(size >> 24),
		0x79, 0x00,
	}
	var body []byte
	body = append(body, amlNameString("_HID", "MSFT0101")...)
	body = append(body, amlNameInt("_STA", 0x0f)...)
	body = append(body, amlNameInt("_UID", 1)...)
	body = append(body, amlNameBuffer("_CRS", crs)...)
	return amlOpPkg([]byte{0x5b, 0x82}, append(amlName("TPM_"), body...))
}

func amlNameString(name, value string) []byte {
	out := []byte{0x08}
	out = append(out, amlName(name)...)
	out = append(out, 0x0d) // StringPrefix
	out = append(out, []byte(value)...)
	out = append(out, 0)
	return out
}

func amlNameInt(name string, value uint64) []byte {
	out := []byte{0x08}
	out = append(out, amlName(name)...)
	out = append(out, amlInt(value)...)
	return out
}

func appendWordIO(b []byte, min, max, length uint16) []byte {
	b = append(b, 0x88, 0x0d, 0x00)
	b = append(b, 0x01, 0x0c, 0x03) // I/O, general flags, type flags
	b = append(b, 0x00, 0x00)
	b = append(b, byte(min), byte(min>>8))
	b = append(b, byte(max), byte(max>>8))
	b = append(b, 0x00, 0x00)
	b = append(b, byte(length), byte(length>>8))
	return b
}

func appendDWordMemory(b []byte, min, max, length uint32, flags byte) []byte {
	b = append(b, 0x87, 0x17, 0x00)
	b = append(b, 0x00, 0x0c, flags) // memory, general flags, type flags
	b = append(b, 0x00, 0x00, 0x00, 0x00)
	b = append(b, byte(min), byte(min>>8), byte(min>>16), byte(min>>24))
	b = append(b, byte(max), byte(max>>8), byte(max>>16), byte(max>>24))
	b = append(b, 0x00, 0x00, 0x00, 0x00)
	b = append(b, byte(length), byte(length>>8), byte(length>>16), byte(length>>24))
	return b
}

func appendQWordMemory(b []byte, min, max, length uint64) []byte {
	b = append(b, 0x8a, 0x2b, 0x00)
	b = append(b, 0x00, 0x0c, 0x01) // memory, general flags, type flags
	b = append(b, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
	for _, v := range []uint64{min, max, 0, length} {
		b = append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24),
			byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56))
	}
	return b
}

// AML encoding helpers for the small DSDT above. Only 4-character names are
// needed here (for example "_SB_", "PCI0" and "_CRS").
func amlName(name string) []byte {
	if len(name) != 4 {
		panic("AML name must be 4 characters: " + name)
	}
	return []byte(name)
}

func amlPkgLen(payloadLen int) []byte {
	// PkgLength includes its own encoding bytes.
	switch {
	case payloadLen+1 <= 0x3f:
		return []byte{byte(payloadLen + 1)}
	case payloadLen+2 <= 0xfff:
		v := payloadLen + 2
		return []byte{0x40 | byte(v&0x0f), byte((v >> 4) & 0xff)}
	case payloadLen+3 <= 0xfffff:
		v := payloadLen + 3
		return []byte{0x80 | byte(v&0x0f), byte((v >> 4) & 0xff), byte((v >> 12) & 0xff)}
	default:
		v := payloadLen + 4
		return []byte{0xc0 | byte(v&0x0f), byte((v >> 4) & 0xff), byte((v >> 12) & 0xff), byte((v >> 20) & 0xff)}
	}
}

func amlOpPkg(op, body []byte) []byte {
	out := append([]byte(nil), op...)
	out = append(out, amlPkgLen(len(body))...)
	out = append(out, body...)
	return out
}

// amlInt encodes a TermArg integer using the shortest AML integer prefix.
func amlInt(v uint64) []byte {
	switch {
	case v <= 0xff:
		return []byte{0x0a, byte(v)}
	case v <= 0xffff:
		return []byte{0x0b, byte(v), byte(v >> 8)}
	case v <= 0xffffffff:
		return []byte{0x0c, byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
	default:
		return []byte{0x0e, byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24),
			byte(v >> 32), byte(v >> 40), byte(v >> 48), byte(v >> 56)}
	}
}

func amlNameEisaID(name string, id uint32) []byte {
	out := []byte{0x08} // NameOp
	out = append(out, amlName(name)...)
	out = append(out, 0x0c) // EisaIdOp
	out = append(out, byte(id), byte(id>>8), byte(id>>16), byte(id>>24))
	return out
}

func amlNameZero(name string) []byte {
	out := []byte{0x08}
	out = append(out, amlName(name)...)
	out = append(out, 0x00) // ZeroOp
	return out
}

func amlPackage(elements ...[]byte) []byte {
	body := []byte{byte(len(elements))}
	for _, e := range elements {
		body = append(body, e...)
	}
	out := []byte{0x12}
	out = append(out, amlPkgLen(len(body))...)
	out = append(out, body...)
	return out
}

func amlNamePackage(name string, elements ...[]byte) []byte {
	out := []byte{0x08}
	out = append(out, amlName(name)...)
	out = append(out, amlPackage(elements...)...)
	return out
}

func amlNameBuffer(name string, data []byte) []byte {
	out := []byte{0x08}
	out = append(out, amlName(name)...)
	// BufferOp: PkgLength covers the BufferSize integer and raw data bytes.
	size := amlInt(uint64(len(data)))
	bufBody := append(append([]byte(nil), size...), data...)
	out = append(out, 0x11)
	out = append(out, amlPkgLen(len(bufBody))...)
	out = append(out, bufBody...)
	return out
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
