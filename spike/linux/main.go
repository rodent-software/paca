//go:build linux

// Command paca-linux-spike is the S0 feasibility probe for the KVM backend.
//
// It boots the same kernel + initramfs under QEMU, Cloud Hypervisor or
// Firecracker, waits for the guest init on vsock, runs a command and records
// boot and exec latency. With -share it exports a rootfs directory over
// virtio-fs (QEMU and Cloud Hypervisor; Firecracker has no virtio-fs).
//
// The guest side is spike/linux/guest. This is not the product runtime.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/protocol"
)

type options struct {
	engine          string
	kernel          string
	initrd          string
	share           string
	fsSocket        string
	tpm             string
	vsockPort       uint
	guestCID        uint
	cpus            int
	memoryMB        int
	samples         int
	command         string
	timeout         time.Duration
	workDir         string
	keep            bool
	verbose         bool
	agentMode       bool
	user            string
	asJSON          bool
	qemu            string
	cloudHypervisor string
	firecracker     string
	virtiofsd       string
}

type result struct {
	Engine    string  `json:"engine"`
	Sample    int     `json:"sample"`
	ConnectMS float64 `json:"connectMs"`
	BootMS    float64 `json:"bootMs"`
	ExecMS    float64 `json:"execMs"`
	Status    int     `json:"status"`
	Output    string  `json:"output,omitempty"`
	Error     string  `json:"error,omitempty"`
	WorkDir   string  `json:"workDir,omitempty"`
}

type summary struct {
	Samples  int     `json:"samples"`
	Failures int     `json:"failures"`
	BootP50  float64 `json:"bootP50Ms"`
	BootP95  float64 `json:"bootP95Ms"`
	BootMin  float64 `json:"bootMinMs"`
	BootMax  float64 `json:"bootMaxMs"`
	ExecP50  float64 `json:"execP50Ms"`
	ExecP95  float64 `json:"execP95Ms"`
}

type report struct {
	Engine  string   `json:"engine"`
	Kernel  string   `json:"kernel"`
	Initrd  string   `json:"initrd,omitempty"`
	Share   string   `json:"share,omitempty"`
	TPM     string   `json:"tpm,omitempty"`
	Agent   bool     `json:"agent,omitempty"`
	Command string   `json:"command"`
	Verbose bool     `json:"-"`
	Samples []result `json:"samples"`
	Summary summary  `json:"summary"`
}

func main() {
	opt := options{}
	flag.StringVar(&opt.engine, "engine", "qemu", "qemu, cloud-hypervisor or firecracker")
	flag.StringVar(&opt.kernel, "kernel", "", "kernel image (bzImage for QEMU/Cloud Hypervisor, ELF vmlinux for Firecracker)")
	flag.StringVar(&opt.initrd, "initrd", "", "initramfs (cpio.gz) containing the guest init")
	flag.StringVar(&opt.share, "share", "", "rootfs directory to export over virtio-fs (QEMU and Cloud Hypervisor)")
	flag.StringVar(&opt.fsSocket, "fs-socket", "", "existing virtiofsd socket; skips starting virtiofsd")
	flag.StringVar(&opt.tpm, "tpm", "", "swtpm control socket for a vTPM (Cloud Hypervisor only)")
	flag.UintVar(&opt.vsockPort, "vsock-port", 1024, "guest vsock port")
	flag.UintVar(&opt.guestCID, "guest-cid", 3, "guest CID")
	flag.IntVar(&opt.cpus, "cpus", 2, "guest vCPUs")
	flag.IntVar(&opt.memoryMB, "memory-mb", 512, "guest memory in MiB")
	flag.IntVar(&opt.samples, "samples", 1, "number of fresh boots")
	flag.StringVar(&opt.command, "command", "echo ok", "command to run in the guest")
	flag.DurationVar(&opt.timeout, "timeout", 30*time.Second, "boot and command timeout")
	flag.StringVar(&opt.workDir, "workdir", "", "directory for logs and sockets (default: a temp dir)")
	flag.BoolVar(&opt.keep, "keep", false, "keep the work directory after the run")
	flag.BoolVar(&opt.verbose, "verbose", false, "print command output")
	flag.BoolVar(&opt.agentMode, "agent", false, "use the real paca-agent protocol instead of the shell")
	flag.StringVar(&opt.user, "user", "", "guest user for the agent command (name or uid)")
	flag.BoolVar(&opt.asJSON, "json", false, "print JSON")
	flag.StringVar(&opt.qemu, "qemu", "qemu-system-x86_64", "qemu-system binary")
	flag.StringVar(&opt.cloudHypervisor, "cloud-hypervisor", "cloud-hypervisor", "cloud-hypervisor binary")
	flag.StringVar(&opt.firecracker, "firecracker", "firecracker", "firecracker binary")
	flag.StringVar(&opt.virtiofsd, "virtiofsd", "virtiofsd", "virtiofsd binary")
	flag.Parse()

	if err := opt.validate(); err != nil {
		fmt.Fprintf(os.Stderr, "paca-linux-spike: %v\n", err)
		os.Exit(2)
	}

	rep, err := run(context.Background(), opt)
	if err != nil {
		fmt.Fprintf(os.Stderr, "paca-linux-spike: %v\n", err)
		os.Exit(1)
	}

	if opt.asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(os.Stderr, "paca-linux-spike: %v\n", err)
			os.Exit(1)
		}
		return
	}
	printReport(rep)
}

