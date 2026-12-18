// Package run stores the on-disk state of a Paca run.
package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	StateFile   = "run.json"
	ControlName = "control.sock"
	ReadyName   = "agent.ready"
)

type Share struct {
	HostPath   string `json:"hostPath"`
	Tag        string `json:"tag"`
	MountPoint string `json:"mountPoint"`
	ReadOnly   bool   `json:"readOnly"`
}

// SecretSpec declares one read-only secret mount for a run or build. Run
// state persists only the secret ID and guest target path, never the host
// source specification or a value. Source is an in-memory field; named runs
// keep source specifications in an owner-only file outside the run directory.
type SecretSpec struct {
	ID     string `json:"id"`
	Source string `json:"-"`
	Target string `json:"target,omitempty"`
}

// MarshalJSON writes the persisted state fields and deliberately omits Source,
// which can contain sensitive command text or host paths.
func (s SecretSpec) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		ID     string `json:"id"`
		Target string `json:"target,omitempty"`
	}{ID: s.ID, Target: s.Target})
}

// UnmarshalJSON reads current state and tolerates legacy state files that
// embedded a source specification, so old run directories can still be
// inspected and restarted.
func (s *SecretSpec) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID     string `json:"id"`
		Source string `json:"source"`
		Target string `json:"target,omitempty"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.ID = raw.ID
	s.Source = raw.Source
	s.Target = raw.Target
	return nil
}

// State is the run.json schema. Fields absent from older state remain zero
// values.
type State struct {
	Name            string            `json:"name"`
	Image           string            `json:"image"`
	ImageDirectory  string            `json:"imageDirectory"`
	RunDirectory    string            `json:"runDirectory"`
	CreatedAt       string            `json:"createdAt"`
	PID             int32             `json:"pid"`
	MACAddress      string            `json:"macAddress"`
	AgentPort       uint32            `json:"agentPort"`
	GuestIP         *string           `json:"guestIP,omitempty"`
	GuestGateway    string            `json:"guestGateway,omitempty"`
	GuestPrefix     int               `json:"guestPrefix,omitempty"`
	EndpointID      string            `json:"endpointID,omitempty"`
	NetworkID       string            `json:"networkID,omitempty"`
	NetworkPort     uint32            `json:"networkPort,omitempty"`
	Publish         []string          `json:"publish,omitempty"`
	NetworkPolicy   string            `json:"networkPolicy,omitempty"`
	NetworkLog      string            `json:"networkLog,omitempty"`
	Shares          []Share           `json:"shares,omitempty"`
	Secrets         []SecretSpec      `json:"secrets,omitempty"`
	Network         *string           `json:"network,omitempty"`
	CPUCount        *int              `json:"cpuCount,omitempty"`
	MemoryMiB       *int              `json:"memoryMiB,omitempty"`
	Bundle          string            `json:"bundle,omitempty"`
	ProcessArgs     []string          `json:"processArgs,omitempty"`
	ProcessEnv      []string          `json:"processEnv,omitempty"`
	ProcessCwd      string            `json:"processCwd,omitempty"`
	ProcessTerminal *bool             `json:"processTerminal,omitempty"`
	ProcessUser     string            `json:"processUser,omitempty"`
	RootfsGuestPath string            `json:"rootfsGuestPath,omitempty"`
	RootfsHostPath  string            `json:"rootfsHostPath,omitempty"`
	KernelPath      string            `json:"kernelPath,omitempty"`
	InitramfsPath   string            `json:"initramfsPath,omitempty"`
	ScratchDisk     string            `json:"scratchDisk,omitempty"`
	Annotations     map[string]string `json:"annotations,omitempty"`
	MainStarted     *bool             `json:"mainStarted,omitempty"`
	MainPID         int32             `json:"mainPID,omitempty"`
	MainExit        *int32            `json:"mainExit,omitempty"`
	// PoolSlot marks a warm-pool lease. Idle slots carry the slot name here and
	// are hidden from ps; a lease carries the slot name and is found through the
	// job's alias run directory.
	PoolSlot   string `json:"poolSlot,omitempty"`
	PoolLease  string `json:"poolLease,omitempty"`
	PoolImage  string `json:"poolImage,omitempty"`
	PoolTarget int    `json:"poolTarget,omitempty"`
	// Snapshot marks a run restored from a Windows HCS snapshot. The snapshot
	// artifact must stay until this run directory is removed or collected.
	Snapshot          string   `json:"snapshot,omitempty"`
	SnapshotStatePath string   `json:"snapshotStatePath,omitempty"`
	SnapshotDisks     []string `json:"snapshotDisks,omitempty"`
	// VTPM marks a Windows HCS run booted with an ephemeral vTPM and the
	// per-run guest/runtime state files in the run directory.
	VTPM bool `json:"vtpm,omitempty"`
}

func (s State) Dir() string { return s.RunDirectory }
func (s State) ControlPath() string {
	return filepath.Join(s.RunDirectory, ControlName)
}
func (s State) ReadyPath() string { return filepath.Join(s.RunDirectory, ReadyName) }
func (s State) IsReady() bool {
	_, err := os.Stat(s.ReadyPath())
	return err == nil
}

// UsesNetwork treats old state as a bridge run.
func (s State) UsesNetwork() bool {
	return s.Network == nil || *s.Network != "none"
}

func Load(dir string) (State, error) {
	data, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		return State{}, fmt.Errorf("no %s in %s: %w", StateFile, dir, err)
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("decode %s: %w", filepath.Join(dir, StateFile), err)
	}
	return state, nil
}

func (s State) Save() error { return SaveAt(s.RunDirectory, s) }

// SaveAt writes a state file into dir. A warm-pool lease has its own alias
// directory but points at the booted slot's RunDirectory, so Save cannot use
// RunDirectory for it.
func SaveAt(dir string, s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, StateFile), data, 0o644)
}

func List(root string) ([]State, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	states := make([]State, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		state, err := Load(filepath.Join(root, entry.Name()))
		if err != nil {
			continue
		}
		states = append(states, state)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].Name < states[j].Name })
	return states, nil
}

func Find(dir, name string) (State, error) {
	state, err := Load(filepath.Join(dir, name))
	if err != nil {
		return State{}, err
	}
	if state.Name != name {
		return State{}, fmt.Errorf("run %s has mismatched state", name)
	}
	return state, nil
}

func ValidName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && r != '.' && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// CreatedAtNow is the ISO-8601 form Paca writes.
func CreatedAtNow() string { return time.Now().UTC().Format(time.RFC3339) }

// Event is a small helper for tests and callers that need a fresh state.
func NewState(name, image, imageDir, runDir string, port uint32) State {
	return State{
		Name:           name,
		Image:          image,
		ImageDirectory: imageDir,
		RunDirectory:   runDir,
		CreatedAt:      CreatedAtNow(),
		AgentPort:      port,
	}
}

// NormalizeName trims and validates a requested run name.
func NormalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !ValidName(name) {
		return "", fmt.Errorf("invalid run name %q", name)
	}
	return name, nil
}
