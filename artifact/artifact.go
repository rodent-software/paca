// Package artifact defines Paca's image artifact format and the storage
// interface used by local and remote backends.
//
// Paca images are not OCI images. A manifest names a Paca config blob and a set
// of content-addressed blobs that make up a Linux rootfs, a macOS disk, or a
// Windows VHDX. The format is deliberately independent of any container
// runtime.
package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// MismatchError reports that content did not hash to its declared digest.
type MismatchError struct {
	Expected Digest
	Actual   Digest
}

func (e MismatchError) Error() string {
	return fmt.Sprintf("digest mismatch: expected %s, got %s", e.Expected, e.Actual)
}

// MediaType identifies the role and encoding of a Paca blob.
type MediaType string

const (
	MediaTypeManifest               MediaType = "application/vnd.paca.image.v1+json"
	MediaTypeConfig                 MediaType = "application/vnd.paca.config.v1+json"
	MediaTypeRootfsLayer            MediaType = "application/vnd.paca.rootfs.layer.v1.tar+gzip"
	MediaTypeRootfsChunk            MediaType = "application/vnd.paca.rootfs.chunk.v1+gzip"
	MediaTypeRootfsIncremental      MediaType = "application/vnd.paca.rootfs.incremental.v1.tar+gzip"
	MediaTypeRootfsIncrementalChunk MediaType = "application/vnd.paca.rootfs.incremental.chunk.v1+gzip"
	MediaTypeCacheSnar              MediaType = "application/vnd.paca.cache.snar"
	MediaTypeDiskChunk              MediaType = "application/vnd.paca.disk.chunk.v1"
	MediaTypeDiskChunkGzip          MediaType = "application/vnd.paca.disk.chunk.v1+gzip"
	MediaTypeNVRAM                  MediaType = "application/vnd.paca.nvram.v1"
	MediaTypeAgent                  MediaType = "application/vnd.paca.agent.v1+json"
	MediaTypeVHDXChunk              MediaType = "application/vnd.paca.vhdx.chunk.v1"
	MediaTypeVHDXChunkGzip          MediaType = "application/vnd.paca.vhdx.chunk.v1+gzip"
)

const (
	AnnotationRole               = "org.paca.role"
	AnnotationDisk               = "org.paca.disk"
	AnnotationOffset             = "org.paca.offset"
	AnnotationLayer              = "org.paca.layer"
	AnnotationChunking           = "org.paca.chunking"
	AnnotationDiskSize           = "org.paca.disk-size"
	AnnotationUncompressedSize   = "org.paca.uncompressed-size"
	AnnotationUncompressedDigest = "org.paca.uncompressed-digest"
	AnnotationSnapshotKind       = "org.paca.snapshot.kind"
	AnnotationSnapshotParent     = "org.paca.snapshot.parent"
	AnnotationSnapshotSnar       = "org.paca.snapshot.snar"
	AnnotationPacafile           = "org.paca.pacafile"
	AnnotationBuilder            = "org.paca.builder"
	AnnotationBuilderVersion     = "org.paca.builder-version"
	AnnotationBase               = "org.paca.base"
	AnnotationContext            = "org.paca.context"
)

const (
	RoleRootfs = "rootfs"
	RoleDisk   = "disk"
	RoleNVRAM  = "nvram"
	RoleVHDX   = "vhdx"
)

// Descriptor names one content-addressed blob.
type Descriptor struct {
	MediaType   MediaType         `json:"mediaType"`
	Digest      Digest            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// Manifest is the Paca image manifest.
type Manifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	MediaType     MediaType         `json:"mediaType"`
	Config        Descriptor        `json:"config"`
	Blobs         []Descriptor      `json:"blobs,omitempty"`
	Annotations   map[string]string `json:"annotations,omitempty"`

	// Raw is the exact manifest JSON when the manifest came from a store.
	Raw []byte `json:"-"`
	// Digest is the digest of Raw.
	Digest Digest `json:"-"`
}

// Platform identifies the guest operating system and architecture.
type Platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

func (p Platform) String() string { return p.OS + "/" + p.Arch }

// Process is the default process configuration for a Linux image. It is a Paca
// field, not an OCI config, but it intentionally covers the same small set of
// process defaults a caller needs.
type Process struct {
	Env        []string `json:"env,omitempty"`
	Entrypoint []string `json:"entrypoint,omitempty"`
	Cmd        []string `json:"cmd,omitempty"`
	User       string   `json:"user,omitempty"`
	WorkingDir string   `json:"workingDir,omitempty"`
}

