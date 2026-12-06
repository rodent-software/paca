// Package image reads Paca's prepared VM image directories.
package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"rodent.software/paca/internal/oci"
)

// Config is the Tart-compatible VM configuration stored as config.json.
type Config struct {
	Version           int      `json:"version,omitempty"`
	OS                string   `json:"os"`
	Arch              string   `json:"arch,omitempty"`
	CPUCount          int      `json:"cpuCount"`
	CPUCountMin       int      `json:"cpuCountMin,omitempty"`
	MemorySize        uint64   `json:"memorySize"`
	MemorySizeMin     uint64   `json:"memorySizeMin,omitempty"`
	MACAddress        string   `json:"macAddress"`
	Display           *Display `json:"display,omitempty"`
	DiskFormat        string   `json:"diskFormat,omitempty"`
	ECID              string   `json:"ecid,omitempty"`
	HardwareModel     string   `json:"hardwareModel,omitempty"`
	MachineIdentifier string   `json:"machineIdentifier,omitempty"`
}

type Display struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (c Config) IsMacOS() bool { return c.OS == "darwin" }

// AgentMarker is written by `paca image prepare`.
type AgentMarker struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Port            uint32 `json:"port"`
	User            string `json:"user"`
	InstalledAt     string `json:"installedAt"`
	AgentPath       string `json:"agentPath"`
	GuestOS         string `json:"guestOS"`
}

// Source is the provenance written by the OCI assembler.
type Source struct {
	Name             string `json:"name"`
	Reference        string `json:"reference"`
	Digest           string `json:"digest"`
	Directory        string `json:"directory"`
	AssembledAt      string `json:"assembledAt"`
	UncompressedDisk uint64 `json:"uncompressedDiskBytes"`
	ChunkCount       int    `json:"chunkCount"`
	NVRAMBytes       int    `json:"nvramBytes"`
}

// Image is one local image directory.
type Image struct {
	Name          string
	Dir           string
	Config        Config
	Agent         *AgentMarker
	Source        *Source
	OCIConfig     *OCIConfig
	Manifest      *oci.Manifest
	ManifestBytes []byte
}

// Prepared reports whether the image has an agent marker.
func (i Image) Prepared() bool { return i.Agent != nil }

// GuestPlatform is the image's guest platform.
func (i Image) GuestPlatform() oci.Platform {
	return oci.Platform{OS: i.Config.OS, Architecture: i.Config.Arch}
}

// IsRootfs reports whether the image is a Linux rootfs tree rather than a disk.
func (i Image) IsRootfs() bool {
	return i.Config.OS == "linux" && (i.Config.DiskFormat == "rootfs" || i.Config.DiskFormat == "")
}

// RootfsPath returns the shared rootfs directory for a Linux image.
func (i Image) RootfsPath() string { return filepath.Join(i.Dir, "rootfs") }

// DiskPath returns the image disk path for its recorded format.
func (i Image) DiskPath() string {
	if i.IsRootfs() {
		return i.RootfsPath()
	}
	name := "disk.img"
	if i.Config.DiskFormat == "vhdx" || i.Config.OS == "windows" {
		name = "disk.vhdx"
	}
	return filepath.Join(i.Dir, name)
}

// Load reads an image directory. A missing manifest or agent is not an error;
// callers use Prepared and Source to distinguish local prepared images from
// freshly assembled ones.
func Load(dir string) (Image, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return Image{}, err
	}
	image := Image{Name: filepath.Base(absolute), Dir: absolute}
	configBytes, err := os.ReadFile(filepath.Join(absolute, "config.json"))
	if err != nil {
		return Image{}, fmt.Errorf("%s: config.json: %w", absolute, err)
	}
	if err := json.Unmarshal(configBytes, &image.Config); err != nil {
		return Image{}, fmt.Errorf("%s: config.json: %w", absolute, err)
	}
	if data, err := os.ReadFile(filepath.Join(absolute, "agent.json")); err == nil {
		var marker AgentMarker
		if err := json.Unmarshal(data, &marker); err != nil {
			return Image{}, fmt.Errorf("%s: agent.json: %w", absolute, err)
		}
		image.Agent = &marker
	} else if !errors.Is(err, os.ErrNotExist) {
		return Image{}, err
	}
	if data, err := os.ReadFile(filepath.Join(absolute, "source.json")); err == nil {
		var source Source
		if err := json.Unmarshal(data, &source); err != nil {
			return Image{}, fmt.Errorf("%s: source.json: %w", absolute, err)
		}
		image.Source = &source
	} else if !errors.Is(err, os.ErrNotExist) {
		return Image{}, err
	}
	if data, err := os.ReadFile(filepath.Join(absolute, "oci-config.json")); err == nil {
		var config OCIConfig
		if err := json.Unmarshal(data, &config); err != nil {
			return Image{}, fmt.Errorf("%s: oci-config.json: %w", absolute, err)
		}
		image.OCIConfig = &config
	} else if !errors.Is(err, os.ErrNotExist) {
		return Image{}, err
	}
	if data, err := os.ReadFile(filepath.Join(absolute, "manifest.json")); err == nil {
		var manifest oci.Manifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			return Image{}, fmt.Errorf("%s: manifest.json: %w", absolute, err)
		}
		image.Manifest = &manifest
		image.ManifestBytes = data
	} else if !errors.Is(err, os.ErrNotExist) {
		return Image{}, err
	}
	return image, nil
}

