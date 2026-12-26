// Package artifact defines the host-local Paca image metadata and digests.
//
// Paca does not keep a content-addressed image store or a remote registry.
// Images are built from Pacafiles into local image directories; this package
// holds the small shared shapes those directories use (guest configuration,
// platform and SHA-256 digests).
package artifact

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
)

// Digest is a SHA-256 content digest in the form "sha256:<hex>".
type Digest string

// FromBytes returns the digest of data.
func FromBytes(data []byte) Digest {
	sum := sha256.Sum256(data)
	return Digest("sha256:" + hex.EncodeToString(sum[:]))
}

// FromReader returns the digest of everything read from r.
func FromReader(r io.Reader) (Digest, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, r); err != nil {
		return "", err
	}
	return Digest("sha256:" + hex.EncodeToString(hash.Sum(nil))), nil
}

// ParseDigest validates and returns a digest.
func ParseDigest(value string) (Digest, error) {
	const prefix = "sha256:"
	if !strings.HasPrefix(value, prefix) {
		return "", fmt.Errorf("invalid digest %q: want sha256:<hex>", value)
	}
	hexPart := strings.TrimPrefix(value, prefix)
	if len(hexPart) != sha256.Size*2 {
		return "", fmt.Errorf("invalid digest %q: want %d hex characters", value, sha256.Size*2)
	}
	if _, err := hex.DecodeString(hexPart); err != nil {
		return "", fmt.Errorf("invalid digest %q: %w", value, err)
	}
	return Digest(value), nil
}

// String returns the canonical digest form.
func (d Digest) String() string { return string(d) }

// Hex returns the hex part without the algorithm prefix.
func (d Digest) Hex() string { return strings.TrimPrefix(string(d), "sha256:") }

// Platform identifies the guest operating system and architecture.
type Platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

func (p Platform) String() string { return p.OS + "/" + p.Arch }

// Process is the default process configuration for a guest.
type Process struct {
	Env        []string `json:"env,omitempty"`
	Entrypoint []string `json:"entrypoint,omitempty"`
	Cmd        []string `json:"cmd,omitempty"`
	User       string   `json:"user,omitempty"`
	WorkingDir string   `json:"workingDir,omitempty"`
}

// Config is the Paca VM configuration stored as the local image's config.json.
type Config struct {
	Version       int      `json:"version"`
	OS            string   `json:"os"`
	Arch          string   `json:"arch,omitempty"`
	Boot          string   `json:"boot,omitempty"` // rootfs or disk
	CPUCount      int      `json:"cpuCount"`
	CPUCountMin   int      `json:"cpuCountMin,omitempty"`
	MemorySize    uint64   `json:"memorySize"`
	MemorySizeMin uint64   `json:"memorySizeMin,omitempty"`
	DiskSize      uint64   `json:"diskSize,omitempty"`
	MACAddress    string   `json:"macAddress"`
	Display       *Display `json:"display,omitempty"`
	DiskFormat    string   `json:"diskFormat,omitempty"`
	VTPM          bool     `json:"vtpm,omitempty"`
	ECID          string   `json:"ecid,omitempty"`
	HardwareModel string   `json:"hardwareModel,omitempty"`
	Process       *Process `json:"process,omitempty"`
}

// Display is retained for VM configuration compatibility.
type Display struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (c Config) IsMacOS() bool { return c.OS == "darwin" }

// EffectiveDiskFormat returns the configured disk format with the legacy
// defaults filled in. An explicit format always wins; old Windows images with
// no diskFormat still mean vhdx.
func (c Config) EffectiveDiskFormat() string {
	if c.DiskFormat != "" {
		return c.DiskFormat
	}
	switch c.OS {
	case "windows":
		return "vhdx"
	case "linux":
		return "rootfs"
	default:
		return "raw"
	}
}

// ValidateName checks a local image name: lowercase letters, digits, '.', '_'
// and '-', starting with a letter or digit. It never contains a slash, scheme,
// tag or digest because local images are directories under <home>/vms.
func ValidateName(name string) error {
	if name == "" {
		return fmt.Errorf("image name is required")
	}
	if len(name) > 128 {
		return fmt.Errorf("image name %q is longer than 128 bytes", name)
	}
	for index, r := range name {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !valid || index == 0 && ((r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')) {
			return fmt.Errorf("image name %q must use letters, digits, '.', '_' or '-' and start with a letter or digit", name)
		}
	}
	return nil
}
