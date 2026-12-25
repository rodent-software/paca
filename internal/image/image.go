// Package image reads and writes Paca's host-local image directories.
package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"rodent.software/paca/artifact"
)

// Config is the Paca VM configuration stored as config.json.
type Config = artifact.Config

// Display is part of the local VM configuration.
type Display = artifact.Display

// Process is the Paca process default stored in the image config.
type Process = artifact.Process

// AgentMarker is written by `paca image prepare`.
type AgentMarker struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Port            uint32 `json:"port"`
	User            string `json:"user"`
	InstalledAt     string `json:"installedAt"`
	AgentPath       string `json:"agentPath"`
	GuestOS         string `json:"guestOS"`
}

// Source is the provenance written to source.json. A built image records the
// PacaFile and bootstrap source it came from, so the image is always
// reproducible on a capable host instead of fetched from a store.
type Source struct {
	Name             string `json:"name"`
	Reference        string `json:"reference,omitempty"`
	Digest           string `json:"digest,omitempty"`
	Directory        string `json:"directory,omitempty"`
	AssembledAt      string `json:"assembledAt"`
	UncompressedDisk uint64 `json:"uncompressedDiskBytes,omitempty"`
	NVRAMBytes       int    `json:"nvramBytes,omitempty"`
	Definition       string `json:"definition,omitempty"`
	DefinitionDigest string `json:"definitionDigest,omitempty"`
	Base             string `json:"base,omitempty"`
	Builder          string `json:"builder,omitempty"`
	BuilderVersion   string `json:"builderVersion,omitempty"`
	Context          string `json:"context,omitempty"`
	PolicyDigest     string `json:"policyDigest,omitempty"`
	BuiltAt          string `json:"builtAt,omitempty"`
}

// Image is one local image directory under <home>/vms/<name>.
type Image struct {
	Name   string
	Dir    string
	Config Config
	Agent  *AgentMarker
	Policy []byte
	Source *Source
	Chain  DiskChain
}

// Prepared reports whether the image has an agent marker.
func (i Image) Prepared() bool { return i.Agent != nil }

// PolicyDigest returns the content digest of the image's default policy, or
// the empty string when the image has none.
func (i Image) PolicyDigest() string {
	if len(i.Policy) == 0 {
		return ""
	}
	return artifact.FromBytes(i.Policy).String()
}

// GuestPlatform is the image's guest platform.
func (i Image) GuestPlatform() artifact.Platform {
	return artifact.Platform{OS: i.Config.OS, Arch: i.Config.Arch}
}

// IsRootfs reports whether the image is a Linux rootfs tree rather than a disk.
func (i Image) IsRootfs() bool {
	return i.Config.OS == "linux" && (i.Config.Boot == "rootfs" || i.Config.DiskFormat == "rootfs" ||
		(i.Config.Boot == "" && i.Config.DiskFormat == ""))
}

// RootfsPath returns the shared rootfs directory for a Linux image.
func (i Image) RootfsPath() string { return filepath.Join(i.Dir, "rootfs") }

// DiskPath returns the image disk path for its recorded format.
func (i Image) DiskPath() string {
	if i.IsRootfs() {
		return i.RootfsPath()
	}
	name := "disk.img"
	if i.Config.EffectiveDiskFormat() == "vhdx" {
		name = "disk.vhdx"
	}
	return filepath.Join(i.Dir, name)
}

// Load reads an image directory.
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
	if data, err := os.ReadFile(filepath.Join(absolute, "policy.yaml")); err == nil {
		image.Policy = data
	} else if !errors.Is(err, os.ErrNotExist) {
		return Image{}, err
	}
	chain, err := LoadDiskChain(absolute)
	if err != nil {
		return Image{}, err
	}
	image.Chain = chain
	if data, err := os.ReadFile(filepath.Join(absolute, "source.json")); err == nil {
		var source Source
		if err := json.Unmarshal(data, &source); err != nil {
			return Image{}, fmt.Errorf("%s: source.json: %w", absolute, err)
		}
		image.Source = &source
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
			// A directory without config.json is not a Paca image.
			continue
		}
		images = append(images, image)
	}
	sort.Slice(images, func(i, j int) bool { return images[i].Name < images[j].Name })
	return images, nil
}

// Identity returns a stable digest of the image's configuration and
// provenance. It identifies a local image in Pacafile.lock and cache keys
// without hashing a multi-gigabyte disk on every build.
func (i Image) Identity() artifact.Digest {
	var source Source
	if i.Source != nil {
		source = *i.Source
	}
	return identityDigest(i.Config, i.Agent, i.Policy, source)
}

