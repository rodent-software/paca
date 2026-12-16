//go:build linux && amd64

package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"unsafe"
)

const (
	virtioPCIVendor       = 0x1af4
	virtioPCIDeviceBlk    = 0x1042
	virtioPCISubsystemBlk = 0x1100

	virtioPCIBarSize     = 0x8000
	virtioPCIMsixOffset  = 0x4000
	virtioPCIPbaOffset   = 0x5000
	virtioPCIMsixVectors = 2

	virtioCommonOffset = 0x0000
	virtioNotifyOffset = 0x1000
	virtioISROffset    = 0x2000
	virtioDeviceOffset = 0x3000

	virtioBlkFeatureFlush = 9
	virtioFeatureVersion1 = 32 // word 1 bit 0

	virtioBlkRequestIn    = 0
	virtioBlkRequestOut   = 1
	virtioBlkRequestFlush = 4

	virtioBlkStatusOK     = 0
	virtioBlkStatusIOErr  = 1
	virtioBlkStatusUnsupp = 2

	virtioDescNext     = 1
	virtioDescWrite    = 2
	virtioDescIndirect = 4

	virtioStatusDriverOK = 4

	kvmSignalMSI = 0x4020AEA5
)

type kvmMSI struct {
	addressLo uint32
	addressHi uint32
	data      uint32
	flags     uint32
	devID     uint32
	pad       [12]byte
}

type msixTableEntry struct {
	addressLo uint32
	addressHi uint32
	data      uint32
	vector    uint32
}

type virtioPCIDevice struct {
	dev            *pciDevice
	memory         []byte
	vmFd           uintptr
	disk           blockDisk
	diskSize       uint64
	legacyIRQ      uint32
	legacyAsserted bool
	legacySignals  int
	legacyErrors   int

	deviceFeatureSel uint32
	driverFeatureSel uint32
	driverFeatures   [2]uint32
	deviceStatus     uint8
	configGeneration uint8
	msixConfig       uint16
	queueSelect      uint16
	queueSize        uint16
	queueMsixVector  uint16
	queueEnabled     uint16
	queueDesc        uint64
	queueAvail       uint64
	queueUsed        uint64
	queueReady       bool
	lastAvail        uint16
	usedIdx          uint16
	interruptStatus  uint8
	msixTable        [virtioPCIMsixVectors]msixTableEntry
	msixPending      uint32
	msixWrites       int
	signalCalls      int
	signalErrors     int
	lastSignalErr    string
}

func newVirtioBlockPCIDevice(pci *pciConfig, memory []byte, vmFd uintptr, disk *os.File) (*virtioPCIDevice, error) {
	if disk == nil {
		return nil, fmt.Errorf("virtio-blk: nil disk")
	}
	wrapped, err := newFileBlockDisk(disk)
	if err != nil {
		return nil, err
	}
	return newVirtioBlockDisk(pci, memory, vmFd, wrapped)
}

func newVirtioBlockDisk(pci *pciConfig, memory []byte, vmFd uintptr, disk blockDisk) (*virtioPCIDevice, error) {
	if disk == nil {
		return nil, fmt.Errorf("virtio-blk: nil disk")
	}
	dev := pci.addDevice(0, 4, 0)
	d := &virtioPCIDevice{
		dev:             dev,
		memory:          memory,
		vmFd:            vmFd,
		disk:            disk,
		diskSize:        disk.Size(),
		queueSize:       256,
		queueMsixVector: 0xffff,
		legacyIRQ:       16,
	}
	initVirtioBlockPCIConfig(dev)
	dev.addBAR(4, virtioPCIBarSize, false, false)
	dev.mmio = d.handleMMIO
	return d, nil
}

