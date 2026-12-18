//go:build darwin || windows

package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

const (
	poolDirName   = "pool"
	poolLockName  = "lock"
	poolFillLog   = "fill.log"
	poolDrainName = "drain"

	poolStateStarting = "starting"
	poolStateIdle     = "idle"
	poolStateLeased   = "leased"
)

// poolProfile is the identity of a warm slot. A checkout may only adopt a slot
// with exactly this profile; anything else is a cold boot.
type poolProfile struct {
	Image       string `json:"image"`
	Fingerprint string `json:"fingerprint"`
	Host        string `json:"host"`
	Network     string `json:"network"`
	CPU         int    `json:"cpu"`
	MemoryMiB   int    `json:"memoryMiB"`
	RootfsMode  string `json:"rootfsMode,omitempty"`
}

// PoolSlot is the durable record of one pre-booted guest.
type PoolSlot struct {
	Slot         string      `json:"slot"`
	Profile      poolProfile `json:"profile"`
	State        string      `json:"state"`
	Lease        string      `json:"lease,omitempty"`
	RunDirectory string      `json:"runDirectory"`
	CreatedAt    string      `json:"createdAt"`
}

func poolRoot(homeDir string) string     { return filepath.Join(homeDir, poolDirName) }
func poolSlotsDir(homeDir string) string { return filepath.Join(poolRoot(homeDir), "slots") }
func poolLockPath(homeDir string) string { return filepath.Join(poolRoot(homeDir), poolLockName) }

func poolDrainRequested(homeDir string) bool {
	_, err := os.Stat(filepath.Join(poolRoot(homeDir), poolDrainName))
	return err == nil
}

