//go:build linux && amd64

package kvm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	directVsockBase = 0xfeb00000
	directVsockIRQ  = 5
	directFSBase    = 0xfeb01000
	directFSIRQBase = 6
	directMaxIRQ    = 15
	maxDirectCPUs   = 255

	kvmGetSupportedCpuid = 0xC008AE05
	kvmSetTSSAddr        = 0xAE47
	kvmCreateIRQChip     = 0xAE60
	kvmCreatePIT2        = 0x4040AE77
	kvmGetRegs           = 0x8090AE81
	kvmSetRegs           = 0x4090AE82
	kvmGetSRegs          = 0x8138AE83
	kvmSetSRegs          = 0x4138AE84
	kvmSetCpuid2         = 0x4008AE90
)

type kvmRegs struct {
	RAX, RBX, RCX, RDX uint64
	RSI, RDI, RSP, RBP uint64
	R8, R9, R10, R11   uint64
	R12, R13, R14, R15 uint64
	RIP, RFLAGS        uint64
}

type kvmSegment struct {
	Base     uint64
	Limit    uint32
	Selector uint16
	Type     uint8
	Present  uint8
	DPL      uint8
	DB       uint8
	S        uint8
	L        uint8
	G        uint8
	AVL      uint8
	Unusable uint8
	Padding  uint8
}

type kvmDTable struct {
	Base    uint64
	Limit   uint16
	Padding [3]uint16
}

type kvmSRegs struct {
	CS, DS, ES, FS, GS, SS  kvmSegment
	TR, LDT                 kvmSegment
	GDT, IDT                kvmDTable
	CR0, CR2, CR3, CR4, CR8 uint64
	EFER                    uint64
	APICBase                uint64
	InterruptBitmap         [4]uint64
}

type pitConfig struct {
	Flags uint32
	Pad   [15]uint32
}

const (
	// Guest RAM above 3 GiB is placed at 4 GiB, leaving the traditional PCI
	// MMIO hole at 3-4 GiB. The direct VMM has no PCI, so that range is marked
	// reserved in E820 and never used by the guest.
	guestLowMemoryEnd = 3 << 30
	guestHighMemory   = 4 << 30
)

type guestMemoryLayout struct {
	total   uint64 // usable RAM requested by the caller
	lowEnd  uint64 // end of the low usable RAM region
	highEnd uint64 // end of the high RAM region, or 0 if none
	mapEnd  uint64 // highest guest physical address mapped into host memory
}

func layoutGuestMemory(total uint64) (guestMemoryLayout, error) {
	if total < 2<<20 {
		return guestMemoryLayout{}, fmt.Errorf("kvm: guest memory %d bytes is too small", total)
	}
	if total > maxGuestMemory {
		return guestMemoryLayout{}, fmt.Errorf("kvm: guest memory %d bytes exceeds the %d GiB direct-KVM limit", total, maxGuestMemory>>30)
	}
	layout := guestMemoryLayout{total: total, lowEnd: total, mapEnd: total}
	if total > guestLowMemoryEnd {
		layout.lowEnd = guestLowMemoryEnd
		layout.highEnd = guestHighMemory + (total - guestLowMemoryEnd)
		layout.mapEnd = layout.highEnd
	}
	return layout, nil
}

type vmmRuntime struct {
	sink   *serialSink
	blkdev *virtioBlockDevice
	fsdevs []*virtioFSDevice
	vsock  *vsockDevice
	vcpus  []*vcpuState

	counters vmmCounters
	stop     atomic.Bool
	timedOut atomic.Bool

	exitMu          sync.Mutex
	guestExitReason string
	guestExitErr    string
}

func (s *vmmRuntime) wakeAll() {
	pid := os.Getpid()
	for _, v := range s.vcpus {
		if tid := v.tid.Load(); tid > 0 {
			_ = unix.Tgkill(pid, int(tid), syscall.SIGUSR1)
		}
	}
}

func (s *vmmRuntime) setGuestExit(reason, errText string) {
	s.exitMu.Lock()
	if s.guestExitReason == "" {
		s.guestExitReason = reason
		s.guestExitErr = errText
	}
	s.exitMu.Unlock()
	s.stop.Store(true)
	s.wakeAll()
}

