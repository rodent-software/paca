//go:build linux && (amd64 || arm64)

package kvm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	arm64RAMBase       = 0x40000000
	arm64MaxCPUs       = 123
	arm64GICDistBase   = 0x08000000
	arm64GICRedistBase = 0x080a0000
	arm64UARTBase      = 0x09000000
	arm64VirtioBase    = 0x0a000000

	fdtMagic             = 0xd00dfeed
	fdtVersion           = 17
	fdtLastCompVersion   = 16
	fdtBeginNode         = 1
	fdtEndNode           = 2
	fdtProp              = 3
	fdtEnd               = 9
	fdtHeaderSize        = 40
	fdtMemRsvMapSize     = 16
	fdtRedistSize        = 0x20000
	fdtGICMaintenancePPI = 9
	fdtClockPhandle      = 2
	fdtGICPhandle        = 1
)

type arm64VirtioNode struct {
	Base uint64
	IRQ  uint32
}

type arm64DTBConfig struct {
	MemoryBase    uint64
	MemoryBytes   uint64
	CPUs          int
	Cmdline       string
	InitrdStart   uint64
	InitrdEnd     uint64
	CmdlineLimit  int
	GICDistBase   uint64
	GICRedistBase uint64
	UARTBase      uint64
	Virtio        []arm64VirtioNode
}

func be32(v uint32) []byte {
	var out [4]byte
	binary.BigEndian.PutUint32(out[:], v)
	return out[:]
}

func be32s(values ...uint32) []byte {
	out := make([]byte, 0, len(values)*4)
	for _, value := range values {
		out = append(out, be32(value)...)
	}
	return out
}

func be64Cells(value uint64) []byte {
	return be32s(uint32(value>>32), uint32(value))
}

func beMemCells(base, size uint64) []byte {
	return be32s(uint32(base>>32), uint32(base), uint32(size>>32), uint32(size))
}

func stringList(values ...string) []byte {
	var out []byte
	for _, value := range values {
		out = append(out, value...)
		out = append(out, 0)
	}
	return out
}

type fdtBuilder struct {
	structBuf bytes.Buffer
	strings   bytes.Buffer
	strOff    map[string]uint32
}

func newFDTBuilder() *fdtBuilder {
	return &fdtBuilder{strOff: make(map[string]uint32)}
}

func (b *fdtBuilder) align4() {
	for b.structBuf.Len()%4 != 0 {
		b.structBuf.WriteByte(0)
	}
}

func (b *fdtBuilder) beginNode(name string) {
	b.structBuf.Write(be32(fdtBeginNode))
	b.structBuf.WriteString(name)
	b.structBuf.WriteByte(0)
	b.align4()
}

func (b *fdtBuilder) endNode() {
	b.structBuf.Write(be32(fdtEndNode))
}

func (b *fdtBuilder) prop(name string, data []byte) {
	off, ok := b.strOff[name]
	if !ok {
		off = uint32(b.strings.Len())
		b.strOff[name] = off
		b.strings.WriteString(name)
		b.strings.WriteByte(0)
	}
	b.structBuf.Write(be32(fdtProp))
	b.structBuf.Write(be32(uint32(len(data))))
	b.structBuf.Write(be32(off))
	b.structBuf.Write(data)
	b.align4()
}

func (b *fdtBuilder) emptyProp(name string) {
	b.prop(name, nil)
}

func (b *fdtBuilder) u32Prop(name string, values ...uint32) {
	b.prop(name, be32s(values...))
}

func (b *fdtBuilder) stringProp(name string, value string) {
	b.prop(name, append([]byte(value), 0))
}

func (b *fdtBuilder) stringsProp(name string, values ...string) {
	b.prop(name, stringList(values...))
}

