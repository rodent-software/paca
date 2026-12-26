//go:build windows

package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Microsoft/go-winio/vhd"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/hcs"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/pacafile"
)

const (
	windowsBootstrapTimeout      = 45 * time.Minute
	windowsVerifyAgentTimeout    = 5 * time.Minute
	windowsVerifyShutdownTimeout = 2 * time.Minute
)

// scratchWindowsBase installs Windows from the bootstrap ISO into a dynamic
// VHDX using an unattended answer file on a small tools ISO, promotes the
// installed disk into a hidden prepared Paca image, and verifies that a fresh
// HCS boot reaches the embedded guest agent before returning it.
func scratchWindowsBase(ctx context.Context, plan pacafile.Plan, homeDir, suffix string, log io.Writer) (base scratchBase, err error) {
	if plan.File.Bootstrap == nil {
		return scratchBase{}, fmt.Errorf("Pacafile has no bootstrap")
	}
	bootstrap := plan.File.Bootstrap
	if log == nil {
		log = io.Discard
	}
	logf := func(format string, args ...any) { fmt.Fprintf(log, "paca: "+format+"\n", args...) }
	agent, err := agentbin.Windows.Binary()
	if err != nil {
		return scratchBase{}, fmt.Errorf("no embedded Windows agent for scratch bootstrap: %w", err)
	}
	imageName := windowsScratchBaseName(plan, agent)
	imageDir := home.ImageDir(homeDir, imageName)
	if validCachedWindowsBase(imageDir) {
		logf("using cached Windows installed base")
		return scratchBase{
			Name:    imageName,
			Dir:     imageDir,
			Digest:  plan.ScratchDigest,
			Cleanup: func() {},
		}, nil
	}
	if _, statErr := os.Stat(imageDir); statErr == nil {
		if err := removeAllWithRetry(imageDir); err != nil {
			return scratchBase{}, fmt.Errorf("remove incomplete cached Windows base: %w", err)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return scratchBase{}, statErr
	}
	isoPath, err := resolveBootstrapSource(ctx, homeDir, bootstrap.Source(), "Windows ISO", log)
	if err != nil {
		return scratchBase{}, err
	}
	diskSize, err := windowsScratchDiskSize(plan)
	if err != nil {
		return scratchBase{}, err
	}
	password, err := generateWindowsPassword()
	if err != nil {
		return scratchBase{}, err
	}
	imageIndex := bootstrap.ImageIndex
	if imageIndex <= 0 {
		imageIndex = windowsDefaultImageIndex
	}
	answer, err := windowsAutounattendXML(windowsAutounattendOptions{
		Username:   windowsBootstrapUser,
		Password:   password,
		ImageIndex: imageIndex,
		ProductKey: bootstrap.ProductKey,
	})
	if err != nil {
		return scratchBase{}, err
	}
	cpuCount := plan.File.Resources.CPU
	if cpuCount <= 0 {
		cpuCount = 2
	}
	memoryMiB := 4096
	if parsed, parseErr := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory)); parseErr != nil {
		return scratchBase{}, fmt.Errorf("resources.memory: %w", parseErr)
	} else if parsed > 0 {
		memoryMiB = parsed
	}
	if err := os.MkdirAll(home.Runs(homeDir), 0o755); err != nil {
		return scratchBase{}, err
	}
	workDir, err := os.MkdirTemp(home.Runs(homeDir), ".paca-scratch-"+suffix+"-")
	if err != nil {
		return scratchBase{}, err
	}
	defer func() { _ = removeAllWithRetry(workDir) }()

	promoted := false
	defer func() {
		if err != nil && promoted {
			_ = removeAllWithRetry(imageDir)
		}
	}()
	diskPath := filepath.Join(workDir, "install.vhdx")
	toolsPath := filepath.Join(workDir, "paca-tools.iso")
	diskSizeLabel := strings.TrimSpace(string(plan.File.Resources.Disk))
	if diskSizeLabel == "" {
		if diskSize%(1<<30) == 0 {
			diskSizeLabel = fmt.Sprintf("%dGiB", diskSize>>30)
		} else {
			diskSizeLabel = formatByteCount(int64(diskSize))
		}
	}
	logf("creating Windows scratch disk %s from %s", diskSizeLabel, filepath.Base(isoPath))
	if err := vhd.CreateVhdx(diskPath, uint32(diskSize>>30), 32); err != nil {
		return scratchBase{}, fmt.Errorf("create Windows scratch VHDX: %w", err)
	}
	if err := createWindowsToolsISO(toolsPath, map[string][]byte{
		windowsAutounattendName:     answer,
		"paca-agent.exe":            agent,
		windowsInstallAgentFilename: windowsInstallAgentScript(),
	}, windowsToolsVolumeLabel); err != nil {
		return scratchBase{}, fmt.Errorf("create Windows tools ISO: %w", err)
	}
	vmName := "paca-bootstrap-" + suffix
	logf("installing Windows in temporary Hyper-V VM %s (unattended; this takes several minutes)", vmName)
	installStart := time.Now()
	if err := installWindowsUnattended(ctx, hyperVInstallOptions{
		VMName:     vmName,
		WorkDir:    workDir,
		DiskPath:   diskPath,
		WindowsISO: isoPath,
		ToolsISO:   toolsPath,
		MemoryMiB:  memoryMiB,
		CPUCount:   cpuCount,
	}, log); err != nil {
		return scratchBase{}, err
	}
	logf("Windows setup finished in %s", time.Since(installStart).Round(time.Second))
	if err := promoteWindowsScratchImage(imageDir, diskPath, plan.Platform.Arch, cpuCount, memoryMiB, diskSize); err != nil {
		return scratchBase{}, err
	}
	promoted = true
	logf("verifying installed Windows scratch image on HCS")
	verifyStart := time.Now()
	if err := verifyWindowsScratchImage(ctx, imageDir, workDir, cpuCount, memoryMiB, log); err != nil {
		return scratchBase{}, err
	}
	logf("verified Windows scratch image with guest agent in %s", time.Since(verifyStart).Round(time.Second))
	return scratchBase{
		Name:    imageName,
		Dir:     imageDir,
		Digest:  plan.ScratchDigest,
		Cleanup: func() {},
	}, nil
}

