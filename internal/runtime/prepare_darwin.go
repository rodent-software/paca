//go:build darwin

package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/vz"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// PrepareOptions configure first-time image preparation.
type PrepareOptions struct {
	Password string
	Agent    string // optional host path; empty uses the embedded Darwin agent
	Port     uint32
	Timeout  time.Duration
	Force    bool
	Keep     bool
	// Fresh marks an image that was just installed from an IPSW. Its first boot
	// uses Virtualization.framework guest provisioning to create the admin
	// account and enable Remote Login before the normal SSH agent install.
	Fresh    bool
	FullName string
	Context  context.Context
}

// Prepare installs the guest agent into an image that has no agent yet.
//
// For a macOS image this is the SSH bootstrap for an image that has no agent
// yet: boot a throwaway clone with NAT, wait for the DHCP lease, install the
// agent and launchd job as root, prove the agent answers over vsock, shut down
// cleanly, and promote the clone's disk and NVRAM back into the image.
func Prepare(homeDir, imageName string, options PrepareOptions) error {
	if options.Timeout <= 0 {
		options.Timeout = 900 * time.Second
	}
	if options.Password == "" {
		options.Password = os.Getenv("PACA_GUEST_PASSWORD")
	}
	if options.Password == "" {
		options.Password = "admin"
	}
	if options.Port == 0 {
		options.Port = protocol.DefaultPort
	}
	imageDir := home.ImageDir(homeDir, imageName)
	img, err := image.Load(imageDir)
	if err != nil {
		return fmt.Errorf("%s is not an image: %w", imageName, err)
	}
	if img.Agent != nil && !options.Force {
		return fmt.Errorf("%s is already prepared; use --force", imageName)
	}
	if img.Config.OS == "linux" {
		if err := validateLinuxGuest(img); err != nil {
			return err
		}
		var agent []byte
		if options.Agent != "" {
			agent, err = os.ReadFile(options.Agent)
			if err != nil {
				return err
			}
		} else {
			agent, err = agentbin.Linux().Binary()
			if err != nil {
				return fmt.Errorf("no embedded Linux agent: %w; pass --agent", err)
			}
		}
		return image.InstallLinuxAgent(img.Dir, agent, image.LinuxAgentPort)
	}
	if img.Config.OS == "windows" {
		return fmt.Errorf("image %s is windows/%s; Windows guests are not supported on macOS hosts; use Windows Hyper-V/HCS", img.Name, img.Config.Arch)
	}
	if img.Config.OS != "darwin" || img.Config.Arch != "arm64" {
		return fmt.Errorf("image is %s/%s, want darwin/arm64", img.Config.OS, img.Config.Arch)
	}
	var agent []byte
	if options.Agent != "" {
		agent, err = os.ReadFile(options.Agent)
		if err != nil {
			return err
		}
	} else {
		agent, err = agentbin.Darwin.Binary()
		if err != nil {
			return fmt.Errorf("no embedded Darwin agent: %w; pass --agent", err)
		}
	}
	if len(agent) == 0 {
		return errors.New("agent binary is empty")
	}
	if err := os.MkdirAll(home.Runs(homeDir), 0o755); err != nil {
		return err
	}
	runDir := filepath.Join(home.Runs(homeDir), "prepare-"+randomSuffix())
	if err := cloneImage(imageDir, runDir); err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(runDir)
		}
	}()
	mac := stableMAC("prepare:" + imageName)
	config := img.Config
	config.MACAddress = mac
	configBytes, _ := json.MarshalIndent(config, "", "  ")
	if err := os.WriteFile(filepath.Join(runDir, "config.json"), configBytes, 0o644); err != nil {
		return err
	}
	cpu := config.CPUCount
	memory := config.MemorySize
	vzConfig := &hypervisor.VZConfig{
		DiskPath:      filepath.Join(runDir, "disk.img"),
		NVRAMPath:     filepath.Join(runDir, "nvram.bin"),
		HardwareModel: config.HardwareModel,
		ECID:          config.ECID,
		MACAddress:    mac,
	}
	vzConfig.Provisioning = prepareProvisioning(options)
	machine, err := vz.NewMachine(hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    cpu,
		MemoryBytes: memory,
		Network:     "nat",
		VZ:          vzConfig,
	})
	if err != nil {
		return err
	}
	defer machine.Close()
	ctx := options.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := machine.Start(ctx); err != nil {
		return err
	}
	failed := true
	defer func() {
		if failed {
			_ = machine.Stop(context.Background())
		}
	}()

	hostAddress, err := waitForSSH(ctx, mac, options.Timeout)
	if err != nil {
		return err
	}
	runner := sshRunner{host: hostAddress, user: "admin", password: options.Password}
	if result, err := runner.run([]string{"/usr/bin/uname", "-m"}, nil, 30*time.Second); err != nil || result.status != 0 {
		return fmt.Errorf("guest shell did not answer: %v %s", err, result.stderr)
	}
	if err := installAgent(runner, agent, options.Port); err != nil {
		return err
	}
	conn, err := machine.AgentConn(ctx, options.Port, 60*time.Second)
	if err != nil {
		return err
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		return err
	}
	var uid strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"/usr/bin/id", "-u"}}, guest.ExecOptions{
		Timeout:  30 * time.Second,
		OnStdout: func(data []byte) { uid.Write(data) },
	})
	client.Close()
	if err != nil || status != 0 || strings.TrimSpace(uid.String()) != "0" {
		return fmt.Errorf("agent self-test failed (status %d, uid %q): %v", status, uid.String(), err)
	}
	_, _ = runner.sudo("/sbin/shutdown -h now", 30*time.Second)
	deadline := time.Now().Add(180 * time.Second)
	for machine.State() != "stopped" && time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
	}
	if machine.State() != "stopped" {
		return errors.New("guest did not shut down; image not promoted")
	}
	failed = false
	_ = machine.Stop(context.Background())
	if err := os.Rename(filepath.Join(runDir, "disk.img"), filepath.Join(imageDir, "disk.img")); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(runDir, "nvram.bin"), filepath.Join(imageDir, "nvram.bin")); err != nil {
		return err
	}
	marker := image.AgentMarker{
		ProtocolVersion: protocol.Version,
		Port:            options.Port,
		User:            "root",
		InstalledAt:     run.CreatedAtNow(),
		AgentPath:       "/usr/local/bin/paca-agent",
		GuestOS:         "darwin",
	}
	markerBytes, _ := json.MarshalIndent(marker, "", "  ")
	if err := os.WriteFile(filepath.Join(imageDir, "agent.json"), markerBytes, 0o644); err != nil {
		return err
	}
	if !options.Keep {
		_ = os.RemoveAll(runDir)
	}
	cleanup = false
	return nil
}

