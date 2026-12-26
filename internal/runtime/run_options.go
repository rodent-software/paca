package runtime

import (
	"io"
	"time"

	"rodent.software/paca/internal/run"
)

// RunOptions are the flags accepted by `paca run` for a one-shot guest run.
// Platform-specific runtime files interpret the fields that apply to them.
type RunOptions struct {
	Name          string
	Kernel        string
	Initramfs     string
	AgentPath     string
	CPUCount      int
	MemoryMiB     int
	DiskSizeBytes uint64
	User          string
	Cwd           string
	Env           []string
	Timeout       time.Duration
	BootTimeout   time.Duration
	Keep          bool
	Timing        bool
	RootfsMode    string   // Linux: "memory" (tmpfs overlay), "disk" (ext4 upper) or "copy"
	Network       string   // "none" (default) or "nat"
	Policies      []string // --policy presets or YAML/JSON policy files
	NoImagePolicy bool     // --no-image-policy disables the image default policy
	Shares        []run.Share
	Secrets       []run.SecretSpec
	Publish       []string
	VTPM          bool   // Windows: boot HCS with a vTPM and Secure Boot
	Snapshot      string // Windows: restore a saved HCS snapshot by name
	Stdout        io.Writer
	Stderr        io.Writer
	Log           func(string)
}