func promoteWindowsScratchImage(imageDir, diskPath, arch string, cpuCount, memoryMiB int, diskSize uint64) error {
	if arch == "" {
		arch = runtime.GOARCH
	}
	if cpuCount <= 0 {
		cpuCount = 2
	}
	if memoryMiB <= 0 {
		memoryMiB = 4096
	}
	if err := os.MkdirAll(filepath.Dir(imageDir), 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(imageDir); err != nil {
		return err
	}
	if err := os.Mkdir(imageDir, 0o755); err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(imageDir)
		}
	}()
	if err := moveWindowsFile(diskPath, filepath.Join(imageDir, "disk.vhdx")); err != nil {
		return fmt.Errorf("promote Windows scratch disk: %w", err)
	}
	config := image.Config{
		Version:    1,
		OS:         "windows",
		Arch:       arch,
		Boot:       "disk",
		CPUCount:   cpuCount,
		MemorySize: uint64(memoryMiB) << 20,
		DiskSize:   diskSize,
		MACAddress: "02:00:00:00:00:01",
		DiskFormat: "vhdx",
		VTPM:       false,
	}
	configData, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(imageDir, "config.json"), configData, 0o644); err != nil {
		return err
	}
	marker := image.AgentMarker{
		ProtocolVersion: protocol.Version,
		Port:            protocol.DefaultPort,
		User:            "",
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
		AgentPath:       windowsAgentGuestPath,
		GuestOS:         "windows",
	}
	markerData, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(imageDir, "agent.json"), markerData, 0o644); err != nil {
		return err
	}
	if _, err := image.Load(imageDir); err != nil {
		return fmt.Errorf("load promoted Windows scratch image: %w", err)
	}
	cleanup = false
	return nil
}

type hyperVInstallOptions struct {
	VMName     string
	WorkDir    string
	DiskPath   string
	WindowsISO string
	ToolsISO   string
	MemoryMiB  int
	CPUCount   int
}

func installWindowsUnattended(ctx context.Context, options hyperVInstallOptions, log io.Writer) error {
	if log == nil {
		log = io.Discard
	}
	if options.MemoryMiB <= 0 {
		options.MemoryMiB = 4096
	}
	if options.CPUCount <= 0 {
		options.CPUCount = 2
	}
	vmDir := filepath.Join(options.WorkDir, "hyperv")
	if err := os.MkdirAll(vmDir, 0o755); err != nil {
		return err
	}
	defer func() {
		// Best-effort cleanup if creation or setup fails or the host is
		// interrupted. A successful path removes the VM explicitly below.
		_ = removeHyperVVM(options.VMName)
	}()
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	_, err := runPowerShellScript(runCtx, hyperVCreateScript(options, vmDir))
	cancel()
	if err != nil {
		return fmt.Errorf("start Windows setup VM: %w", err)
	}
	logStart := time.Now()
	nextProgress := logStart.Add(30 * time.Second)
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("Windows scratch bootstrap cancelled: %w", err)
		}
		state, err := queryHyperVVMState(ctx, options.VMName)
		if err != nil {
			return fmt.Errorf("query Windows setup VM: %w", err)
		}
		if strings.EqualFold(strings.TrimSpace(state), "Off") {
			break
		}
		if time.Since(logStart) >= windowsBootstrapTimeout {
			return fmt.Errorf("Windows setup did not finish within %s (VM state %s)", windowsBootstrapTimeout, state)
		}
		if time.Now().After(nextProgress) {
			fmt.Fprintf(log, "paca: Windows setup still running after %s (VM state %s)\n", time.Since(logStart).Round(time.Second), state)
			nextProgress = time.Now().Add(60 * time.Second)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("Windows scratch bootstrap cancelled: %w", ctx.Err())
		case <-time.After(5 * time.Second):
		}
	}
	if err := removeHyperVVMWithRetry(options.VMName); err != nil {
		return fmt.Errorf("remove Windows setup VM: %w", err)
	}
	return nil
}

