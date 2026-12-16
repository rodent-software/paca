//go:build linux && (amd64 || arm64)

package kvm

import (
	"bytes"
	"encoding/binary"
	"io"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	kvmIO = 0xAE

	kvmGetAPIVersion       = 0xAE00
	kvmCreateVM            = 0xAE01
	kvmGetVcpuMmapSize     = 0xAE04
	kvmCreateVCPU          = 0xAE41
	kvmSetUserMemoryRegion = 0x4020AE46
	kvmRun                 = 0xAE80
	kvmIRQLine             = 0x4008AE61 // _IOW(KVMIO, 0x61, struct kvm_irq_level)

	kvmExitException     = 1
	kvmExitIO            = 2
	kvmExitHLT           = 5
	kvmExitMMIO          = 6
	kvmExitIRQWindowOpen = 7
	kvmExitShutdown      = 8
	kvmExitFailEntry     = 9
	kvmExitIntr          = 10
	kvmExitInternalError = 17
	kvmExitSystemEvent   = 24
	kvmExitIOAPICEOI     = 26
	kvmExitX86RDMSR      = 29
	kvmExitX86WRMSR      = 30

	kvmSystemEventShutdown = 1
	kvmSystemEventReset    = 2
	kvmSystemEventCrash    = 3

	kvmExitIOOut = 1

	kvmRunExitReasonOffset = 8
	kvmRunIOOffset         = 32
	kvmRunMMIOOffset       = 32
	kvmRunSystemOffset     = 32

	kvmMMIODataOffset = 8
	kvmMMIOLenOffset  = 16
	kvmMMIOWriteOff   = 20

	maxGuestMemory = 64 << 30
)

type kvmIRQLevel struct {
	Irq   uint32
	Level uint32
}

// updateDeviceIRQLocked changes a device's IRQ line when its asserted state
// changes. The caller holds the device lock.
func updateDeviceIRQLocked(vmFd int, irq uint32, state *bool, assert bool) {
	if vmFd < 0 || *state == assert {
		return
	}
	if setDeviceIRQ(vmFd, irq, assert) {
		*state = assert
	} else if !assert {
		*state = false
	}
}

type userspaceMemoryRegion struct {
	Slot          uint32
	Flags         uint32
	GuestPhysAddr uint64
	MemorySize    uint64
	UserspaceAddr uint64
}

type bootConfig struct {
	KernelPath  string
	InitrdPath  string
	Cmdline     string
	MemoryBytes uint64
	CPUs        int
	Serial      io.Writer
	StopMarkers []string
	Timeout     time.Duration
	StopCh      <-chan struct{}
	Ready       chan<- *vsockDevice

	// Optional virtio-mmio virtio-vsock device.
	VsockEnabled bool
	VsockCID     uint64
	VsockBase    uint64
	VsockIRQ     uint32

	// Optional virtio-fs shares served by virtiofsd over vhost-user.
	FSConfigs []fsConfig
	// Optional raw virtio-blk disk.
	DiskPath     string
	DiskReadOnly bool
	DiskBase     uint64
	DiskIRQ      uint32
}

type bootResult struct {
	LoadDuration  time.Duration
	BootDuration  time.Duration
	TotalDuration time.Duration
	ExitReason    string
	Marker        string
	SerialBytes   int64
	VCPUExits     uint64
	IOExits       uint64
	MMIOExits     uint64
	HLTExits      uint64
	Error         string
}

func ioctl(fd, req, arg uintptr) (uintptr, error) {
	r1, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, req, arg)
	if errno != 0 {
		return 0, errno
	}
	return r1, nil
}

func ioctlPtr(fd, req uintptr, ptr unsafe.Pointer) (uintptr, error) {
	return ioctl(fd, req, uintptr(ptr))
}

type vmmCounters struct {
	vcpuExits atomic.Uint64
	ioExits   atomic.Uint64
	mmioExits atomic.Uint64
	hltExits  atomic.Uint64
}

type vcpuState struct {
	id     int
	fd     int
	runMem []byte
	tid    atomic.Int64
}

func parseMMIO(run []byte) (addr uint64, data []byte, length uint32, write bool) {
	addr = binary.LittleEndian.Uint64(run[kvmRunMMIOOffset:])
	length = binary.LittleEndian.Uint32(run[kvmRunMMIOOffset+kvmMMIOLenOffset:])
	write = run[kvmRunMMIOOffset+kvmMMIOWriteOff] != 0
	data = run[kvmRunMMIOOffset+kvmMMIODataOffset : kvmRunMMIOOffset+kvmMMIODataOffset+8]
	return
}

func writeMMIOData(run []byte, length uint32, data []byte) {
	off := kvmRunMMIOOffset + kvmMMIODataOffset
	for i := uint32(0); i < length && i < 8; i++ {
		run[off+int(i)] = data[i]
	}
}

type serialSink struct {
	mu      sync.Mutex
	out     io.Writer
	markers []string
	buf     bytes.Buffer
	tail    []byte
	marker  string
	bytes   int64
}

func newSerialSink(out io.Writer, markers []string) *serialSink {
	return &serialSink{out: out, markers: markers}
}

func (s *serialSink) write(b byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bytes++
	s.buf.WriteByte(b)
	s.tail = append(s.tail, b)
	if len(s.tail) > 512 {
		s.tail = s.tail[len(s.tail)-512:]
	}
	if s.marker == "" && len(s.markers) > 0 {
		for _, marker := range s.markers {
			if bytes.Contains(s.tail, []byte(marker)) {
				s.marker = marker
				break
			}
		}
	}
	if b == '\n' || s.buf.Len() >= 1024 {
		_ = s.flushLocked()
	}
}

func (s *serialSink) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func (s *serialSink) flushLocked() error {
	if s.buf.Len() == 0 {
		return nil
	}
	_, err := s.out.Write(s.buf.Bytes())
	s.buf.Reset()
	return err
}

func (s *serialSink) Marker() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.marker
}

func (s *serialSink) Bytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytes
}