func (s *vmmRuntime) takeGuestExit() (string, string, bool) {
	s.exitMu.Lock()
	defer s.exitMu.Unlock()
	if s.guestExitReason == "" {
		return "", "", false
	}
	return s.guestExitReason, s.guestExitErr, true
}

func (s *vmmRuntime) handleExit(run []byte, reason uint32) (exitReason, exitErr string, stop bool) {
	switch reason {
	case kvmExitIO:
		s.counters.ioExits.Add(1)
		handleIOExit(run, s.sink)
	case kvmExitMMIO:
		s.counters.mmioExits.Add(1)
		addr, data, length, write := parseMMIO(run)
		if length > 8 {
			length = 8
		}
		if s.blkdev != nil && s.blkdev.inRange(addr, uint64(length)) {
			s.blkdev.handleMMIO(addr-s.blkdev.base, data[:length], write)
		} else if matched := func() bool {
			for _, fsdev := range s.fsdevs {
				if fsdev.inRange(addr, uint64(length)) {
					fsdev.handleMMIO(addr-fsdev.base, data[:length], write)
					return true
				}
			}
			return false
		}(); matched {
		} else if s.vsock != nil && s.vsock.inRange(addr, uint64(length)) {
			s.vsock.handleMMIO(addr-s.vsock.base, data[:length], write)
		} else if !write {
			for i := uint32(0); i < length; i++ {
				data[i] = 0xff
			}
		}
	case kvmExitHLT:
		s.counters.hltExits.Add(1)
		// Re-enter KVM; if the guest is halted with interrupts enabled
		// KVM_RUN blocks until an interrupt arrives.
	case kvmExitIRQWindowOpen, kvmExitIntr, kvmExitIOAPICEOI, kvmExitX86RDMSR, kvmExitX86WRMSR:
		// Not needed for this device model; re-enter.
	case kvmExitShutdown:
		return "shutdown", "", true
	case kvmExitSystemEvent:
		ev := binary.LittleEndian.Uint32(run[kvmRunSystemOffset:])
		switch ev {
		case kvmSystemEventShutdown:
			return "system-shutdown", "", true
		case kvmSystemEventReset:
			return "system-reset", "", true
		case kvmSystemEventCrash:
			return "system-crash", "", true
		default:
			return fmt.Sprintf("system-event-%d", ev), "", true
		}
	case kvmExitFailEntry:
		hwReason := binary.LittleEndian.Uint64(run[kvmRunMMIOOffset:])
		return "fail-entry", fmt.Sprintf("KVM_EXIT_FAIL_ENTRY reason=%#x", hwReason), true
	case kvmExitInternalError:
		suberr := binary.LittleEndian.Uint32(run[kvmRunMMIOOffset:])
		ndata := binary.LittleEndian.Uint32(run[kvmRunMMIOOffset+4:])
		return "internal-error", fmt.Sprintf("KVM_EXIT_INTERNAL_ERROR suberror=%d ndata=%d", suberr, ndata), true
	case kvmExitException:
		exc := binary.LittleEndian.Uint32(run[kvmRunMMIOOffset:])
		errCode := binary.LittleEndian.Uint32(run[kvmRunMMIOOffset+4:])
		return "exception", fmt.Sprintf("KVM_EXIT_EXCEPTION vector=%d error=%#x", exc, errCode), true
	default:
		return fmt.Sprintf("exit-%d", reason), fmt.Sprintf("unhandled KVM exit reason %d", reason), true
	}
	return "", "", false
}

func (s *vmmRuntime) runAP(v *vcpuState, wg *sync.WaitGroup) {
	defer wg.Done()
	runtime.LockOSThread()
	v.tid.Store(int64(unix.Gettid()))
	defer func() {
		v.tid.Store(0)
		runtime.UnlockOSThread()
	}()
	for {
		if s.stop.Load() || s.timedOut.Load() {
			return
		}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(v.fd), kvmRun, 0)
		s.counters.vcpuExits.Add(1)
		if errno == unix.EINTR || errno == unix.EAGAIN {
			if s.stop.Load() || s.timedOut.Load() {
				return
			}
			continue
		}
		if errno != 0 {
			s.setGuestExit("ioctl-error", fmt.Sprintf("vCPU %d KVM_RUN: %v", v.id, errno))
			return
		}
		reason := binary.LittleEndian.Uint32(v.runMem[kvmRunExitReasonOffset:])
		exitReason, exitErr, stop := s.handleExit(v.runMem, reason)
		if stop {
			if exitReason == "" {
				exitReason = fmt.Sprintf("exit-%d", reason)
			}
			s.setGuestExit(exitReason, exitErr)
			return
		}
		if s.stop.Load() || s.timedOut.Load() {
			return
		}
	}
}