func hyperVCreateScript(options hyperVInstallOptions, vmDir string) string {
	memoryBytes := uint64(options.MemoryMiB) << 20
	template := `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$vmName = __VM_NAME__
$vmPath = __VM_PATH__
$vhd = __VHD__
$isoWindows = __ISO_WINDOWS__
$isoTools = __ISO_TOOLS__
New-Item -ItemType Directory -Force -Path $vmPath | Out-Null
New-VM -Name $vmName -Path $vmPath -MemoryStartupBytes __MEMORY_BYTES__ -Generation 2 -NoVHD -ErrorAction Stop | Out-Null
Set-VMProcessor -VMName $vmName -Count __CPU_COUNT__ -ErrorAction Stop
Set-VMMemory -VMName $vmName -DynamicMemoryEnabled $false -StartupBytes __MEMORY_BYTES__ -ErrorAction Stop
Set-VM -Name $vmName -AutomaticCheckpointsEnabled $false -ErrorAction Stop
Add-VMHardDiskDrive -VMName $vmName -Path $vhd -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0 -ErrorAction Stop
Add-VMDvdDrive -VMName $vmName -Path $isoWindows -ErrorAction Stop | Out-Null
Add-VMDvdDrive -VMName $vmName -Path $isoTools -ErrorAction Stop | Out-Null
Get-VMNetworkAdapter -VMName $vmName -ErrorAction SilentlyContinue | Remove-VMNetworkAdapter -ErrorAction SilentlyContinue
$disk = Get-VMHardDiskDrive -VMName $vmName
$dvds = @(Get-VMDvdDrive -VMName $vmName | Sort-Object ControllerNumber,ControllerLocation)
$bootOrder = @($disk) + $dvds
Set-VMFirmware -VMName $vmName -EnableSecureBoot On -SecureBootTemplate MicrosoftWindows -BootOrder $bootOrder -ErrorAction Stop
Start-VM -Name $vmName -ErrorAction Stop
# Windows installation media waits for a key press before loading the UEFI boot loader.
$system = Get-CimInstance -Namespace root/virtualization/v2 -ClassName Msvm_ComputerSystem -Filter "ElementName='$vmName'"
$keyboard = Get-CimAssociatedInstance -InputObject $system -ResultClassName Msvm_Keyboard
$keyDeadline = (Get-Date).AddSeconds(12)
while ((Get-Date) -lt $keyDeadline) {
    Invoke-CimMethod -InputObject $keyboard -MethodName TypeText -Arguments @{ AsciiText = ' ' } -ErrorAction SilentlyContinue | Out-Null
    Start-Sleep -Milliseconds 300
}
`

	return strings.NewReplacer(
		"__VM_NAME__", powershellQuote(options.VMName),
		"__VM_PATH__", powershellQuote(vmDir),
		"__VHD__", powershellQuote(options.DiskPath),
		"__ISO_WINDOWS__", powershellQuote(options.WindowsISO),
		"__ISO_TOOLS__", powershellQuote(options.ToolsISO),
		"__MEMORY_BYTES__", fmt.Sprintf("%d", memoryBytes),
		"__CPU_COUNT__", fmt.Sprintf("%d", options.CPUCount),
	).Replace(template)
}

func queryHyperVVMState(ctx context.Context, name string) (string, error) {
	script := "$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n(Get-VM -Name " +
		powershellQuote(name) + " -ErrorAction Stop).State.ToString()"
	output, err := runPowerShellScript(ctx, script)
	if err != nil {
		return "", err
	}
	lines := strings.Fields(output)
	if len(lines) == 0 {
		return "", errors.New("Get-VM returned no state")
	}
	return lines[len(lines)-1], nil
}

func removeHyperVVM(name string) error {
	script := "$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n$vm = Get-VM -Name " +
		powershellQuote(name) + " -ErrorAction SilentlyContinue\nif ($vm) {\n  if ($vm.State -ne 'Off') { Stop-VM -Name " +
		powershellQuote(name) + " -TurnOff -Force -ErrorAction SilentlyContinue }\n  Remove-VM -Name " +
		powershellQuote(name) + " -Force -ErrorAction Stop\n}"
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := runPowerShellScript(ctx, script)
	return err
}

