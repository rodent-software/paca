//go:build linux && amd64

// Command windows-kvm is a spike for issue #158: booting OVMF/EFI guests on
// Paca's direct /dev/kvm VMM without QEMU. It is intentionally standalone and
// experimental; see docs/spikes/direct-kvm-windows.md.
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	kvmGetAPIVersion       = 0xAE00
	kvmCreateVM            = 0xAE01
	kvmGetVcpuMmapSize     = 0xAE04
	kvmCreateVCPU          = 0xAE41
	kvmSetUserMemoryRegion = 0x4020AE46
	kvmSetTSSAddr          = 0xAE47
	kvmCreateIRQChip       = 0xAE60
	kvmCreatePIT2          = 0x4040AE77
	kvmGetRegs             = 0x8090AE81
	kvmSetRegs             = 0x4090AE82
	kvmGetSRegs            = 0x8138AE83
	kvmSetSRegs            = 0x4138AE84
	kvmSetCpuid2           = 0x4008AE90
	kvmGetSupportedCpuid   = 0xC008AE05
	kvmRun                 = 0xAE80
	kvmGetLAPIC            = 0x8400AE8E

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
	kvmExitIOOut         = 1
	kvmIRQLine           = 0x4008AE61
	kvmRunIOOffset       = 32
	kvmRunMMIOOffset     = 32
	kvmMMIODataOffset    = 8
	kvmMMIOLenOffset     = 16
	kvmMMIOWriteOff      = 20

	ovmfFirmwareBase = 0xffc00000
	ovmfFirmwareSize = 4 << 20
	ovmfCodeAlign    = 0x40
	ovmfAliasBase    = 0xe0000
	ovmfAliasSize    = 0x20000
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

type userspaceMemoryRegion struct {
	Slot          uint32
	Flags         uint32
	GuestPhysAddr uint64
	MemorySize    uint64
	UserspaceAddr uint64
}

type pitConfig struct {
	Flags uint32
	Pad   [15]uint32
}

type kvmIRQLevel struct {
	Irq   uint32
	Level uint32
}

func setIRQLine(vmFd uintptr, irq, level uint32) error {
	if vmFd == 0 {
		return nil
	}
	line := kvmIRQLevel{Irq: irq, Level: level}
	_, err := ioctlPtr(vmFd, kvmIRQLine, unsafe.Pointer(&line))
	return err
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

type config struct {
	ovmfCode    string
	ovmfVars    string
	ovmfVarsOut string
	kernel      string
	initrd      string
	cmdline     string
	fwcfgTree   string
	memMB       uint64
	cpus        int
	timeout     time.Duration
	serialPath  string
	pflashTrace string
	verbose     bool
	dumpRAM     bool
	stopMarker  string
	diskPath    string
	diskOverlay string
	diskCommit  string
	swtpmSocket string
	vsockPort   uint
	vsockCID    uint64
	netDevice   bool
	netTestPort int
}

func main() {
	var cfg config
	flag.StringVar(&cfg.ovmfCode, "ovmf-code", "/usr/share/OVMF/OVMF_CODE_4M.fd", "OVMF code pflash image")
	flag.StringVar(&cfg.ovmfVars, "ovmf-vars", "/usr/share/OVMF/OVMF_VARS_4M.fd", "OVMF vars pflash image")
	flag.StringVar(&cfg.ovmfVarsOut, "ovmf-vars-out", "", "write the updated OVMF variable store here on exit")
	flag.StringVar(&cfg.kernel, "kernel", ".build/linux-guest/vmlinuz", "EFI-stub kernel blob")
	flag.StringVar(&cfg.initrd, "initrd", ".build/linux-guest/paca-initramfs.cpio.gz", "initrd blob")
	flag.StringVar(&cfg.cmdline, "cmdline", "console=ttyS0 rdinit=/init hpet=disable", "kernel command line")
	flag.StringVar(&cfg.fwcfgTree, "fwcfg-tree", "", "optional directory of reference fw_cfg files overriding built-ins")
	flag.Uint64Var(&cfg.memMB, "mem-mb", 512, "guest memory in MiB")
	flag.IntVar(&cfg.cpus, "cpus", 1, "vCPU count (spike only supports 1)")
	flag.DurationVar(&cfg.timeout, "timeout", 30*time.Second, "boot timeout")
	flag.StringVar(&cfg.serialPath, "serial", "/tmp/uefi-serial.log", "guest serial output file")
	flag.StringVar(&cfg.pflashTrace, "pflash-trace", "", "write pflash1 write trace here")
	flag.BoolVar(&cfg.verbose, "v", false, "log unhandled exits")
	flag.BoolVar(&cfg.dumpRAM, "dump-ram", false, "dump 0x1e000000..mem on timeout to /tmp/ovmf-ram.bin")
	flag.StringVar(&cfg.stopMarker, "stop-marker", "Run /init as init process", "stop successfully when this text appears on the guest serial console")
	flag.StringVar(&cfg.diskPath, "disk", "", "attach a raw disk as a modern virtio-blk-pci device")
	flag.StringVar(&cfg.diskOverlay, "disk-overlay", "", "use a new in-process copy-on-write overlay on top of -disk")
	flag.StringVar(&cfg.diskCommit, "disk-commit", "", "commit the merged -disk-overlay image to this path on exit")
	flag.StringVar(&cfg.swtpmSocket, "swtpm", "", "attach a TPM TIS device at 0x90000000 backed by this swtpm data socket")
	flag.UintVar(&cfg.vsockPort, "vsock-port", 0, "attach a modern virtio-vsock-pci device listening on this host port (0 disables)")
	flag.Uint64Var(&cfg.vsockCID, "vsock-cid", 3, "guest CID for the virtio-vsock-pci device")
	flag.BoolVar(&cfg.netDevice, "net", false, "attach a modern virtio-net-pci device bridged to the gVisor netstack")
	flag.IntVar(&cfg.netTestPort, "net-test-port", 0, "host 127.0.0.1 TCP echo port for the net proof (0 chooses a free port)")
	flag.Parse()
	if err := run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "uefi-spike:", err)
		os.Exit(1)
	}
}

