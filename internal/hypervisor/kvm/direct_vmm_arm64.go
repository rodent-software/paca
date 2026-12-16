//go:build linux && arm64

package kvm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	directVsockBase = arm64VirtioBase
	directVsockIRQ  = 5
	directFSBase    = arm64VirtioBase + 0x1000
	directFSIRQBase = 6
	directMaxIRQ    = 15
	maxDirectCPUs   = arm64MaxCPUs

	kvmCheckExtension     = 0xAE03
	kvmGetOneReg          = 0x4010AEAB
	kvmSetOneReg          = 0x4010AEAC
	kvmARMCPUInit         = 0x4020AEAE
	kvmARMPreferredTarget = 0x8020AEAF
	kvmCreateDeviceIoctl  = 0xC00CAEE0
	kvmSetDeviceAttr      = 0x4018AEE1

	kvmCapARMVMIPASize = 165

	kvmDevTypeArmVGICV3         = 7
	kvmVGICGroupAddr            = 0
	kvmVGICGroupNrIRQs          = 3
	kvmVGICGroupCtrl            = 4
	kvmVGICAddrTypeDist         = 2
	kvmVGICAddrTypeRedistRegion = 5
	kvmVGICCtrlInit             = 0

	kvmARMCPUFeaturePowerOff = 0
	kvmARMCPUFeaturePSCI02   = 2

	kvmARMExceptionExit = 28 // KVM_EXIT_ARM_NISV

	kvmRegARM64   = 0x6000000000000000
	kvmRegSizeU64 = 0x0030000000000000
	kvmRegARMCore = 0x0010 << 16

	arm64CoreRegX0Offset     = 0
	arm64CoreRegPCOffset     = 256
	arm64CoreRegPstateOffset = 264
	arm64EL1hPstate          = 0x3c5 // EL1h, DAIF masked
)

type kvmOneReg struct {
	ID   uint64
	Addr uint64
}

type kvmVCPUInit struct {
	Target   uint32
	Features [7]uint32
}

type kvmCreateDevice struct {
	Type  uint32
	FD    uint32
	Flags uint32
}

type kvmDeviceAttr struct {
	Flags uint32
	Group uint32
	Attr  uint64
	Addr  uint64
}

type arm64VMMRuntime struct {
	sink   *serialSink
	blkdev *virtioBlockDevice
	fsdevs []*virtioFSDevice
	vsock  *vsockDevice
	uart   *pl011Device
	vcpus  []*vcpuState

	counters vmmCounters
	stop     atomic.Bool
	timedOut atomic.Bool

	exitMu          sync.Mutex
	guestExitReason string
	guestExitErr    string
}

func appendDeviceBootArgs(cmdline string, _ []fsConfig, _ uint64, _ uint32) string {
	return cmdline
}

func (s *arm64VMMRuntime) wakeAll() {
	pid := os.Getpid()
	for _, v := range s.vcpus {
		if tid := v.tid.Load(); tid > 0 {
			_ = unix.Tgkill(pid, int(tid), syscall.SIGUSR1)
		}
	}
}

func (s *arm64VMMRuntime) setGuestExit(reason, errText string) {
	s.exitMu.Lock()
	if s.guestExitReason == "" {
		s.guestExitReason = reason
		s.guestExitErr = errText
	}
	s.exitMu.Unlock()
	s.stop.Store(true)
	s.wakeAll()
}

func (s *arm64VMMRuntime) takeGuestExit() (string, string, bool) {
	s.exitMu.Lock()
	defer s.exitMu.Unlock()
	if s.guestExitReason == "" {
		return "", "", false
	}
	return s.guestExitReason, s.guestExitErr, true
}

