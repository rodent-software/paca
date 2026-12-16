//go:build linux && amd64

// Command spike-kvm boots a Linux x86_64 kernel directly on /dev/kvm with a
// minimal device model: one vCPU, guest RAM, in-kernel irqchip/PIT and an
// emulated 8250 serial port. It is the first direct-KVM spike for replacing
// Cloud Hypervisor on Linux; see docs/spikes/direct-kvm.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/containers/gvisor-tap-vsock/pkg/virtualnetwork"
	log "github.com/sirupsen/logrus"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/protocol"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type hostResult struct {
	AgentMs  float64         `json:"agentMs,omitempty"`
	ExecMs   float64         `json:"execMs,omitempty"`
	Hello    *protocol.Hello `json:"hello,omitempty"`
	Command  []string        `json:"command,omitempty"`
	ExitCode int32           `json:"exitCode,omitempty"`
	Stdout   string          `json:"stdout,omitempty"`
	Stderr   string          `json:"stderr,omitempty"`
}

type sampleReport struct {
	Index       int         `json:"index"`
	LoadMs      float64     `json:"loadMs"`
	BootMs      float64     `json:"bootMs"`
	TotalMs     float64     `json:"totalMs"`
	ExitReason  string      `json:"exitReason"`
	Marker      string      `json:"marker,omitempty"`
	SerialBytes int64       `json:"serialBytes"`
	VCPUExits   uint64      `json:"vcpuExits"`
	IOExits     uint64      `json:"ioExits"`
	MMIOExits   uint64      `json:"mmioExits"`
	HLTExits    uint64      `json:"hltExits"`
	Agent       *hostResult `json:"agent,omitempty"`
	Error       string      `json:"error,omitempty"`
}

type report struct {
	Kernel      string         `json:"kernel"`
	Initrd      string         `json:"initrd,omitempty"`
	MemoryMiB   uint64         `json:"memoryMiB"`
	CPUs        int            `json:"cpus"`
	Cmdline     string         `json:"cmdline"`
	StopMarkers []string       `json:"stopMarkers,omitempty"`
	Samples     []sampleReport `json:"samples"`
}