func run(cfg config) error {
	if cfg.cpus != 1 {
		return errors.New("spike currently supports only -cpus 1")
	}
	if cfg.diskCommit != "" && cfg.diskOverlay == "" {
		return errors.New("-disk-commit requires -disk-overlay")
	}
	code, err := os.ReadFile(cfg.ovmfCode)
	if err != nil {
		return fmt.Errorf("read OVMF code: %w", err)
	}
	varsPath := cfg.ovmfVars
	if varsPath == "" {
		return errors.New("OVMF vars path is required")
	}
	vars, err := os.ReadFile(varsPath)
	if err != nil {
		return fmt.Errorf("read OVMF vars: %w", err)
	}
	if len(code)+len(vars) != ovmfFirmwareSize {
		return fmt.Errorf("OVMF code+vars is %d bytes, want %d", len(code)+len(vars), ovmfFirmwareSize)
	}
	if len(vars) < 0x1000 || len(code) < ovmfAliasSize {
		return errors.New("OVMF image is too small")
	}
	codeBase := uint64(ovmfFirmwareBase + len(vars))
	aliasOffset := len(code) - ovmfAliasSize

	serialFile, err := os.Create(cfg.serialPath)
	if err != nil {
		return fmt.Errorf("create serial log: %w", err)
	}
	defer serialFile.Close()
	var pflashTrace *os.File
	if cfg.pflashTrace != "" {
		pflashTrace, err = os.Create(cfg.pflashTrace)
		if err != nil {
			return err
		}
		defer pflashTrace.Close()
	}

	var tpmDev *tpmTISDevice
	if cfg.swtpmSocket != "" {
		tpmDev, err = newTPMTISDevice(cfg.swtpmSocket)
		if err != nil {
			return err
		}
		defer tpmDev.Close()
		cfg.cmdline = strings.TrimSpace(cfg.cmdline + " paca.tpm=1")
	}
	var netEcho *tcpEchoServer
	if cfg.netDevice {
		netEcho, err = startTCPEcho(cfg.netTestPort)
		if err != nil {
			return fmt.Errorf("net test echo: %w", err)
		}
		defer netEcho.Close()
		cfg.cmdline = strings.TrimSpace(fmt.Sprintf("%s paca.net_test_port=%d", cfg.cmdline, netEcho.port))
	}
	fw, err := newFWCFG(cfg, vars)
	if err != nil {
		return err
	}

	kvm, err := unix.Open("/dev/kvm", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open /dev/kvm: %w", err)
	}
	defer unix.Close(kvm)
	api, err := ioctl(uintptr(kvm), kvmGetAPIVersion, 0)
	if err != nil {
		return fmt.Errorf("KVM_GET_API_VERSION: %w", err)
	}
	if api != 12 {
		return fmt.Errorf("unexpected KVM API version %d", api)
	}
	vm, err := ioctl(uintptr(kvm), kvmCreateVM, 0)
	if err != nil {
		return fmt.Errorf("KVM_CREATE_VM: %w", err)
	}
	defer unix.Close(int(vm))

	memBytes := cfg.memMB << 20
	if memBytes < 2<<20 || memBytes > 3<<30 {
		return fmt.Errorf("spike supports 2 MiB..3 GiB low memory, got %d MiB", cfg.memMB)
	}
	guestRAM, err := unix.Mmap(-1, 0, int(memBytes), unix.PROT_READ|unix.PROT_WRITE,
		unix.MAP_PRIVATE|unix.MAP_ANONYMOUS|unix.MAP_NORESERVE)
	if err != nil {
		return fmt.Errorf("mmap guest RAM: %w", err)
	}
	defer unix.Munmap(guestRAM)

	regions := []userspaceMemoryRegion{
		{Slot: 0, GuestPhysAddr: 0, MemorySize: 0xa0000, UserspaceAddr: uint64(uintptr(unsafe.Pointer(&guestRAM[0])))},
		{Slot: 1, GuestPhysAddr: 0x100000, MemorySize: memBytes - 0x100000, UserspaceAddr: uint64(uintptr(unsafe.Pointer(&guestRAM[0x100000])))},
		{Slot: 2, GuestPhysAddr: codeBase, MemorySize: uint64(len(code)), UserspaceAddr: uint64(uintptr(unsafe.Pointer(&code[0])))},
		{Slot: 3, GuestPhysAddr: ovmfAliasBase, MemorySize: uint64(ovmfAliasSize), UserspaceAddr: uint64(uintptr(unsafe.Pointer(&code[aliasOffset])))},
	}
	for i := range regions {
		if _, err := ioctlPtr(vm, kvmSetUserMemoryRegion, unsafe.Pointer(&regions[i])); err != nil {
			return fmt.Errorf("KVM_SET_USER_MEMORY_REGION slot %d: %w", regions[i].Slot, err)
		}
	}
	_, _ = ioctl(vm, kvmSetTSSAddr, 0xfffbd000)
	if _, err := ioctl(vm, kvmCreateIRQChip, 0); err != nil {
		return fmt.Errorf("KVM_CREATE_IRQCHIP: %w", err)
	}
	pit := pitConfig{}
	if _, err := ioctlPtr(vm, kvmCreatePIT2, unsafe.Pointer(&pit)); err != nil {
		fmt.Fprintf(os.Stderr, "uefi-spike: KVM_CREATE_PIT2: %v\n", err)
	}

	runSize, err := ioctl(uintptr(kvm), kvmGetVcpuMmapSize, 0)
	if err != nil {
		return fmt.Errorf("KVM_GET_VCPU_MMAP_SIZE: %w", err)
	}
	vcpu, err := ioctl(vm, kvmCreateVCPU, 0)
	if err != nil {
		return fmt.Errorf("KVM_CREATE_VCPU: %w", err)
	}
	defer unix.Close(int(vcpu))
	runMem, err := unix.Mmap(int(vcpu), 0, int(runSize), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return fmt.Errorf("mmap kvm_run: %w", err)
	}
	defer unix.Munmap(runMem)
	if err := setSupportedCPUID(uintptr(kvm), vcpu, 0); err != nil {
		return err
	}
	if err := setupResetState(vcpu); err != nil {
		return err
	}

	pci := newPCIConfig()
	var virtioBlk *virtioPCIDevice
	var diskOverlay *overlayDisk
	if cfg.diskPath != "" {
		if cfg.diskOverlay != "" {
			baseFile, openErr := os.Open(cfg.diskPath)
			if openErr != nil {
				return fmt.Errorf("open base disk: %w", openErr)
			}
			defer baseFile.Close()
			baseDisk, wrapErr := newFileBlockDisk(baseFile)
			if wrapErr != nil {
				return fmt.Errorf("open base disk: %w", wrapErr)
			}
			diskOverlay, err = newOverlayDisk(baseDisk, cfg.diskOverlay, overlayDefaultCluster)
			if err != nil {
				return fmt.Errorf("disk overlay: %w", err)
			}
			defer diskOverlay.Close()
			virtioBlk, err = newVirtioBlockDisk(pci, guestRAM, vm, diskOverlay)
		} else {
			diskFile, openErr := os.OpenFile(cfg.diskPath, os.O_RDWR, 0)
			if openErr != nil {
				return fmt.Errorf("open disk: %w", openErr)
			}
			defer diskFile.Close()
			virtioBlk, err = newVirtioBlockPCIDevice(pci, guestRAM, vm, diskFile)
		}
		if err != nil {
			return fmt.Errorf("virtio-blk-pci: %w", err)
		}
	}
	var virtioVsock *virtioVsockPCIDevice
	if cfg.vsockPort != 0 {
		if uint64(cfg.vsockPort) > 0xffffffff {
			return fmt.Errorf("vsock port %d out of range", cfg.vsockPort)
		}
		virtioVsock, err = newVirtioVsockPCIDevice(pci, guestRAM, vm, cfg.vsockCID, uint32(cfg.vsockPort))
		if err != nil {
			return fmt.Errorf("virtio-vsock-pci: %w", err)
		}
	}
	var virtioNet *virtioNetPCIDevice
	if cfg.netDevice {
		virtioNet, err = newVirtioNetPCIDevice(pci, guestRAM, vm)
		if err != nil {
			return fmt.Errorf("virtio-net-pci: %w", err)
		}
	}
	m := &machine{
		cfg:         cfg,
		serial:      serialFile,
		memory:      guestRAM,
		fwcfg:       fw,
		vars:        newPFlash(vars),
		code:        code,
		codeBase:    codeBase,
		aliasBase:   ovmfAliasBase,
		aliasSize:   ovmfAliasSize,
		aliasStart:  aliasOffset,
		pci:         pci,
		tpm:         tpmDev,
		virtioBlk:   virtioBlk,
		virtioVsock: virtioVsock,
		virtioNet:   virtioNet,
		startTime:   time.Now(),
		seenIO:      map[string]int{},
		seenMMIO:    map[string]int{},
		pflashTrace: pflashTrace,
	}

	m.initCMOS()

	var stop atomic.Bool
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR1)
	defer signal.Stop(sigs)
	wakeCh := make(chan os.Signal, 1)
	signal.Notify(wakeCh, syscall.SIGUSR2)
	defer signal.Stop(wakeCh)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mainTID := unix.Gettid()
	var netBridge *netBridge
	if cfg.netDevice {
		wake := func() { _ = unix.Tgkill(os.Getpid(), mainTID, syscall.SIGUSR2) }
		netBridge, err = newNetBridge(virtioNet, wake)
		if err != nil {
			return fmt.Errorf("net bridge: %w", err)
		}
		defer netBridge.Close()
	}
	go func() {
		<-sigs
		stop.Store(true)
		_ = unix.Tgkill(os.Getpid(), mainTID, syscall.SIGUSR1)
	}()
	deadline := time.Now().Add(cfg.timeout)
	if cfg.timeout > 0 {
		go func() {
			time.Sleep(cfg.timeout)
			stop.Store(true)
			_ = unix.Tgkill(os.Getpid(), mainTID, syscall.SIGUSR1)
		}()
	}
	start := time.Now()
	exits := uint64(0)
	reasonCounts := map[uint32]uint64{}
	markerHit := false
	timedOut := false
	poweredOff := false
	for {
		select {
		case <-wakeCh:
		default:
		}
		if m.virtioNet != nil {
			m.virtioNet.pumpHostRx()
		}
		if m.powerOff.Load() {
			poweredOff = true
			break
		}
		if m.hitMarker.Load() {
			markerHit = true
			break
		}
		if stop.Load() || (!deadline.IsZero() && time.Now().After(deadline)) {
			if cfg.verbose {
				var regs kvmRegs
				if _, err := ioctlPtr(vcpu, kvmGetRegs, unsafe.Pointer(&regs)); err == nil {
					fmt.Fprintf(os.Stderr, "uefi-spike: timeout/stop RIP=%#x RSP=%#x\n", regs.RIP, regs.RSP)
				}
			}
			if cfg.dumpRAM && memBytes > 0x1e000000 {
				_ = os.WriteFile("/tmp/ovmf-ram.bin", guestRAM[0x1e000000:memBytes], 0o644)
			}
			timedOut = true
			break
		}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, vcpu, kvmRun, 0)
		if errno == unix.EINTR || errno == unix.EAGAIN {
			continue
		}
		if errno != 0 {
			return fmt.Errorf("KVM_RUN: %v", errno)
		}
		exits++
		reason := binary.LittleEndian.Uint32(runMem[8:])
		reasonCounts[reason]++
		stopVM := false
		switch reason {
		case kvmExitIO:
			m.handleIO(runMem)
		case kvmExitMMIO:
			m.handleMMIO(runMem)
		case kvmExitHLT, kvmExitIRQWindowOpen, kvmExitIntr, kvmExitIOAPICEOI, kvmExitX86RDMSR, kvmExitX86WRMSR:
		case kvmExitShutdown:
			fmt.Fprintln(os.Stderr, "uefi-spike: guest shutdown")
			stopVM = true
		case kvmExitSystemEvent:
			ev := binary.LittleEndian.Uint32(runMem[32:])
			fmt.Fprintf(os.Stderr, "uefi-spike: system event %d\n", ev)
			stopVM = true
		case kvmExitFailEntry:
			hwReason := binary.LittleEndian.Uint64(runMem[32:])
			return fmt.Errorf("KVM_EXIT_FAIL_ENTRY reason=%#x", hwReason)
		case kvmExitInternalError:
			suberr := binary.LittleEndian.Uint32(runMem[32:])
			ndata := binary.LittleEndian.Uint32(runMem[36:])
			return fmt.Errorf("KVM_EXIT_INTERNAL_ERROR suberror=%d ndata=%d", suberr, ndata)
		default:
			return fmt.Errorf("unhandled KVM exit %d", reason)
		}
		if stopVM {
			break
		}
	}
	if cfg.ovmfVarsOut != "" {
		if err := os.WriteFile(cfg.ovmfVarsOut, m.vars.mem, 0o644); err != nil {
			return fmt.Errorf("write OVMF vars: %w", err)
		}
	}
	if cfg.diskCommit != "" {
		if err := diskOverlay.Commit(cfg.diskCommit); err != nil {
			return fmt.Errorf("commit disk overlay: %w", err)
		}
	}
	fmt.Fprintf(os.Stderr, "uefi-spike: exits=%d elapsed=%s serial=%d bytes marker=%v poweroff=%v varsDirty=%v pflash reads=%d writes=%d", exits, time.Since(start), m.serialBytes, markerHit, poweredOff, m.vars.dirty, m.pflashReads, m.pflashWrites)
	if diskOverlay != nil {
		fmt.Fprintf(os.Stderr, " overlayDirty=%d", diskOverlay.DirtyClusters())
	}
	if m.virtioVsock != nil {
		fmt.Fprintf(os.Stderr, " vsock accepted=%d echoes=%d tx=%d rx=%d signals=%d errors=%d", m.virtioVsock.accepted, m.virtioVsock.echoes, m.virtioVsock.packetsTx, m.virtioVsock.packetsRx, m.virtioVsock.signalCalls, m.virtioVsock.signalErrors)
	}
	if m.tpm != nil {
		fmt.Fprintf(os.Stderr, " tpm requests=%d", m.tpm.requests)
	}
	if m.virtioNet != nil {
		tcpConns := int64(0)
		if netEcho != nil {
			tcpConns = netEcho.conns.Load()
		}
		fmt.Fprintf(os.Stderr, " net tx=%d rx=%d ctrl=%d tcp=%d signals=%d errors=%d", m.virtioNet.framesTx, m.virtioNet.framesRx, m.virtioNet.ctrlCommands, tcpConns, m.virtioNet.signalCalls, m.virtioNet.signalErrors)
	}
	fmt.Fprintln(os.Stderr)
	m.dumpSeen()
	if m.cfg.verbose {
		fmt.Fprintf(os.Stderr, "pci:\n%s", m.pci.dump())
		if m.virtioBlk != nil {
			fmt.Fprintf(os.Stderr, "virtio-blk: %s\n", m.virtioBlk.debugState())
		}
		if m.virtioVsock != nil {
			fmt.Fprintf(os.Stderr, "virtio-vsock: %s\n", m.virtioVsock.debugState())
		}
		if m.virtioNet != nil {
			fmt.Fprintf(os.Stderr, "virtio-net: %s\n", m.virtioNet.debugState())
		}
		fmt.Fprintf(os.Stderr, "fw_cfg reads:\n%s\norder:\n%s\n", m.fwcfg.dumpReads(), m.fwcfg.dumpOrder())
	}
	if timedOut && !poweredOff {
		return fmt.Errorf("timed out before stop marker %q or poweroff", cfg.stopMarker)
	}
	return nil
}

