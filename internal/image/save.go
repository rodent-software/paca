package image

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"rodent.software/paca/artifact"
)

const diskChunkSize = 64 << 20

// SaveOptions control artifact metadata written by Save.
type SaveOptions struct {
	Log         func(string)
	Annotations map[string]string
	// Config overrides config.json when set. Snapshots use it to remove
	// run-specific fields such as the MAC address.
	Config *Config
	// Agent overrides agent.json when set. Builders clear volatile install
	// timestamps so unchanged builds keep a stable artifact digest.
	Agent *AgentMarker
	// Reference overrides the reference recorded in the manifest. Remote
	// stores rewrite a reference to its in-repository image key, while the
	// manifest should keep the user-facing reference.
	Reference *artifact.Reference
}

// Save writes a local image as a Paca artifact into store.
func Save(ctx context.Context, img Image, ref artifact.Reference, store artifact.Store, log func(string)) (artifact.Digest, error) {
	return SaveWithOptions(ctx, img, ref, store, SaveOptions{Log: log})
}

// SaveWithOptions writes a local image with additional manifest annotations.
func SaveWithOptions(ctx context.Context, img Image, ref artifact.Reference, store artifact.Store, options SaveOptions) (artifact.Digest, error) {
	log := options.Log
	if log == nil {
		log = func(string) {}
	}
	config := img.Config
	var configData []byte
	var err error
	if options.Config != nil {
		config = *options.Config
		configData, err = json.MarshalIndent(config, "", "  ")
	} else {
		configData, err = os.ReadFile(filepath.Join(img.Dir, "config.json"))
	}
	if err != nil {
		return "", err
	}
	configDescriptor, err := putBytes(ctx, store, artifact.MediaTypeConfig, configData)
	if err != nil {
		return "", err
	}
	manifestRef := ref
	if options.Reference != nil {
		manifestRef = *options.Reference
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        configDescriptor,
		Annotations: map[string]string{
			"org.paca.reference":   manifestRef.String(),
			"org.paca.guest.os":    config.OS,
			"org.paca.guest.arch":  config.Arch,
			"org.paca.disk-format": config.DiskFormat,
		},
	}
	if config.Boot != "" {
		manifest.Annotations["org.paca.boot"] = config.Boot
	}
	for key, value := range options.Annotations {
		manifest.Annotations[key] = value
	}
	var agent []byte
	if options.Agent != nil {
		agent, err = json.MarshalIndent(options.Agent, "", "  ")
	} else {
		agent, err = os.ReadFile(filepath.Join(img.Dir, "agent.json"))
	}
	if err == nil {
		descriptor, err := putBytes(ctx, store, artifact.MediaTypeAgent, agent)
		if err != nil {
			return "", err
		}
		manifest.Blobs = append(manifest.Blobs, descriptor)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if img.IsRootfs() {
		layers, err := img.RootfsLayers()
		if err != nil {
			return "", err
		}
		if len(layers) > 0 {
			for _, layerPath := range layers {
				info, err := os.Stat(layerPath)
				if err != nil {
					return "", err
				}
				layer, err := putFile(ctx, store, artifact.MediaTypeRootfsLayer, layerPath, info.Size())
				if err != nil {
					return "", err
				}
				manifest.Blobs = append(manifest.Blobs, layer)
				log(fmt.Sprintf("rootfs layer %s (%d bytes)", layer.Digest, layer.Size))
			}
		} else {
			layerPath, size, err := archiveRootfs(img.RootfsPath())
			if err != nil {
				return "", err
			}
			defer os.Remove(layerPath)
			layer, err := putFile(ctx, store, artifact.MediaTypeRootfsLayer, layerPath, size)
			if err != nil {
				return "", err
			}
			manifest.Blobs = append(manifest.Blobs, layer)
			log(fmt.Sprintf("rootfs layer %s (%d bytes)", layer.Digest, layer.Size))
		}
	} else {
		diskPath := img.DiskPath()
		info, err := os.Stat(diskPath)
		if err != nil {
			return "", err
		}
		manifest.Annotations[artifact.AnnotationDiskSize] = strconv.FormatInt(info.Size(), 10)
		chunkType := artifact.MediaTypeDiskChunk
		if img.Config.DiskFormat == "vhdx" || img.Config.OS == "windows" {
			chunkType = artifact.MediaTypeVHDXChunk
		}
		chunks, err := putDiskChunks(ctx, store, diskPath, info.Size(), chunkType, log)
		if err != nil {
			return "", err
		}
		manifest.Blobs = append(manifest.Blobs, chunks...)
		if nvram, err := os.ReadFile(filepath.Join(img.Dir, "nvram.bin")); err == nil {
			descriptor, err := putBytes(ctx, store, artifact.MediaTypeNVRAM, nvram)
			if err != nil {
				return "", err
			}
			manifest.Blobs = append(manifest.Blobs, descriptor)
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	digest, err := store.PutManifest(ctx, ref, manifest)
	if err != nil {
		return "", err
	}
	log(fmt.Sprintf("manifest %s", digest))
	return digest, nil
}

func putBytes(ctx context.Context, store artifact.Store, mediaType artifact.MediaType, data []byte) (artifact.Descriptor, error) {
	digest := artifact.FromBytes(data)
	if _, err := store.Put(ctx, digest, int64(len(data)), bytesReader(data)); err != nil {
		return artifact.Descriptor{}, err
	}
	return artifact.Descriptor{MediaType: mediaType, Digest: digest, Size: int64(len(data))}, nil
}

func putFile(ctx context.Context, store artifact.Store, mediaType artifact.MediaType, path string, size int64) (artifact.Descriptor, error) {
	file, err := os.Open(path)
	if err != nil {
		return artifact.Descriptor{}, err
	}
	defer file.Close()
	digest, err := digestFile(file)
	if err != nil {
		return artifact.Descriptor{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return artifact.Descriptor{}, err
	}
	if _, err := store.Put(ctx, digest, size, file); err != nil {
		return artifact.Descriptor{}, err
	}
	return artifact.Descriptor{MediaType: mediaType, Digest: digest, Size: size}, nil
}

func putDiskChunks(ctx context.Context, store artifact.Store, path string, size int64, mediaType artifact.MediaType, log func(string)) ([]artifact.Descriptor, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var descriptors []artifact.Descriptor
	buffer := make([]byte, diskChunkSize)
	for offset := int64(0); offset < size; offset += diskChunkSize {
		length := int64(diskChunkSize)
		if remaining := size - offset; remaining < length {
			length = remaining
		}
		data := buffer[:length]
		if _, err := file.ReadAt(data, offset); err != nil && err != io.EOF {
			return nil, err
		}
		if allZero(data, len(data)) {
			continue
		}
		digest := artifact.FromBytes(data)
		if _, err := store.Put(ctx, digest, int64(len(data)), bytesReader(data)); err != nil {
			return nil, err
		}
		descriptors = append(descriptors, artifact.Descriptor{
			MediaType: mediaType,
			Digest:    digest,
			Size:      int64(len(data)),
			Annotations: map[string]string{
				artifact.AnnotationOffset: strconv.FormatInt(offset, 10),
			},
		})
		log(fmt.Sprintf("disk chunk at %d (%d bytes)", offset, length))
	}
	return descriptors, nil
}

// reproducibleMtime is used for every rootfs entry in a saved layer. Guest
// step output naturally carries the time it ran; normalizing it makes an
// unchanged input produce an unchanged artifact digest.
var reproducibleMtime = time.Unix(0, 0).UTC()

func archiveRootfs(root string) (string, int64, error) {
	tmp, err := os.CreateTemp("", "paca-rootfs-*.tar.gz")
	if err != nil {
		return "", 0, err
	}
	path := tmp.Name()
	gz := gzip.NewWriter(tmp)
	gz.Header.ModTime = time.Time{}
	gz.Header.OS = 255
	tw := tar.NewWriter(gz)
	err = filepath.Walk(root, func(current string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(current)
			if err != nil {
				return err
			}
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relative)
		if info.IsDir() {
			header.Name += "/"
		}
		header.ModTime = reproducibleMtime
		header.AccessTime = time.Time{}
		header.ChangeTime = time.Time{}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.Open(current)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, file)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if err != nil {
		tw.Close()
		gz.Close()
		tmp.Close()
		os.Remove(path)
		return "", 0, err
	}
	if err := tw.Close(); err != nil {
		gz.Close()
		tmp.Close()
		os.Remove(path)
		return "", 0, err
	}
	if err := gz.Close(); err != nil {
		tmp.Close()
		os.Remove(path)
		return "", 0, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(path)
		return "", 0, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(path)
		return "", 0, err
	}
	stat, err := os.Stat(path)
	if err != nil {
		os.Remove(path)
		return "", 0, err
	}
	return path, stat.Size(), nil
}

func digestFile(file *os.File) (artifact.Digest, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return artifact.Digest("sha256:" + hex.EncodeToString(hash.Sum(nil))), nil
}

func bytesReader(data []byte) io.Reader {
	return &sliceReader{data: data}
}

type sliceReader struct {
	data []byte
}

func (r *sliceReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}
