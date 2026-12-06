package image

import (
	"archive/tar"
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
	"runtime"
	"strings"
	"time"

	"rodent.software/paca/internal/oci"
	"rodent.software/paca/internal/protocol"
)

// LinuxAgentPort is the vsock port the Linux initramfs starts the agent on.
const LinuxAgentPort = 1024

// OCIConfig is the subset of the OCI image config Paca needs to start a Linux
// container. The raw JSON is kept as oci-config.json in the image directory.
type OCIConfig struct {
	OS           string     `json:"os"`
	Architecture string     `json:"architecture"`
	Config       OCIProcess `json:"config"`
}

// OCIProcess is the image's default process settings.
type OCIProcess struct {
	Env        []string `json:"Env,omitempty"`
	Entrypoint []string `json:"Entrypoint,omitempty"`
	Cmd        []string `json:"Cmd,omitempty"`
	User       string   `json:"User,omitempty"`
	WorkingDir string   `json:"WorkingDir,omitempty"`
}

// UnpackRootfs materializes a Linux OCI image as a directory tree. It applies
// layer whiteouts and stores the OCI config alongside the rootfs so `paca run`
// can honor the image's command, environment and user.
func UnpackRootfs(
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
	if resolved.Manifest.Config == nil {
		return Source{}, errors.New("image manifest has no config descriptor")
	}
	layers := resolved.Manifest.Layers
	if len(layers) == 0 {
		return Source{}, errors.New("image has no layers")
	}
	for _, layer := range layers {
		if !strings.Contains(layer.MediaType, "tar") {
			return Source{}, fmt.Errorf("unsupported layer media type %s; want a tar layer", layer.MediaType)
		}
	}

	configBytes, err := fetch(ctx, blobs, *resolved.Manifest.Config)
	if err != nil {
		return Source{}, err
	}
	var config OCIConfig
	if err := json.Unmarshal(configBytes, &config); err != nil {
		return Source{}, fmt.Errorf("invalid OCI image config: %w", err)
	}
	if config.OS == "" {
		config.OS = "linux"
	}
	if config.OS != "linux" {
		return Source{}, fmt.Errorf("image is %s/%s, want linux/%s", config.OS, config.Architecture, runtime.GOARCH)
	}
	if config.Architecture == "" {
		config.Architecture = runtime.GOARCH
	}
	if config.Architecture != runtime.GOARCH {
		return Source{}, fmt.Errorf("image is linux/%s, host is linux/%s", config.Architecture, runtime.GOARCH)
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

	rootfs := filepath.Join(tmp, "rootfs")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		return Source{}, err
	}
	var declared int64
	for index, layer := range layers {
		declared += layer.Size
		data, err := fetch(ctx, blobs, layer)
		if err != nil {
			return Source{}, fmt.Errorf("layer %d: %w", index, err)
		}
		if err := extractLayer(data, rootfs); err != nil {
			return Source{}, fmt.Errorf("layer %d: %w", index, err)
		}
		log(fmt.Sprintf("layer %d/%d extracted (%d bytes compressed)", index+1, len(layers), layer.Size))
	}

	configFile := Config{
		Version:    1,
		OS:         "linux",
		Arch:       config.Architecture,
		CPUCount:   2,
		MemorySize: 512 << 20,
		MACAddress: "02:00:00:00:00:01",
		DiskFormat: "rootfs",
	}
	configData, err := json.MarshalIndent(configFile, "", "  ")
	if err != nil {
		return Source{}, err
	}
	for file, data := range map[string][]byte{
		"config.json":     configData,
		"oci-config.json": configBytes,
		"manifest.json":   resolved.ManifestBytes,
	} {
		if err := os.WriteFile(filepath.Join(tmp, file), data, 0o644); err != nil {
			return Source{}, err
		}
	}
	source := Source{
		Name:             name,
		Reference:        resolved.Reference.String(),
		Digest:           resolved.Digest.String(),
		Directory:        directory,
		AssembledAt:      time.Now().UTC().Format(time.RFC3339),
		UncompressedDisk: uint64(declared),
		ChunkCount:       len(layers),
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

// InstallLinuxAgent writes the guest agent into a rootfs image and records the
// marker `paca image inspect` uses. The agent must be a Linux static binary.
func InstallLinuxAgent(directory string, agent []byte, port uint32) error {
	if len(agent) == 0 {
		return errors.New("agent binary is empty")
	}
	rootfs := filepath.Join(directory, "rootfs")
	if info, err := os.Stat(rootfs); err != nil || !info.IsDir() {
		return fmt.Errorf("%s has no rootfs: %w", directory, err)
	}
	if port == 0 {
		port = LinuxAgentPort
	}
	agentPath := filepath.Join(rootfs, "usr", "local", "bin", "paca-agent")
	if err := os.MkdirAll(filepath.Dir(agentPath), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(agentPath), ".paca-agent-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(agent); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, agentPath); err != nil {
		return err
	}
	marker := AgentMarker{
		ProtocolVersion: protocol.Version,
		Port:            port,
		User:            "root",
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
		AgentPath:       "/usr/local/bin/paca-agent",
		GuestOS:         "linux",
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "agent.json"), data, 0o644)
}

func extractLayer(data []byte, rootDir string) error {
	tmp, err := os.CreateTemp("", "paca-layer-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	defer tmp.Close()

	if err := decompressLayer(tmp, data); err != nil {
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

func decompressLayer(dst io.Writer, data []byte) error {
	switch {
	case len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b:
		reader, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		defer reader.Close()
		_, err = io.Copy(dst, reader)
		return err
	case len(data) >= 4 && bytes.Equal(data[:4], []byte{0x28, 0xb5, 0x2f, 0xfd}):
		return errors.New("zstd-compressed layers are not supported yet")
	default:
		_, err := dst.Write(data)
		return err
	}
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

// secureName turns a tar entry into a path relative to the root, rejecting
// absolute paths and parent traversal.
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

// rootSymlink keeps an absolute image symlink working for the guest while
// making it relative on the host, so os.Root cannot follow it outside the
// rootfs. An image's `/bin -> /usr/bin` becomes `bin -> usr/bin`; inside the
// guest both resolve to the same path.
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