func (s *arm64VMMRuntime) handleExit(run []byte, reason uint32) (exitReason, exitErr string, stop bool) {
	switch reason {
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
		} else if s.uart != nil && s.uart.inRange(addr, uint64(length)) {
			s.uart.handleMMIO(addr-s.uart.base, data[:length], write)
		} else if !write {
			for i := uint32(0); i < length; i++ {
				data[i] = 0
			}
		}
	case kvmExitIRQWindowOpen, kvmExitIntr:
		// Re-enter the guest.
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
	case kvmARMExceptionExit:
		esr := binary.LittleEndian.Uint64(run[kvmRunMMIOOffset:])
		ipa := binary.LittleEndian.Uint64(run[kvmRunMMIOOffset+8:])
		return "arm-nisv", fmt.Sprintf("KVM_EXIT_ARM_NISV esr_iss=%#x fault_ipa=%#x", esr, ipa), true
	default:
		return fmt.Sprintf("exit-%d", reason), fmt.Sprintf("unhandled KVM exit reason %d", reason), true
	}
	return "", "", false
}

func (s *arm64VMMRuntime) runAP(v *vcpuState, wg *sync.WaitGroup) {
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

func arm64CoreRegID(byteOffset uint64) uint64 {
	return kvmRegARM64 | kvmRegSizeU64 | kvmRegARMCore | (byteOffset / 4)
}

func setArm64OneReg(fd int, id uint64, value uint64) error {
	reg := kvmOneReg{ID: id, Addr: uint64(uintptr(unsafe.Pointer(&value)))}
	_, err := ioctlPtr(uintptr(fd), kvmSetOneReg, unsafe.Pointer(&reg))
	runtime.KeepAlive(&value)
	if err != nil {
		return fmt.Errorf("KVM_SET_ONE_REG %#x: %w", id, err)
	}
	return nil
}

func setArm64GICDeviceAttr(gicFd int, group uint32, attr uint64, value unsafe.Pointer) error {
	devAttr := kvmDeviceAttr{Group: group, Attr: attr, Addr: uint64(uintptr(value))}
	_, err := ioctlPtr(uintptr(gicFd), kvmSetDeviceAttr, unsafe.Pointer(&devAttr))
	runtime.KeepAlive(value)
	if err != nil {
		return fmt.Errorf("KVM_SET_DEVICE_ATTR group=%d attr=%#x: %w", group, attr, err)
	}
	return nil
}

func setupArm64GIC(vm uintptr, cpus int, distBase, redistBase uint64) (int, error) {
	device := kvmCreateDevice{Type: kvmDevTypeArmVGICV3, FD: ^uint32(0)}
	if _, err := ioctlPtr(vm, kvmCreateDeviceIoctl, unsafe.Pointer(&device)); err != nil {
		return -1, fmt.Errorf("KVM_CREATE_DEVICE VGICv3: %w", err)
	}
	if device.FD == ^uint32(0) || int32(device.FD) < 0 {
		return -1, errors.New("KVM_CREATE_DEVICE VGICv3 returned no fd")
	}
	gicFd := int(device.FD)
	ok := false
	defer func() {
		if !ok {
			_ = unix.Close(gicFd)
		}
	}()
	var nrIRQs uint32 = 256
	if err := setArm64GICDeviceAttr(gicFd, kvmVGICGroupNrIRQs, 0, unsafe.Pointer(&nrIRQs)); err != nil {
		return -1, err
	}
	dist := distBase
	if err := setArm64GICDeviceAttr(gicFd, kvmVGICGroupAddr, kvmVGICAddrTypeDist, unsafe.Pointer(&dist)); err != nil {
		return -1, err
	}
	redist := (uint64(cpus) << 52) | (((redistBase >> 16) & 0xffffffffffff) << 16)
	if err := setArm64GICDeviceAttr(gicFd, kvmVGICGroupAddr, kvmVGICAddrTypeRedistRegion, unsafe.Pointer(&redist)); err != nil {
		return -1, err
	}
	if err := setArm64GICDeviceAttr(gicFd, kvmVGICGroupCtrl, kvmVGICCtrlInit, nil); err != nil {
		return -1, err
	}
	ok = true
	return gicFd, nil
}

func copyArm64GuestMemory(mem []byte, guestAddr uint64, data []byte) error {
	if guestAddr < arm64RAMBase {
		return fmt.Errorf("guest address %#x is below RAM base", guestAddr)
	}
	off := guestAddr - arm64RAMBase
	if off > uint64(len(mem)) || uint64(len(data)) > uint64(len(mem))-off {
		return fmt.Errorf("guest range %#x+%d is outside RAM", guestAddr, len(data))
	}
	copy(mem[off:off+uint64(len(data))], data)
	return nil
}

func alignUp64(value, align uint64) uint64 {
	return (value + align - 1) &^ (align - 1)
}

func runBareKVM(cfg bootConfig) (bootResult, error) {
	start := time.Now()
	var result bootResult
	result.ExitReason = "unknown"

	if cfg.CPUs == 0 {
		cfg.CPUs = 1
	}
	if cfg.CPUs < 0 || cfg.CPUs > arm64MaxCPUs {
		return result, fmt.Errorf("arm64 VMM supports 1-%d CPUs, got %d", arm64MaxCPUs, cfg.CPUs)
	}
	if cfg.MemoryBytes == 0 {
		cfg.MemoryBytes = 512 << 20
	}
	if cfg.MemoryBytes < 2<<20 || cfg.MemoryBytes > maxGuestMemory {
		return result, fmt.Errorf("invalid guest memory size %d", cfg.MemoryBytes)
	}
	ramEnd := arm64RAMBase + cfg.MemoryBytes
	if ramEnd < arm64RAMBase {
		return result, errors.New("guest memory range overflows")
	}

	kernel, err := os.ReadFile(cfg.KernelPath)
	if err != nil {
		return result, fmt.Errorf("read kernel: %w", err)
	}
	if len(kernel) < 64 || binary.LittleEndian.Uint32(kernel[56:60]) != 0x644d5241 {
		return result, errors.New("kernel is not an uncompressed arm64 Image (missing ARM\\x64 header; use the arm64 Image, not the EFI zboot vmlinuz)")
	}
	flags := binary.LittleEndian.Uint64(kernel[24:32])
	if flags&1 != 0 {
		return result, errors.New("big-endian arm64 kernel images are not supported")
	}
	textOffset := binary.LittleEndian.Uint64(kernel[8:16])
	imageSize := binary.LittleEndian.Uint64(kernel[16:24])
	if imageSize == 0 {
		imageSize = uint64(len(kernel))
	}
	loadOffset := textOffset
	if loadOffset < 4<<10 {
		loadOffset += 2 << 20
	}
	kernelLoad := arm64RAMBase + loadOffset
	if kernelLoad+kernelImageSpan(kernel, imageSize) > ramEnd {
		return result, fmt.Errorf("kernel image (%#x+%d) does not fit in guest RAM", kernelLoad, kernelImageSpan(kernel, imageSize))
	}
	var initrd []byte
	if cfg.InitrdPath != "" {
		initrd, err = os.ReadFile(cfg.InitrdPath)
		if err != nil {
			return result, fmt.Errorf("read initrd: %w", err)
		}
	}

	var mem []byte
	memFD := -1
	if len(cfg.FSConfigs) > 0 {
		memFD, err = unix.MemfdCreate("paca-guest", unix.MFD_CLOEXEC)
		if err != nil {
			return result, fmt.Errorf("memfd guest RAM: %w", err)
		}
		defer unix.Close(memFD)
		if err := unix.Ftruncate(memFD, int64(cfg.MemoryBytes)); err != nil {
			return result, fmt.Errorf("size memfd guest RAM: %w", err)
		}
		mem, err = unix.Mmap(memFD, 0, int(cfg.MemoryBytes), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	} else {
		mem, err = unix.Mmap(-1, 0, int(cfg.MemoryBytes), unix.PROT_READ|unix.PROT_WRITE,
			unix.MAP_PRIVATE|unix.MAP_ANONYMOUS|unix.MAP_NORESERVE)
	}
	if err != nil {
		return result, fmt.Errorf("mmap guest RAM: %w", err)
	}
	defer unix.Munmap(mem)

	if err := copyArm64GuestMemory(mem, kernelLoad, kernel); err != nil {
		return result, err
	}

	initrdStart, initrdEnd := uint64(0), uint64(0)
	initrdBase := arm64RAMBase + minUint64(cfg.MemoryBytes/2, 128<<20)
	if len(initrd) > 0 {
		initrdStart = initrdBase
		kernelEnd := kernelLoad + kernelImageSpan(kernel, imageSize)
		if initrdStart < kernelEnd {
			initrdStart = kernelEnd
		}
		initrdStart = alignUp64(initrdStart, 4096)
		initrdEnd = initrdStart + uint64(len(initrd))
		if initrdEnd > ramEnd {
			return result, fmt.Errorf("initrd (%d bytes) does not fit in guest RAM", len(initrd))
		}
		if err := copyArm64GuestMemory(mem, initrdStart, initrd); err != nil {
			return result, err
		}
	}
	dtbAddr := alignUp64(maxUint64(initrdBase, initrdEnd), 2<<20)
	if dtbAddr < kernelLoad+kernelImageSpan(kernel, imageSize) {
		dtbAddr = alignUp64(kernelLoad+kernelImageSpan(kernel, imageSize), 2<<20)
	}
	if dtbAddr >= ramEnd {
		return result, errors.New("no room for the device tree in guest RAM")
	}

	var virtio []arm64VirtioNode
	if cfg.VsockEnabled {
		base := cfg.VsockBase
		if base == 0 {
			base = directVsockBase
		}
		irq := cfg.VsockIRQ
		if irq == 0 {
			irq = directVsockIRQ
		}
		virtio = append(virtio, arm64VirtioNode{Base: base, IRQ: irq})
	}
	for i := range cfg.FSConfigs {
		base := cfg.FSConfigs[i].Base
		if base == 0 {
			base = directFSBase + uint64(i)*0x1000
		}
		irq := cfg.FSConfigs[i].IRQ
		if irq == 0 {
			irq = directFSIRQBase + uint32(i)
		}
		virtio = append(virtio, arm64VirtioNode{Base: base, IRQ: irq})
	}
	if cfg.DiskPath != "" {
		base := cfg.DiskBase
		if base == 0 {
			base = directFSBase + uint64(len(cfg.FSConfigs))*0x1000
		}
		irq := cfg.DiskIRQ
		if irq == 0 {
			irq = directFSIRQBase + uint32(len(cfg.FSConfigs))
		}
		virtio = append(virtio, arm64VirtioNode{Base: base, IRQ: irq})
	}
	dtb, err := buildArm64DTB(arm64DTBConfig{
		MemoryBase:    arm64RAMBase,
		MemoryBytes:   cfg.MemoryBytes,
		CPUs:          cfg.CPUs,
		Cmdline:       cfg.Cmdline,
		InitrdStart:   initrdStart,
		InitrdEnd:     initrdEnd,
		GICDistBase:   arm64GICDistBase,
		GICRedistBase: arm64GICRedistBase,
		UARTBase:      arm64UARTBase,
		Virtio:        virtio,
	})
	if err != nil {
		return result, err
	}
	if dtbAddr+uint64(len(dtb)) > ramEnd {
		return result, errors.New("device tree does not fit in guest RAM")
	}
	if err := copyArm64GuestMemory(mem, dtbAddr, dtb); err != nil {
		return result, err
	}
	result.LoadDuration = time.Since(start)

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
	if ipaBits, err := ioctl(uintptr(kvm), kvmCheckExtension, kvmCapARMVMIPASize); err == nil && ipaBits > 0 && ipaBits < 64 {
		if ramEnd > uint64(1)<<uint(ipaBits) {
			return result, fmt.Errorf("guest physical address %#x exceeds host KVM IPA limit %d bits", ramEnd, ipaBits)
		}
	}

	vm, err := ioctl(uintptr(kvm), kvmCreateVM, 0)
	if err != nil {
		return result, fmt.Errorf("KVM_CREATE_VM: %w", err)
	}
	defer unix.Close(int(vm))

	region := userspaceMemoryRegion{
		Slot:          0,
		GuestPhysAddr: arm64RAMBase,
		MemorySize:    cfg.MemoryBytes,
		UserspaceAddr: uint64(uintptr(unsafe.Pointer(&mem[0]))),
	}
	if _, err := ioctlPtr(vm, kvmSetUserMemoryRegion, unsafe.Pointer(&region)); err != nil {
		return result, fmt.Errorf("KVM_SET_USER_MEMORY_REGION: %w", err)
	}

	var vsock *vsockDevice
	if cfg.VsockEnabled {
		base := cfg.VsockBase
		if base == 0 {
			base = directVsockBase
		}
		irq := cfg.VsockIRQ
		if irq == 0 {
			irq = directVsockIRQ
		}
		cid := cfg.VsockCID
		if cid == 0 {
			cid = 3
		}
		vsock = newVsockDevice(mem, arm64RAMBase, int(vm), base, irq, cid)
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
			diskBase = directFSBase + uint64(len(cfg.FSConfigs))*0x1000
		}
		diskIRQ := cfg.DiskIRQ
		if diskIRQ == 0 {
			diskIRQ = directFSIRQBase + uint32(len(cfg.FSConfigs))
		}
		blkdev, err = newVirtioBlockDevice(mem, arm64RAMBase, file, int(vm), diskBase, diskIRQ, cfg.DiskReadOnly)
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
			base = directFSBase + uint64(i)*0x1000
		}
		irq := fsCfg.IRQ
		if irq == 0 {
			irq = directFSIRQBase + uint32(i)
		}
		fsdev, err := newVirtioFSDevice(mem, arm64RAMBase, memFD, int(vm), base, irq, fsCfg.Tag, fsCfg.SocketPath)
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
	var preferred kvmVCPUInit
	if _, err := ioctlPtr(vm, kvmARMPreferredTarget, unsafe.Pointer(&preferred)); err != nil {
		return result, fmt.Errorf("KVM_ARM_PREFERRED_TARGET: %w", err)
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
		init := kvmVCPUInit{Target: preferred.Target}
		init.Features[0] |= 1 << kvmARMCPUFeaturePSCI02
		if i > 0 {
			init.Features[0] |= 1 << kvmARMCPUFeaturePowerOff
		}
		if _, err := ioctlPtr(fd, kvmARMCPUInit, unsafe.Pointer(&init)); err != nil {
			_ = unix.Close(int(fd))
			return result, fmt.Errorf("KVM_ARM_VCPU_INIT %d: %w", i, err)
		}
		if i == 0 {
			if err := setArm64OneReg(int(fd), arm64CoreRegID(arm64CoreRegX0Offset), dtbAddr); err != nil {
				_ = unix.Close(int(fd))
				return result, err
			}
			if err := setArm64OneReg(int(fd), arm64CoreRegID(arm64CoreRegPCOffset), kernelLoad); err != nil {
				_ = unix.Close(int(fd))
				return result, err
			}
			if err := setArm64OneReg(int(fd), arm64CoreRegID(arm64CoreRegPstateOffset), arm64EL1hPstate); err != nil {
				_ = unix.Close(int(fd))
				return result, err
			}
		}
		runMem, err := unix.Mmap(int(fd), 0, int(runSize), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			_ = unix.Close(int(fd))
			return result, fmt.Errorf("mmap kvm_run %d: %w", i, err)
		}
		vcpus = append(vcpus, &vcpuState{id: i, fd: int(fd), runMem: runMem})
	}

	gicFd, err := setupArm64GIC(vm, cfg.CPUs, arm64GICDistBase, arm64GICRedistBase)
	if err != nil {
		return result, err
	}
	defer unix.Close(gicFd)

	sink := newSerialSink(cfg.Serial, cfg.StopMarkers)
	uart := newPL011Device(arm64UARTBase, sink)
	vmm := &arm64VMMRuntime{
		sink:   sink,
		blkdev: blkdev,
		fsdevs: fsdevs,
		vsock:  vsock,
		uart:   uart,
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

func kernelImageSpan(kernel []byte, imageSize uint64) uint64 {
	if imageSize < uint64(len(kernel)) {
		return uint64(len(kernel))
	}
	return imageSize
}

func minUint64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}