func appendDeviceBootArgs(cmdline string, fsConfigs []fsConfig, diskBase uint64, diskIRQ uint32) string {
	appendDeviceArg := func(base uint64, irq uint32) {
		arg := fmt.Sprintf("virtio_mmio.device=%d@%#x:%d", virtioMMIORegionSize, base, irq)
		if !strings.Contains(cmdline, arg) {
			cmdline += " " + arg
		}
	}
	appendDeviceArg(directVsockBase, directVsockIRQ)
	for i := range fsConfigs {
		appendDeviceArg(fsConfigs[i].Base, fsConfigs[i].IRQ)
	}
	if diskBase != 0 {
		appendDeviceArg(diskBase, diskIRQ)
	}
	return cmdline
}

func runBareKVM(cfg bootConfig) (bootResult, error) {
	start := time.Now()
	var result bootResult
	result.ExitReason = "unknown"

	if cfg.CPUs == 0 {
		cfg.CPUs = 1
	}
	if cfg.CPUs < 1 || cfg.CPUs > 255 {
		return result, fmt.Errorf("kvm: direct VMM supports 1-255 vCPUs, got %d", cfg.CPUs)
	}
	if cfg.MemoryBytes == 0 {
		cfg.MemoryBytes = 512 << 20
	}
	if cfg.Serial == nil {
		cfg.Serial = io.Discard
	}

	kernel, err := os.ReadFile(cfg.KernelPath)
	if err != nil {
		return result, fmt.Errorf("read kernel: %w", err)
	}
	var initrd []byte
	if cfg.InitrdPath != "" {
		initrd, err = os.ReadFile(cfg.InitrdPath)
		if err != nil {
			return result, fmt.Errorf("read initrd: %w", err)
		}
	}

	kvm, err := unix.Open("/dev/kvm", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return result, fmt.Errorf("open /dev/kvm: %w", err)
	}
	defer unix.Close(kvm)
	api, err := ioctl(uintptr(kvm), kvmGetAPIVersion, 0)
	if err != nil {
		return result, fmt.Errorf("KVM_GET_API_VERSION: %w", err)
	}
	if api != 12 {
		return result, fmt.Errorf("unexpected KVM API version %d", api)
	}

	layout, err := layoutGuestMemory(cfg.MemoryBytes)
	if err != nil {
		return result, err
	}
	var mem []byte
	memFD := -1
	if len(cfg.FSConfigs) > 0 {
		memFD, err = unix.MemfdCreate("paca-guest", unix.MFD_CLOEXEC)
		if err != nil {
			return result, fmt.Errorf("memfd guest RAM: %w", err)
		}
		defer unix.Close(memFD)
		if err := unix.Ftruncate(memFD, int64(layout.mapEnd)); err != nil {
			return result, fmt.Errorf("size memfd guest RAM: %w", err)
		}
		mem, err = unix.Mmap(memFD, 0, int(layout.mapEnd), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	} else {
		mem, err = unix.Mmap(-1, 0, int(layout.mapEnd), unix.PROT_READ|unix.PROT_WRITE,
			unix.MAP_PRIVATE|unix.MAP_ANONYMOUS|unix.MAP_NORESERVE)
	}
	if err != nil {
		return result, fmt.Errorf("mmap guest RAM: %w", err)
	}
	defer unix.Munmap(mem)

	kernelLoad, bootParamsAddr, _, _, err := prepareBoot(cfg, mem, kernel, initrd)
	if err != nil {
		return result, err
	}
	result.LoadDuration = time.Since(start)

	vm, err := ioctl(uintptr(kvm), kvmCreateVM, 0)
	if err != nil {
		return result, fmt.Errorf("KVM_CREATE_VM: %w", err)
	}
	defer unix.Close(int(vm))

	memRegions := []userspaceMemoryRegion{{
		Slot:          0,
		GuestPhysAddr: 0,
		MemorySize:    layout.lowEnd,
		UserspaceAddr: uint64(uintptr(unsafe.Pointer(&mem[0]))),
	}}
	if layout.highEnd > 0 {
		memRegions = append(memRegions, userspaceMemoryRegion{
			Slot:          1,
			GuestPhysAddr: guestHighMemory,
			MemorySize:    layout.highEnd - guestHighMemory,
			UserspaceAddr: uint64(uintptr(unsafe.Pointer(&mem[guestHighMemory]))),
		})
	}
	for i := range memRegions {
		if _, err := ioctlPtr(vm, kvmSetUserMemoryRegion, unsafe.Pointer(&memRegions[i])); err != nil {
			return result, fmt.Errorf("KVM_SET_USER_MEMORY_REGION slot %d: %w", i, err)
		}
	}
	// KVM on x86 expects a TSS address before the vCPU is created. The page is
	// not accessed by the boot path; failures are ignored on kernels that do
	// not require it.
	_, _ = ioctl(vm, kvmSetTSSAddr, 0xfffbd000)
	if _, err := ioctl(vm, kvmCreateIRQChip, 0); err != nil {
		return result, fmt.Errorf("KVM_CREATE_IRQCHIP: %w", err)
	}
	pit := pitConfig{}
	if _, err := ioctlPtr(vm, kvmCreatePIT2, unsafe.Pointer(&pit)); err != nil {
		// Some kernels/media do not expose PIT2; the in-kernel PIT is not
		// strictly required for a short boot.
		fmt.Fprintf(os.Stderr, "kvm: KVM_CREATE_PIT2: %v\n", err)
	}

	var vsock *vsockDevice
	if cfg.VsockEnabled {
		base := cfg.VsockBase
		if base == 0 {
			base = 0xfeb00000
		}
		irq := cfg.VsockIRQ
		if irq == 0 {
			irq = 5
		}
		cid := cfg.VsockCID
		if cid == 0 {
			cid = 3
		}
		vsock = newVsockDevice(mem, 0, int(vm), base, irq, cid)
		defer vsock.Close()
	}
	var blkdev *virtioBlockDevice
	if cfg.DiskPath != "" {
		flags := os.O_RDWR
		if cfg.DiskReadOnly {
			flags = os.O_RDONLY
		}
		file, err := os.OpenFile(cfg.DiskPath, flags, 0)
		if err != nil {
			return result, fmt.Errorf("open disk: %w", err)
		}
		diskBase := cfg.DiskBase
		if diskBase == 0 {
			diskBase = 0xfeb02000
		}
		diskIRQ := cfg.DiskIRQ
		if diskIRQ == 0 {
			diskIRQ = 7
		}
		blkdev, err = newVirtioBlockDevice(mem, 0, file, int(vm), diskBase, diskIRQ, cfg.DiskReadOnly)
		if err != nil {
			_ = file.Close()
			return result, err
		}
		defer blkdev.Close()
	}

	var fsdevs []*virtioFSDevice
	for i := range cfg.FSConfigs {
		fsCfg := cfg.FSConfigs[i]
		if fsCfg.SocketPath == "" {
			return result, fmt.Errorf("virtio-fs share %q has no socket path", fsCfg.Tag)
		}
		base := fsCfg.Base
		if base == 0 {
			base = 0xfeb01000 + uint64(i)*0x1000
		}
		irq := fsCfg.IRQ
		if irq == 0 {
			irq = uint32(6 + i)
		}
		fsdev, err := newVirtioFSDevice(mem, 0, memFD, int(vm), base, irq, fsCfg.Tag, fsCfg.SocketPath)
		if err != nil {
			return result, err
		}
		fsdevs = append(fsdevs, fsdev)
		defer func(d *virtioFSDevice) { _ = d.Close() }(fsdev)
	}

	runSize, err := ioctl(uintptr(kvm), kvmGetVcpuMmapSize, 0)
	if err != nil {
		return result, fmt.Errorf("KVM_GET_VCPU_MMAP_SIZE: %w", err)
	}
	var vcpus []*vcpuState
	defer func() {
		for _, v := range vcpus {
			_ = unix.Munmap(v.runMem)
			_ = unix.Close(v.fd)
		}
	}()
	for i := 0; i < cfg.CPUs; i++ {
		fd, err := ioctl(vm, kvmCreateVCPU, uintptr(i))
		if err != nil {
			return result, fmt.Errorf("KVM_CREATE_VCPU %d: %w", i, err)
		}
		runMem, err := unix.Mmap(int(fd), 0, int(runSize), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			_ = unix.Close(int(fd))
			return result, fmt.Errorf("mmap kvm_run %d: %w", i, err)
		}
		if err := setSupportedCPUID(uintptr(kvm), fd, uint32(i)); err != nil {
			_ = unix.Munmap(runMem)
			_ = unix.Close(int(fd))
			return result, err
		}
		if i == 0 {
			if err := setupBSP(int(fd), kernelLoad, bootParamsAddr); err != nil {
				_ = unix.Munmap(runMem)
				_ = unix.Close(int(fd))
				return result, err
			}
		}
		vcpus = append(vcpus, &vcpuState{id: i, fd: int(fd), runMem: runMem})
	}

	sink := newSerialSink(cfg.Serial, cfg.StopMarkers)
	vmm := &vmmRuntime{
		sink:   sink,
		blkdev: blkdev,
		fsdevs: fsdevs,
		vsock:  vsock,
		vcpus:  vcpus,
	}
	var deadline time.Time
	if cfg.Timeout > 0 {
		deadline = time.Now().Add(cfg.Timeout)
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGUSR1)
	defer signal.Stop(sigs)
	var timer *time.Timer
	if cfg.Timeout > 0 {
		timer = time.AfterFunc(cfg.Timeout, func() {
			vmm.timedOut.Store(true)
			vmm.wakeAll()
		})
		defer timer.Stop()
	}
	vmDone := make(chan struct{})
	defer close(vmDone)
	if cfg.StopCh != nil {
		go func() {
			select {
			case <-cfg.StopCh:
				vmm.stop.Store(true)
				vmm.wakeAll()
			case <-vmDone:
			}
		}()
	}

	bootStart := time.Now()
	var apWG sync.WaitGroup
	for _, v := range vcpus[1:] {
		apWG.Add(1)
		go vmm.runAP(v, &apWG)
	}
	if cfg.Ready != nil {
		cfg.Ready <- vsock
	}

	bsp := vcpus[0]
	runtime.LockOSThread()
	bsp.tid.Store(int64(unix.Gettid()))
	defer func() {
		bsp.tid.Store(0)
		runtime.UnlockOSThread()
	}()

	var exitReason, exitErr string
	timeoutNow := func() bool {
		if vmm.timedOut.Load() || (!deadline.IsZero() && time.Now().After(deadline)) {
			exitReason = "timeout"
			exitErr = "timed out before guest exit"
			return true
		}
		return false
	}
	for {
		if m := sink.Marker(); m != "" {
			result.Marker = m
			exitReason = "stop-marker"
			break
		}
		if timeoutNow() {
			break
		}
		if reason, errText, ok := vmm.takeGuestExit(); ok {
			exitReason, exitErr = reason, errText
			break
		}
		if vmm.stop.Load() {
			exitReason = "stopped"
			break
		}
		// KVM_RUN explicitly requires the ioctl argument to be zero; the
		// run structure is the shared mmap on the vCPU fd.
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(bsp.fd), kvmRun, 0)
		vmm.counters.vcpuExits.Add(1)
		if errno == unix.EINTR || errno == unix.EAGAIN {
			if timeoutNow() {
				break
			}
			if reason, errText, ok := vmm.takeGuestExit(); ok {
				exitReason, exitErr = reason, errText
				break
			}
			if vmm.stop.Load() {
				exitReason = "stopped"
				break
			}
			continue
		}
		if errno != 0 {
			exitReason = "ioctl-error"
			exitErr = fmt.Sprintf("KVM_RUN: %v", errno)
			break
		}
		reason := binary.LittleEndian.Uint32(bsp.runMem[kvmRunExitReasonOffset:])
		var stop bool
		exitReason, exitErr, stop = vmm.handleExit(bsp.runMem, reason)
		if stop {
			break
		}
	}

	vmm.stop.Store(true)
	vmm.wakeAll()
	apsDone := make(chan struct{})
	go func() {
		apWG.Wait()
		close(apsDone)
	}()
	for waiting := true; waiting; {
		select {
		case <-apsDone:
			waiting = false
		case <-time.After(10 * time.Millisecond):
			vmm.wakeAll()
		}
	}

	result.BootDuration = time.Since(bootStart)
	result.TotalDuration = time.Since(start)
	result.ExitReason = exitReason
	result.Error = exitErr
	result.VCPUExits = vmm.counters.vcpuExits.Load()
	result.IOExits = vmm.counters.ioExits.Load()
	result.MMIOExits = vmm.counters.mmioExits.Load()
	result.HLTExits = vmm.counters.hltExits.Load()
	result.SerialBytes = sink.Bytes()
	if err := sink.Flush(); err != nil && result.Error == "" {
		result.Error = fmt.Sprintf("flush serial: %v", err)
	}
	return result, nil
}

