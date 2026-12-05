package oci

import "fmt"

// Platform identifies the guest operating system and CPU architecture.
type Platform struct {
	Architecture string `json:"architecture"`
	OS           string `json:"os"`
	Variant      string `json:"variant,omitempty"`
}

func (p Platform) String() string {
	if p.Variant != "" {
		return p.OS + "/" + p.Architecture + "/" + p.Variant
	}
	return p.OS + "/" + p.Architecture
}

// Descriptor is an OCI manifest descriptor.
type Descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Platform    *Platform         `json:"platform,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// Manifest is an OCI image manifest, including the Tart media types.
type Manifest struct {
	SchemaVersion int               `json:"schemaVersion,omitempty"`
	MediaType     string            `json:"mediaType,omitempty"`
	Config        *Descriptor       `json:"config,omitempty"`
	Layers        []Descriptor      `json:"layers,omitempty"`
	Annotations   map[string]string `json:"annotations,omitempty"`
}

// Index is an OCI image index or Docker manifest list.
type Index struct {
	SchemaVersion int          `json:"schemaVersion,omitempty"`
	MediaType     string       `json:"mediaType,omitempty"`
	Manifests     []Descriptor `json:"manifests"`
}

const (
	MediaTypeOCIManifest = "application/vnd.oci.image.manifest.v1+json"
	MediaTypeOCIIndex    = "application/vnd.oci.image.index.v1+json"
	MediaTypeDockerList  = "application/vnd.docker.distribution.manifest.list.v2+json"
	MediaTypeDockerV2    = "application/vnd.docker.distribution.manifest.v2+json"

	TartConfig     = "application/vnd.cirruslabs.tart.config.v1"
	TartDiskV2     = "application/vnd.cirruslabs.tart.disk.v2"
	TartASIF       = "application/vnd.cirruslabs.tart.disk.asif.overlay.v1"
	TartNVRAM      = "application/vnd.cirruslabs.tart.nvram.v1"
	TartDiskSize   = "org.cirruslabs.tart.uncompressed-disk-size"
	TartSize       = "org.cirruslabs.tart.uncompressed-size"
	TartContent    = "org.cirruslabs.tart.uncompressed-content-digest"
	PacaPlatform   = "org.paca.platform"
	PacaDiskFormat = "org.paca.disk-format"
)

// IsIndex reports whether bytes look like an OCI index rather than a manifest.
func IsIndex(contentType string, data []byte) bool {
	if contains(contentType, "image.index") || contains(contentType, "manifest.list") {
		return true
	}
	var index Index
	return len(data) > 0 && jsonHasManifests(data, &index)
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func jsonHasManifests(data []byte, index *Index) bool {
	if err := decodeJSON(data, index); err != nil {
		return false
	}
	return len(index.Manifests) > 0
}

// SelectPlatform picks the descriptor for platform. Matching requires OS and
// architecture; Vole's hosts are darwin/arm64 and windows/amd64.
func SelectPlatform(index Index, platform Platform, reference string) (Descriptor, error) {
	for _, descriptor := range index.Manifests {
		if descriptor.Platform == nil {
			continue
		}
		if descriptor.Platform.OS == platform.OS &&
			descriptor.Platform.Architecture == platform.Architecture {
			return descriptor, nil
		}
	}
	available := make([]string, 0, len(index.Manifests))
	for _, descriptor := range index.Manifests {
		if descriptor.Platform != nil {
			available = append(available, descriptor.Platform.String())
		}
	}
	return Descriptor{}, fmt.Errorf("no %s manifest for %s; available: %v",
		platform, reference, available)
}

// ResolvedImage is the concrete manifest a reference resolved to.
type ResolvedImage struct {
	Reference     Reference
	Platform      *Platform
	MediaType     string
	Digest        Digest
	Manifest      Manifest
	ManifestBytes []byte
	IndexDigest   *Digest
}