func (o *options) validate() error {
	switch o.engine {
	case "qemu", "cloud-hypervisor", "firecracker":
	default:
		return fmt.Errorf("unknown engine %q", o.engine)
	}
	if o.kernel == "" {
		return fmt.Errorf("-kernel is required")
	}
	if o.initrd == "" {
		return fmt.Errorf("-initrd is required")
	}
	if (o.share != "" || o.fsSocket != "") && o.engine == "firecracker" {
		return fmt.Errorf("firecracker has no virtio-fs; omit -share or use a block rootfs")
	}
	if o.user != "" && !o.agentMode {
		return fmt.Errorf("-user is only wired for -agent mode")
	}
	if o.tpm != "" && o.engine != "cloud-hypervisor" {
		return fmt.Errorf("-tpm is only wired for cloud-hypervisor")
	}
	if o.samples < 1 {
		return fmt.Errorf("-samples must be at least 1")
	}
	if o.timeout <= 0 {
		return fmt.Errorf("-timeout must be positive")
	}
	return nil
}

func run(ctx context.Context, opt options) (report, error) {
	rep := report{
		Engine:  opt.engine,
		Kernel:  opt.kernel,
		Initrd:  opt.initrd,
		Share:   opt.share,
		TPM:     opt.tpm,
		Agent:   opt.agentMode,
		Command: opt.command,
		Verbose: opt.verbose,
	}

	for i := 0; i < opt.samples; i++ {
		res := runSample(ctx, opt, i)
		rep.Samples = append(rep.Samples, res)
	}

	var boots, execs []float64
	for _, s := range rep.Samples {
		if s.Error != "" {
			rep.Summary.Failures++
			continue
		}
		boots = append(boots, s.BootMS)
		execs = append(execs, s.ExecMS)
	}
	rep.Summary.Samples = len(rep.Samples)
	if len(boots) > 0 {
		rep.Summary.BootMin = minFloat(boots)
		rep.Summary.BootMax = maxFloat(boots)
		rep.Summary.BootP50 = percentile(boots, 0.50)
		rep.Summary.BootP95 = percentile(boots, 0.95)
		rep.Summary.ExecP50 = percentile(execs, 0.50)
		rep.Summary.ExecP95 = percentile(execs, 0.95)
	}
	if rep.Summary.Failures == len(rep.Samples) {
		return rep, fmt.Errorf("all %d samples failed; last: %s", len(rep.Samples), rep.Samples[len(rep.Samples)-1].Error)
	}
	return rep, nil
}

func runSample(ctx context.Context, opt options, index int) result {
	dir := opt.workDir
	if dir != "" {
		dir = fmt.Sprintf("%s/%s-%d", strings.TrimRight(dir, "/"), opt.engine, index)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return result{Engine: opt.engine, Sample: index, Error: err.Error()}
		}
	} else {
		var err error
		dir, err = os.MkdirTemp("", "paca-linux-"+opt.engine+"-")
		if err != nil {
			return result{Engine: opt.engine, Sample: index, Error: err.Error()}
		}
	}
	if !opt.keep && opt.workDir == "" {
		defer os.RemoveAll(dir)
	}

	res := result{Engine: opt.engine, Sample: index, WorkDir: dir}
	m, err := startEngine(ctx, opt, dir)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer m.close()

	if opt.agentMode {
		return runAgentSample(ctx, opt, m, res)
	}

	conn, connectMS, err := m.waitReady(ctx, opt.timeout)
	if err != nil {
		res.Error = err.Error()
		m.logTail(&res)
		return res
	}
	defer conn.Close()
	res.ConnectMS = connectMS

	// Boot latency is measured to a completed command, not to the first
	// byte: the shell must have been exec'd and must be reading the socket.
	_, _, _, err = runCommand(conn, "true", opt.timeout)
	if err != nil {
		res.Error = "ready command: " + err.Error()
		m.logTail(&res)
		return res
	}
	res.BootMS = float64(time.Since(m.started)) / float64(time.Millisecond)

	out, status, elapsed, err := runCommand(conn, opt.command, opt.timeout)
	res.Status = status
	res.ExecMS = float64(elapsed) / float64(time.Millisecond)
	res.Output = limitOutput(out)
	if err != nil {
		res.Error = err.Error()
		m.logTail(&res)
	}
	return res
}

