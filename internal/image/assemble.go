package image

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/oci"
)

// BlobSource supplies a manifest layer by digest.
type BlobSource interface {
	Blob(ctx context.Context, digest oci.Digest, size int64) ([]byte, error)
}

// Assemble materializes a Tart-compatible OCI manifest into a local image
// directory. The config and NVRAM layers become files, and LZ4 disk chunks are
// written sparsely at increasing offsets.
func Assemble(
	ctx context.Context,
	resolved oci.ResolvedImage,
	name, directory string,
	force bool,
	blobs BlobSource,
	log func(string),
) (Source, error) {
	if log == nil {
		log = func(string) {}
	}
	layers := resolved.Manifest.Layers
	if len(layers) < 3 {
		return Source{}, fmt.Errorf("invalid tart image layout: expected config, disk chunks, NVRAM")
	}
	if layers[0].MediaType != oci.TartConfig {
		return Source{}, fmt.Errorf("invalid tart image layout: first layer is %s", layers[0].MediaType)
	}
	if layers[len(layers)-1].MediaType != oci.TartNVRAM {
		return Source{}, fmt.Errorf("invalid tart image layout: last layer is %s", layers[len(layers)-1].MediaType)
	}
	diskLayers := layers[1 : len(layers)-1]
	if len(diskLayers) == 0 {
		return Source{}, fmt.Errorf("invalid tart image layout: no disk chunks")
	}
	var chunks []diskChunk
	var total int64
	for _, layer := range diskLayers {
		if layer.MediaType == oci.TartASIF {
			return Source{}, fmt.Errorf("unsupported image: stacked ASIF overlays are not implemented")
		}
		if layer.MediaType != oci.TartDiskV2 {
			return Source{}, fmt.Errorf("invalid tart image layout: unsupported disk layer %s", layer.MediaType)
		}
		sizeText := layer.Annotations[oci.TartSize]
		size, err := strconv.ParseInt(sizeText, 10, 64)
		if err != nil || size < 0 {
			return Source{}, fmt.Errorf("missing layer annotation %s", oci.TartSize)
		}
		digestText := layer.Annotations[oci.TartContent]
		digest, err := oci.ParseDigest(digestText)
		if err != nil {
			return Source{}, fmt.Errorf("missing layer annotation %s: %w", oci.TartContent, err)
		}
		chunks = append(chunks, diskChunk{descriptor: layer, size: size, digest: digest})
		total += size
	}
	if declared := resolved.Manifest.Annotations[oci.TartDiskSize]; declared != "" {
		declaredBytes, err := strconv.ParseInt(declared, 10, 64)
		if err == nil && declaredBytes != total {
			log(fmt.Sprintf("warning: manifest declares %d disk bytes, chunks add up to %d", declaredBytes, total))
		}
	}

	config, err := fetch(ctx, blobs, layers[0])
	if err != nil {
		return Source{}, err
	}
	if err := validateConfig(config); err != nil {
		return Source{}, err
	}
	nvram, err := fetch(ctx, blobs, layers[len(layers)-1])
	if err != nil {
		return Source{}, err
	}

	parent := filepath.Dir(directory)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Source{}, err
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(directory)+".tmp-")
	if err != nil {
		return Source{}, err
	}
	defer os.RemoveAll(tmp)

	if existing, err := os.ReadDir(directory); err == nil {
		if len(existing) > 0 && !force {
			return Source{}, fmt.Errorf("%s already exists (use --force to replace it)", directory)
		}
		if force || len(existing) == 0 {
			if err := os.RemoveAll(directory); err != nil {
				return Source{}, err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Source{}, err
	}

	if err := os.WriteFile(filepath.Join(tmp, "config.json"), config, 0o644); err != nil {
		return Source{}, err
	}
	diskPath := filepath.Join(tmp, "disk.img")
	disk, err := os.OpenFile(diskPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return Source{}, err
	}
	if err := disk.Truncate(total); err != nil {
		disk.Close()
		return Source{}, err
	}
	var offset int64
	for index, chunk := range chunks {
		compressed, err := fetch(ctx, blobs, chunk.descriptor)
		if err != nil {
			disk.Close()
			return Source{}, err
		}
		uncompressed, err := decodeAppleLZ4(compressed, int(chunk.size))
		if err != nil {
			disk.Close()
			return Source{}, fmt.Errorf("disk assembly failed: chunk %d: %w", index, err)
		}
		actual := oci.FromBytes(uncompressed)
		if actual != chunk.digest {
			disk.Close()
			return Source{}, oci.MismatchError{Expected: chunk.digest, Actual: actual}
		}
		if err := writeSparse(disk, uncompressed, offset); err != nil {
			disk.Close()
			return Source{}, fmt.Errorf("disk assembly failed: chunk %d: %w", index, err)
		}
		log(fmt.Sprintf("disk chunk %d/%d: %d bytes at offset %d", index+1, len(chunks), chunk.size, offset))
		offset += chunk.size
	}
	if offset != total {
		disk.Close()
		return Source{}, fmt.Errorf("disk assembly failed: wrote %d bytes, expected %d", offset, total)
	}
	if err := disk.Sync(); err != nil {
		disk.Close()
		return Source{}, err
	}
	if err := disk.Close(); err != nil {
		return Source{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "nvram.bin"), nvram, 0o644); err != nil {
		return Source{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), resolved.ManifestBytes, 0o644); err != nil {
		return Source{}, err
	}
	source := Source{
		Name:             name,
		Reference:        resolved.Reference.String(),
		Digest:           resolved.Digest.String(),
		Directory:        directory,
		AssembledAt:      time.Now().UTC().Format(time.RFC3339),
		UncompressedDisk: uint64(total),
		ChunkCount:       len(chunks),
		NVRAMBytes:       len(nvram),
	}
	data, err := json.MarshalIndent(source, "", "  ")
	if err != nil {
		return Source{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "source.json"), data, 0o644); err != nil {
		return Source{}, err
	}
	if err := os.Rename(tmp, directory); err != nil {
		return Source{}, err
	}
	return source, nil
}

type diskChunk struct {
	descriptor oci.Descriptor
	size       int64
	digest     oci.Digest
}

func fetch(ctx context.Context, blobs BlobSource, descriptor oci.Descriptor) ([]byte, error) {
	digest, err := oci.ParseDigest(descriptor.Digest)
	if err != nil {
		return nil, fmt.Errorf("invalid layer digest %s: %w", descriptor.Digest, err)
	}
	data, err := blobs.Blob(ctx, digest, descriptor.Size)
	if err != nil {
		return nil, err
	}
	if actual := oci.FromBytes(data); actual != digest {
		return nil, oci.MismatchError{Expected: digest, Actual: actual}
	}
	if descriptor.Size > 0 && int64(len(data)) != descriptor.Size {
		return nil, fmt.Errorf("blob %s is %d bytes, expected %d", digest, len(data), descriptor.Size)
	}
	return data, nil
}

func validateConfig(data []byte) error {
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return fmt.Errorf("invalid VM config layer: %w", err)
	}
	guestOS, _ := object["os"].(string)
	if guestOS == "" {
		guestOS = "darwin"
	}
	required := []string{"version", "arch", "cpuCount", "memorySize", "macAddress"}
	if guestOS == "darwin" {
		required = append(required, "ecid", "hardwareModel")
	}
	for _, key := range required {
		if _, ok := object[key]; !ok {
			return fmt.Errorf("invalid VM config layer: missing %s for os=%s", key, guestOS)
		}
	}
	if guestOS != "darwin" {
		return fmt.Errorf("unsupported image: Tart assembly only supports darwin guests, got %s", guestOS)
	}
	return nil
}

// writeSparse writes only non-zero 1 MiB blocks. The file has already been
// truncated to its full size, so skipped blocks read as zero.
func writeSparse(file *os.File, data []byte, offset int64) error {
	const block = 1 << 20
	zero := make([]byte, block)
	for index := 0; index < len(data); {
		count := len(data) - index
		if count > block {
			count = block
		}
		if !allZero(data[index:index+count], zero[:count]) {
			if _, err := file.WriteAt(data[index:index+count], offset+int64(index)); err != nil {
				return err
			}
		}
		index += count
	}
	return nil
}

func allZero(data, zero []byte) bool {
	for i, value := range data {
		if value != zero[i] {
			return false
		}
	}
	return true
}

// DefaultName is the local name for a resolved reference.
func DefaultName(reference oci.Reference) string { return oci.DefaultImageName(reference) }

// NormalizeDirectory trims a trailing slash from a local image directory.
func NormalizeDirectory(path string) string {
	return strings.TrimSuffix(path, string(os.PathSeparator))
}
