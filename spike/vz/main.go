//go:build darwin && arm64

// Command paca-vz-spike is the M0 feasibility probe for the Go/VZ backend.
//
// It boots a copy of an existing prepared macOS image, optionally with no
// network or VZ NAT, connects to the guest agent over virtio-vsock, runs a
// command, and optionally mounts one host directory over virtiofs. It is not
// the Paca runtime; it proves the pieces the runtime will need.
package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Code-Hex/vz/v3"
)

const (
	helloFrame  = byte(1)
	execFrame   = byte(2)
	stdoutFrame = byte(3)
	stderrFrame = byte(4)
	exitFrame   = byte(5)
	errorFrame  = byte(6)
)

type guestConfig struct {
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	CPUCount      int    `json:"cpuCount"`
	MemorySize    uint64 `json:"memorySize"`
	MACAddress    string `json:"macAddress"`
	DiskFormat    string `json:"diskFormat"`
	ECID          string `json:"ecid"`
	HardwareModel string `json:"hardwareModel"`
}

type agentMarker struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Port            uint32 `json:"port"`
	GuestOS         string `json:"guestOS"`
}

type helloMessage struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Service         string `json:"service"`
	UID             uint32 `json:"uid"`
	PID             int32  `json:"pid"`
}

type execRequest struct {
	Command     []string          `json:"command"`
	Cwd         string            `json:"cwd,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Stdin       bool              `json:"stdin,omitempty"`
	User        string            `json:"user,omitempty"`
}

type exitMessage struct {
	Status int32 `json:"status"`
}

type errorMessage struct {
	Message string `json:"message"`
}

type result struct {
	Image        string  `json:"image"`
	Network      string  `json:"network"`
	Share        bool    `json:"share"`
	BootSeconds  float64 `json:"bootSeconds"`
	ExecSeconds  float64 `json:"execSeconds"`
	ExitStatus   int32   `json:"exitStatus"`
	Stdout       string  `json:"stdout"`
	Stderr       string  `json:"stderr"`
	GuestVersion string  `json:"guestVersion,omitempty"`
}

func main() {
	home := os.Getenv("PACA_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			fatal(err)
		}
		home = filepath.Join(userHome, ".paca")
	}
	var (
		image       = flag.String("image", filepath.Join(home, "vms", "tahoe-base"), "prepared image directory")
		network     = flag.String("network", "none", "network mode: none or nat")
		share       = flag.String("share", "", "optional host:tag:guest share")
		command     = flag.String("command", "/usr/bin/sw_vers -productVersion", "guest command")
		bootTimeout = flag.Duration("boot-timeout", 180*time.Second, "time to wait for the guest agent")
		keep        = flag.Bool("keep", false, "keep the cloned run directory")
		jsonOut     = flag.Bool("json", false, "print the result as JSON")
	)
	flag.Parse()

	r, err := run(*image, *network, *share, *command, *bootTimeout, *keep)
	if err != nil {
		fatal(err)
	}
	if *jsonOut {
		data, _ := json.MarshalIndent(r, "", "  ")
		fmt.Println(string(data))
		return
	}
	fmt.Printf("image:       %s\n", r.Image)
	fmt.Printf("network:     %s\n", r.Network)
	fmt.Printf("share:       %v\n", r.Share)
	fmt.Printf("boot:        %.2fs\n", r.BootSeconds)
	fmt.Printf("exec:        %.2fs\n", r.ExecSeconds)
	fmt.Printf("exit:        %d\n", r.ExitStatus)
	fmt.Printf("stdout:      %s\n", strings.TrimSpace(r.Stdout))
	if strings.TrimSpace(r.Stderr) != "" {
		fmt.Printf("stderr:      %s\n", strings.TrimSpace(r.Stderr))
	}
}

func run(image, network, share, command string, bootTimeout time.Duration, keep bool) (*result, error) {
	if network != "none" && network != "nat" {
		return nil, fmt.Errorf("network must be none or nat, got %q", network)
	}
	config, marker, err := loadImage(image)
	if err != nil {
		return nil, err
	}
	runDir, err := cloneImage(image)
	if err != nil {
		return nil, err
	}
	if !keep {
		defer os.RemoveAll(filepath.Dir(runDir))
	}
	fmt.Fprintf(os.Stderr, "spike: cloned %s to %s\n", image, runDir)

	shareTag := ""
	shareGuest := ""
	shareHost := ""
	if share != "" {
		parts := strings.SplitN(share, ":", 3)
		if len(parts) != 3 {
			return nil, errors.New("--share must be host:tag:guest")
		}
		shareHost, shareTag, shareGuest = parts[0], parts[1], parts[2]
		if _, err := os.Stat(shareHost); err != nil {
			return nil, fmt.Errorf("share host path: %w", err)
		}
	}

	configuration, err := makeConfiguration(runDir, config, network, shareHost, shareTag)
	if err != nil {
		return nil, err
	}
	if ok, err := configuration.Validate(); err != nil || !ok {
		return nil, fmt.Errorf("VZ configuration is invalid: %v", err)
	}
	machine, err := vz.NewVirtualMachine(configuration)
	if err != nil {
		return nil, fmt.Errorf("new virtual machine: %w", err)
	}
	started := time.Now()
	if err := machine.Start(vz.WithStartUpFromMacOSRecovery(false)); err != nil {
		return nil, fmt.Errorf("start virtual machine: %w", err)
	}
	defer stop(machine)

	conn, err := connectAgent(machine, marker.Port, bootTimeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	bootSeconds := time.Since(started).Seconds()

	args := []string{"/bin/sh", "-c", command}
	if shareHost != "" {
		mount := fmt.Sprintf("mkdir -p %s && mount -t virtiofs %s %s && %s",
			shellQuote(shareGuest), shellQuote(shareTag), shellQuote(shareGuest), command)
		args = []string{"/bin/sh", "-c", mount}
	}
	execStart := time.Now()
	status, stdout, stderr, err := execGuest(conn, args, 120*time.Second)
	if err != nil {
		return nil, err
	}
	return &result{
		Image:       image,
		Network:     network,
		Share:       shareHost != "",
		BootSeconds: bootSeconds,
		ExecSeconds: time.Since(execStart).Seconds(),
		ExitStatus:  status,
		Stdout:      string(stdout),
		Stderr:      string(stderr),
	}, nil
}

func loadImage(dir string) (guestConfig, agentMarker, error) {
	var config guestConfig
	var marker agentMarker
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return config, marker, err
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return config, marker, fmt.Errorf("config.json: %w", err)
	}
	if config.OS != "darwin" || config.Arch != "arm64" {
		return config, marker, fmt.Errorf("image is %s/%s, want darwin/arm64", config.OS, config.Arch)
	}
	data, err = os.ReadFile(filepath.Join(dir, "agent.json"))
	if err != nil {
		return config, marker, fmt.Errorf("prepared agent marker: %w", err)
	}
	if err := json.Unmarshal(data, &marker); err != nil {
		return config, marker, fmt.Errorf("agent.json: %w", err)
	}
	if marker.ProtocolVersion != 1 {
		return config, marker, fmt.Errorf("agent protocol %d, want 1", marker.ProtocolVersion)
	}
	if marker.Port == 0 {
		marker.Port = 8080
	}
	return config, marker, nil
}

func cloneImage(image string) (string, error) {
	root, err := os.MkdirTemp("", "paca-vz-spike-")
	if err != nil {
		return "", err
	}
	runDir := filepath.Join(root, filepath.Base(image))
	cmd := exec.Command("/bin/cp", "-c", "-R", image, runDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		cmd = exec.Command("/bin/cp", "-R", image, runDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			os.RemoveAll(root)
			return "", fmt.Errorf("clone image: %v: %s", err, out)
		}
	} else if len(out) > 0 {
		fmt.Fprintf(os.Stderr, "spike: clone: %s\n", out)
	}
	return runDir, nil
}

func makeConfiguration(dir string, config guestConfig, network, shareHost, shareTag string) (*vz.VirtualMachineConfiguration, error) {
	hardwareData, err := base64.StdEncoding.DecodeString(config.HardwareModel)
	if err != nil {
		return nil, fmt.Errorf("hardware model: %w", err)
	}
	hardware, err := vz.NewMacHardwareModelWithData(hardwareData)
	if err != nil {
		return nil, err
	}
	if !hardware.Supported() {
		return nil, errors.New("hardware model is not supported by this host")
	}
	ecidData, err := base64.StdEncoding.DecodeString(config.ECID)
	if err != nil {
		return nil, fmt.Errorf("ecid: %w", err)
	}
	identifier, err := vz.NewMacMachineIdentifierWithData(ecidData)
	if err != nil {
		return nil, err
	}
	aux, err := vz.NewMacAuxiliaryStorage(filepath.Join(dir, "nvram.bin"))
	if err != nil {
		return nil, err
	}
	platform, err := vz.NewMacPlatformConfiguration(
		vz.WithMacHardwareModel(hardware),
		vz.WithMacMachineIdentifier(identifier),
		vz.WithMacAuxiliaryStorage(aux),
	)
	if err != nil {
		return nil, err
	}
	bootLoader, err := vz.NewMacOSBootLoader()
	if err != nil {
		return nil, err
	}
	cpu := uint(config.CPUCount)
	if cpu == 0 {
		cpu = 4
	}
	memory := config.MemorySize
	if memory == 0 {
		memory = 8 << 30
	}
	configuration, err := vz.NewVirtualMachineConfiguration(bootLoader, cpu, memory)
	if err != nil {
		return nil, err
	}
	configuration.SetPlatformVirtualMachineConfiguration(platform)

	disk, err := vz.NewDiskImageStorageDeviceAttachment(filepath.Join(dir, "disk.img"), false)
	if err != nil {
		return nil, err
	}
	block, err := vz.NewVirtioBlockDeviceConfiguration(disk)
	if err != nil {
		return nil, err
	}
	configuration.SetStorageDevicesVirtualMachineConfiguration([]vz.StorageDeviceConfiguration{block})

	entropy, err := vz.NewVirtioEntropyDeviceConfiguration()
	if err != nil {
		return nil, err
	}
	configuration.SetEntropyDevicesVirtualMachineConfiguration([]*vz.VirtioEntropyDeviceConfiguration{entropy})

	socket, err := vz.NewVirtioSocketDeviceConfiguration()
	if err != nil {
		return nil, err
	}
	configuration.SetSocketDevicesVirtualMachineConfiguration([]vz.SocketDeviceConfiguration{socket})

	if network == "nat" {
		attachment, err := vz.NewNATNetworkDeviceAttachment()
		if err != nil {
			return nil, err
		}
		device, err := vz.NewVirtioNetworkDeviceConfiguration(attachment)
		if err != nil {
			return nil, err
		}
		hw, err := net.ParseMAC(config.MACAddress)
		if err != nil {
			return nil, fmt.Errorf("MAC address: %w", err)
		}
		mac, err := vz.NewMACAddress(hw)
		if err != nil {
			return nil, err
		}
		device.SetMACAddress(mac)
		configuration.SetNetworkDevicesVirtualMachineConfiguration([]*vz.VirtioNetworkDeviceConfiguration{device})
	}

	if shareHost != "" {
		dirShare, err := vz.NewSharedDirectory(shareHost, false)
		if err != nil {
			return nil, err
		}
		share, err := vz.NewSingleDirectoryShare(dirShare)
		if err != nil {
			return nil, err
		}
		fs, err := vz.NewVirtioFileSystemDeviceConfiguration(shareTag)
		if err != nil {
			return nil, err
		}
		fs.SetDirectoryShare(share)
		configuration.SetDirectorySharingDevicesVirtualMachineConfiguration(
			[]vz.DirectorySharingDeviceConfiguration{fs})
	}

	// Headless: no graphics, audio, keyboard or pointing device.
	configuration.SetGraphicsDevicesVirtualMachineConfiguration(nil)
	configuration.SetAudioDevicesVirtualMachineConfiguration(nil)
	configuration.SetKeyboardsVirtualMachineConfiguration(nil)
	configuration.SetPointingDevicesVirtualMachineConfiguration(nil)
	return configuration, nil
}

func stop(machine *vz.VirtualMachine) {
	if machine == nil || machine.State() == vz.VirtualMachineStateStopped {
		return
	}
	_ = machine.Stop()
}

func connectAgent(machine *vz.VirtualMachine, port uint32, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		devices := machine.SocketDevices()
		if len(devices) == 0 {
			return nil, errors.New("virtual machine has no socket device")
		}
		type connection struct {
			conn net.Conn
			err  error
		}
		ch := make(chan connection, 1)
		go func() {
			conn, err := devices[0].Connect(port)
			ch <- connection{conn: conn, err: err}
		}()
		select {
		case got := <-ch:
			if got.err != nil {
				last = got.err
				break
			}
			conn := got.conn
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			typ, payload, err := readFrame(conn)
			if err != nil {
				conn.Close()
				last = err
				break
			}
			if typ != helloFrame {
				conn.Close()
				last = fmt.Errorf("agent sent frame %d before hello", typ)
				break
			}
			var hello helloMessage
			if err := json.Unmarshal(payload, &hello); err != nil {
				conn.Close()
				last = err
				break
			}
			if hello.ProtocolVersion != 1 {
				conn.Close()
				last = fmt.Errorf("agent protocol %d, want 1", hello.ProtocolVersion)
				break
			}
			_ = conn.SetReadDeadline(time.Time{})
			return conn, nil
		case <-time.After(10 * time.Second):
			last = errors.New("vsock connect timed out")
		}
		time.Sleep(300 * time.Millisecond)
	}
	if last == nil {
		last = errors.New("timed out")
	}
	return nil, fmt.Errorf("guest agent did not answer on vsock port %d: %w", port, last)
}

func execGuest(conn net.Conn, command []string, timeout time.Duration) (int32, []byte, []byte, error) {
	request, err := json.Marshal(execRequest{Command: command})
	if err != nil {
		return 0, nil, nil, err
	}
	if err := writeFrame(conn, execFrame, request); err != nil {
		return 0, nil, nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	var stdout, stderr []byte
	for {
		typ, payload, err := readFrame(conn)
		if err != nil {
			return 0, stdout, stderr, err
		}
		switch typ {
		case stdoutFrame:
			stdout = append(stdout, payload...)
		case stderrFrame:
			stderr = append(stderr, payload...)
		case exitFrame:
			var exit exitMessage
			if err := json.Unmarshal(payload, &exit); err != nil {
				return 0, stdout, stderr, err
			}
			return exit.Status, stdout, stderr, nil
		case errorFrame:
			var message errorMessage
			_ = json.Unmarshal(payload, &message)
			return 0, stdout, stderr, errors.New(message.Message)
		}
	}
}

func readFrame(conn net.Conn) (byte, []byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return 0, nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length < 1 || length > 16<<20 {
		return 0, nil, fmt.Errorf("invalid frame length %d", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(conn, body); err != nil {
		return 0, nil, err
	}
	return body[0], body[1:], nil
}

func writeFrame(conn net.Conn, typ byte, payload []byte) error {
	if len(payload)+1 > 16<<20 {
		return errors.New("frame too large")
	}
	header := make([]byte, 5+len(payload))
	binary.BigEndian.PutUint32(header, uint32(len(payload)+1))
	header[4] = typ
	copy(header[5:], payload)
	_, err := conn.Write(header)
	return err
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "spike:", err)
	os.Exit(1)
}
