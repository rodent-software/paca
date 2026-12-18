package image

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/artifact"
)

// Materialize turns a Paca manifest and its blobs into a local image directory.
// It is the only image-assembly path: there is no OCI import here.
func Materialize(
	ctx context.Context,
	manifest artifact.Manifest,
	name, directory string,
	force bool,
	store artifact.BlobStore,
	log func(string),
) (Source, error) {
	if log == nil {
		log = func(string) {}
	}
	if err := manifest.Validate(); err != nil {
		return Source{}, err
	}
	configBytes, err := readBlob(ctx, store, manifest.Config)
	if err != nil {
		return Source{}, fmt.Errorf("config: %w", err)
	}
	var config Config
	if err := json.Unmarshal(configBytes, &config); err != nil {
		return Source{}, fmt.Errorf("decode config: %w", err)
	}
	if config.OS == "" {
		return Source{}, errors.New("image config has no os")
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

	configData, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return Source{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "config.json"), configData, 0o644); err != nil {
		return Source{}, err
	}
	manifestData, err := artifact.MarshalManifest(manifest)
	if err != nil {
		return Source{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), manifestData, 0o644); err != nil {
		return Source{}, err
	}
	if _, err := writeMetadataBlobs(ctx, manifest, store, tmp); err != nil {
		return Source{}, err
	}

	rootfs := config.Boot == "rootfs" || config.DiskFormat == "rootfs" ||
		(config.Boot == "" && config.DiskFormat == "" && config.OS == "linux")
	var uncompressedDisk uint64
	var chunkCount int
	var nvramBytes int
	if rootfs {
		rootfsDir := filepath.Join(tmp, "rootfs")
		if err := os.MkdirAll(rootfsDir, 0o755); err != nil {
			return Source{}, err
		}
		layers, others, err := CollectRootfsLayers(manifest, artifact.MediaTypeRootfsLayer, artifact.MediaTypeRootfsChunk)
		if err != nil {
			return Source{}, err
		}
		for _, descriptor := range others {
			if descriptor.MediaType == artifact.MediaTypeAgent || descriptor.MediaType == artifact.MediaTypePolicy {
				continue
			}
			return Source{}, fmt.Errorf("unsupported rootfs media type %s", descriptor.MediaType)
		}
		for index, layer := range layers {
			if layer.Descriptor != nil {
				data, err := readBlob(ctx, store, *layer.Descriptor)
				if err != nil {
					return Source{}, fmt.Errorf("rootfs layer %d: %w", index, err)
				}
				if err := extractLayer(data, rootfsDir); err != nil {
					return Source{}, fmt.Errorf("rootfs layer %d: %w", index, err)
				}
			} else {
				reader, err := layer.Open(ctx, store)
				if err != nil {
					return Source{}, fmt.Errorf("rootfs layer %d: %w", index, err)
				}
				extractErr := extractLayerStream(reader, rootfsDir)
				closeErr := reader.Close()
				if extractErr != nil {
					return Source{}, fmt.Errorf("rootfs layer %d: %w", index, extractErr)
				}
				if closeErr != nil {
					return Source{}, fmt.Errorf("rootfs layer %d: %w", index, closeErr)
				}
			}
			log(fmt.Sprintf("rootfs layer %d/%d extracted", index+1, len(layers)))
			chunkCount++
		}
	} else {
		diskName := "disk.img"
		if config.EffectiveDiskFormat() == "vhdx" {
			diskName = "disk.vhdx"
		}
		diskPath := filepath.Join(tmp, diskName)
		disk, err := os.OpenFile(diskPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
		if err != nil {
			return Source{}, err
		}
		var offset int64
		for index, descriptor := range manifest.Blobs {
			switch descriptor.MediaType {
			case artifact.MediaTypeAgent, artifact.MediaTypePolicy:
				continue
			case artifact.MediaTypeNVRAM:
				nvram, err := readBlob(ctx, store, descriptor)
				if err != nil {
					disk.Close()
					return Source{}, fmt.Errorf("nvram: %w", err)
				}
				if err := os.WriteFile(filepath.Join(tmp, "nvram.bin"), nvram, 0o644); err != nil {
					disk.Close()
					return Source{}, err
				}
				nvramBytes += len(nvram)
			case artifact.MediaTypeDiskChunk, artifact.MediaTypeDiskChunkGzip, artifact.MediaTypeVHDXChunk, artifact.MediaTypeVHDXChunkGzip:
				data, err := readDiskChunk(ctx, store, descriptor)
				if err != nil {
					disk.Close()
					return Source{}, fmt.Errorf("disk chunk %d: %w", index, err)
				}
				chunkOffset := offset
				if value := descriptor.Annotations[artifact.AnnotationOffset]; value != "" {
					parsed, err := strconv.ParseInt(value, 10, 64)
					if err != nil || parsed < 0 {
						disk.Close()
						return Source{}, fmt.Errorf("disk chunk %d: invalid offset %q", index, value)
					}
					chunkOffset = parsed
				}
				if err := writeSparse(disk, data, chunkOffset); err != nil {
					disk.Close()
					return Source{}, fmt.Errorf("disk chunk %d: %w", index, err)
				}
				offset = chunkOffset + int64(len(data))
				uncompressedDisk = uint64(offset)
				chunkCount++
			default:
				disk.Close()
				return Source{}, fmt.Errorf("blob %d: unsupported disk media type %s", index, descriptor.MediaType)
			}
		}
		if value := manifest.Annotations[artifact.AnnotationDiskSize]; value != "" {
			declared, err := strconv.ParseInt(value, 10, 64)
			if err != nil || declared < 0 {
				disk.Close()
				return Source{}, fmt.Errorf("invalid disk size annotation %q", value)
			}
			if declared > offset {
				offset = declared
			}
		}
		if offset == 0 {
			disk.Close()
			return Source{}, errors.New("disk image has no disk chunks")
		}
		if err := disk.Truncate(offset); err != nil {
			disk.Close()
			return Source{}, err
		}
		uncompressedDisk = uint64(offset)
		if err := disk.Sync(); err != nil {
			disk.Close()
			return Source{}, err
		}
		if err := disk.Close(); err != nil {
			return Source{}, err
		}
	}

	manifestDigest := artifact.FromBytes(manifestData)
	source := Source{
		Name:             name,
		Reference:        manifest.Annotations["org.paca.reference"],
		Digest:           manifestDigest.String(),
		Directory:        directory,
		AssembledAt:      time.Now().UTC().Format(time.RFC3339),
		UncompressedDisk: uncompressedDisk,
		ChunkCount:       chunkCount,
		NVRAMBytes:       nvramBytes,
	}
	sourceData, err := json.MarshalIndent(source, "", "  ")
	if err != nil {
		return Source{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "source.json"), sourceData, 0o644); err != nil {
		return Source{}, err
	}
	if err := os.Rename(tmp, directory); err != nil {
		return Source{}, err
	}
	return source, nil
}

// writeMetadataBlobs extracts small metadata blobs next to the image payload:
// the agent marker and an optional default network policy.
func writeMetadataBlobs(ctx context.Context, manifest artifact.Manifest, store artifact.BlobStore, dir string) (hasPolicy bool, err error) {
	for index, descriptor := range manifest.Blobs {
		switch descriptor.MediaType {
		case artifact.MediaTypeAgent:
			data, err := readBlob(ctx, store, descriptor)
			if err != nil {
				return false, fmt.Errorf("agent marker %d: %w", index, err)
			}
			if err := os.WriteFile(filepath.Join(dir, "agent.json"), data, 0o644); err != nil {
				return false, err
			}
		case artifact.MediaTypePolicy:
			if hasPolicy {
				return false, fmt.Errorf("blob %d: duplicate policy blob", index)
			}
			data, err := readBlob(ctx, store, descriptor)
			if err != nil {
				return false, fmt.Errorf("policy blob %d: %w", index, err)
			}
			if err := os.WriteFile(filepath.Join(dir, "policy.yaml"), data, 0o644); err != nil {
				return false, err
			}
			hasPolicy = true
		}
	}
	return hasPolicy, nil
}

func readBlob(ctx context.Context, store artifact.BlobStore, descriptor artifact.Descriptor) ([]byte, error) {
	return artifact.ReadAll(ctx, store, descriptor.Digest, descriptor.Size)
}

func readDiskChunk(ctx context.Context, store artifact.BlobStore, descriptor artifact.Descriptor) ([]byte, error) {
	data, err := readBlob(ctx, store, descriptor)
	if err != nil {
		return nil, err
	}
	switch descriptor.MediaType {
	case artifact.MediaTypeDiskChunk, artifact.MediaTypeVHDXChunk:
		return data, nil
	case artifact.MediaTypeDiskChunkGzip, artifact.MediaTypeVHDXChunkGzip:
		raw, err := decompressChunk(data)
		if err != nil {
			return nil, fmt.Errorf("decompress gzip chunk: %w", err)
		}
		sizeText, ok := descriptor.Annotations[artifact.AnnotationUncompressedSize]
		if !ok {
			return nil, errors.New("compressed disk chunk has no uncompressed size annotation")
		}
		size, err := strconv.ParseInt(sizeText, 10, 64)
		if err != nil || size <= 0 {
			return nil, fmt.Errorf("invalid uncompressed size %q", sizeText)
		}
		if int64(len(raw)) != size {
			return nil, fmt.Errorf("chunk decompressed to %d bytes, expected %d", len(raw), size)
		}
		digestText, ok := descriptor.Annotations[artifact.AnnotationUncompressedDigest]
		if !ok {
			return nil, errors.New("compressed disk chunk has no uncompressed digest annotation")
		}
		expected, err := artifact.ParseDigest(digestText)
		if err != nil {
			return nil, err
		}
		actual := artifact.FromBytes(raw)
		if actual != expected {
			return nil, artifact.MismatchError{Expected: expected, Actual: actual}
		}
		return raw, nil
	default:
		return nil, fmt.Errorf("unsupported disk chunk media type %s", descriptor.MediaType)
	}
}

func extractLayer(data []byte, rootDir string) error {
	return extractLayerStream(bytes.NewReader(data), rootDir)
}

func extractLayerStream(source io.Reader, rootDir string) error {
	buffered := bufio.NewReader(source)
	magic, _ := buffered.Peek(2)
	var reader io.Reader = buffered
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(buffered)
		if err != nil {
			return err
		}
		defer gz.Close()
		reader = gz
	}

	tmp, err := os.CreateTemp("", "paca-layer-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	defer tmp.Close()
	if _, err := io.Copy(tmp, reader); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := applyWhiteouts(name, rootDir); err != nil {
		return err
	}
	return extractFiles(name, rootDir)
}

func applyWhiteouts(tarPath, rootDir string) error {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := tar.NewReader(file)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := secureName(header.Name)
		if err != nil {
			return err
		}
		dir, base := path.Split(name)
		if base == ".wh..wh..opq" {
			if err := removeDirContents(root, dir); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(base, ".wh.") {
			target := path.Join(dir, strings.TrimPrefix(base, ".wh."))
			if target == "." {
				continue
			}
			if err := root.RemoveAll(target); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
}

func removeDirContents(root *os.Root, dir string) error {
	if dir == "" {
		dir = "."
	}
	file, err := root.Open(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, readErr := file.ReadDir(-1)
	file.Close()
	if readErr != nil {
		return readErr
	}
	for _, entry := range entries {
		if err := root.RemoveAll(path.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func extractFiles(tarPath, rootDir string) error {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := tar.NewReader(file)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := secureName(header.Name)
		if err != nil {
			return err
		}
		dir, base := path.Split(name)
		if base == ".wh..wh..opq" || strings.HasPrefix(base, ".wh.") {
			continue
		}
		if name == "." {
			continue
		}
		mode := header.FileInfo().Mode().Perm()
		switch header.Typeflag {
		case tar.TypeDir:
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			if err := root.MkdirAll(name, mode); err != nil {
				return err
			}
			if err := root.Chmod(name, mode); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := root.MkdirAll(dir, 0o755); err != nil && dir != "" && dir != "." {
				return err
			}
			if info, err := root.Lstat(name); err == nil {
				if info.IsDir() {
					if err := root.RemoveAll(name); err != nil {
						return err
					}
				} else if err := root.Remove(name); err != nil {
					return err
				}
			}
			out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, reader); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			_ = root.Chmod(name, mode)
		case tar.TypeSymlink:
			link, err := rootSymlink(name, header.Linkname)
			if err != nil {
				return err
			}
			if err := root.MkdirAll(dir, 0o755); err != nil && dir != "" && dir != "." {
				return err
			}
			if info, err := root.Lstat(name); err == nil {
				if info.IsDir() {
					if err := root.RemoveAll(name); err != nil {
						return err
					}
				} else if err := root.Remove(name); err != nil {
					return err
				}
			}
			if err := root.Symlink(link, name); err != nil {
				return err
			}
			_ = root.Lchown(name, header.Uid, header.Gid)
			continue
		case tar.TypeLink:
			link, err := secureName(header.Linkname)
			if err != nil {
				return err
			}
			if err := root.MkdirAll(dir, 0o755); err != nil && dir != "" && dir != "." {
				return err
			}
			if err := root.Link(link, name); err != nil {
				return err
			}
			continue
		case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			// Device nodes come from the guest's devtmpfs, not the image.
			continue
		default:
			continue
		}
		if header.Typeflag == tar.TypeDir || header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			_ = root.Chown(name, header.Uid, header.Gid)
			_ = root.Chtimes(name, header.AccessTime, header.ModTime)
		}
	}
}

func replaceIfNotDir(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return nil
	}
	return root.Remove(name)
}

func secureName(name string) (string, error) {
	clean := path.Clean(strings.TrimPrefix(name, "./"))
	if clean == "." {
		return ".", nil
	}
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("tar entry %q escapes the rootfs", name)
	}
	return clean, nil
}

func rootSymlink(name, target string) (string, error) {
	if !strings.HasPrefix(target, "/") {
		resolved := path.Clean(path.Join(path.Dir(name), target))
		if resolved == ".." || strings.HasPrefix(resolved, "../") {
			return "", fmt.Errorf("symlink %q -> %q escapes the rootfs", name, target)
		}
		return target, nil
	}
	target = strings.TrimPrefix(path.Clean(target), "/")
	if target == "." {
		target = ""
	}
	relative, err := filepath.Rel(filepath.FromSlash(path.Dir(name)), filepath.FromSlash(target))
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relative), nil
}

func writeSparse(file *os.File, data []byte, offset int64) error {
	const block = 1 << 20
	for index := 0; index < len(data); {
		count := len(data) - index
		if count > block {
			count = block
		}
		if !allZero(data[index:index+count], count) {
			if _, err := file.WriteAt(data[index:index+count], offset+int64(index)); err != nil {
				return err
			}
		}
		index += count
	}
	return nil
}

func allZero(data []byte, count int) bool {
	for _, value := range data[:count] {
		if value != 0 {
			return false
		}
	}
	return true
}