type machine struct {
	cfg          config
	serial       *os.File
	serialBytes  int64
	memory       []byte
	fwcfg        *fwcfgDevice
	vars         *pflashChip
	code         []byte
	codeBase     uint64
	aliasBase    uint64
	aliasSize    int
	aliasStart   int
	pci          *pciConfig
	tpm          *tpmTISDevice
	virtioBlk    *virtioPCIDevice
	virtioVsock  *virtioVsockPCIDevice
	virtioNet    *virtioNetPCIDevice
	lastCMOS     byte
	cmos         [128]byte
	startTime    time.Time
	seenIO       map[string]int
	seenMMIO     map[string]int
	hitMarker    atomic.Bool
	serialTail   []byte
	pflashReads  int
	pflashWrites int
	lastPFlash   string
	pflashTrace  *os.File
	pm1Status    uint16
	pm1Enable    uint16
	pm1Control   uint16
	powerOff     atomic.Bool
	verbose      bool
}

func (m *machine) dumpSeen() {
	if !m.cfg.verbose {
		return
	}
	keys := make([]string, 0, len(m.seenIO))
	for k := range m.seenIO {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintf(os.Stderr, "unhandled IO ports (first 80):\n")
	for i, k := range keys {
		if i >= 80 {
			break
		}
		fmt.Fprintf(os.Stderr, "  %s x%d\n", k, m.seenIO[k])
	}
	mkeys := make([]string, 0, len(m.seenMMIO))
	for k := range m.seenMMIO {
		mkeys = append(mkeys, k)
	}
	sort.Strings(mkeys)
	fmt.Fprintf(os.Stderr, "unhandled MMIO (first 40):\n")
	for i, k := range mkeys {
		if i >= 40 {
			break
		}
		fmt.Fprintf(os.Stderr, "  %s x%d\n", k, m.seenMMIO[k])
	}
}

func (m *machine) serialWrite(b byte) {
	m.serialBytes++
	_, _ = m.serial.Write([]byte{b})
	if m.cfg.stopMarker != "" && !m.hitMarker.Load() {
		m.serialTail = append(m.serialTail, b)
		if len(m.serialTail) > 512 {
			m.serialTail = m.serialTail[len(m.serialTail)-512:]
		}
		if bytes.Contains(m.serialTail, []byte(m.cfg.stopMarker)) {
			m.hitMarker.Store(true)
		}
	}
}

func (m *machine) handleIO(run []byte) {
	io := run[kvmRunIOOffset:]
	direction := io[0]
	size := int(io[1])
	port := binary.LittleEndian.Uint16(io[2:4])
	count := int(binary.LittleEndian.Uint32(io[4:8]))
	dataOff := binary.LittleEndian.Uint64(io[8:16])
	if size == 0 || count == 0 || dataOff+uint64(size*count) > uint64(len(run)) {
		return
	}
	data := run[dataOff : dataOff+uint64(size*count)]
	isOut := direction == kvmExitIOOut
	// Most accesses have count == 1. Handle string I/O to serial/fw_cfg/data ports.
	for i := 0; i < count; i++ {
		p := port
		chunk := data[i*size : (i+1)*size]
		m.ioAccess(p, size, chunk, isOut)
	}
}

func (m *machine) ioAccess(port uint16, size int, data []byte, isOut bool) {
	value := func() uint32 {
		var v uint32
		for i := 0; i < size && i < 4; i++ {
			v |= uint32(data[i]) << (8 * i)
		}
		return v
	}
	put := func(v uint32) {
		for i := 0; i < size && i < 4; i++ {
			data[i] = byte(v >> (8 * i))
		}
	}
	switch {
	case port == 0x510:
		if isOut {
			var sel uint16
			if size == 1 {
				sel = uint16(data[0])
			} else {
				sel = uint16(value())
			}
			m.fwcfg.selectItem(sel)
		} else {
			put(0)
		}
	case port == 0x511:
		if isOut {
			// fw_cfg data writes are only used by writeable files; none here.
		} else {
			for i := 0; i < size; i++ {
				data[i] = m.fwcfg.readByte()
			}
		}
	case port == 0x402:
		if isOut {
			for i := 0; i < size; i++ {
				m.serialWrite(data[i])
			}
		}
	case port >= 0x3f8 && port <= 0x3ff:
		if isOut {
			if port == 0x3f8 {
				for i := 0; i < size; i++ {
					m.serialWrite(data[i])
				}
			}
		} else {
			put(serialReadByte(port))
		}
	case port >= 0xcf8 && port <= 0xcff:
		if isOut {
			m.pci.ioWrite(port, data)
		} else {
			for i := range data {
				data[i] = 0xff
			}
			m.pci.ioRead(port, data)
		}
	case port >= 0x600 && port < 0x680:
		// ICH9 ACPI PM block: PM1 status/enable at 0x600/0x602, control at
		// 0x604, and the 3.579545 MHz PM timer at 0x608.
		switch {
		case port == 0x600:
			if isOut {
				m.pm1Status &^= uint16(value())
			} else {
				put(uint32(m.pm1Status))
			}
		case port == 0x602:
			if isOut {
				m.pm1Enable = uint16(value())
			} else {
				put(uint32(m.pm1Enable))
			}
		case port == 0x604:
			if isOut {
				v := uint16(value())
				m.pm1Control = v
				if v&(1<<13) != 0 { // SLP_EN
					m.powerOff.Store(true)
				}
			} else {
				put(uint32(m.pm1Control))
			}
		case !isOut && port == 0x608:
			ticks := uint32(uint64(time.Since(m.startTime).Nanoseconds()) * 3579545 / 1_000_000_000)
			put(ticks & 0xffffff)
		case !isOut:
			put(0)
		}
	case port == 0x70:
		if isOut {
			m.lastCMOS = byte(value()) & 0x7f
		} else {
			put(uint32(m.lastCMOS))
		}
	case port == 0x71:
		if isOut {
			if int(m.lastCMOS) < len(m.cmos) {
				v := byte(value())
				if m.lastCMOS == 0x0d {
					v |= 0x80 // status D bit 7 (valid RAM/time) is read-only
				}
				m.cmos[m.lastCMOS] = v
			}
		} else {
			if int(m.lastCMOS) < len(m.cmos) {
				put(uint32(m.cmos[m.lastCMOS]))
			} else {
				put(0xff)
			}
		}
	default:
		if isOut {
			if m.cfg.verbose {
				m.seenIO[fmt.Sprintf("out %#x/%d", port, size)]++
			}
		} else {
			put(0xff)
			if m.cfg.verbose {
				m.seenIO[fmt.Sprintf("in %#x/%d", port, size)]++
			}
		}
	}
}

func serialReadByte(port uint16) uint32 {
	switch port {
	case 0x3f8:
		return 0
	case 0x3f9, 0x3fb, 0x3fc, 0x3ff:
		return 0
	case 0x3fa:
		return 0x01
	case 0x3fd:
		return 0x60
	case 0x3fe:
		return 0xb0
	default:
		return 0
	}
}

func (m *machine) handleMMIO(run []byte) {
	addr := binary.LittleEndian.Uint64(run[kvmRunMMIOOffset:])
	length := binary.LittleEndian.Uint32(run[kvmRunMMIOOffset+kvmMMIOLenOffset:])
	write := run[kvmRunMMIOOffset+kvmMMIOWriteOff] != 0
	if length > 8 {
		length = 8
	}
	data := run[kvmRunMMIOOffset+kvmMMIODataOffset : kvmRunMMIOOffset+kvmMMIODataOffset+8]
	chunk := data[:length]
	switch {
	case m.tpm != nil && addr >= tpmTISBase && addr+uint64(length) <= tpmTISBase+tpmTISSize:
		off := addr - tpmTISBase
		if write {
			m.tpm.MMIOWrite(off, chunk)
		} else {
			m.tpm.MMIORead(off, chunk)
		}
	case addr >= ovmfFirmwareBase && addr+uint64(length) <= ovmfFirmwareBase+uint64(len(m.vars.mem)):
		off := int(addr - ovmfFirmwareBase)
		if write {
			m.pflashWrites++
			if m.pflashTrace != nil && len(chunk) > 0 {
				var v uint32
				for i := 0; i < len(chunk) && i < 4; i++ {
					v |= uint32(chunk[i]) << (8 * i)
				}
				fmt.Fprintf(m.pflashTrace, "%x %x %d\n", off, v, len(chunk))
			}
			m.vars.write(off, chunk)
		} else {
			m.pflashReads++
			m.vars.readInto(off, chunk)
		}
		m.lastPFlash = fmt.Sprintf("%#x/%d w=%v off=%#x", addr, length, write, off)
	case addr >= m.codeBase && addr+uint64(length) <= m.codeBase+uint64(len(m.code)):
		off := int(addr - m.codeBase)
		if write {
			// The spike maps code as normal memory; writes here should not occur.
			copy(m.code[off:], chunk)
		} else {
			copy(chunk, m.code[off:])
		}
	case addr >= m.aliasBase && addr+uint64(length) <= m.aliasBase+uint64(m.aliasSize):
		off := m.aliasStart + int(addr-m.aliasBase)
		if write {
			copy(m.code[off:], chunk)
		} else {
			copy(chunk, m.code[off:])
		}
	case addr >= 0xb0000000 && addr < 0xc0000000:
		m.pci.ecamAccess(addr-0xb0000000, chunk, write)
	case addr >= 0xe0000000 && addr < 0xf0000000:
		m.pci.ecamAccess(addr-0xe0000000, chunk, write)
	default:
		if m.pci.mmioAccess(addr, chunk, write) {
			return
		}
		if write {
			if m.cfg.verbose {
				m.seenMMIO[fmt.Sprintf("write %#x/%d", addr, length)]++
			}
		} else {
			for i := range chunk {
				chunk[i] = 0xff
			}
			if m.cfg.verbose {
				m.seenMMIO[fmt.Sprintf("read %#x/%d", addr, length)]++
			}
		}
	}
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

func setupResetState(vcpu uintptr) error {
	var regs kvmRegs
	if _, err := ioctlPtr(vcpu, kvmGetRegs, unsafe.Pointer(&regs)); err != nil {
		return fmt.Errorf("KVM_GET_REGS: %w", err)
	}
	var sregs kvmSRegs
	if _, err := ioctlPtr(vcpu, kvmGetSRegs, unsafe.Pointer(&sregs)); err != nil {
		return fmt.Errorf("KVM_GET_SREGS: %w", err)
	}
	regs.RIP = 0xfff0
	regs.RFLAGS = 0x2
	if _, err := ioctlPtr(vcpu, kvmSetRegs, unsafe.Pointer(&regs)); err != nil {
		return fmt.Errorf("KVM_SET_REGS: %w", err)
	}
	sregs.CS = kvmSegment{Base: 0xffff0000, Limit: 0xffff, Selector: 0xf000, Type: 0xb, Present: 1, S: 1}
	data := kvmSegment{Limit: 0xffff, Type: 0x3, Present: 1, S: 1}
	sregs.DS, sregs.ES, sregs.FS, sregs.GS, sregs.SS = data, data, data, data, data
	sregs.GDT = kvmDTable{}
	sregs.IDT = kvmDTable{}
	sregs.CR0 = 0x60000010
	sregs.CR2 = 0
	sregs.CR3 = 0
	sregs.CR4 = 0
	sregs.CR8 = 0
	sregs.EFER = 0
	if _, err := ioctlPtr(vcpu, kvmSetSRegs, unsafe.Pointer(&sregs)); err != nil {
		return fmt.Errorf("KVM_SET_SREGS: %w", err)
	}
	return nil
}

func (m *machine) initCMOS() {
	// Minimal MC146818 RTC: 2026-01-01 00:00:00 in BCD, 24-hour mode,
	// update-in-progress clear, and status D valid.
	m.cmos[0x00] = 0x00 // seconds
	m.cmos[0x02] = 0x00 // minutes
	m.cmos[0x04] = 0x00 // hours
	m.cmos[0x07] = 0x01 // day
	m.cmos[0x08] = 0x01 // month
	m.cmos[0x09] = 0x26 // year
	m.cmos[0x0a] = 0x26 // status A: 32.768kHz, divider
	m.cmos[0x0b] = 0x02 // status B: 24-hour, BCD, interrupts off
	m.cmos[0x0c] = 0x00 // status C
	m.cmos[0x0d] = 0x80 // status D: valid RAM/time
	m.cmos[0x0f] = 0x00 // shutdown status
	m.cmos[0x32] = 0x20 // century
}
