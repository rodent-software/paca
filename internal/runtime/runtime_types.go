package runtime

import (
	"io"
	"strings"
	"time"

	"rodent.software/paca/internal/run"
)

// CreateOptions are the flags accepted by `paca create`. Fields only
// meaningful on one backend are documented as such; other platforms ignore
// them or reject them at the API boundary.
type CreateOptions struct {
	Name          string
	Network       string
	Policies      []string
	NoImagePolicy bool
	BootTimeout   time.Duration
	MemoryMiB     int
	CPUCount      int
	Shares        []run.Share
	Secrets       []run.SecretSpec
	Publish       []string
	// VTPM is only accepted by the Windows HCS runtime.
	VTPM bool
	// Linux guest overrides. Empty values use installed assets.
	Kernel     string
	Initramfs  string
	AgentPath  string
	RootfsMode string // memory (tmpfs overlay), disk (ext4 upper) or copy
	// Snapshot restores a saved Windows HCS snapshot by name instead of cold booting.
	Snapshot string
	// SnapshotDiskPath, SnapshotStatePath and SnapshotDisks restore a host-local
	// saved-state snapshot directory (used by the Windows build cache). The chain
	// is ordered from oldest to newest and ends with SnapshotDiskPath; Commit
	// flattens it above the base image.
	SnapshotDiskPath  string
	SnapshotStatePath string
	SnapshotDisks     []string
	// WatchParent makes the VM host daemon stop the guest if the creating
	// process exits. Builders use it so a killed build does not leave a VM.
	WatchParent bool
	// Pool tries to adopt an idle pre-booted slot and replenishes the pool in
	// the background. A missing or incompatible slot falls back to a cold boot.
	Pool bool
	// PoolTarget is the number of idle slots to maintain; zero uses the host
	// cap. It is ignored for a slot's own boot.
	PoolTarget int
	// PoolSlot is set only by the pool filler.
	PoolSlot string
}

// ExecOptions are the flags accepted by `paca exec`.
type ExecOptions struct {
	Command  []string
	Cwd      string
	User     string
	Env      []string
	Timeout  time.Duration
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
	OnSignal func(func(int32) error)
}

// Environment converts KEY=VALUE flags into the agent's map.
func (o ExecOptions) Environment() map[string]string {
	if len(o.Env) == 0 {
		return nil
	}
	values := make(map[string]string, len(o.Env))
	for _, entry := range o.Env {
		if index := strings.IndexByte(entry, '='); index >= 0 {
			values[entry[:index]] = entry[index+1:]
		}
	}
	return values
}

// ListEntry is the JSON shape `paca ps --format json` exposes.
type ListEntry struct {
	ID      string  `json:"id"`
	PID     int32   `json:"pid"`
	Status  string  `json:"status"`
	Bundle  *string `json:"bundle,omitempty"`
	Created string  `json:"created"`
}

// Capabilities is the backend-neutral host contract reported by
// `paca capabilities`. Backend-specific fields are omitted when false.
type Capabilities struct {
	Backend     string   `json:"backend"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
	CPUs        int      `json:"cpus"`
	MemoryBytes uint64   `json:"memoryBytes"`
	MaxGuests   int      `json:"maxGuests"`
	Network     []string `json:"network"`
	Limits      bool     `json:"limits"`
	Services    bool     `json:"services"`
	Root        bool     `json:"root"`
	Pool        bool     `json:"pool"`
	Snapshot    bool     `json:"snapshot,omitempty"`
	VTPM        bool     `json:"vtpm,omitempty"`
	Linux       bool     `json:"linux,omitempty"`
	Windows     bool     `json:"windows,omitempty"`
}