func prepareProvisioning(options PrepareOptions) *hypervisor.GuestProvisioning {
	if !options.Fresh {
		return nil
	}
	fullName := strings.TrimSpace(options.FullName)
	if fullName == "" {
		fullName = "Paca Admin"
	}
	return &hypervisor.GuestProvisioning{
		FullName: fullName,
		Username: "admin",
		Password: options.Password,
	}
}

type sshResult struct {
	status int
	stdout string
	stderr string
}

type sshRunner struct {
	host     string
	user     string
	password string
}

func (r sshRunner) run(command []string, stdin []byte, timeout time.Duration) (sshResult, error) {
	script, err := os.CreateTemp("", "paca-askpass-*")
	if err != nil {
		return sshResult{}, err
	}
	askpass := script.Name()
	defer os.Remove(askpass)
	if err := script.Chmod(0o700); err != nil {
		script.Close()
		return sshResult{}, err
	}
	if _, err := script.WriteString("#!/bin/sh\nprintf '%s\\n' \"$PACA_SSH_PASSWORD\"\n"); err != nil {
		script.Close()
		return sshResult{}, err
	}
	script.Close()
	quoted := make([]string, 0, len(command))
	for _, arg := range command {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\\''")+"'")
	}
	args := []string{
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "PreferredAuthentications=password",
		"-o", "PubkeyAuthentication=no",
		"-o", "ConnectTimeout=10",
		"-o", "LogLevel=ERROR",
		r.user + "@" + r.host,
		strings.Join(quoted, " "),
	}
	cmd := exec.Command("/usr/bin/ssh", args...)
	cmd.Env = append(os.Environ(),
		"SSH_ASKPASS="+askpass,
		"SSH_ASKPASS_REQUIRE=force",
		"DISPLAY=:0",
		"PACA_SSH_PASSWORD="+r.password,
	)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return sshResult{}, err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		result := sshResult{stdout: stdout.String(), stderr: stderr.String()}
		if cmd.ProcessState != nil {
			result.status = cmd.ProcessState.ExitCode()
		}
		if result.status == 255 {
			return result, fmt.Errorf("ssh: %s", strings.TrimSpace(result.stderr))
		}
		if err != nil && result.status < 0 {
			return result, err
		}
		return result, nil
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return sshResult{}, errors.New("ssh timed out")
	}
}

func (r sshRunner) sudo(command string, timeout time.Duration) (sshResult, error) {
	return r.run([]string{"/usr/bin/sudo", "-S", "-p", "", "/bin/sh", "-c", command},
		[]byte(r.password+"\n"), timeout)
}

