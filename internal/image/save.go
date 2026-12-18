package image

import (
	"archive/tar"
	"context"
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
	// Policy overrides policy.yaml when set. A non-nil empty slice suppresses
	// the local image's default policy; nil reads policy.yaml when present.
	Policy []byte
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
	var policy []byte
	if options.Policy != nil {
		policy = options.Policy
	} else {
		policy, err = os.ReadFile(filepath.Join(img.Dir, "policy.yaml"))
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if os.IsNotExist(err) {
			policy = nil
		}
	}
	if len(policy) > 0 {
		descriptor, err := putBytes(ctx, store, artifact.MediaTypePolicy, policy)
		if err != nil {
			return "", err
		}
		manifest.Blobs = append(manifest.Blobs, descriptor)
		manifest.Annotations[artifact.AnnotationPolicy] = descriptor.Digest.String()
	}
	if img.IsRootfs() {
		layers, err := img.RootfsLayers()
		if err != nil {
			return "", err
		}
		if len(layers) > 0 {
			for layerIndex, layerPath := range layers {
				reader, err := openRootfsTarStream(layerPath)
				if err != nil {
					return "", err
				}
				chunks, chunkErr := WriteRootfsChunks(ctx, store, reader, artifact.MediaTypeRootfsChunk, layerIndex, log)
				closeErr := reader.Close()
				if chunkErr != nil {
					return "", chunkErr
				}
				if closeErr != nil {
					return "", closeErr
				}
				manifest.Blobs = append(manifest.Blobs, chunks...)
			}
		} else {
			chunks, err := writeRootfsChunks(ctx, store, artifact.MediaTypeRootfsChunk, 0, log, func(writer io.Writer) error {
				return writeRootfsTar(img.RootfsPath(), writer)
			})
			if err != nil {
				return "", err
			}
			manifest.Blobs = append(manifest.Blobs, chunks...)
		}
		manifest.Annotations[artifact.AnnotationChunking] = RootfsChunkingAlgorithm
	} else {
		diskPath := img.DiskPath()
		info, err := os.Stat(diskPath)
		if err != nil {
			return "", err
		}
		manifest.Annotations[artifact.AnnotationDiskSize] = strconv.FormatInt(info.Size(), 10)
		chunkType := artifact.MediaTypeDiskChunk
		if img.Config.EffectiveDiskFormat() == "vhdx" {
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

func compressedDiskChunkType(mediaType artifact.MediaType) (artifact.MediaType, error) {
	switch mediaType {
	case artifact.MediaTypeDiskChunk:
		return artifact.MediaTypeDiskChunkGzip, nil
	case artifact.MediaTypeVHDXChunk:
		return artifact.MediaTypeVHDXChunkGzip, nil
	default:
		return "", fmt.Errorf("unsupported disk chunk media type %s", mediaType)
	}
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
		compressedType, err := compressedDiskChunkType(mediaType)
		if err != nil {
			return nil, err
		}
		rawDigest := artifact.FromBytes(data)
		annotations := map[string]string{
			artifact.AnnotationOffset: strconv.FormatInt(offset, 10),
		}
		blob := data
		blobDigest := rawDigest
		blobSize := int64(len(data))
		blobType := mediaType
		compressed, err := compressChunk(data)
		if err != nil {
			return nil, err
		}
		if len(compressed) < len(data) {
			blob = compressed
			blobDigest = artifact.FromBytes(compressed)
			blobSize = int64(len(compressed))
			blobType = compressedType
			annotations[artifact.AnnotationUncompressedSize] = strconv.Itoa(len(data))
			annotations[artifact.AnnotationUncompressedDigest] = rawDigest.String()
		}
		if _, err := store.Put(ctx, blobDigest, blobSize, bytesReader(blob)); err != nil {
			return nil, err
		}
		descriptors = append(descriptors, artifact.Descriptor{
			MediaType:   blobType,
			Digest:      blobDigest,
			Size:        blobSize,
			Annotations: annotations,
		})
		if blobType == compressedType {
			log(fmt.Sprintf("disk chunk at %d (%d bytes -> %d gzip bytes)", offset, length, len(compressed)))
		} else {
			log(fmt.Sprintf("disk chunk at %d (%d bytes)", offset, length))
		}
	}
	return descriptors, nil
}

// reproducibleMtime is used for every rootfs entry in a saved layer. Guest
// step output naturally carries the time it ran; normalizing it makes an
// unchanged input produce an unchanged artifact digest.
var reproducibleMtime = time.Unix(0, 0).UTC()

func writeRootfsTar(root string, output io.Writer) error {
	tw := tar.NewWriter(output)
	err := filepath.Walk(root, func(current string, info os.FileInfo, walkErr error) error {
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
		_ = tw.Close()
		return err
	}
	return tw.Close()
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