func runAgentSample(ctx context.Context, opt options, m *machine, res result) result {
	readyClient, connectMS, err := m.waitAgent(ctx, opt.timeout)
	if err != nil {
		res.Error = err.Error()
		m.logTail(&res)
		return res
	}
	res.ConnectMS = connectMS
	if opt.verbose {
		fmt.Fprintf(os.Stderr, "agent hello: %+v\n", readyClient.Hello())
	}

	// The agent serves one exec per connection. Measure boot on a tiny exec,
	// then open a second connection for the requested command.
	if _, err := readyClient.Exec(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", "true"},
	}, guest.ExecOptions{Timeout: opt.timeout}); err != nil {
		readyClient.Close()
		res.Error = "ready exec: " + err.Error()
		m.logTail(&res)
		return res
	}
	readyClient.Close()
	res.BootMS = float64(time.Since(m.started)) / float64(time.Millisecond)

	client, _, err := m.waitAgent(ctx, opt.timeout)
	if err != nil {
		res.Error = "second agent connection: " + err.Error()
		m.logTail(&res)
		return res
	}
	defer client.Close()

	var stdout, stderr bytes.Buffer
	start := time.Now()
	status, err := client.Exec(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", opt.command},
		User:    opt.user,
	}, guest.ExecOptions{
		Timeout:  opt.timeout,
		OnStdout: func(p []byte) { _, _ = stdout.Write(p) },
		OnStderr: func(p []byte) { _, _ = stderr.Write(p) },
	})
	res.ExecMS = float64(time.Since(start)) / float64(time.Millisecond)
	res.Status = int(status)
	out := stdout.String()
	if stderr.Len() > 0 {
		out += stderr.String()
	}
	res.Output = limitOutput(out)
	if err != nil {
		res.Error = err.Error()
		m.logTail(&res)
	}
	return res
}

func (m *machine) logTail(res *result) {
	if tail := readTail(m.serialPath, 20); tail != "" {
		res.Error += "\nserial log:\n" + tail
	}
}

func limitOutput(s string) string {
	const max = 4096
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n... (truncated)"
}

func printReport(rep report) {
	fmt.Printf("engine:  %s\n", rep.Engine)
	fmt.Printf("kernel:  %s\n", rep.Kernel)
	if rep.Initrd != "" {
		fmt.Printf("initrd:  %s\n", rep.Initrd)
	}
	if rep.Share != "" {
		fmt.Printf("share:   %s\n", rep.Share)
	}
	if rep.TPM != "" {
		fmt.Printf("tpm:     %s\n", rep.TPM)
	}
	mode := "shell"
	if rep.Agent {
		mode = "agent"
	}
	fmt.Printf("mode:    %s\n", mode)
	fmt.Printf("command: %s\n\n", rep.Command)
	fmt.Printf("%-16s %6s %9s %9s %9s %9s %7s\n",
		"engine", "sample", "connect", "boot", "exec", "status", "error")
	for _, s := range rep.Samples {
		errText := ""
		if s.Error != "" {
			errText = "yes"
		}
		fmt.Printf("%-16s %6d %8.1fms %8.1fms %8.1fms %9d %7s\n",
			s.Engine, s.Sample, s.ConnectMS, s.BootMS, s.ExecMS, s.Status, errText)
		if s.Error != "" {
			for _, line := range strings.Split(s.Error, "\n") {
				fmt.Printf("  %s\n", line)
			}
		}
		if (rep.Verbose || rep.Summary.Samples == 1) && s.Output != "" {
			for _, line := range strings.Split(strings.TrimRight(s.Output, "\n"), "\n") {
				fmt.Printf("  output: %s\n", line)
			}
		}
	}
	fmt.Printf("\nboot p50 %.1f ms  p95 %.1f ms  min %.1f  max %.1f  (n=%d, failures=%d)\n",
		rep.Summary.BootP50, rep.Summary.BootP95, rep.Summary.BootMin, rep.Summary.BootMax,
		rep.Summary.Samples, rep.Summary.Failures)
	fmt.Printf("exec p50 %.1f ms  p95 %.1f ms\n", rep.Summary.ExecP50, rep.Summary.ExecP95)
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	idx := int(float64(len(sorted))*p+0.999999) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func minFloat(values []float64) float64 {
	m := values[0]
	for _, v := range values[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

func maxFloat(values []float64) float64 {
	m := values[0]
	for _, v := range values[1:] {
		if v > m {
			m = v
		}
	}
	return m
}