func waitForSSH(ctx context.Context, mac string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if address := leaseForMAC(mac); address != "" {
			last = address
			cmd := exec.Command("/usr/bin/nc", "-z", "-G", "1", address, "22")
			if err := cmd.Run(); err == nil {
				return address, nil
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if last != "" {
		return "", fmt.Errorf("guest did not accept SSH within %s (last address %s)", timeout, last)
	}
	return "", fmt.Errorf("guest did not get a DHCP lease within %s", timeout)
}

func leaseForMAC(mac string) string {
	data, err := os.ReadFile("/var/db/dhcpd_leases")
	if err != nil {
		return ""
	}
	return leaseAddressForMAC(string(data), mac)
}

// leaseAddressForMAC finds the most recent DHCP lease for mac in the
// /var/db/dhcpd_leases format. Virtualization.framework records hardware
// addresses like "1,2:e:52:b:10:a2" with unpadded octets, so both sides are
// normalized before comparing.
func leaseAddressForMAC(data, mac string) string {
	wanted := normalizeMAC(mac)
	if wanted == "" {
		return ""
	}
	var found string
	for _, block := range strings.Split(data, "}") {
		var hardware, address string
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "hw_address="):
				hardware = normalizeMAC(strings.TrimPrefix(line, "hw_address="))
			case strings.HasPrefix(line, "ip_address="):
				address = strings.TrimSpace(strings.TrimPrefix(line, "ip_address="))
			}
		}
		if hardware == wanted && address != "" {
			found = address
		}
	}
	return found
}

func normalizeMAC(value string) string {
	value = strings.TrimSpace(value)
	if index := strings.LastIndex(value, ","); index >= 0 {
		value = strings.TrimSpace(value[index+1:])
	}
	parts := strings.Split(value, ":")
	if len(parts) != 6 {
		compact := strings.ToLower(strings.ReplaceAll(value, ":", ""))
		if len(compact) != 12 {
			return ""
		}
		return compact
	}
	var normalized strings.Builder
	for _, part := range parts {
		parsed, err := strconv.ParseUint(strings.TrimSpace(part), 16, 8)
		if err != nil {
			return ""
		}
		fmt.Fprintf(&normalized, "%02x", parsed)
	}
	return normalized.String()
}

func installAgent(runner sshRunner, agent []byte, port uint32) error {
	if result, err := runner.run([]string{"/bin/sh", "-c", "cat > /tmp/paca-agent"}, agent, 120*time.Second); err != nil || result.status != 0 {
		return fmt.Errorf("upload agent: %v %s", err, result.stderr)
	}
	sudo := func(command string) error {
		result, err := runner.sudo(command, 120*time.Second)
		if err != nil || result.status != 0 {
			return fmt.Errorf("sudo %s: %v %s", command, err, result.stderr)
		}
		return nil
	}
	if err := sudo("/bin/mkdir -p /usr/local/bin"); err != nil {
		return err
	}
	if err := sudo("/usr/bin/install -m 0755 -o root -g wheel /tmp/paca-agent /usr/local/bin/paca-agent"); err != nil {
		return err
	}
	plist := launchdPlist(port)
	if result, err := runner.run([]string{"/bin/sh", "-c", "cat > /tmp/dev.paca.agent.plist"}, []byte(plist), 30*time.Second); err != nil || result.status != 0 {
		return fmt.Errorf("upload launchd plist: %v %s", err, result.stderr)
	}
	// Recent macOS protects /Library/Apple with SIP, so install the daemon in
	// the standard /Library/LaunchDaemons directory.
	if err := sudo("/bin/mkdir -p /Library/LaunchDaemons"); err != nil {
		return err
	}
	if err := sudo("/usr/bin/install -m 0644 -o root -g wheel /tmp/dev.paca.agent.plist /Library/LaunchDaemons/dev.paca.agent.plist"); err != nil {
		return err
	}
	_, _ = runner.sudo("/bin/launchctl bootout system/dev.paca.agent 2>/dev/null || true", 30*time.Second)
	if err := sudo("/bin/launchctl bootstrap system /Library/LaunchDaemons/dev.paca.agent.plist"); err != nil {
		return err
	}
	synthetic := `set -eu
conf=/etc/synthetic.conf
for name in workspace cache; do
  if ! /usr/bin/grep -Eq "^${name}([[:space:]]|$)" "$conf" 2>/dev/null; then
    printf '%s\n' "$name" | /usr/bin/tee -a "$conf" >/dev/null
  fi
done
if /usr/bin/grep -qx run "$conf" 2>/dev/null; then
  /usr/bin/sed -i '' '/^run$/d' "$conf"
fi
if ! /usr/bin/grep -Eq "^run[[:space:]]+/private/var/run$" "$conf" 2>/dev/null; then
  printf 'run\t/private/var/run\n' | /usr/bin/tee -a "$conf" >/dev/null
fi`
	if result, err := runner.sudo(synthetic, 60*time.Second); err != nil || result.status != 0 {
		return fmt.Errorf("configure synthetic directories: %v %s", err, result.stderr)
	}
	return nil
}

func launchdPlist(port uint32) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.paca.agent</string>
  <key>ProgramArguments</key>
  <array><string>/usr/local/bin/paca-agent</string><string>--port</string><string>%d</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ProcessType</key><string>Interactive</string>
  <key>StandardOutPath</key><string>/var/log/paca-agent.log</string>
  <key>StandardErrorPath</key><string>/var/log/paca-agent.log</string>
</dict>
</plist>`, port)
}
