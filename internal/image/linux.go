package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rodent.software/paca/internal/protocol"
)

// LinuxAgentPort is the vsock port the Linux initramfs starts the agent on.
const LinuxAgentPort = 1024

// InstallLinuxAgent writes the guest agent into a rootfs image and records the
// marker `paca image inspect` uses. The agent must be a Linux static binary.
func InstallLinuxAgent(directory string, agent []byte, port uint32) error {
	if len(agent) == 0 {
		return errors.New("agent binary is empty")
	}
	rootfs := filepath.Join(directory, "rootfs")
	if info, err := os.Stat(rootfs); err != nil || !info.IsDir() {
		return fmt.Errorf("%s has no rootfs: %w", directory, err)
	}
	if port == 0 {
		port = LinuxAgentPort
	}
	agentPath := filepath.Join(rootfs, "usr", "local", "bin", "paca-agent")
	if err := os.MkdirAll(filepath.Dir(agentPath), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(agentPath), ".paca-agent-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(agent); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, agentPath); err != nil {
		return err
	}
	marker := AgentMarker{
		ProtocolVersion: protocol.Version,
		Port:            port,
		User:            "root",
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
		AgentPath:       "/usr/local/bin/paca-agent",
		GuestOS:         "linux",
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "agent.json"), data, 0o644)
}