func withPoolLock(homeDir string, fn func() error) error {
	if err := os.MkdirAll(poolSlotsDir(homeDir), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(poolLockPath(homeDir), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	unlock, err := lockPoolFile(file)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func readPoolSlotsLocked(homeDir string) ([]PoolSlot, error) {
	entries, err := os.ReadDir(poolSlotsDir(homeDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	slots := make([]PoolSlot, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(poolSlotsDir(homeDir), entry.Name()))
		if err != nil {
			return nil, err
		}
		var slot PoolSlot
		if err := json.Unmarshal(data, &slot); err != nil || slot.Slot == "" {
			continue
		}
		slots = append(slots, slot)
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].CreatedAt < slots[j].CreatedAt })
	return slots, nil
}

func writePoolSlotLocked(homeDir string, slot PoolSlot) error {
	data, err := json.MarshalIndent(slot, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(poolSlotsDir(homeDir), slot.Slot+".json")
	tmp, err := os.CreateTemp(poolSlotsDir(homeDir), ".slot-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}

func removePoolSlotLocked(homeDir, slot string) error {
	err := os.Remove(filepath.Join(poolSlotsDir(homeDir), slot+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// PoolFingerprint identifies the image and host configuration a slot was
// booted from. A changed base disk, agent, config or host build invalidates it.
func PoolFingerprint(imageDir string) (string, error) {
	digest := sha256.New()
	prepareHostFingerprint(digest)
	for _, name := range []string{"config.json", "agent.json", "policy.yaml", "source.json", "manifest.json"} {
		data, err := os.ReadFile(filepath.Join(imageDir, name))
		if err == nil {
			fmt.Fprintf(digest, "%s\x00%s\x00", name, data)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	for _, name := range poolImageFingerprintFiles(imageDir) {
		info, err := os.Stat(filepath.Join(imageDir, name))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(digest, "%s\x00%d\x00%d\x00", name, info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

type byteWriter interface{ Write([]byte) (int, error) }

func poolProfileFor(homeDir, imageName string, options CreateOptions) (poolProfile, error) {
	imageDir := home.ImageDir(homeDir, imageName)
	img, err := image.Load(imageDir)
	if err != nil {
		return poolProfile{}, fmt.Errorf("%s is not an image: %w", imageName, err)
	}
	if options.VTPM || img.Config.VTPM {
		return poolProfile{}, errors.New("--vtpm cannot be combined with --pool")
	}
	if !options.NoImagePolicy && len(img.Policy) > 0 && normalizePoolNetwork(options.Network) == "nat" {
		return poolProfile{}, errors.New("image default policy cannot be combined with the warm pool; warm pool slots do not carry a policy")
	}
	fingerprint, err := PoolFingerprint(imageDir)
	if err != nil {
		return poolProfile{}, err
	}
	network := normalizePoolNetwork(options.Network)
	cpu := options.CPUCount
	if cpu <= 0 {
		cpu = img.Config.CPUCount
	}
	memory := options.MemoryMiB
	if memory <= 0 {
		memory = int(img.Config.MemorySize >> 20)
	}
	host := poolHostIdentity()
	rootfsMode, err := poolRootfsMode(img, options, memory)
	if err != nil {
		return poolProfile{}, err
	}
	return poolProfile{
		Image: imageName, Fingerprint: fingerprint, Host: host,
		Network: network, CPU: cpu, MemoryMiB: memory, RootfsMode: rootfsMode,
	}, nil
}

func (p poolProfile) key() string {
	data, _ := json.Marshal(p)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (p poolProfile) matches(slot PoolSlot) bool {
	return slot.Profile.Image == p.Image &&
		slot.Profile.Fingerprint == p.Fingerprint &&
		slot.Profile.Host == p.Host &&
		slot.Profile.Network == p.Network &&
		slot.Profile.CPU == p.CPU &&
		slot.Profile.MemoryMiB == p.MemoryMiB &&
		slot.Profile.RootfsMode == p.RootfsMode
}

func poolEligible(options CreateOptions) bool {
	if len(options.Shares) > 0 || len(options.Publish) > 0 || len(options.Policies) > 0 {
		return false
	}
	return poolNetworkAllowed(options.Network)
}

// cleanPoolLocked discards records whose slot is gone or no longer usable.
func cleanPoolLocked(homeDir string) error {
	slots, err := readPoolSlotsLocked(homeDir)
	if err != nil {
		return err
	}
	for _, slot := range slots {
		stale := false
		if slot.State == poolStateStarting {
			created, err := time.Parse(time.RFC3339, slot.CreatedAt)
			if err != nil || time.Since(created) > 10*time.Minute {
				stale = true
			}
		} else {
			state, err := run.Load(slot.RunDirectory)
			if err != nil || !state.IsAlive() || !state.IsReady() {
				stale = true
			}
		}
		if slot.State == poolStateLeased {
			alias := home.RunDir(homeDir, slot.Lease)
			if _, err := os.Stat(filepath.Join(alias, run.StateFile)); err != nil {
				stale = true
			}
		}
		if !stale {
			continue
		}
		if slot.State != poolStateStarting {
			_ = os.RemoveAll(slot.RunDirectory)
		}
		if slot.Lease != "" {
			alias := home.RunDir(homeDir, slot.Lease)
			if alias != slot.RunDirectory {
				_ = os.RemoveAll(alias)
			}
		}
		_ = removePoolSlotLocked(homeDir, slot.Slot)
	}
	// A fill that died between Create and its record update can leave a booted
	// pool slot with no record. It is hidden from ps, so clean it here.
	records := map[string]bool{}
	slots, err = readPoolSlotsLocked(homeDir)
	if err != nil {
		return err
	}
	for _, slot := range slots {
		records[slot.Slot] = true
	}
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return err
	}
	for _, state := range states {
		if state.PoolSlot == "" || state.PoolLease != "" || records[state.PoolSlot] {
			continue
		}
		if state.IsAlive() && poolVMHostProcess(state.PID) {
			_ = Stop(homeDir, state.Name, true)
		}
		_ = os.RemoveAll(state.RunDirectory)
	}
	return nil
}

func totalGuestsLocked(homeDir string) (int, error) {
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return 0, err
	}
	unique := map[string]bool{}
	for _, state := range states {
		if state.IsAlive() {
			unique[state.RunDirectory] = true
		}
	}
	slots, err := readPoolSlotsLocked(homeDir)
	if err != nil {
		return 0, err
	}
	for _, slot := range slots {
		if slot.State == poolStateStarting {
			unique["starting:"+slot.Slot] = true
		}
	}
	return len(unique), nil
}

// ClaimPoolSlot adopts an idle pre-booted slot for name. The alias directory
// is a normal run state whose RunDirectory points at the slot, so every run
// command keeps working without moving a live VM or its control socket.
func ClaimPoolSlot(homeDir, imageName, name string, options CreateOptions) (run.State, bool, error) {
	if !poolEligible(options) {
		return run.State{}, false, nil
	}
	profile, err := poolProfileFor(homeDir, imageName, options)
	if err != nil {
		return run.State{}, false, err
	}
	var claimed run.State
	found := false
	err = withPoolLock(homeDir, func() error {
		if err := cleanPoolLocked(homeDir); err != nil {
			return err
		}
		slots, err := readPoolSlotsLocked(homeDir)
		if err != nil {
			return err
		}
		for index := range slots {
			slot := slots[index]
			if slot.State != poolStateIdle || !profile.matches(slot) {
				continue
			}
			state, err := run.Load(slot.RunDirectory)
			if err != nil || !state.IsAlive() || !state.IsReady() {
				_ = os.RemoveAll(slot.RunDirectory)
				_ = removePoolSlotLocked(homeDir, slot.Slot)
				continue
			}
			aliasDir := home.RunDir(homeDir, name)
			alias := state
			alias.Name = name
			alias.RunDirectory = slot.RunDirectory
			alias.CreatedAt = run.CreatedAtNow()
			alias.PoolSlot = slot.Slot
			alias.PoolLease = name
			alias.PoolImage = imageName
			if options.PoolTarget > 0 {
				alias.PoolTarget = options.PoolTarget
			} else if alias.PoolTarget == 0 {
				alias.PoolTarget = HostCapabilities().MaxGuests
			}
			if err := run.SaveAt(aliasDir, alias); err != nil {
				return err
			}
			slot.State = poolStateLeased
			slot.Lease = name
			if err := writePoolSlotLocked(homeDir, slot); err != nil {
				_ = os.RemoveAll(aliasDir)
				return err
			}
			claimed = alias
			found = true
			return nil
		}
		return nil
	})
	return claimed, found, err
}

// ReleasePoolSlot forgets a lease or a drained slot and removes its alias.
func ReleasePoolSlot(homeDir, name string, state run.State) {
	_ = withPoolLock(homeDir, func() error {
		slots, err := readPoolSlotsLocked(homeDir)
		if err != nil {
			return nil
		}
		for _, slot := range slots {
			if slot.Slot != state.PoolSlot && slot.Slot != name && slot.Lease != name {
				continue
			}
			_ = removePoolSlotLocked(homeDir, slot.Slot)
			if slot.Lease != "" {
				alias := home.RunDir(homeDir, slot.Lease)
				if alias != slot.RunDirectory {
					_ = os.RemoveAll(alias)
				}
			}
		}
		if state.PoolSlot != "" || state.PoolLease != "" {
			alias := home.RunDir(homeDir, name)
			if alias != state.RunDirectory {
				_ = os.RemoveAll(alias)
			}
		}
		return nil
	})
}

// PoolStatus returns the current records after discarding stale ones.
func PoolStatus(homeDir string) ([]PoolSlot, error) {
	if err := withPoolLock(homeDir, func() error { return cleanPoolLocked(homeDir) }); err != nil {
		return nil, err
	}
	var slots []PoolSlot
	err := withPoolLock(homeDir, func() error {
		var err error
		slots, err = readPoolSlotsLocked(homeDir)
		return err
	})
	return slots, err
}

// PoolFill keeps target idle pre-booted slots for profile, never exceeding the
// host's two-guest cap. A leased slot is a running guest too, so a job plus a
// full pool is two guests. It reserves a "starting" record first so two fills
// cannot race past the cap.
func PoolFill(homeDir, imageName string, options CreateOptions, target int) error {
	if len(options.Policies) > 0 {
		return errors.New("--policy is not supported by the warm pool yet")
	}
	if poolDrainRequested(homeDir) {
		return errors.New("warm pool is draining; retry after the drain finishes")
	}
	if !poolNetworkAllowed(options.Network) {
		return fmt.Errorf("network %q is not supported by the warm pool on this host", options.Network)
	}
	profile, err := poolProfileFor(homeDir, imageName, options)
	if err != nil {
		return err
	}
	if target <= 0 {
		target = HostCapabilities().MaxGuests
	}
	if max := HostCapabilities().MaxGuests; target > max {
		target = max
	}
	options.Network = profile.Network
	options.CPUCount = profile.CPU
	options.MemoryMiB = profile.MemoryMiB
	options.PoolTarget = target
	if options.BootTimeout <= 0 {
		options.BootTimeout = 180 * time.Second
	}
	for {
		var slot PoolSlot
		var evict *PoolSlot
		stop := false
		err := withPoolLock(homeDir, func() error {
			if poolDrainRequested(homeDir) {
				stop = true
				return nil
			}
			if err := cleanPoolLocked(homeDir); err != nil {
				return err
			}
			total, err := totalGuestsLocked(homeDir)
			if err != nil {
				return err
			}
			slots, err := readPoolSlotsLocked(homeDir)
			if err != nil {
				return err
			}
			idle := 0
			for index := range slots {
				current := slots[index]
				if (current.State == poolStateIdle || current.State == poolStateStarting) && profile.matches(current) {
					idle++
				}
			}
			if idle >= target {
				stop = true
				return nil
			}
			if total >= HostCapabilities().MaxGuests {
				// Make room by discarding an idle slot for a different image or
				// network profile; it cannot serve this fill.
				for index := range slots {
					current := slots[index]
					if current.State != poolStateIdle || profile.matches(current) {
						continue
					}
					evict = &slots[index]
					break
				}
				if evict == nil {
					stop = true
					return nil
				}
				if err := removePoolSlotLocked(homeDir, evict.Slot); err != nil {
					return err
				}
				return nil
			}
			slot = PoolSlot{
				Slot:         nextPoolName(homeDir, profile),
				Profile:      profile,
				State:        poolStateStarting,
				RunDirectory: home.RunDir(homeDir, ""),
				CreatedAt:    run.CreatedAtNow(),
			}
			slot.RunDirectory = home.RunDir(homeDir, slot.Slot)
			return writePoolSlotLocked(homeDir, slot)
		})
		if err != nil {
			return err
		}
		if evict != nil {
			if err := Stop(homeDir, evict.Slot, true); err != nil {
				return err
			}
			if err := os.RemoveAll(evict.RunDirectory); err != nil {
				return err
			}
			continue
		}
		if stop {
			return nil
		}
		createOptions := options
		createOptions.Name = slot.Slot
		createOptions.PoolSlot = slot.Slot
		state, err := Create(homeDir, imageName, createOptions)
		if err != nil {
			_ = withPoolLock(homeDir, func() error { return removePoolSlotLocked(homeDir, slot.Slot) })
			_ = os.RemoveAll(slot.RunDirectory)
			return fmt.Errorf("warm pool: boot %s: %w", slot.Slot, err)
		}
		err = withPoolLock(homeDir, func() error {
			slots, err := readPoolSlotsLocked(homeDir)
			if err != nil {
				return err
			}
			for _, current := range slots {
				if current.Slot != slot.Slot {
					continue
				}
				current.State = poolStateIdle
				current.RunDirectory = state.RunDirectory
				return writePoolSlotLocked(homeDir, current)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
}

func nextPoolName(homeDir string, profile poolProfile) string {
	base := "pool-" + profile.key()[:8]
	for index := 0; index < 1000; index++ {
		name := fmt.Sprintf("%s-%d", base, index)
		if _, err := os.Stat(home.RunDir(homeDir, name)); errors.Is(err, os.ErrNotExist) {
			if _, err := os.Stat(filepath.Join(poolSlotsDir(homeDir), name+".json")); errors.Is(err, os.ErrNotExist) {
				return name
			}
		}
	}
	return fmt.Sprintf("%s-%d", base, time.Now().UnixNano())
}

// PoolDrain cancels pending fills and removes idle slots. A leased slot belongs
// to a job and is left for that job's removal. In-flight starts are allowed to
// finish so their VMs can be stopped cleanly, and no new fill work starts while
// the drain marker exists.
func PoolDrain(homeDir string) (int, error) {
	if err := os.MkdirAll(poolRoot(homeDir), 0o755); err != nil {
		return 0, err
	}
	marker := filepath.Join(poolRoot(homeDir), poolDrainName)
	if err := os.WriteFile(marker, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644); err != nil {
		return 0, err
	}
	defer os.Remove(marker)

	deadline := time.Now().Add(3 * time.Minute)
	removed := 0
	for {
		var idle []PoolSlot
		starting := false
		err := withPoolLock(homeDir, func() error {
			if err := cleanPoolLocked(homeDir); err != nil {
				return err
			}
			slots, err := readPoolSlotsLocked(homeDir)
			if err != nil {
				return err
			}
			for _, slot := range slots {
				switch slot.State {
				case poolStateStarting:
					starting = true
				case poolStateIdle:
					idle = append(idle, slot)
				}
			}
			return nil
		})
		if err != nil {
			return removed, err
		}
		if len(idle) == 0 && !starting {
			return removed, nil
		}
		if len(idle) == 0 {
			if time.Now().After(deadline) {
				return removed, errors.New("warm pool drain timed out waiting for a starting slot")
			}
			time.Sleep(500 * time.Millisecond)
			continue
		}
		for _, slot := range idle {
			if err := Stop(homeDir, slot.Slot, true); err != nil {
				return removed, err
			}
			state, loadErr := run.Load(slot.RunDirectory)
			if loadErr == nil {
				state.PoolSlot = slot.Slot
			} else {
				state = run.State{PoolSlot: slot.Slot, RunDirectory: slot.RunDirectory}
			}
			if err := os.RemoveAll(slot.RunDirectory); err != nil {
				return removed, err
			}
			ReleasePoolSlot(homeDir, slot.Slot, state)
			removed++
		}
	}
}

// startPoolFill replenishes asynchronously after a checkout or cold start.
func startPoolFill(homeDir, imageName string, options CreateOptions, target int) {
	if !options.Pool || options.PoolSlot != "" || !poolEligible(options) || poolDrainRequested(homeDir) {
		return
	}
	executable, err := os.Executable()
	if err != nil {
		return
	}
	if err := os.MkdirAll(poolRoot(homeDir), 0o755); err != nil {
		return
	}
	logFile, err := os.OpenFile(filepath.Join(poolRoot(homeDir), poolFillLog),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer logFile.Close()
	if target <= 0 {
		target = HostCapabilities().MaxGuests
	}
	args := []string{"__poolfill", "--home", homeDir, "--image", imageName,
		"--network", options.Network, "--slots", strconv.Itoa(target)}
	if options.NoImagePolicy {
		args = append(args, "--no-image-policy")
	}
	if options.CPUCount > 0 {
		args = append(args, "--cpu", strconv.Itoa(options.CPUCount))
	}
	if options.MemoryMiB > 0 {
		args = append(args, "--memory", strconv.Itoa(options.MemoryMiB))
	}
	if options.RootfsMode != "" {
		args = append(args, "--rootfs", options.RootfsMode)
	}
	_ = poolStartDetached(executable, args, logFile)
}
