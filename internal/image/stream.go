package image

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/artifact"
)

// RootfsLayersDirectory holds rootfs layers that were not extracted on the
// host. It is the local Linux rootfs representation on Windows, where NTFS
// cannot preserve symlinks and POSIX modes for an unprivileged user.
const RootfsLayersDirectory = "rootfs-layers"

// RootfsLayers returns the local rootfs layer files in apply order. An image
// materialized as an extracted rootfs tree has no layer files and returns nil.
func (i Image) RootfsLayers() ([]string, error) {
	dir := filepath.Join(i.Dir, RootfsLayersDirectory)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	layers := make([]string, 0, len(names))
	for _, name := range names {
		layers = append(layers, filepath.Join(dir, name))
	}
	return layers, nil
}

// MaterializeStreamed turns a manifest into a local image without extracting
// Linux rootfs layers. Each logical rootfs layer is reassembled from its
// monolithic or chunked blobs under rootfs-layers/ and is applied inside the
// guest at boot.
func MaterializeStreamed(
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
	rootfs := config.OS == "linux" && (config.Boot == "rootfs" || config.DiskFormat == "rootfs" ||
		(config.Boot == "" && config.DiskFormat == ""))
	if !rootfs {
		return Materialize(ctx, manifest, name, directory, force, store, log)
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
	for index, descriptor := range manifest.Blobs {
		if descriptor.MediaType != artifact.MediaTypeAgent {
			continue
		}
		data, err := readBlob(ctx, store, descriptor)
		if err != nil {
			return Source{}, fmt.Errorf("agent marker %d: %w", index, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "agent.json"), data, 0o644); err != nil {
			return Source{}, err
		}
	}
	layerDir := filepath.Join(tmp, RootfsLayersDirectory)
	if err := os.MkdirAll(layerDir, 0o755); err != nil {
		return Source{}, err
	}
	layers, others, err := CollectRootfsLayers(manifest, artifact.MediaTypeRootfsLayer, artifact.MediaTypeRootfsChunk)
	if err != nil {
		return Source{}, err
	}
	for _, descriptor := range others {
		if descriptor.MediaType == artifact.MediaTypeAgent {
			continue
		}
		return Source{}, fmt.Errorf("unsupported rootfs media type %s", descriptor.MediaType)
	}
	layerCount := 0
	for index, layer := range layers {
		reader, err := layer.Open(ctx, store)
		if err != nil {
			return Source{}, fmt.Errorf("rootfs layer %d: %w", index, err)
		}
		layerPath := filepath.Join(layerDir, fmt.Sprintf("%04d.tar.gz", layerCount))
		out, err := os.OpenFile(layerPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			reader.Close()
			return Source{}, err
		}
		written, copyErr := io.Copy(out, reader)
		reader.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return Source{}, fmt.Errorf("rootfs layer %d: %w", index, copyErr)
		}
		if closeErr != nil {
			return Source{}, closeErr
		}
		if expected := layer.CompressedSize(); expected >= 0 && written != expected {
			return Source{}, fmt.Errorf("rootfs layer %d: read %d bytes, expected %d", index, written, expected)
		}
		layerCount++
		log(fmt.Sprintf("rootfs layer %d streamed (%d bytes)", layerCount, written))
	}
	if layerCount == 0 {
		return Source{}, errors.New("rootfs image has no rootfs layers")
	}
	manifestDigest := artifact.FromBytes(manifestData)
	source := Source{
		Name:        name,
		Reference:   manifest.Annotations["org.paca.reference"],
		Digest:      manifestDigest.String(),
		Directory:   directory,
		AssembledAt: time.Now().UTC().Format(time.RFC3339),
		ChunkCount:  layerCount,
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

// NormalizeRootfsArchive rewrites a rootfs tar (gzip or plain) as a
// reproducible gzip layer: same content, modes, ownership and links, with
// normalized names and mtimes. It validates entry names without extracting
// anything on the host.
func NormalizeRootfsArchive(source io.Reader, destination io.Writer) error {
	reader := bufio.NewReader(source)
	magic, _ := reader.Peek(2)
	var stream io.Reader = reader
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			return err
		}
		defer gz.Close()
		stream = gz
	}
	tarReader := tar.NewReader(stream)
	gz := gzip.NewWriter(destination)
	gz.Header.ModTime = time.Time{}
	gz.Header.OS = 255
	tarWriter := tar.NewWriter(gz)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			tarWriter.Close()
			gz.Close()
			return err
		}
		name, err := secureName(header.Name)
		if err != nil {
			tarWriter.Close()
			gz.Close()
			return err
		}
		if name == "." {
			continue
		}
		out := *header
		out.Name = name
		if header.Typeflag == tar.TypeDir && !strings.HasSuffix(out.Name, "/") {
			out.Name += "/"
		}
		out.ModTime = reproducibleMtime
		out.AccessTime = time.Time{}
		out.ChangeTime = time.Time{}
		out.PAXRecords = nil
		if err := tarWriter.WriteHeader(&out); err != nil {
			tarWriter.Close()
			gz.Close()
			return err
		}
		if header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			if _, err := io.Copy(tarWriter, tarReader); err != nil {
				tarWriter.Close()
				gz.Close()
				return err
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		gz.Close()
		return err
	}
	return gz.Close()
}

func normalizeRootfsTarFile(sourcePath, destinationPath string) error {
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	out, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err := NormalizeRootfsArchive(source, out); err != nil {
		out.Close()
		os.Remove(destinationPath)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