func (b *fdtBuilder) finish() ([]byte, error) {
	b.structBuf.Write(be32(fdtEnd))
	b.align4()
	total := fdtHeaderSize + fdtMemRsvMapSize + b.structBuf.Len() + b.strings.Len()
	total = (total + 7) &^ 7
	out := make([]byte, total)
	binary.BigEndian.PutUint32(out[0:4], fdtMagic)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(out)))
	offStruct := uint32(fdtHeaderSize + fdtMemRsvMapSize)
	offStrings := offStruct + uint32(b.structBuf.Len())
	binary.BigEndian.PutUint32(out[8:12], offStruct)
	binary.BigEndian.PutUint32(out[12:16], offStrings)
	binary.BigEndian.PutUint32(out[16:20], fdtHeaderSize)
	binary.BigEndian.PutUint32(out[20:24], fdtVersion)
	binary.BigEndian.PutUint32(out[24:28], fdtLastCompVersion)
	binary.BigEndian.PutUint32(out[28:32], 0) // boot_cpuid_phys
	binary.BigEndian.PutUint32(out[32:36], uint32(b.strings.Len()))
	binary.BigEndian.PutUint32(out[36:40], uint32(b.structBuf.Len()))
	copy(out[offStruct:], b.structBuf.Bytes())
	copy(out[offStrings:], b.strings.Bytes())
	return out, nil
}

func arm64MPIDR(id int) uint32 {
	// Match KVM's kvm_calculate_mpidr(): Aff0 is limited to 16 CPUs by the
	// GICv3 SGI affinity encoding, and the remaining ids spill into Aff1/2.
	return uint32(id&0xf) | uint32((id>>4)&0xff)<<8 | uint32((id>>12)&0xff)<<16
}

// arm64GICRedistRegion encodes a KVM_DEV_ARM_VGIC_GRP_ADDR attribute for
// KVM_VGIC_V3_ADDR_TYPE_REDIST_REGION: count in bits 63:52, the 64 KiB-aligned
// base address in bits 51:16, flags in bits 15:12 and the region index in
// bits 11:0.
func arm64GICRedistRegion(cpus int, base uint64) uint64 {
	const baseMask = (uint64(1) << 52) - (uint64(1) << 16)
	return (uint64(cpus) << 52) | (base & baseMask)
}