func prepareBoot(cfg bootConfig, mem, kernel, initrd []byte) (kernelLoad, bootParams, cmdline, initrdAddr uint64, err error) {
	layout, err := layoutGuestMemory(cfg.MemoryBytes)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if uint64(len(mem)) < layout.mapEnd {
		return 0, 0, 0, 0, fmt.Errorf("guest RAM mapping is %d bytes, need %d", len(mem), layout.mapEnd)
	}
	if len(kernel) < 0x400 || string(kernel[0x202:0x206]) != "HdrS" {
		return 0, 0, 0, 0, errors.New("kernel is not an x86 bzImage (missing HdrS)")
	}
	version := binary.LittleEndian.Uint16(kernel[0x206:])
	if version < 0x0205 {
		return 0, 0, 0, 0, fmt.Errorf("boot protocol %#x is too old", version)
	}
	setupSects := uint64(kernel[0x1f1])
	if setupSects == 0 {
		setupSects = 4
	}
	setupBytes := (setupSects + 1) * 512
	if setupBytes >= uint64(len(kernel)) {
		return 0, 0, 0, 0, errors.New("invalid bzImage setup size")
	}
	kernelLoad = 0x100000
	const bootParamsAddr = 0x7000
	const cmdlineAddr = 0x20000
	if bootParamsAddr+4096 > layout.lowEnd {
		return 0, 0, 0, 0, errors.New("guest memory too small for boot params")
	}
	if cmdlineAddr+uint64(len(cfg.Cmdline)+1) > layout.lowEnd {
		return 0, 0, 0, 0, errors.New("guest memory too small for cmdline")
	}
	payload := kernel[setupBytes:]
	if kernelLoad+uint64(len(payload)) > layout.lowEnd {
		return 0, 0, 0, 0, fmt.Errorf("kernel payload %d bytes does not fit in %d bytes of low guest RAM", len(payload), layout.lowEnd)
	}
	copy(mem[kernelLoad:], payload)

	params := mem[bootParamsAddr : bootParamsAddr+4096]
	// Copy the setup_header from the bzImage into a clean boot_params block.
	// sizeof(struct setup_header) is 0x7b bytes; 0x1f1..0x26c.
	copy(params[0x1f1:0x26c], kernel[0x1f1:0x26c])
	put8 := func(off int, v uint8) { params[off] = v }
	put32 := func(off int, v uint32) { binary.LittleEndian.PutUint32(params[off:], v) }
	put64 := func(off int, v uint64) { binary.LittleEndian.PutUint64(params[off:], v) }

	put32(0x1e0, uint32(cfg.MemoryBytes>>10)) // alt_mem_k
	put8(0x1ef, 0)                            // sentinel: boot_params is valid
	put8(0x210, 0xff)                         // type_of_loader: unknown
	put8(0x211, 0x01)                         // LOADED_HIGH, no KASLR
	put32(0x214, uint32(kernelLoad))          // code32_start
	if len(initrd) > 0 {
		initrdSize := uint64(len(initrd))
		// Keep the initrd below the kernel's advertised initrd_addr_max and
		// inside the low RAM region, even when high memory is present.
		initrdTop := layout.lowEnd
		const defaultInitrdAddrMax = 0x7fffffff
		if initrdTop > defaultInitrdAddrMax {
			initrdTop = defaultInitrdAddrMax
		}
		if initrdSize+0x100000 >= initrdTop {
			return 0, 0, 0, 0, fmt.Errorf("initrd %d bytes does not fit in %d bytes of low guest RAM", len(initrd), layout.lowEnd)
		}
		initrdAddr = (initrdTop - initrdSize - 4096) &^ 0xfff
		if initrdAddr < kernelLoad+uint64(len(payload)) {
			return 0, 0, 0, 0, errors.New("initrd overlaps kernel in low guest RAM")
		}
		copy(mem[initrdAddr:], initrd)
		put32(0x218, uint32(initrdAddr))
		put32(0x21c, uint32(len(initrd)))
		put32(0x0c0, uint32(initrdAddr>>32))
		put32(0x0c4, uint32(uint64(len(initrd))>>32))
	}
	put32(0x228, cmdlineAddr)
	put32(0x238, uint32(len(cfg.Cmdline)+1))
	put32(0x0c8, 0)
	copy(mem[cmdlineAddr:], cfg.Cmdline)
	mem[cmdlineAddr+uint64(len(cfg.Cmdline))] = 0

	// E820: conventional memory, two reserved holes, low usable RAM, and (for
	// guests above 3 GiB) the 3-4 GiB PCI hole plus high usable RAM.
	type e820Entry struct {
		addr, size uint64
		typ        uint32
	}
	var entries []e820Entry
	entries = append(entries,
		e820Entry{0, 0x9fc00, 1},
		e820Entry{0x9fc00, 0xa0000 - 0x9fc00, 2},
		e820Entry{0xf0000, 0x100000 - 0xf0000, 2},
		e820Entry{0x100000, layout.lowEnd - 0x100000, 1},
	)
	if layout.highEnd > 0 {
		entries = append(entries,
			e820Entry{layout.lowEnd, guestHighMemory - layout.lowEnd, 2},
			e820Entry{guestHighMemory, layout.highEnd - guestHighMemory, 1},
		)
	}
	put8(0x1e8, uint8(len(entries)))
	for i, e := range entries {
		off := 0x2d0 + i*20
		put64(off, e.addr)
		put64(off+8, e.size)
		put32(off+16, e.typ)
	}
	if err := writeMPTable(mem, cfg.CPUs); err != nil {
		return 0, 0, 0, 0, err
	}
	return kernelLoad, bootParamsAddr, cmdlineAddr, initrdAddr, nil
}

