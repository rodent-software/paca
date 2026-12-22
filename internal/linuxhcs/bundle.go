package linuxhcs

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/linuxassets"
)

const (
	defaultAlpineMirror = "https://dl-cdn.alpinelinux.org/alpine"
	defaultAlpineImage  = "alpine:3.22"
)

// BundleOptions control building one release asset archive.
type BundleOptions struct {
	Arch        string
	OutDir      string
	ScratchPath string
	RepoURL     string
	Log         func(string)
	Client      *http.Client
}

// BuildBundle downloads the Alpine linux-virt kernel and modules for arch,
// builds the HCS and Unix initramfs images with the embedded guest binaries,
// and writes paca-linux-assets-<arch>.tar.gz into OutDir with entries under
// assets/linux/.
func BuildBundle(ctx context.Context, options BundleOptions) (string, error) {
	arch := options.Arch
	switch arch {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("unsupported Linux guest arch %q", arch)
	}
	if options.OutDir == "" {
		return "", errors.New("bundle output directory is required")
	}
	if options.ScratchPath == "" {
		return "", errors.New("scratch template path is required")
	}
	repo := options.RepoURL
	if repo == "" {
		var err error
		repo, err = alpineRepoForArch(arch)
		if err != nil {
			return "", err
		}
	}
	repo = strings.TrimRight(repo, "/")
	client := options.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Minute}
	}
	log := options.Log
	if log == nil {
		log = func(string) {}
	}
	agentBinary, err := agentPlatform(arch).Binary()
	if err != nil {
		return "", fmt.Errorf("no embedded Linux/%s agent: %w; build Paca with scripts/build-agents.sh", arch, err)
	}
	initBinary, err := agentbin.LinuxInitBinary(arch)
	if err != nil {
		return "", fmt.Errorf("no embedded Linux/%s paca-init: %w; build Paca with scripts/build-agents.sh", arch, err)
	}
	netBinary, err := agentbin.LinuxNetBinary(arch)
	if err != nil {
		return "", fmt.Errorf("no embedded Linux/%s paca-net: %w; build Paca with scripts/build-agents.sh", arch, err)
	}
	log("fetching Alpine package index from " + repo)
	index, err := fetchPackageIndex(ctx, client, repo)
	if err != nil {
		return "", err
	}
	pkgVersion, err := parsePackageVersion(index, "linux-virt")
	if err != nil {
		return "", err
	}
	needed := unionModules(arch)
	packageURL := repo + "/linux-virt-" + pkgVersion + ".apk"
	log("fetching " + packageURL)
	kernelData, kernelVersion, modules, err := fetchLinuxVirt(ctx, client, packageURL, needed)
	if err != nil {
		return "", err
	}
	byName, err := modulesByName(modules)
	if err != nil {
		return "", err
	}
	files := map[string][]byte{
		linuxassets.KernelVmlinuz: kernelData,
	}
	baseModules, err := selectModules(byName, unixBaseModules(arch))
	if err != nil {
		return "", err
	}
	baseInitramfs, err := buildProductInitramfs(initBinary, agentBinary, netBinary, kernelVersion, baseModules, nil, false)
	if err != nil {
		return "", err
	}
	netModules, err := selectModules(byName, unixNetModules(arch))
	if err != nil {
		return "", err
	}
	netInitramfs, err := buildProductInitramfs(initBinary, agentBinary, netBinary, kernelVersion, netModules, nil, true)
	if err != nil {
		return "", err
	}
	files[linuxassets.Initramfs] = baseInitramfs
	files[linuxassets.InitramfsNet] = netInitramfs
	if arch == "arm64" {
		image, err := extractArm64Image(kernelData)
		if err != nil {
			return "", err
		}
		files[linuxassets.KernelImage] = image
	} else {
		tools, err := fetchMkfsFiles(ctx, client, repo, index)
		if err != nil {
			return "", err
		}
		hcsMods, err := selectModules(byName, hcsModules)
		if err != nil {
			return "", err
		}
		hcsInitramfs, err := buildProductInitramfs(initBinary, agentBinary, netBinary, kernelVersion, hcsMods, tools, true)
		if err != nil {
			return "", err
		}
		files[linuxassets.InitramfsHCS] = hcsInitramfs
	}
	scratchData, err := linuxassets.EncodeSparseFile(options.ScratchPath)
	if err != nil {
		return "", fmt.Errorf("encode scratch template: %w", err)
	}
	files[linuxassets.ScratchSparse] = scratchData

	if err := os.MkdirAll(options.OutDir, 0o755); err != nil {
		return "", err
	}
	outPath := filepath.Join(options.OutDir, linuxassets.BundleName(arch))
	if err := writeBundleArchive(outPath, files); err != nil {
		return "", err
	}
	log(fmt.Sprintf("built %s (%s, kernel %s)", outPath, arch, kernelVersion))
	return outPath, nil
}