func initVirtioBlockPCIConfig(dev *pciDevice) {
	cfg := &dev.cfg
	putLE16(cfg[0x00:], virtioPCIVendor)
	putLE16(cfg[0x02:], virtioPCIDeviceBlk)
	putLE16(cfg[0x04:], 0) // command: firmware enables memory/bus master
	putLE16(cfg[0x06:], 0x0010)
	cfg[0x08] = 1 // revision
	cfg[0x09] = 0x00
	cfg[0x0a] = 0x00
	cfg[0x0b] = 0x01 // mass storage (as QEMU virtio-blk-pci)
	cfg[0x0e] = 0x00 // conventional PCI endpoint
	putLE16(cfg[0x2c:], virtioPCIVendor)
	putLE16(cfg[0x2e:], virtioPCISubsystemBlk)
	cfg[0x34] = 0x40 // first capability
	cfg[0x3d] = 0x01 // interrupt pin A

	// MSI-X capability at 0x40.
	cfg[0x40] = 0x11
	cfg[0x41] = 0x50
	putLE16(cfg[0x42:], uint16(virtioPCIMsixVectors-1))
	putLE32(cfg[0x44:], uint32(virtioPCIMsixOffset)|4) // table BIR 4
	putLE32(cfg[0x48:], uint32(virtioPCIPbaOffset)|4)  // PBA BIR 4

	// Virtio PCI capabilities. Capability structures use fixed 0x10/0x20
	// spacing so the notify capability's 20-byte length cannot overlap the
	// next capability.
	addVirtioCap := func(off int, cfgType byte, bar byte, regionOff, regionLen uint32, notifyMultiplier bool) {
		cfg[off] = 0x09
		cfg[off+2] = 16
		if notifyMultiplier {
			cfg[off+2] = 20
		}
		cfg[off+3] = cfgType
		cfg[off+4] = bar
		putLE32(cfg[off+8:], regionOff)
		putLE32(cfg[off+12:], regionLen)
		if notifyMultiplier {
			putLE32(cfg[off+16:], 4)
		}
	}
	addVirtioCap(0x50, 1, 4, virtioCommonOffset, 0x1000, false) // common
	addVirtioCap(0x60, 2, 4, virtioNotifyOffset, 0x1000, true)  // notify
	addVirtioCap(0x80, 3, 4, virtioISROffset, 0x1000, false)    // ISR
	addVirtioCap(0x90, 4, 4, virtioDeviceOffset, 0x1000, false) // device
	cfg[0x51] = 0x60                                            // common next
	cfg[0x61] = 0x80                                            // notify next
	cfg[0x81] = 0x90                                            // ISR next
	cfg[0x91] = 0x00                                            // device next
}

func (d *virtioPCIDevice) deviceFeatures(sel uint32) uint32 {
	switch sel {
	case 0:
		return 1 << virtioBlkFeatureFlush
	case 1:
		return 1 << (virtioFeatureVersion1 - 32)
	default:
		return 0
	}
}

func (d *virtioPCIDevice) commonSnapshot() [64]byte {
	var buf [64]byte
	putLE32(buf[0:], d.deviceFeatureSel)
	putLE32(buf[4:], d.deviceFeatures(d.deviceFeatureSel))
	putLE32(buf[8:], d.driverFeatureSel)
	if d.driverFeatureSel < 2 {
		putLE32(buf[12:], d.driverFeatures[d.driverFeatureSel])
	}
	putLE16(buf[16:], d.msixConfig)
	putLE16(buf[18:], 1) // num_queues
	buf[20] = d.deviceStatus
	buf[21] = d.configGeneration
	putLE16(buf[22:], d.queueSelect)
	if d.queueSelect == 0 {
		putLE16(buf[24:], d.queueSize)
		putLE16(buf[26:], d.queueMsixVector)
		putLE16(buf[28:], d.queueEnabled)
		putLE16(buf[30:], 0) // notify_off
		putLE64(buf[32:], d.queueDesc)
		putLE64(buf[40:], d.queueAvail)
		putLE64(buf[48:], d.queueUsed)
	}
	return buf
}

func overlaps(off, n, start, end int) bool {
	return off < end && off+n > start
}

func (d *virtioPCIDevice) commonWrite(off int, data []byte) {
	if off < 0 || off >= 64 || len(data) == 0 {
		return
	}
	old := d.commonSnapshot()
	buf := old
	copy(buf[off:], data)
	// Restore read-only fields from the device snapshot.
	copy(buf[4:8], old[4:8])
	copy(buf[18:20], old[18:20])
	buf[21] = old[21]
	copy(buf[30:32], old[30:32])
	n := len(data)
	if overlaps(off, n, 0, 4) {
		d.deviceFeatureSel = binary.LittleEndian.Uint32(buf[0:])
	}
	if overlaps(off, n, 8, 12) {
		d.driverFeatureSel = binary.LittleEndian.Uint32(buf[8:])
	}
	if overlaps(off, n, 12, 16) && d.driverFeatureSel < 2 {
		d.driverFeatures[d.driverFeatureSel] = binary.LittleEndian.Uint32(buf[12:])
	}
	if overlaps(off, n, 16, 18) {
		d.msixConfig = binary.LittleEndian.Uint16(buf[16:])
	}
	if overlaps(off, n, 20, 21) {
		status := buf[20]
		if status == 0 {
			d.reset()
			return
		}
		d.deviceStatus = status
	}
	if overlaps(off, n, 22, 24) {
		d.queueSelect = binary.LittleEndian.Uint16(buf[22:])
	}
	if overlaps(off, n, 24, 26) && d.queueSelect == 0 {
		size := binary.LittleEndian.Uint16(buf[24:])
		if size > 0 && size <= 256 && size&(size-1) == 0 {
			d.queueSize = size
		}
	}
	if overlaps(off, n, 26, 28) {
		d.queueMsixVector = binary.LittleEndian.Uint16(buf[26:])
	}
	if overlaps(off, n, 28, 30) && d.queueSelect == 0 {
		enable := binary.LittleEndian.Uint16(buf[28:])
		if enable != 0 && !d.queueReady {
			d.queueReady = true
			d.lastAvail = 0
			d.usedIdx = 0
			d.queueEnabled = 1
		}
	}
	if d.queueSelect == 0 {
		if overlaps(off, n, 32, 40) {
			d.queueDesc = binary.LittleEndian.Uint64(buf[32:])
		}
		if overlaps(off, n, 40, 48) {
			d.queueAvail = binary.LittleEndian.Uint64(buf[40:])
		}
		if overlaps(off, n, 48, 56) {
			d.queueUsed = binary.LittleEndian.Uint64(buf[48:])
		}
	}
}