func main() {
	var (
		kernel       = flag.String("kernel", ".build/linux-guest/vmlinuz", "x86_64 bzImage")
		initrd       = flag.String("initrd", ".build/linux-guest/paca-initramfs.cpio.gz", "initramfs image")
		cmdline      = flag.String("cmdline", "console=ttyS0 panic=1 rdinit=/init paca.agent=0", "kernel command line")
		memoryMiB    = flag.Uint64("memory", 512, "guest memory in MiB")
		cpus         = flag.Int("cpus", 1, "guest vCPUs")
		timeout      = flag.Duration("timeout", 15*time.Second, "boot timeout per sample")
		samples      = flag.Int("samples", 1, "number of fresh boots")
		serialLog    = flag.String("serial-log", "", "write serial output here instead of stdout")
		jsonOut      = flag.Bool("json", false, "print the report as JSON")
		quiet        = flag.Bool("quiet", false, "discard serial output")
		vsock        = flag.Bool("vsock", false, "add a virtio-mmio virtio-vsock device")
		agent        = flag.Bool("agent", false, "enable vsock, connect to the guest agent and read hello")
		agentPort    = flag.Uint("agent-port", 1024, "guest vsock agent port")
		agentExec    = flag.String("exec", "", "command to run through the guest agent after hello (whitespace separated)")
		shareDir     = flag.String("share", "", "host directory exported to the guest over virtio-fs")
		fsTag        = flag.String("fs-tag", "paca-root", "virtio-fs tag")
		fsReadOnly   = flag.Bool("fs-readonly", true, "export the virtio-fs share read-only")
		virtiofsd    = flag.String("virtiofsd", "", "virtiofsd binary (default: autodetect)")
		diskPath     = flag.String("disk", "", "raw disk image for virtio-blk (scratch disk)")
		diskReadOnly = flag.Bool("disk-readonly", false, "open the virtio-blk disk read-only")
		netEnabled   = flag.Bool("net", false, "enable guest NAT networking over vsock port 1025 (uses the net initramfs)")
		stopMarkers  stringList
	)
	flag.Var(&stopMarkers, "stop-marker", "stop when this serial substring appears (repeatable)")
	flag.Parse()

	if *samples <= 0 {
		fatalf("-samples must be > 0")
	}
	if *cpus <= 0 {
		fatalf("-cpus must be > 0")
	}
	if *memoryMiB == 0 {
		fatalf("-memory must be > 0")
	}
	if *agent || *netEnabled {
		*vsock = true
	}
	effectiveCmdline := *cmdline
	if *agent && strings.Contains(effectiveCmdline, "paca.agent=0") {
		effectiveCmdline = strings.Replace(effectiveCmdline, "paca.agent=0", "paca.agent=1", 1)
	}
	if *shareDir != "" && !strings.Contains(effectiveCmdline, "paca.share_tag=") {
		effectiveCmdline += " paca.share_tag=" + *fsTag
	}
	if *netEnabled && !strings.Contains(effectiveCmdline, "paca.net=") {
		effectiveCmdline += " paca.net=1 paca.net_port=1025 paca.net_ip=192.168.127.2/24 paca.net_gateway=192.168.127.1 paca.net_dns=192.168.127.1"
	}
	if *vsock && !strings.Contains(effectiveCmdline, "virtio_mmio.device=4096@0xfeb00000:5") {
		effectiveCmdline += " virtio_mmio.device=4096@0xfeb00000:5"
	}
	if *shareDir != "" && !strings.Contains(effectiveCmdline, "virtio_mmio.device=4096@0xfeb01000:6") {
		effectiveCmdline += " virtio_mmio.device=4096@0xfeb01000:6"
	}
	if *diskPath != "" {
		if !strings.Contains(effectiveCmdline, "paca.scratch=") {
			effectiveCmdline += " paca.scratch=1"
		}
		if !strings.Contains(effectiveCmdline, "virtio_mmio.device=4096@0xfeb02000:7") {
			effectiveCmdline += " virtio_mmio.device=4096@0xfeb02000:7"
		}
	}
	var fsCfg *fsConfig
	if *shareDir != "" {
		abs, err := filepath.Abs(*shareDir)
		if err != nil {
			fatalf("share path: %v", err)
		}
		fsCfg = &fsConfig{
			SharedDir: abs,
			Tag:       *fsTag,
			ReadOnly:  *fsReadOnly,
			VirtioFSD: *virtiofsd,
		}
	}

	rep := report{
		Kernel:      *kernel,
		Initrd:      *initrd,
		MemoryMiB:   *memoryMiB,
		CPUs:        *cpus,
		Cmdline:     effectiveCmdline,
		StopMarkers: stopMarkers,
	}
	failed := false
	for i := 0; i < *samples; i++ {
		var out io.Writer = os.Stdout
		var logFile *os.File
		if *quiet {
			out = io.Discard
		} else if *serialLog != "" {
			path := *serialLog
			if *samples > 1 {
				path = fmt.Sprintf("%s.%d", path, i)
			}
			f, err := os.Create(path)
			if err != nil {
				fatalf("create serial log: %v", err)
			}
			logFile = f
			out = f
		}
		var hr *hostResult
		var hostAction func(*vsockDevice, time.Time) error
		processStart := time.Now()
		if *agent {
			hr = &hostResult{}
			if *agentExec != "" {
				hr.Command = splitCommand(*agentExec)
			}
			hostAction = func(dev *vsockDevice, _ time.Time) error {
				if *netEnabled {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					cleanup, err := startSpikeNetwork(ctx, dev)
					if err != nil {
						return fmt.Errorf("guest network: %w", err)
					}
					defer cleanup()
				}
				return runAgent(dev, processStart, uint32(*agentPort), hr.Command, 30*time.Second, hr)
			}
		}
		res, err := runBareKVM(bootConfig{
			KernelPath:   *kernel,
			InitrdPath:   *initrd,
			Cmdline:      effectiveCmdline,
			MemoryBytes:  *memoryMiB << 20,
			CPUs:         *cpus,
			Serial:       out,
			StopMarkers:  stopMarkers,
			Timeout:      *timeout,
			VsockEnabled: *vsock,
			HostAction:   hostAction,
			FS:           fsCfg,
			DiskPath:     *diskPath,
			DiskReadOnly: *diskReadOnly,
		})
		if logFile != nil {
			_ = logFile.Close()
		}
		sr := sampleReport{
			Index:       i,
			LoadMs:      ms(res.LoadDuration),
			BootMs:      ms(res.BootDuration),
			TotalMs:     ms(res.TotalDuration),
			ExitReason:  res.ExitReason,
			Marker:      res.Marker,
			SerialBytes: res.SerialBytes,
			VCPUExits:   res.VCPUExits,
			IOExits:     res.IOExits,
			MMIOExits:   res.MMIOExits,
			HLTExits:    res.HLTExits,
			Agent:       hr,
			Error:       res.Error,
		}
		if err != nil {
			sr.Error = err.Error()
			failed = true
		}
		if sr.Error != "" {
			failed = true
		}
		rep.Samples = append(rep.Samples, sr)
		if !*jsonOut {
			fmt.Fprintf(os.Stderr, "sample %d: load %.1f ms, boot %.1f ms, total %.1f ms, exit=%s",
				i, sr.LoadMs, sr.BootMs, sr.TotalMs, sr.ExitReason)
			if sr.Marker != "" {
				fmt.Fprintf(os.Stderr, " marker=%q", sr.Marker)
			}
			if sr.Agent != nil && sr.Agent.Hello != nil {
				fmt.Fprintf(os.Stderr, " agent=%q uid=%d pid=%d agentMs=%.1f",
					sr.Agent.Hello.Service, sr.Agent.Hello.UID, sr.Agent.Hello.PID, sr.Agent.AgentMs)
				if len(sr.Agent.Command) > 0 {
					fmt.Fprintf(os.Stderr, " exit=%d", sr.Agent.ExitCode)
				}
			}
			if sr.Error != "" {
				fmt.Fprintf(os.Stderr, " error=%s", sr.Error)
			}
			fmt.Fprintln(os.Stderr)
		}
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else if len(rep.Samples) > 1 {
		printSummary(os.Stderr, rep.Samples)
	}
	if failed {
		os.Exit(1)
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000.0 }

func printSummary(w io.Writer, samples []sampleReport) {
	var boot []float64
	for _, s := range samples {
		if s.BootMs > 0 {
			boot = append(boot, s.BootMs)
		}
	}
	if len(boot) == 0 {
		return
	}
	sort.Float64s(boot)
	fmt.Fprintf(w, "boot ms: min %.1f p50 %.1f p95 %.1f max %.1f (n=%d)\n",
		boot[0], percentile(boot, 0.50), percentile(boot, 0.95), boot[len(boot)-1], len(boot))
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "spike-kvm: "+format+"\n", args...)
	os.Exit(2)
}

func runAgent(dev *vsockDevice, bootStart time.Time, port uint32, command []string, timeout time.Duration, out *hostResult) error {
	deadline := time.Now().Add(timeout)
	var last error
	var conn io.ReadWriteCloser
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		c, err := dev.DialGuest(ctx, port)
		cancel()
		if err == nil {
			conn = c
			break
		}
		last = err
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn == nil {
		if last == nil {
			last = errors.New("timed out")
		}
		return fmt.Errorf("connect to guest vsock port %d: %w", port, last)
	}
	defer conn.Close()
	netConn, ok := conn.(net.Conn)
	if !ok {
		return errors.New("vsock connection does not implement net.Conn")
	}
	client, err := guest.Connect(netConn, 5*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	hello := client.Hello()
	out.Hello = &hello
	out.AgentMs = ms(time.Since(bootStart))
	if len(command) == 0 {
		return nil
	}
	var stdout, stderr strings.Builder
	start := time.Now()
	status, err := client.Exec(protocol.ExecRequest{
		Command:     command,
		Environment: map[string]string{"PATH": "/usr/local/bin:/usr/bin:/bin:/sbin:/usr/sbin"},
	}, guest.ExecOptions{
		Timeout:  20 * time.Second,
		OnStdout: func(data []byte) { stdout.Write(data) },
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	out.ExecMs = ms(time.Since(start))
	out.ExitCode = status
	out.Stdout = stdout.String()
	out.Stderr = stderr.String()
	return err
}

// splitCommand splits a command line on whitespace while honoring simple
// single/double quotes and backslash escapes. It is for the spike CLI only,
// not a shell.
func splitCommand(text string) []string {
	var args []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	started := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '\\' && !inSingle && i+1 < len(text):
			i++
			cur.WriteByte(text[i])
			started = true
		case c == '\'' && !inDouble:
			inSingle = !inSingle
			started = true
		case c == '"' && !inSingle:
			inDouble = !inDouble
			started = true
		case (c == ' ' || c == '\t' || c == '\n') && !inSingle && !inDouble:
			if started {
				args = append(args, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteByte(c)
			started = true
		}
	}
	if started {
		args = append(args, cur.String())
	}
	return args
}

const (
	spikeGuestNetworkPort = 1025
	spikeGuestNetworkIP   = "192.168.127.2/24"
	spikeGuestGatewayIP   = "192.168.127.1"
	spikeGuestHostIP      = "192.168.127.254"
	spikeGuestNetworkMask = "192.168.127.0/24"
	spikeGuestNetworkMAC  = "5a:94:ef:e4:0c:ee"
	spikeGuestGatewayMAC  = "5a:94:ef:e4:0c:dd"
)

func startSpikeNetwork(ctx context.Context, dev *vsockDevice) (func(), error) {
	log.SetLevel(log.PanicLevel)
	configuration := &types.Configuration{
		MTU:               1500,
		Subnet:            spikeGuestNetworkMask,
		GatewayIP:         spikeGuestGatewayIP,
		GatewayMacAddress: spikeGuestGatewayMAC,
		GatewayVirtualIPs: []string{spikeGuestHostIP},
		NAT:               map[string]string{spikeGuestHostIP: "127.0.0.1"},
		DHCPStaticLeases:  map[string]string{spikeGuestNetworkIP[:len(spikeGuestNetworkIP)-3]: spikeGuestNetworkMAC},
		DNSSearchDomains:  nil,
	}
	network, err := virtualnetwork.New(configuration)
	if err != nil {
		return nil, err
	}
	listener, err := dev.ListenGuest(ctx, spikeGuestNetworkPort)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = network.AcceptStdio(ctx, conn)
			}()
		}
	}()
	cleanup := func() {
		cancel()
		_ = listener.Close()
		<-done
	}
	return cleanup, nil
}