func agentPlatform(arch string) agentbin.Platform {
	if arch == "arm64" {
		return agentbin.LinuxARM64
	}
	return agentbin.LinuxAMD64
}

func alpineRepoForArch(arch string) (string, error) {
	mirror := strings.TrimRight(firstValue(os.Getenv("PACA_ALPINE_MIRROR"), defaultAlpineMirror), "/")
	image := firstValue(os.Getenv("PACA_ALPINE_IMAGE"), defaultAlpineImage)
	branch := image
	if index := strings.LastIndex(image, ":"); index >= 0 {
		branch = image[index+1:]
	}
	if branch == "" {
		branch = "3.22"
	}
	if !strings.HasPrefix(branch, "v") {
		branch = "v" + branch
	}
	var alpineArch string
	switch arch {
	case "amd64":
		alpineArch = "x86_64"
	case "arm64":
		alpineArch = "aarch64"
	default:
		return "", fmt.Errorf("unsupported Linux guest arch %q", arch)
	}
	return mirror + "/" + branch + "/main/" + alpineArch, nil
}

func unionModules(arch string) []string {
	var names []string
	if arch == "amd64" {
		names = append(names, hcsModules...)
	}
	names = append(names, unixNetModules(arch)...)
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func modulesByName(modules []moduleFile) (map[string]moduleFile, error) {
	out := make(map[string]moduleFile, len(modules))
	for _, module := range modules {
		base := path.Base(module.guestPath)
		name := strings.TrimSuffix(strings.TrimSuffix(base, ".gz"), ".ko")
		if name == "" {
			return nil, fmt.Errorf("kernel module %s has no name", module.guestPath)
		}
		out[name] = module
	}
	return out, nil
}

func selectModules(byName map[string]moduleFile, names []string) ([]moduleFile, error) {
	out := make([]moduleFile, 0, len(names))
	for _, name := range names {
		module, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("linux-virt package is missing kernel module %s", name)
		}
		out = append(out, module)
	}
	return out, nil
}

// extractArm64Image finds the gzip payload inside Alpine's EFI zboot arm64
// vmlinuz and returns the uncompressed Image that VZ and arm64 KVM boot.
func extractArm64Image(vmlinuz []byte) ([]byte, error) {
	offset := bytes.Index(vmlinuz, []byte{0x1f, 0x8b})
	if offset < 0 {
		return nil, errors.New("arm64 vmlinuz has no gzip payload")
	}
	reader, err := gzip.NewReader(bytes.NewReader(vmlinuz[offset:]))
	if err != nil {
		return nil, fmt.Errorf("decode arm64 Image: %w", err)
	}
	reader.Multistream(false)
	image, err := io.ReadAll(reader)
	closeErr := reader.Close()
	if err != nil {
		return nil, fmt.Errorf("decode arm64 Image: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("decode arm64 Image: %w", closeErr)
	}
	if len(image) == 0 {
		return nil, errors.New("decoded arm64 Image is empty")
	}
	return image, nil
}

func writeBundleArchive(outPath string, files map[string][]byte) error {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var out bytes.Buffer
	gz, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return err
	}
	gz.Header.ModTime = time.Time{}
	gz.Header.OS = 255
	tw := tar.NewWriter(gz)
	writeEntry := func(name string, mode int64, typeflag byte, data []byte) error {
		header := &tar.Header{
			Name:     name,
			Mode:     mode,
			Size:     int64(len(data)),
			Typeflag: typeflag,
			ModTime:  time.Unix(0, 0),
			Format:   tar.FormatUSTAR,
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if len(data) == 0 {
			return nil
		}
		_, err := tw.Write(data)
		return err
	}
	if err := writeEntry("assets/", 0o755, tar.TypeDir, nil); err != nil {
		return err
	}
	if err := writeEntry("assets/linux/", 0o755, tar.TypeDir, nil); err != nil {
		return err
	}
	for _, name := range names {
		if err := writeEntry("assets/linux/"+name, 0o644, tar.TypeReg, files[name]); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return writeBundleFileAtomic(outPath, out.Bytes(), 0o644)
}

func writeBundleFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".paca-bundle-*.tmp")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tempName, path)
}