func (d *virtioPCIDevice) reset() {
	d.clearLegacyIRQ()
	d.deviceStatus = 0
	d.deviceFeatureSel = 0
	d.driverFeatureSel = 0
	d.driverFeatures = [2]uint32{}
	d.msixConfig = 0
	d.queueSelect = 0
	d.queueSize = 256
	d.queueMsixVector = 0xffff
	d.queueEnabled = 0
	d.queueDesc = 0
	d.queueAvail = 0
	d.queueUsed = 0
	d.queueReady = false
	d.lastAvail = 0
	d.usedIdx = 0
	d.interruptStatus = 0
}

func (d *virtioPCIDevice) handleMMIO(offset uint64, data []byte, write bool) {
	if len(data) == 0 {
		return
	}
	switch {
	case offset < 0x1000:
		if write {
			d.commonWrite(int(offset), data)
		} else {
			buf := d.commonSnapshot()
			for i := range data {
				pos := int(offset) + i
				if pos < len(buf) {
					data[i] = buf[pos]
				} else {
					data[i] = 0
				}
			}
		}
	case offset < 0x2000:
		if write {
			d.processQueue()
		} else {
			for i := range data {
				data[i] = 0
			}
		}
	case offset < 0x3000:
		if !write {
			for i := range data {
				data[i] = 0
			}
			data[0] = d.interruptStatus
			d.interruptStatus = 0
			d.clearLegacyIRQ()
		}
	case offset < 0x4000:
		if !write {
			var cfg [8]byte
			putLE64(cfg[:], d.diskSize/512)
			pos := int(offset) - virtioDeviceOffset
			for i := range data {
				if pos+i >= 0 && pos+i < len(cfg) {
					data[i] = cfg[pos+i]
				} else {
					data[i] = 0
				}
			}
		}
	case offset < 0x5000:
		d.handleMsixTable(offset-virtioPCIMsixOffset, data, write)
	case offset < 0x6000:
		if !write {
			var pba [4]byte
			putLE32(pba[:], d.msixPending)
			pos := int(offset) - virtioPCIPbaOffset
			for i := range data {
				if pos+i >= 0 && pos+i < len(pba) {
					data[i] = pba[pos+i]
				} else {
					data[i] = 0
				}
			}
		}
	}
}

func (d *virtioPCIDevice) handleMsixTable(rel uint64, data []byte, write bool) {
	vec := int(rel / 16)
	field := int(rel % 16)
	if vec < 0 || vec >= virtioPCIMsixVectors {
		if !write {
			for i := range data {
				data[i] = 0
			}
		}
		return
	}
	entry := &d.msixTable[vec]
	if write {
		d.msixWrites++
	}
	if !write {
		var raw [16]byte
		putLE32(raw[0:], entry.addressLo)
		putLE32(raw[4:], entry.addressHi)
		putLE32(raw[8:], entry.data)
		putLE32(raw[12:], entry.vector)
		for i := range data {
			if field+i < len(raw) {
				data[i] = raw[field+i]
			} else {
				data[i] = 0
			}
		}
		return
	}
	if field+len(data) > 16 {
		return
	}
	var raw [16]byte
	putLE32(raw[0:], entry.addressLo)
	putLE32(raw[4:], entry.addressHi)
	putLE32(raw[8:], entry.data)
	putLE32(raw[12:], entry.vector)
	copy(raw[field:], data)
	entry.addressLo = binary.LittleEndian.Uint32(raw[0:])
	entry.addressHi = binary.LittleEndian.Uint32(raw[4:])
	entry.data = binary.LittleEndian.Uint32(raw[8:])
	entry.vector = binary.LittleEndian.Uint32(raw[12:])
	if entry.vector&1 == 0 && d.msixPending&(1<<uint(vec)) != 0 {
		d.msixPending &^= 1 << uint(vec)
		d.signalVector(vec)
	}
}