// Config is the Paca VM configuration stored as the manifest config blob and as
// the local image's config.json.
type Config struct {
	Version           int      `json:"version"`
	OS                string   `json:"os"`
	Arch              string   `json:"arch,omitempty"`
	Boot              string   `json:"boot,omitempty"` // rootfs or disk
	CPUCount          int      `json:"cpuCount"`
	CPUCountMin       int      `json:"cpuCountMin,omitempty"`
	MemorySize        uint64   `json:"memorySize"`
	MemorySizeMin     uint64   `json:"memorySizeMin,omitempty"`
	MACAddress        string   `json:"macAddress"`
	Display           *Display `json:"display,omitempty"`
	DiskFormat        string   `json:"diskFormat,omitempty"`
	VTPM              bool     `json:"vtpm,omitempty"`
	ECID              string   `json:"ecid,omitempty"`
	HardwareModel     string   `json:"hardwareModel,omitempty"`
	MachineIdentifier string   `json:"machineIdentifier,omitempty"`
	Process           *Process `json:"process,omitempty"`
}

// Display is retained for VM configuration compatibility.
type Display struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (c Config) IsMacOS() bool { return c.OS == "darwin" }

// EffectiveDiskFormat returns the configured disk format with the legacy
// defaults filled in. An explicit format always wins, so a Windows raw disk
// stays raw while old Windows images with no diskFormat still mean vhdx.>>>>>>> a0976b7 (runtime: add Windows amd64 guests on Linux KVM)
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

// Validate checks the manifest structure. It does not require every blob to
// exist; stores validate content when they resolve it.
func (m Manifest) Validate() error {
	if m.SchemaVersion != 1 {
		return fmt.Errorf("unsupported Paca manifest schema %d", m.SchemaVersion)
	}
	if m.MediaType != MediaTypeManifest {
		return fmt.Errorf("unsupported Paca manifest media type %q", m.MediaType)
	}
	if err := validateDescriptor(m.Config); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	for index, descriptor := range m.Blobs {
		if err := validateDescriptor(descriptor); err != nil {
			return fmt.Errorf("blob %d: %w", index, err)
		}
	}
	return nil
}

func validateDescriptor(d Descriptor) error {
	if d.MediaType == "" {
		return errors.New("missing media type")
	}
	if _, err := ParseDigest(string(d.Digest)); err != nil {
		return err
	}
	if d.Size < 0 {
		return errors.New("negative size")
	}
	return nil
}

// ParseManifest decodes and validates a manifest, retaining its exact bytes.
func ParseManifest(data []byte) (Manifest, error) {
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode Paca manifest: %w", err)
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	manifest.Raw = append([]byte(nil), data...)
	manifest.Digest = FromBytes(data)
	return manifest, nil
}

// MarshalManifest returns the canonical bytes for a manifest.
func MarshalManifest(manifest Manifest) ([]byte, error) {
	if len(manifest.Raw) > 0 {
		return append([]byte(nil), manifest.Raw...), nil
	}
	if manifest.SchemaVersion == 0 {
		manifest.SchemaVersion = 1
	}
	if manifest.MediaType == "" {
		manifest.MediaType = MediaTypeManifest
	}
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	manifest.Raw = data
	manifest.Digest = FromBytes(data)
	return data, nil
}

// BlobInfo describes a stored blob.
type BlobInfo struct {
	Digest Digest
	Size   int64
}

// BlobStore is the content-addressed blob portion of an artifact store.
type BlobStore interface {
	Stat(ctx context.Context, digest Digest) (BlobInfo, error)
	Open(ctx context.Context, digest Digest, offset, length int64) (io.ReadCloser, error)
	Put(ctx context.Context, digest Digest, size int64, r io.Reader) (created bool, err error)
}

// ManifestStore resolves references and stores manifests.
type ManifestStore interface {
	Resolve(ctx context.Context, ref Reference) (Manifest, error)
	GetManifest(ctx context.Context, digest Digest) (Manifest, error)
	PutManifest(ctx context.Context, ref Reference, manifest Manifest) (Digest, error)
}

// Store is the complete artifact store surface.
type Store interface {
	BlobStore
	ManifestStore
}

// Tagger is an optional capability for mutable tags.
type Tagger interface {
	Tag(ctx context.Context, name, tag string, digest Digest) error
}

// Lister is an optional capability for listing tags.
type Lister interface {
	Tags(ctx context.Context, name string) ([]string, error)
}

// Deleter is an optional capability for removing a manifest reference.
type Deleter interface {
	DeleteManifest(ctx context.Context, ref Reference) error
}

// ReadAll reads a complete blob from a store.
func ReadAll(ctx context.Context, store BlobStore, digest Digest, size int64) ([]byte, error) {
	reader, err := store.Open(ctx, digest, 0, size)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if actual := FromBytes(data); actual != digest {
		return nil, MismatchError{Expected: digest, Actual: actual}
	}
	if size >= 0 && int64(len(data)) != size {
		return nil, fmt.Errorf("blob %s is %d bytes, expected %d", digest, len(data), size)
	}
	return data, nil
}