func buildArm64DTB(cfg arm64DTBConfig) ([]byte, error) {
	if cfg.CPUs < 1 || cfg.CPUs > arm64MaxCPUs {
		return nil, fmt.Errorf("arm64 DTB supports 1-%d CPUs, got %d", arm64MaxCPUs, cfg.CPUs)
	}
	if cfg.MemoryBase == 0 || cfg.MemoryBytes == 0 || cfg.MemoryBase+cfg.MemoryBytes < cfg.MemoryBase {
		return nil, errors.New("invalid arm64 guest memory range")
	}
	if cfg.GICDistBase == 0 || cfg.GICRedistBase == 0 || cfg.UARTBase == 0 {
		return nil, errors.New("arm64 DTB requires GIC and UART addresses")
	}
	if cfg.CmdlineLimit > 0 && len(cfg.Cmdline)+1 > cfg.CmdlineLimit {
		return nil, fmt.Errorf("kernel command line is %d bytes, limit is %d", len(cfg.Cmdline)+1, cfg.CmdlineLimit)
	}
	b := newFDTBuilder()
	gicrSize := uint64(fdtRedistSize) * uint64(cfg.CPUs)
	uartPath := fmt.Sprintf("/pl011@%x", cfg.UARTBase)

	b.beginNode("")
	b.u32Prop("#address-cells", 2)
	b.u32Prop("#size-cells", 2)
	b.stringProp("compatible", "paca,virt")
	b.u32Prop("interrupt-parent", fdtGICPhandle)

	b.beginNode("chosen")
	if cfg.Cmdline != "" {
		b.stringProp("bootargs", cfg.Cmdline)
	}
	b.stringProp("stdout-path", uartPath)
	if cfg.InitrdEnd > cfg.InitrdStart {
		b.prop("linux,initrd-start", be64Cells(cfg.InitrdStart))
		b.prop("linux,initrd-end", be64Cells(cfg.InitrdEnd))
	}
	b.endNode()

	b.beginNode("aliases")
	b.stringProp("serial0", uartPath)
	b.endNode()

	b.beginNode("clk24mhz")
	b.stringProp("compatible", "fixed-clock")
	b.u32Prop("#clock-cells", 0)
	b.u32Prop("clock-frequency", 24000000)
	b.stringProp("clock-output-names", "clk24mhz")
	b.u32Prop("phandle", fdtClockPhandle)
	b.endNode()

	b.beginNode("psci")
	b.stringsProp("compatible", "arm,psci-0.2", "arm,psci")
	b.stringProp("method", "hvc")
	b.endNode()

	b.beginNode(fmt.Sprintf("memory@%x", cfg.MemoryBase))
	b.stringProp("device_type", "memory")
	b.prop("reg", beMemCells(cfg.MemoryBase, cfg.MemoryBytes))
	b.endNode()

	b.beginNode("cpus")
	b.u32Prop("#address-cells", 1)
	b.u32Prop("#size-cells", 0)
	for i := 0; i < cfg.CPUs; i++ {
		b.beginNode(fmt.Sprintf("cpu@%x", arm64MPIDR(i)))
		b.stringProp("device_type", "cpu")
		b.stringsProp("compatible", "arm,armv8")
		b.u32Prop("reg", arm64MPIDR(i))
		b.stringProp("enable-method", "psci")
		b.endNode()
	}
	b.endNode()

	b.beginNode(fmt.Sprintf("intc@%x", cfg.GICDistBase))
	b.stringProp("compatible", "arm,gic-v3")
	b.u32Prop("#interrupt-cells", 3)
	b.emptyProp("interrupt-controller")
	b.u32Prop("#address-cells", 2)
	b.u32Prop("#size-cells", 2)
	b.emptyProp("ranges")
	b.u32Prop("#redistributor-regions", 1)
	b.prop("reg", concatBytes(
		beMemCells(cfg.GICDistBase, 0x10000),
		beMemCells(cfg.GICRedistBase, gicrSize),
	))
	b.u32Prop("phandle", fdtGICPhandle)
	b.u32Prop("interrupts", 1, fdtGICMaintenancePPI, 4)
	b.endNode()

	b.beginNode("timer")
	b.stringsProp("compatible", "arm,armv8-timer", "arm,armv7-timer")
	b.emptyProp("always-on")
	b.u32Prop("interrupts",
		1, 13, 4, // secure EL1 physical timer
		1, 14, 4, // non-secure EL1 physical timer
		1, 11, 4, // virtual timer
		1, 10, 4, // EL2 hypervisor timer
	)
	b.endNode()

	b.beginNode(fmt.Sprintf("pl011@%x", cfg.UARTBase))
	b.stringsProp("compatible", "arm,pl011", "arm,primecell")
	b.prop("reg", beMemCells(cfg.UARTBase, 0x1000))
	b.u32Prop("interrupts", 0, 1, 4) // SPI 1, level high
	b.u32Prop("clocks", fdtClockPhandle, fdtClockPhandle)
	b.stringsProp("clock-names", "uartclk", "apb_pclk")
	b.endNode()

	for _, node := range cfg.Virtio {
		if node.Base == 0 {
			continue
		}
		b.beginNode(fmt.Sprintf("virtio_mmio@%x", node.Base))
		b.stringProp("compatible", "virtio,mmio")
		b.prop("reg", beMemCells(node.Base, 0x1000))
		b.u32Prop("interrupts", 0, node.IRQ, 1) // SPI, edge rising
		b.emptyProp("dma-coherent")
		b.endNode()
	}
	b.endNode()
	return b.finish()
}

func concatBytes(parts ...[]byte) []byte {
	total := 0
	for _, part := range parts {
		total += len(part)
	}
	out := make([]byte, 0, total)
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}
