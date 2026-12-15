package runtime

import (
	"fmt"
	"io"
	"time"

	"rodent.software/paca/internal/run"
)

// RunOptions are the flags accepted by `paca run` for a one-shot guest run.
// Platform-specific runtime files interpret the fields that apply to them.
type RunOptions struct {
	Name            string
	Kernel          string
	Initramfs       string
	CloudHypervisor string
	VirtioFSD       string
	AgentPath       string
	CPUCount        int
	MemoryMiB       int
	User            string
	Cwd             string
	Env             []string
	Timeout         time.Duration
	BootTimeout     time.Duration
	Keep            bool
	Timing          bool
	RootfsMode      string // Linux: "memory" (tmpfs overlay), "disk" (ext4 upper) or "copy"
	Network         string // "none" (default) or "nat"
	Shares          []run.Share
	Publish         []string
	VTPM            bool   // Windows: boot HCS with a vTPM and Secure Boot
	Snapshot        string // Windows: restore a saved HCS snapshot by name
	Stdout          io.Writer
	Stderr          io.Writer
	Log             func(string)
}

// ExitError reports a non-zero guest status without an infrastructure error.
type ExitError struct{ Status int32 }

func (e ExitError) Error() string { return fmt.Sprintf("command exited with status %d", e.Status) }