func (d *virtioPCIDevice) msixMessageControl() uint16 {
	return binary.LittleEndian.Uint16(d.dev.cfg[0x42:0x44])
}

func (d *virtioPCIDevice) signalInterrupt() {
	d.interruptStatus |= 1
	if d.msixMessageControl()&(1<<15) == 0 {
		d.assertLegacyIRQ()
		return
	}
	vec := int(d.queueMsixVector)
	if vec == 0xffff || vec < 0 || vec >= virtioPCIMsixVectors {
		vec = 0
	}
	d.signalVector(vec)
}

func (d *virtioPCIDevice) assertLegacyIRQ() {
	if d.legacyAsserted {
		return
	}
	d.legacyAsserted = true
	d.legacySignals++
	if err := setIRQLine(d.vmFd, d.legacyIRQ, 1); err != nil {
		d.legacyErrors++
		d.lastSignalErr = err.Error()
	}
}

func (d *virtioPCIDevice) clearLegacyIRQ() {
	if !d.legacyAsserted {
		return
	}
	d.legacyAsserted = false
	if err := setIRQLine(d.vmFd, d.legacyIRQ, 0); err != nil {
		d.legacyErrors++
		d.lastSignalErr = err.Error()
	}
}

func (d *virtioPCIDevice) signalVector(vec int) {
	ctrl := d.msixMessageControl()
	entry := d.msixTable[vec]
	if ctrl&(1<<14) != 0 || entry.vector&1 != 0 || entry.data == 0 {
		d.msixPending |= 1 << uint(vec)
		return
	}
	msi := kvmMSI{
		addressLo: entry.addressLo,
		addressHi: entry.addressHi,
		data:      entry.data,
	}
	d.signalCalls++
	if _, err := ioctlPtr(d.vmFd, kvmSignalMSI, unsafe.Pointer(&msi)); err != nil {
		d.signalErrors++
		d.lastSignalErr = err.Error()
		d.interruptStatus |= 0x80
	}
}

func (d *virtioPCIDevice) guestSlice(addr uint64, length uint32) ([]byte, bool) {
	if addr > uint64(len(d.memory)) || uint64(length) > uint64(len(d.memory))-addr {
		return nil, false
	}
	// The spike maps 0..0xa0000 and 0x100000..mem; reject the VGA hole.
	if addr < 0x100000 && addr+uint64(length) > 0xa0000 {
		return nil, false
	}
	return d.memory[addr : addr+uint64(length)], true
}

type virtioBlkDesc struct {
	addr  uint64
	len   uint32
	flags uint16
}

func (d *virtioPCIDevice) descriptorChain(head uint16) ([]virtioBlkDesc, bool) {
	if !d.queueReady || d.queueSize == 0 || d.queueDesc == 0 {
		return nil, false
	}
	var chain []virtioBlkDesc
	index := head
	seen := make(map[uint16]bool)
	for len(chain) < 64 {
		if index >= d.queueSize || seen[index] {
			return nil, false
		}
		seen[index] = true
		raw, ok := d.guestSlice(d.queueDesc+uint64(index)*16, 16)
		if !ok {
			return nil, false
		}
		addr := binary.LittleEndian.Uint64(raw[0:8])
		length := binary.LittleEndian.Uint32(raw[8:12])
		flags := binary.LittleEndian.Uint16(raw[12:14])
		next := binary.LittleEndian.Uint16(raw[14:16])
		if flags&virtioDescIndirect != 0 {
			return nil, false
		}
		chain = append(chain, virtioBlkDesc{addr: addr, len: length, flags: flags})
		if flags&virtioDescNext == 0 {
			return chain, true
		}
		index = next
	}
	return nil, false
}

func (d *virtioPCIDevice) processQueue() {
	if !d.queueReady || d.queueSize == 0 || d.queueAvail == 0 || d.queueUsed == 0 {
		return
	}
	availHdr, ok := d.guestSlice(d.queueAvail, 4)
	if !ok {
		return
	}
	availIdx := binary.LittleEndian.Uint16(availHdr[2:4])
	completed := false
	for d.lastAvail != availIdx {
		slot := d.lastAvail % d.queueSize
		entry, ok := d.guestSlice(d.queueAvail+4+uint64(slot)*2, 2)
		if !ok {
			return
		}
		head := binary.LittleEndian.Uint16(entry)
		d.lastAvail++
		written := d.handleBlkRequest(head)
		d.addUsed(head, written)
		completed = true
	}
	if completed {
		d.signalInterrupt()
	}
}