func removeHyperVVMWithRetry(name string) error {
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		err = removeHyperVVM(name)
		if err == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
	}
	return err
}

func runPowerShellScript(ctx context.Context, script string) (string, error) {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	output, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		if text == "" {
			return "", err
		}
		return text, fmt.Errorf("%w: %s", err, text)
	}
	return text, nil
}

func powershellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func verifyWindowsScratchImage(ctx context.Context, imageDir, workDir string, cpuCount, memoryMiB int, log io.Writer) error {
	diskPath := filepath.Join(imageDir, "disk.vhdx")
	verifyDisk := filepath.Join(workDir, "verify.vhdx")
	if err := vhd.CreateDiffVhd(verifyDisk, diskPath, 32); err != nil {
		return fmt.Errorf("create verification VHDX: %w", err)
	}
	machine, err := hcs.NewMachine(hypervisor.Spec{
		Directory:   filepath.Join(workDir, "verify-vm"),
		CPUCount:    cpuCount,
		MemoryBytes: uint64(memoryMiB) << 20,
		Network:     "none",
		HCS:         &hypervisor.HCSConfig{DiskPath: verifyDisk},
	})
	if err != nil {
		return fmt.Errorf("create HCS verification machine: %w", err)
	}
	defer machine.Close()
	if err := machine.Start(ctx); err != nil {
		return fmt.Errorf("start HCS verification machine: %w", err)
	}
	defer func() { _ = machine.Stop(context.Background()) }()
	client, err := waitForWindowsGuestAgent(ctx, machine, windowsVerifyAgentTimeout)
	if err != nil {
		return fmt.Errorf("verify Windows scratch image boot: %w", err)
	}
	var stdout strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"cmd.exe", "/c", "echo scratch-ready"}}, guest.ExecOptions{
		Timeout:  30 * time.Second,
		OnStdout: func(data []byte) { _, _ = stdout.Write(data) },
	})
	if err != nil {
		client.Close()
		return fmt.Errorf("verify Windows scratch image agent exec: %w", err)
	}
	if status != 0 || !strings.Contains(stdout.String(), "scratch-ready") {
		client.Close()
		return fmt.Errorf("verify Windows scratch image agent exec failed: status %d output %q", status, strings.TrimSpace(stdout.String()))
	}
	if log == nil {
		log = io.Discard
	}
	shutdownStatus, shutdownErr := client.Exec(protocol.ExecRequest{Command: []string{"shutdown.exe", "/s", "/t", "5", "/f"}}, guest.ExecOptions{Timeout: 20 * time.Second})
	if shutdownErr != nil {
		fmt.Fprintf(log, "paca: verification guest shutdown command: %v\n", shutdownErr)
	} else if shutdownStatus != 0 {
		fmt.Fprintf(log, "paca: verification guest shutdown command exited with status %d\n", shutdownStatus)
	}
	client.Close()
	// HCS keeps a Windows compute system in Running until the host closes or
	// terminates it, so wait for Windows to flush and power off after the
	// scheduled shutdown, then release the HCS VM.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Second):
	}
	if err := machine.Stop(ctx); err != nil {
		return fmt.Errorf("stop HCS verification machine: %w", err)
	}
	return nil
}

func waitForWindowsGuestAgent(ctx context.Context, machine hypervisor.Machine, timeout time.Duration) (*guest.Client, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if lastErr != nil {
				return nil, fmt.Errorf("guest agent did not answer within %s: %w", timeout, lastErr)
			}
			return nil, fmt.Errorf("guest agent did not answer within %s", timeout)
		}
		chunk := remaining
		if chunk > 30*time.Second {
			chunk = 30 * time.Second
		}
		conn, err := machine.AgentConn(ctx, protocol.DefaultPort, chunk)
		if err != nil {
			lastErr = err
			if time.Now().After(deadline) {
				continue
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		client, err := guest.Connect(conn, 10*time.Second)
		if err != nil {
			lastErr = err
			_ = conn.Close()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		return client, nil
	}
}

func moveWindowsFile(source, destination string) error {
	if err := os.Rename(source, destination); err == nil {
		return nil
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(destination)
	if err != nil {
		return err
	}
	buffer := make([]byte, 4<<20)
	if _, err := io.CopyBuffer(out, in, buffer); err != nil {
		out.Close()
		_ = os.Remove(destination)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(destination)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(destination)
		return err
	}
	_ = os.Remove(source)
	return nil
}

func removeAllWithRetry(path string) error {
	var err error
	for attempt := 0; attempt < 12; attempt++ {
		err = os.RemoveAll(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * 250 * time.Millisecond)
	}
	return err
}