// List returns image directories under <home>/vms.
func List(home string) ([]Image, error) {
	dir := filepath.Join(home, "vms")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	images := make([]Image, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name()[0] == '.' {
			continue
		}
		image, err := Load(filepath.Join(dir, entry.Name()))
		if err != nil {
			// A directory without config.json is not an image Paca assembled.
			continue
		}
		images = append(images, image)
	}
	sort.Slice(images, func(i, j int) bool { return images[i].Name < images[j].Name })
	return images, nil
}

// Summary is the JSON shape `paca image inspect --json` exposes.
type Summary struct {
	Name          string        `json:"name"`
	Reference     string        `json:"reference,omitempty"`
	Digest        string        `json:"digest,omitempty"`
	OS            string        `json:"os"`
	Arch          string        `json:"arch"`
	Driver        string        `json:"driver"`
	DiskFormat    string        `json:"diskFormat"`
	DiskBytes     int64         `json:"diskBytes"`
	NVRAMBytes    int64         `json:"nvramBytes,omitempty"`
	Prepared      bool          `json:"prepared"`
	AgentPort     uint32        `json:"agentPort,omitempty"`
	AgentProtocol int           `json:"agentProtocol,omitempty"`
	InstalledAt   string        `json:"installedAt,omitempty"`
	AssembledAt   string        `json:"assembledAt,omitempty"`
	Chunks        int           `json:"chunks,omitempty"`
	Manifest      *oci.Manifest `json:"manifest,omitempty"`
}

// Driver returns the hypervisor driver name for this guest OS.
func Driver(osName string) string {
	switch osName {
	case "windows":
		return "hyperv"
	case "linux":
		return "kvm"
	default:
		return "vz"
	}
}

func (i Image) Summary() Summary {
	summary := Summary{
		Name:       i.Name,
		OS:         i.Config.OS,
		Arch:       i.Config.Arch,
		Driver:     Driver(i.Config.OS),
		DiskFormat: i.Config.DiskFormat,
		Prepared:   i.Prepared(),
		Manifest:   i.Manifest,
	}
	if summary.DiskFormat == "" {
		switch i.Config.OS {
		case "windows":
			summary.DiskFormat = "vhdx"
		case "linux":
			summary.DiskFormat = "rootfs"
		default:
			summary.DiskFormat = "raw"
		}
	}
	if i.IsRootfs() {
		summary.DiskBytes = treeSize(i.RootfsPath())
	} else if info, err := os.Stat(i.DiskPath()); err == nil {
		summary.DiskBytes = info.Size()
	}
	if info, err := os.Stat(filepath.Join(i.Dir, "nvram.bin")); err == nil {
		summary.NVRAMBytes = info.Size()
	}
	if i.Agent != nil {
		summary.AgentPort = i.Agent.Port
		summary.AgentProtocol = i.Agent.ProtocolVersion
		summary.InstalledAt = i.Agent.InstalledAt
	}
	if i.Source != nil {
		summary.Reference = i.Source.Reference
		summary.Digest = i.Source.Digest
		summary.AssembledAt = i.Source.AssembledAt
		summary.Chunks = i.Source.ChunkCount
	}
	return summary
}

func treeSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// Age returns the disk modification time, used by image pruning.
func (i Image) Age() (time.Time, error) {
	info, err := os.Stat(i.DiskPath())
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}
