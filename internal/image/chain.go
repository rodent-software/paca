package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DiskChainFile is written next to a differencing disk image to record every
// host-local VHDX parent above it, ordered from oldest to newest. Standalone
// images have no chain file.
const DiskChainFile = "disk-chain.json"

// DiskChainVersion is the schema version written by WriteDiskChain.
const DiskChainVersion = 1

// DiskChain describes the parent disks of a Windows differencing image. Each
// path is an absolute host path; the image's own disk is not included.
type DiskChain struct {
	Version int      `json:"version"`
	Parents []string `json:"parents,omitempty"`
}

// LoadDiskChain reads a disk chain file. An image without a chain file is a
// standalone disk and returns the zero value without error.
func LoadDiskChain(dir string) (DiskChain, error) {
	data, err := os.ReadFile(filepath.Join(dir, DiskChainFile))
	if errors.Is(err, os.ErrNotExist) {
		return DiskChain{}, nil
	}
	if err != nil {
		return DiskChain{}, err
	}
	var chain DiskChain
	if err := json.Unmarshal(data, &chain); err != nil {
		return DiskChain{}, fmt.Errorf("%s: %w", DiskChainFile, err)
	}
	if chain.Version != DiskChainVersion {
		return DiskChain{}, fmt.Errorf("%s: unsupported version %d", DiskChainFile, chain.Version)
	}
	return chain, nil
}

// WriteDiskChain writes chain into dir. An empty chain writes no file so
// standalone images keep their existing layout.
func WriteDiskChain(dir string, chain DiskChain) error {
	if len(chain.Parents) == 0 {
		return nil
	}
	if chain.Version == 0 {
		chain.Version = DiskChainVersion
	}
	if chain.Version != DiskChainVersion {
		return fmt.Errorf("disk chain: unsupported version %d", chain.Version)
	}
	if err := chain.ValidateParents(false); err != nil {
		return err
	}
	data, err := json.MarshalIndent(chain, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, DiskChainFile), data, 0o644)
}

// Validate checks the chain against diskPath. requireFiles also verifies every
// parent disk exists and is a regular file.
func (c DiskChain) Validate(diskPath string, requireFiles bool) error {
	if c.Version == 0 && len(c.Parents) == 0 {
		return nil
	}
	if c.Version != DiskChainVersion {
		return fmt.Errorf("disk chain: unsupported version %d", c.Version)
	}
	if err := c.ValidateParents(requireFiles); err != nil {
		return err
	}
	if diskPath == "" {
		return nil
	}
	key := diskPathKey(diskPath)
	for _, parent := range c.Parents {
		if diskPathKey(parent) == key {
			return fmt.Errorf("disk chain contains the image disk itself: %s", diskPath)
		}
	}
	return nil
}

// ValidateParents checks that the parent list is non-empty, unique and
// optionally present on disk.
func (c DiskChain) ValidateParents(requireFiles bool) error {
	if c.Version == 0 && len(c.Parents) == 0 {
		return nil
	}
	if c.Version != DiskChainVersion {
		return fmt.Errorf("disk chain: unsupported version %d", c.Version)
	}
	seen := make(map[string]bool, len(c.Parents))
	for _, parent := range c.Parents {
		trimmed := strings.TrimSpace(parent)
		if trimmed == "" {
			return errors.New("disk chain contains an empty parent path")
		}
		key := diskPathKey(trimmed)
		if seen[key] {
			return fmt.Errorf("disk chain repeats parent %s", trimmed)
		}
		seen[key] = true
		if requireFiles {
			info, err := os.Stat(trimmed)
			if err != nil {
				return fmt.Errorf("disk chain parent %s: %w", trimmed, err)
			}
			if info.IsDir() {
				return fmt.Errorf("disk chain parent %s is a directory", trimmed)
			}
		}
	}
	return nil
}

func diskPathKey(path string) string {
	clean := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

// DiskChainReferences reports whether any image under <home>/vms other than
// excludeName has diskPath as a parent.
func DiskChainReferences(homeDir, diskPath, excludeName string) (string, error) {
	images, err := List(homeDir)
	if err != nil {
		return "", err
	}
	key := diskPathKey(diskPath)
	for _, img := range images {
		if img.Name == excludeName {
			continue
		}
		for _, parent := range img.Chain.Parents {
			if diskPathKey(parent) == key {
				return img.Name, nil
			}
		}
	}
	return "", nil
}