func setSupportedCPUID(kvm, vcpu uintptr, apicID uint32) error {
	const maxEntries = 256
	const entrySize = 40
	buf := make([]byte, 8+maxEntries*entrySize)
	binary.LittleEndian.PutUint32(buf[:4], maxEntries)
	if _, err := ioctlPtr(kvm, kvmGetSupportedCpuid, unsafe.Pointer(&buf[0])); err != nil {
		return fmt.Errorf("KVM_GET_SUPPORTED_CPUID: %w", err)
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	for i := 0; i < count && i < maxEntries; i++ {
		off := 8 + i*entrySize
		if binary.LittleEndian.Uint32(buf[off:]) != 1 {
			continue
		}
		// CPUID.1:EBX[31:24] is the initial local APIC ID. KVM may also
		// maintain this per vCPU, but set it explicitly so CPUID and the MP
		// table agree for every processor.
		ebx := binary.LittleEndian.Uint32(buf[off+16:])
		ebx = (ebx & 0x00ffffff) | (apicID << 24)
		binary.LittleEndian.PutUint32(buf[off+16:], ebx)
		break
	}
	if _, err := ioctlPtr(vcpu, kvmSetCpuid2, unsafe.Pointer(&buf[0])); err != nil {
		return fmt.Errorf("KVM_SET_CPUID2: %w", err)
	}
	return nil
}

func setupBSP(vcpu int, kernelLoad, bootParams uint64) error {
	var regs kvmRegs
	if _, err := ioctlPtr(uintptr(vcpu), kvmGetRegs, unsafe.Pointer(&regs)); err != nil {
		return fmt.Errorf("KVM_GET_REGS: %w", err)
	}
	regs.RIP = kernelLoad
	regs.RSI = bootParams
	regs.RSP = bootParams + 0x1e8
	regs.RFLAGS = 0x2
	if _, err := ioctlPtr(uintptr(vcpu), kvmSetRegs, unsafe.Pointer(&regs)); err != nil {
		return fmt.Errorf("KVM_SET_REGS: %w", err)
	}

	var sregs kvmSRegs
	if _, err := ioctlPtr(uintptr(vcpu), kvmGetSRegs, unsafe.Pointer(&sregs)); err != nil {
		return fmt.Errorf("KVM_GET_SREGS: %w", err)
	}
	code := kvmSegment{
		Base: 0, Limit: 0xffffffff, Selector: 0x10, Type: 0xb,
		Present: 1, DPL: 0, DB: 1, S: 1, L: 0, G: 1,
	}
	data := kvmSegment{
		Base: 0, Limit: 0xffffffff, Selector: 0x18, Type: 0x3,
		Present: 1, DPL: 0, DB: 1, S: 1, L: 0, G: 1,
	}
	sregs.CS = code
	sregs.DS, sregs.ES, sregs.FS, sregs.GS, sregs.SS = data, data, data, data, data
	sregs.GDT = kvmDTable{}
	sregs.IDT = kvmDTable{}
	sregs.CR0 = 0x60000011 // PE|ET plus cache-disable bits from reset
	sregs.CR2 = 0
	sregs.CR3 = 0
	sregs.CR4 = 0
	sregs.CR8 = 0
	sregs.EFER = 0
	if _, err := ioctlPtr(uintptr(vcpu), kvmSetSRegs, unsafe.Pointer(&sregs)); err != nil {
		return fmt.Errorf("KVM_SET_SREGS: %w", err)
	}
	return nil
}

func handleIOExit(run []byte, sink *serialSink) {
	direction := run[kvmRunIOOffset]
	size := uint64(run[kvmRunIOOffset+1])
	port := binary.LittleEndian.Uint16(run[kvmRunIOOffset+2:])
	count := binary.LittleEndian.Uint32(run[kvmRunIOOffset+4:])
	dataOffset := binary.LittleEndian.Uint64(run[kvmRunIOOffset+8:])
	if size == 0 || dataOffset == 0 || dataOffset+size*uint64(count) > uint64(len(run)) {
		return
	}
	data := run[dataOffset : dataOffset+size*uint64(count)]
	for i := uint32(0); i < count; i++ {
		idx := i * uint32(size)
		b := data[idx]
		if direction == kvmExitIOOut {
			if isSerialPort(port) {
				switch port {
				case 0x3f8:
					sink.write(b)
				}
			}
			continue
		}
		if isSerialPort(port) {
			data[idx] = serialRead(port)
		} else if port == 0x70 || port == 0x71 {
			// A minimal RTC/CMOS stub keeps the kernel's RTC probe quick;
			// returning all-ones makes it wait for a timeout.
			for j := uint32(0); j < uint32(size); j++ {
				data[idx+j] = 0
			}
		} else {
			// Unclaimed I/O reads return all-ones. This is what firmware
			// and other VMMs expose, and it lets legacy probes such as
			// i8042 fail fast instead of timing out.
			for j := uint32(0); j < uint32(size); j++ {
				data[idx+j] = 0xff
			}
		}
	}
}

func isSerialPort(port uint16) bool {
	return port >= 0x3f8 && port <= 0x3ff
}

func serialRead(port uint16) byte {
	switch port {
	case 0x3f8: // RBR/THR/DLL
		return 0
	case 0x3f9, 0x3fb, 0x3fc, 0x3ff: // IER/LCR/MCR/SCR
		return 0
	case 0x3fa: // IIR
		return 0x01 // no pending interrupt
	case 0x3fd: // LSR
		return 0x60 // THRE | TEMT
	case 0x3fe: // MSR
		return 0xb0
	default:
		return 0
	}
}