func (d *virtioPCIDevice) addUsed(head uint16, written uint32) {
	base := d.queueUsed + 4 + uint64(d.usedIdx%d.queueSize)*8
	raw, ok := d.guestSlice(base, 8)
	if !ok {
		return
	}
	binary.LittleEndian.PutUint32(raw[0:4], uint32(head))
	binary.LittleEndian.PutUint32(raw[4:8], written)
	d.usedIdx++
	if idx, ok := d.guestSlice(d.queueUsed+2, 2); ok {
		binary.LittleEndian.PutUint16(idx, d.usedIdx)
	}
}

func (d *virtioPCIDevice) handleBlkRequest(head uint16) uint32 {
	chain, ok := d.descriptorChain(head)
	if !ok || len(chain) < 2 {
		return 1
	}
	headerDesc := chain[0]
	if headerDesc.flags&virtioDescWrite != 0 || headerDesc.len < 16 {
		return 1
	}
	header, ok := d.guestSlice(headerDesc.addr, 16)
	if !ok {
		return 1
	}
	reqType := binary.LittleEndian.Uint32(header[0:4])
	sector := binary.LittleEndian.Uint64(header[8:16])
	statusDesc := chain[len(chain)-1]
	if statusDesc.flags&virtioDescWrite == 0 || statusDesc.len < 1 {
		return 1
	}
	status, ok := d.guestSlice(statusDesc.addr, 1)
	if !ok {
		return 1
	}
	data := chain[1 : len(chain)-1]
	statusCode := byte(virtioBlkStatusOK)
	written := uint32(1)
	switch reqType {
	case virtioBlkRequestIn:
		if d.blkRead(sector, data) {
			for _, desc := range data {
				written += desc.len
			}
		} else {
			statusCode = virtioBlkStatusIOErr
		}
	case virtioBlkRequestOut:
		if !d.blkWrite(sector, data) {
			statusCode = virtioBlkStatusIOErr
		}
	case virtioBlkRequestFlush:
		if err := d.disk.Sync(); err != nil {
			statusCode = virtioBlkStatusIOErr
		}
	default:
		statusCode = virtioBlkStatusUnsupp
	}
	status[0] = statusCode
	if statusCode != virtioBlkStatusOK {
		written = 1
	}
	return written
}

func (d *virtioPCIDevice) blkRead(sector uint64, data []virtioBlkDesc) bool {
	offset := sector * 512
	if sector > ^uint64(0)/512 {
		return false
	}
	for _, desc := range data {
		if desc.flags&virtioDescWrite == 0 {
			return false
		}
		if offset+uint64(desc.len) > d.diskSize || offset+uint64(desc.len) < offset {
			return false
		}
		raw, ok := d.guestSlice(desc.addr, desc.len)
		if !ok {
			return false
		}
		n, err := d.disk.ReadAt(raw, int64(offset))
		if err != nil || n != len(raw) {
			return false
		}
		offset += uint64(desc.len)
	}
	return true
}

func (d *virtioPCIDevice) blkWrite(sector uint64, data []virtioBlkDesc) bool {
	offset := sector * 512
	if sector > ^uint64(0)/512 {
		return false
	}
	for _, desc := range data {
		if desc.flags&virtioDescWrite != 0 {
			return false
		}
		if offset+uint64(desc.len) > d.diskSize || offset+uint64(desc.len) < offset {
			return false
		}
		raw, ok := d.guestSlice(desc.addr, desc.len)
		if !ok {
			return false
		}
		n, err := d.disk.WriteAt(raw, int64(offset))
		if err != nil || n != len(raw) {
			return false
		}
		offset += uint64(desc.len)
	}
	return true
}

func (d *virtioPCIDevice) debugState() string {
	return fmt.Sprintf("status=%#x queueSel=%d size=%d enable=%d ready=%v desc=%#x avail=%#x used=%#x msix=%#x msixWrites=%d signals=%d errors=%d lastErr=%q table=%+v pending=%#x caps=% x",
		d.deviceStatus, d.queueSelect, d.queueSize, d.queueEnabled, d.queueReady, d.queueDesc, d.queueAvail, d.queueUsed,
		d.msixMessageControl(), d.msixWrites, d.signalCalls, d.signalErrors, d.lastSignalErr, d.msixTable, d.msixPending, d.dev.cfg[0x40:0xa0])
}