func identityDigest(config Config, agent *AgentMarker, policy []byte, source Source) artifact.Digest {
	var marker *AgentMarker
	if agent != nil {
		copyMarker := *agent
		copyMarker.InstalledAt = ""
		marker = &copyMarker
	}
	// Keep the digest independent of local timestamps and directories while
	// still covering every reproducible input: recipe, base, builder, config,
	// agent marker and policy.
	basis := struct {
		Config           Config       `json:"config"`
		Agent            *AgentMarker `json:"agent,omitempty"`
		Policy           string       `json:"policy,omitempty"`
		Definition       string       `json:"definition,omitempty"`
		DefinitionDigest string       `json:"definitionDigest,omitempty"`
		Base             string       `json:"base,omitempty"`
		Builder          string       `json:"builder,omitempty"`
		BuilderVersion   string       `json:"builderVersion,omitempty"`
		Context          string       `json:"context,omitempty"`
		PolicyDigest     string       `json:"policyDigest,omitempty"`
	}{
		Config:           config,
		Agent:            marker,
		Policy:           string(policy),
		Definition:       source.Definition,
		DefinitionDigest: source.DefinitionDigest,
		Base:             source.Base,
		Builder:          source.Builder,
		BuilderVersion:   source.BuilderVersion,
		Context:          source.Context,
		PolicyDigest:     source.PolicyDigest,
	}
	data, err := json.Marshal(basis)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return artifact.Digest("sha256:" + hex.EncodeToString(sum[:]))
}

// Summary is the JSON shape `paca image inspect --json` exposes.
type Summary struct {
	Name          string `json:"name"`
	Reference     string `json:"reference,omitempty"`
	Digest        string `json:"digest,omitempty"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Driver        string `json:"driver"`
	DiskFormat    string `json:"diskFormat"`
	VTPM          bool   `json:"vtpm,omitempty"`
	DiskBytes     int64  `json:"diskBytes"`
	NVRAMBytes    int64  `json:"nvramBytes,omitempty"`
	Prepared      bool   `json:"prepared"`
	AgentPort     uint32 `json:"agentPort,omitempty"`
	AgentProtocol int    `json:"agentProtocol,omitempty"`
	InstalledAt   string `json:"installedAt,omitempty"`
	AssembledAt   string `json:"assembledAt,omitempty"`
	PolicyDigest  string `json:"policyDigest,omitempty"`
	Definition    string `json:"definition,omitempty"`
	Base          string `json:"base,omitempty"`
	BuiltAt       string `json:"builtAt,omitempty"`
}

// Driver returns the hypervisor driver name for this guest OS. The driver is a
// property of the guest image (Windows VHDX is Hyper-V), not of the host
// inspecting it.
func Driver(c Config) string {
	switch c.OS {
	case "windows":
		if c.EffectiveDiskFormat() == "vhdx" {
			return "hyperv"
		}
		return "unsupported"
	case "linux":
		switch runtime.GOOS {
		case "darwin":
			return "vz"
		case "windows":
			return "hcs"
		default:
			return "kvm"
		}
	default:
		return "vz"
	}
}

func (i Image) Summary() Summary {
	summary := Summary{
		Name:         i.Name,
		OS:           i.Config.OS,
		Arch:         i.Config.Arch,
		Driver:       Driver(i.Config),
		DiskFormat:   i.Config.EffectiveDiskFormat(),
		VTPM:         i.Config.VTPM,
		Prepared:     i.Prepared(),
		PolicyDigest: i.PolicyDigest(),
	}
	if i.IsRootfs() {
		if layers, err := i.RootfsLayers(); err == nil && len(layers) > 0 {
			for _, layer := range layers {
				if info, statErr := os.Stat(layer); statErr == nil {
					summary.DiskBytes += info.Size()
				}
			}
		} else {
			summary.DiskBytes = treeSize(i.RootfsPath())
		}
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
		summary.Definition = i.Source.Definition
		summary.Base = i.Source.Base
		summary.BuiltAt = i.Source.BuiltAt
	}
	if summary.Digest == "" {
		summary.Digest = i.Identity().String()
	}
	return summary
}

func treeSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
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

// Age returns the image modification time, used by image pruning.
func (i Image) Age() (time.Time, error) {
	if i.IsRootfs() {
		if layers, err := i.RootfsLayers(); err == nil && len(layers) > 0 {
			var newest time.Time
			for _, layer := range layers {
				info, statErr := os.Stat(layer)
				if statErr != nil {
					return time.Time{}, statErr
				}
				if info.ModTime().After(newest) {
					newest = info.ModTime()
				}
			}
			return newest, nil
		}
	}
	info, err := os.Stat(i.DiskPath())
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}
