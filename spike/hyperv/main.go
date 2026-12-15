//go:build windows

// Command spike-hyperv is the M0-B Hyper-V/HCS HvSocket spike host harness.
//
// It creates a differencing VHDX from a prepared Windows base, boots it as a
// Gen2 HCS VM with no network adapter, connects to a guest listener over
// HvSocket using a stable service GUID, exchanges a ping, and verifies that
// termination and cleanup leave no compute system or child disk behind.
//
// It is not the Paca runtime and makes no claims by itself; see
// docs/spikes/hyperv.md for the runbook and the decisions this spike settles.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"github.com/Microsoft/go-winio/pkg/guid"
	"github.com/Microsoft/go-winio/vhd"
	"golang.org/x/sys/windows"
)

const defaultSecureBootTemplate = "1734c6e8-3154-4dda-ba5f-a874cc483422"
const defaultSecurityDescriptor = "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-32-578)"

type hostInfo struct {
	Hostname        string `json:"hostname"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	Elevated        bool   `json:"elevated"`
	HCSAvailable    bool   `json:"hcsAvailable"`
	HCSError        string `json:"hcsError,omitempty"`
	ExistingSystems int    `json:"existingSystems"`
}

type sampleResult struct {
	Index                 int     `json:"index"`
	ID                    string  `json:"id"`
	RuntimeID             string  `json:"runtimeId,omitempty"`
	Disk                  string  `json:"disk"`
	CreateSeconds         float64 `json:"createSeconds"`
	StartSeconds          float64 `json:"startSeconds"`
	ColdBootToPingSeconds float64 `json:"coldBootToPingSeconds,omitempty"`
	PingRoundTripMillis   float64 `json:"pingRoundTripMs,omitempty"`
	TerminateSeconds      float64 `json:"terminateSeconds,omitempty"`
	CleanupSeconds        float64 `json:"cleanupSeconds,omitempty"`
	CleanupVerified       bool    `json:"cleanupVerified"`
	Error                 string  `json:"error,omitempty"`
}

type report struct {
	Host         hostInfo       `json:"host"`
	Base         string         `json:"base,omitempty"`
	ServiceGUID  string         `json:"serviceGuid,omitempty"`
	Owner        string         `json:"owner,omitempty"`
	MemoryMB     uint64         `json:"memoryMB,omitempty"`
	CPUs         uint32         `json:"cpus,omitempty"`
	SecureBoot   string         `json:"secureBoot,omitempty"`
	SecureBootID string         `json:"secureBootTemplateId,omitempty"`
	EnableTPM    bool           `json:"enableTpm"`
	Samples      []sampleResult `json:"samples,omitempty"`
	Reconciled   []string       `json:"reconciled,omitempty"`
	Error        string         `json:"error,omitempty"`
}

func main() {
	var (
		basePath       = flag.String("base", `C:\paca-spike\base.vhdx`, "prepared Windows base VHDX")
		workDir        = flag.String("work", `C:\paca-spike\run`, "scratch directory for the differencing disk")
		owner          = flag.String("owner", defaultOwner, "HCS Owner for the spike compute systems")
		memoryMB       = flag.Uint64("memory", 4096, "guest memory in MiB")
		cpus           = flag.Uint("cpus", 2, "guest processor count")
		serviceGUID    = flag.String("service-guid", defaultServiceGUID, "AF_HYPERV service GUID")
		securityDesc   = flag.String("security-descriptor", defaultSecurityDescriptor, "HvSocket bind/connect SDDL")
		secureBoot     = flag.String("secure-boot", "Apply", "Secure Boot template application: Apply or Skip")
		secureBootID   = flag.String("secure-boot-template", defaultSecureBootTemplate, "Secure Boot template GUID")
		enableTPM      = flag.Bool("tpm", false, "enable the ephemeral vTPM (requires elevated GuestState file creation)")
		isolation      = flag.String("isolation", "GuestStateOnly", "IsolationType when -tpm is set (empty to omit)")
		samples        = flag.Int("samples", 1, "number of fresh boots to measure")
		bootTimeout    = flag.Duration("boot-timeout", 180*time.Second, "time to wait for the guest ping")
		cleanupTimeout = flag.Duration("cleanup-timeout", 30*time.Second, "time to wait for cleanup to settle")
		blockSizeMB    = flag.Uint("block-mb", 32, "differencing VHDX block size in MiB")
		keep           = flag.Bool("keep", false, "keep the differencing disk and work directory")
		cleanupBefore  = flag.Bool("cleanup", true, "reconcile leftover compute systems owned by -owner before starting")
		cleanupOnly    = flag.Bool("cleanup-only", false, "reconcile -owner compute systems, remove -work, and exit")
		abandon        = flag.Bool("abandon", false, "start a VM and block without closing its handle (for killed-host testing)")
		probeOnly      = flag.Bool("probe-only", false, "report the host/HCS probe and exit without booting")
		jsonOut        = flag.Bool("json", false, "print the report as JSON")
	)
	flag.Parse()

	if *secureBoot != "Apply" && *secureBoot != "Skip" {
		fatal(fmt.Errorf("--secure-boot must be Apply or Skip, got %q", *secureBoot))
	}
	if *samples <= 0 {
		fatal(errors.New("--samples must be greater than zero"))
	}
	if _, err := guid.FromString(*serviceGUID); err != nil {
		fatal(fmt.Errorf("--service-guid: %w", err))
	}

	rep := report{
		Base:         *basePath,
		ServiceGUID:  *serviceGUID,
		Owner:        *owner,
		MemoryMB:     *memoryMB,
		CPUs:         uint32(*cpus),
		SecureBoot:   *secureBoot,
		SecureBootID: *secureBootID,
		EnableTPM:    *enableTPM,
	}
	if *secureBoot == "Skip" {
		rep.SecureBootID = ""
	}
	rep.Host = probeHost()

	if *cleanupOnly {
		cleaned, err := reconcile(*owner, *cleanupTimeout)
		rep.Reconciled = cleaned
		if err != nil {
			rep.Error = err.Error()
		} else if err := removeWorkDir(*workDir); err != nil {
			rep.Error = err.Error()
		}
		finish(rep, *jsonOut, rep.Error != "")
		return
	}

	if *probeOnly {
		finish(rep, *jsonOut, !rep.Host.HCSAvailable)
		return
	}

	if !rep.Host.HCSAvailable {
		rep.Error = rep.Host.HCSError
		finish(rep, *jsonOut, true)
		return
	}

	if *cleanupBefore {
		cleaned, err := reconcile(*owner, *cleanupTimeout)
		rep.Reconciled = cleaned
		if err != nil {
			rep.Error = fmt.Sprintf("reconcile stale systems: %v", err)
			finish(rep, *jsonOut, true)
			return
		}
	}

	if _, err := os.Stat(*basePath); err != nil {
		rep.Error = fmt.Sprintf("base VHDX: %v", err)
		finish(rep, *jsonOut, true)
		return
	}
	absBase, err := filepath.Abs(*basePath)
	if err != nil {
		rep.Error = fmt.Sprintf("base VHDX path: %v", err)
		finish(rep, *jsonOut, true)
		return
	}
	absWork, err := filepath.Abs(*workDir)
	if err != nil {
		rep.Error = fmt.Sprintf("work directory path: %v", err)
		finish(rep, *jsonOut, true)
		return
	}
	if err := os.MkdirAll(absWork, 0o700); err != nil {
		rep.Error = fmt.Sprintf("create work directory: %v", err)
		finish(rep, *jsonOut, true)
		return
	}

	if *abandon {
		s := sampleResult{Index: 0, ID: fmt.Sprintf("paca-hvspike-%d-%d", os.Getpid(), time.Now().UnixNano()), Disk: filepath.Join(absWork, "disk.vhdx")}
		if err := startAbandoned(s, absBase, *owner, *serviceGUID, *securityDesc, *secureBoot, *secureBootID, *enableTPM, *isolation, uint64(*memoryMB), uint32(*cpus), *blockSizeMB, absWork); err != nil {
			rep.Error = err.Error()
		} else {
			fmt.Fprintf(os.Stderr, "spike: abandoned %s (pid %d); kill this process, then run -cleanup-only\n", s.ID, os.Getpid())
		}
		finish(rep, *jsonOut, rep.Error != "")
		return
	}

	for i := 0; i < *samples; i++ {
		res := runSample(i+1, absBase, absWork, *owner, *serviceGUID, *securityDesc, *secureBoot, *secureBootID, *enableTPM, *isolation, uint64(*memoryMB), uint32(*cpus), *blockSizeMB, *bootTimeout, *cleanupTimeout, *keep)
		rep.Samples = append(rep.Samples, res)
		if res.Error != "" {
			rep.Error = res.Error
			break
		}
	}
	if !*keep {
		_ = os.Remove(absWork)
	}
	finish(rep, *jsonOut, rep.Error != "")
}

func probeHost() hostInfo {
	host, _ := os.Hostname()
	info := hostInfo{
		Hostname: host,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
	}
	info.Elevated = windows.GetCurrentProcessToken().IsElevated()
	if err := hcsAvailable(); err != nil {
		info.HCSError = err.Error()
		return info
	}
	systems, err := hcsEnumerate("{}")
	if err != nil {
		info.HCSError = err.Error()
		return info
	}
	info.HCSAvailable = true
	info.ExistingSystems = len(systems)
	return info
}

func runSample(index int, base, work, owner, serviceGUID, securityDesc, secureBoot, secureBootID string, enableTPM bool, isolationType string, memoryMB uint64, cpus uint32, blockSizeMB uint, bootTimeout, cleanupTimeout time.Duration, keep bool) (out sampleResult) {
	id := fmt.Sprintf("paca-hvspike-%d-%d-%d", os.Getpid(), index, time.Now().UnixNano())
	disk := filepath.Join(work, "disk.vhdx")
	out = sampleResult{Index: index, ID: id, Disk: disk}
	diskHandled := false
	defer func() {
		if diskHandled {
			return
		}
		cleanupStart := time.Now()
		if !keep {
			gone, err := removeDisk(disk, cleanupTimeout)
			if err != nil && out.Error == "" {
				out.Error = err.Error()
			}
			out.CleanupVerified = gone && err == nil
		} else {
			out.CleanupVerified = true
		}
		out.CleanupSeconds = time.Since(cleanupStart).Seconds()
	}()

	if err := os.Remove(disk); err != nil && !os.IsNotExist(err) {
		out.Error = fmt.Sprintf("remove old child disk: %v", err)
		return out
	}
	if err := vhd.CreateDiffVhd(disk, base, uint32(blockSizeMB)); err != nil {
		out.Error = fmt.Sprintf("create differencing VHDX: %v", err)
		return out
	}

	vmgs, vmrs, err := prepareGuestState(id, work, enableTPM)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	opts := vmConfigOptions{
		ID:                   id,
		Owner:                owner,
		DiskPath:             disk,
		MemoryMB:             memoryMB,
		CPUs:                 cpus,
		ServiceGUID:          strings.ToLower(serviceGUID),
		SecurityDescriptor:   securityDesc,
		SecureBootTemplate:   secureBoot,
		SecureBootTemplateID: secureBootID,
		EnableTPM:            enableTPM,
		GuestStateFilePath:   vmgs,
		RuntimeStateFilePath: vmrs,
		IsolationType:        isolationType,
	}
	if err := validateVMConfigOptions(opts); err != nil {
		out.Error = err.Error()
		return out
	}
	cfg := buildVMConfig(opts)
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		out.Error = fmt.Sprintf("encode HCS document: %v", err)
		return out
	}

	createStart := time.Now()
	sys, err := hcsCreate(id, string(cfgJSON))
	out.CreateSeconds = time.Since(createStart).Seconds()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	diskHandled = true
	defer func() {
		cleanupStart := time.Now()
		termStart := time.Now()
		if err := sys.terminate(cleanupTimeout); err != nil && out.Error == "" {
			out.Error = err.Error()
		}
		_ = sys.close()
		out.TerminateSeconds = time.Since(termStart).Seconds()

		gone, goneErr := waitForSystemGone(id, cleanupTimeout)
		if goneErr != nil && out.Error == "" {
			out.Error = goneErr.Error()
		}
		diskGone := true
		var diskErr error
		if !keep {
			diskGone, diskErr = removeDisk(disk, cleanupTimeout)
			if diskErr != nil && out.Error == "" {
				out.Error = diskErr.Error()
			}
		}
		out.CleanupSeconds = time.Since(cleanupStart).Seconds()
		out.CleanupVerified = gone && goneErr == nil && diskGone && diskErr == nil
	}()

	startBegin := time.Now()
	if err := sys.start(bootTimeout); err != nil {
		out.Error = fmt.Sprintf("start: %v", err)
		return out
	}
	out.StartSeconds = time.Since(startBegin).Seconds()

	runtimeID, err := waitForRuntimeID(sys, 15*time.Second)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.RuntimeID = runtimeID

	rtt, err := pingGuest(runtimeID, strings.ToLower(serviceGUID), bootTimeout)
	if err != nil {
		out.Error = fmt.Sprintf("HvSocket ping: %v", err)
		return out
	}
	out.ColdBootToPingSeconds = time.Since(startBegin).Seconds()
	out.PingRoundTripMillis = float64(rtt) / float64(time.Millisecond)
	return out
}

func waitForRuntimeID(sys *hcsSystemHandle, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		props, err := sys.properties()
		if err != nil {
			lastErr = err
		} else if props.RuntimeID != "" {
			return strings.ToLower(props.RuntimeID), nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if lastErr != nil {
		return "", fmt.Errorf("read RuntimeId: %w", lastErr)
	}
	return "", errors.New("HCS properties did not include RuntimeId")
}

func pingGuest(runtimeID, serviceGUID string, timeout time.Duration) (time.Duration, error) {
	vm, err := guid.FromString(runtimeID)
	if err != nil {
		return 0, fmt.Errorf("runtime id: %w", err)
	}
	svc, err := guid.FromString(serviceGUID)
	if err != nil {
		return 0, fmt.Errorf("service GUID: %w", err)
	}
	addr := &winio.HvsockAddr{VMID: vm, ServiceID: svc}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		conn, err := winio.Dial(ctx, addr)
		cancel()
		if err != nil {
			lastErr = err
			time.Sleep(250 * time.Millisecond)
			continue
		}
		pingStart := time.Now()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write([]byte("ping\n")); err != nil {
			_ = conn.Close()
			return 0, fmt.Errorf("write ping: %w", err)
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		rtt := time.Since(pingStart)
		_ = conn.Close()
		if err != nil {
			return 0, fmt.Errorf("read ping reply: %w", err)
		}
		if strings.TrimSpace(line) != "pong" {
			return 0, fmt.Errorf("unexpected ping reply %q", strings.TrimSpace(line))
		}
		return rtt, nil
	}
	if lastErr == nil {
		lastErr = errors.New("timed out")
	}
	return 0, lastErr
}

func waitForSystemGone(id string, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		systems, err := hcsEnumerate("{}")
		if err != nil {
			return false, err
		}
		found := false
		for _, s := range systems {
			if strings.EqualFold(s.ID, id) {
				found = true
				break
			}
		}
		if !found {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("compute system %s still present after %s", id, timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func removeDisk(path string, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		err := os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return true, nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return false, fmt.Errorf("remove child disk %s: %w", path, lastErr)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func reconcile(owner string, timeout time.Duration) ([]string, error) {
	var cleaned []string
	deadline := time.Now().Add(timeout)
	for {
		systems, err := hcsEnumerate("{}")
		if err != nil {
			return cleaned, err
		}
		var remaining []hcsSystemProperties
		for _, s := range systems {
			if !strings.EqualFold(s.Owner, owner) {
				continue
			}
			remaining = append(remaining, s)
			sys, err := hcsOpen(s.ID)
			if err != nil {
				// It may have disappeared between enumerate and open.
				continue
			}
			_ = sys.terminate(timeout)
			_ = sys.close()
			cleaned = append(cleaned, s.ID)
		}
		if len(remaining) == 0 {
			return cleaned, nil
		}
		if time.Now().After(deadline) {
			ids := make([]string, 0, len(remaining))
			for _, s := range remaining {
				ids = append(ids, s.ID)
			}
			return cleaned, fmt.Errorf("compute systems still owned by %s after %s: %s", owner, timeout, strings.Join(ids, ", "))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func prepareGuestState(id, work string, enableTPM bool) (vmgs, vmrs string, err error) {
	if !enableTPM {
		return "", "", nil
	}
	vmgs = filepath.Join(work, "vm.vmgs")
	vmrs = filepath.Join(work, "vm.vmrs")
	if _, statErr := os.Stat(vmgs); os.IsNotExist(statErr) {
		if err := hcsCreateEmptyGuestStateFile(vmgs); err != nil {
			return "", "", err
		}
	} else if statErr != nil {
		return "", "", statErr
	}
	if _, statErr := os.Stat(vmrs); os.IsNotExist(statErr) {
		if err := hcsCreateEmptyRuntimeStateFile(vmrs); err != nil {
			return "", "", err
		}
	} else if statErr != nil {
		return "", "", statErr
	}
	if err := hcsGrantVmAccess(id, vmgs); err != nil {
		return "", "", err
	}
	if err := hcsGrantVmAccess(id, vmrs); err != nil {
		return "", "", err
	}
	return vmgs, vmrs, nil
}

func removeWorkDir(path string) error {
	if path == "" {
		return nil
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("remove work directory %s: %w", path, err)
	}
	return nil
}

func startAbandoned(s sampleResult, base, owner, serviceGUID, securityDesc, secureBoot, secureBootID string, enableTPM bool, isolationType string, memoryMB uint64, cpus uint32, blockSizeMB uint, work string) error {
	if err := os.Remove(s.Disk); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove old child disk: %v", err)
	}
	if err := vhd.CreateDiffVhd(s.Disk, base, uint32(blockSizeMB)); err != nil {
		return fmt.Errorf("create differencing VHDX: %v", err)
	}
	vmgs, vmrs, err := prepareGuestState(s.ID, work, enableTPM)
	if err != nil {
		return err
	}
	opts := vmConfigOptions{
		ID:                   s.ID,
		Owner:                owner,
		DiskPath:             s.Disk,
		MemoryMB:             memoryMB,
		CPUs:                 cpus,
		ServiceGUID:          strings.ToLower(serviceGUID),
		SecurityDescriptor:   securityDesc,
		SecureBootTemplate:   secureBoot,
		SecureBootTemplateID: secureBootID,
		EnableTPM:            enableTPM,
		GuestStateFilePath:   vmgs,
		RuntimeStateFilePath: vmrs,
		IsolationType:        isolationType,
	}
	if err := validateVMConfigOptions(opts); err != nil {
		return err
	}
	cfgJSON, err := json.Marshal(buildVMConfig(opts))
	if err != nil {
		return err
	}
	sys, err := hcsCreate(s.ID, string(cfgJSON))
	if err != nil {
		return err
	}
	if err := sys.start(60 * time.Second); err != nil {
		_ = sys.close()
		return err
	}
	props, err := sys.properties()
	if err != nil {
		return err
	}
	state := map[string]string{"id": s.ID, "disk": s.Disk, "runtimeId": props.RuntimeID, "work": work}
	data, _ := json.MarshalIndent(state, "", "  ")
	_ = os.WriteFile(filepath.Join(work, "abandon.json"), data, 0o600)
	select {}
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := p * float64(len(sorted)-1)
	lo := int(pos)
	hi := lo + 1
	if hi >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	frac := pos - float64(lo)
	return sorted[lo] + frac*(sorted[hi]-sorted[lo])
}

func finish(rep report, jsonOut, failed bool) {
	if jsonOut {
		data, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(data))
	} else {
		fmt.Printf("host:         %s (%s/%s)\n", rep.Host.Hostname, rep.Host.OS, rep.Host.Arch)
		fmt.Printf("elevated:     %v\n", rep.Host.Elevated)
		fmt.Printf("hcs:          %v", rep.Host.HCSAvailable)
		if rep.Host.HCSError != "" {
			fmt.Printf(" (%s)", rep.Host.HCSError)
		}
		fmt.Println()
		if len(rep.Reconciled) > 0 {
			fmt.Printf("reconciled:   %s\n", strings.Join(rep.Reconciled, ", "))
		}
		if len(rep.Samples) > 0 {
			boots := make([]float64, 0, len(rep.Samples))
			cleanups := make([]float64, 0, len(rep.Samples))
			for _, s := range rep.Samples {
				fmt.Printf("sample %d:     id=%s boot-to-ping=%.2fs create=%.2fs cleanup=%.2fs verified=%v",
					s.Index, s.ID, s.ColdBootToPingSeconds, s.CreateSeconds, s.CleanupSeconds, s.CleanupVerified)
				if s.PingRoundTripMillis > 0 {
					fmt.Printf(" ping-rtt=%.2fms", s.PingRoundTripMillis)
				}
				if s.Error != "" {
					fmt.Printf(" error=%s", s.Error)
				}
				fmt.Println()
				if s.ColdBootToPingSeconds > 0 {
					boots = append(boots, s.ColdBootToPingSeconds)
				}
				if s.CleanupSeconds > 0 {
					cleanups = append(cleanups, s.CleanupSeconds)
				}
			}
			if len(boots) > 0 {
				sort.Float64s(boots)
				fmt.Printf("boot-to-ping: p50=%.2fs p95=%.2fs\n", percentile(boots, 0.5), percentile(boots, 0.95))
			}
			if len(cleanups) > 0 {
				sort.Float64s(cleanups)
				fmt.Printf("cleanup:      p50=%.2fs p95=%.2fs\n", percentile(cleanups, 0.5), percentile(cleanups, 0.95))
			}
		}
		if rep.Error != "" {
			fmt.Printf("error:        %s\n", rep.Error)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "spike:", err)
	os.Exit(1)
}
