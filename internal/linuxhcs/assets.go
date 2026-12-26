// Package linuxhcs prepares the kernel and initramfs used by Paca's Linux
// guests on Windows HCS. The host cannot extract Linux rootfs trees onto NTFS,
// so the product initramfs boots a direct Linux kernel, mounts a Plan9
// transport share, and extracts rootfs layers inside the guest.
package linuxhcs

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
)

const (
	// DefaultAlpineRepo is the Alpine v3.22 x86_64 main repository containing
	// linux-virt and its kernel modules.
	DefaultAlpineRepo = "https://dl-cdn.alpinelinux.org/alpine/v3.22/main/x86_64"
	KernelAssetName   = "vmlinuz"
	InitramfsName     = "paca-initramfs.cpio.gz"
	assetsManifest    = "paca-hcs-assets.json"
)

// Ordered kernel modules needed by the HCS Linux guest: AF_VSOCK on Hyper-V,
// 9p over fd transport, overlayfs, and SCSI/ext4 for a writable scratch disk.
var hcsModules = []string{
	"vsock",
	"hv_sock",
	"netfs",
	"9pnet",
	"9pnet_fd",
	"9p",
	"overlay",
	"scsi_transport_fc",
	"hv_storvsc",
	"sd_mod",
	"crc16",
	"crc32c_generic",
	"mbcache",
	"jbd2",
	"ext4",
	"tun",
}

// Unix KVM/VZ guests mount the rootfs over virtio-9p or virtio-fs and use a
// host-side scratch template, so their initramfs carries only the modules the
// microVM needs.
func unixBaseModules(arch string) []string {
	modules := []string{
		"vsock",
		"vmw_vsock_virtio_transport_common",
		"vmw_vsock_virtio_transport",
		"fuse",
		"virtiofs",
		"overlay",
		"crc16",
		"crc32c_generic",
		"libcrc32c",
		"mbcache",
		"jbd2",
		"ext4",
		"virtio_blk",
		"netfs",
		"9pnet",
		"9p",
		"9pnet_virtio",
	}
	switch arch {
	case "arm64":
		modules = append(modules, "virtio_mmio")
	case "amd64":
		modules = append(modules, "hv_sock", "9pnet_fd")
	}
	return modules
}

func unixNetModules(arch string) []string {
	return append(append([]string(nil), unixBaseModules(arch)...), "tun")
}

// mkfsPackages supplies the e2fsprogs userland used to format a fresh scratch
// disk inside the guest. The initramfs has no libc, so the musl loader and the
// shared libraries mke2fs links against are bundled too. Each package lists the
// guest paths that must be present in the initramfs.
func mkfsPackagesForArch(arch string) []struct {
	name  string
	paths []string
} {
	loader := "lib/ld-musl-x86_64.so.1"
	if arch == "arm64" {
		loader = "lib/ld-musl-aarch64.so.1"
	}
	return []struct {
		name  string
		paths []string
	}{
		{"e2fsprogs", []string{"sbin/mke2fs"}},
		{"e2fsprogs-libs", []string{"usr/lib/libext2fs.so.2", "usr/lib/libe2p.so.2", "usr/lib/libss.so.2"}},
		{"libblkid", []string{"usr/lib/libblkid.so.1"}},
		{"libeconf", []string{"usr/lib/libeconf.so.0"}},
		{"libuuid", []string{"usr/lib/libuuid.so.1"}},
		{"libcom_err", []string{"usr/lib/libcom_err.so.2"}},
		{"musl", []string{loader}},
	}
}

// Assets are the resolved kernel and initramfs paths.
type Assets struct {
	KernelPath    string
	InitramfsPath string
}

// InstallOptions control asset installation.
type InstallOptions struct {
	RepoURL string
	Force   bool
	Log     func(string)
	Client  *http.Client
}

// Manifest records how the installed assets were produced.
type Manifest struct {
	Repo            string   `json:"repo"`
	Package         string   `json:"package"`
	Version         string   `json:"version"`
	KernelVersion   string   `json:"kernelVersion"`
	KernelSHA256    string   `json:"kernelSha256"`
	InitramfsSHA256 string   `json:"initramfsSha256"`
	Modules         []string `json:"modules"`
	InstalledAt     string   `json:"installedAt,omitempty"`
}

// AssetDir returns the Linux assets directory under a Paca home.
func AssetDir(homeDir string) string {
	return filepath.Join(homeDir, "assets", "linux")
}

// Resolve finds the kernel and initramfs for a Linux HCS guest. Explicit flags
// and environment variables override the installed assets.
func Resolve(homeDir, kernelFlag, initramfsFlag string) (Assets, error) {
	kernel := firstValue(kernelFlag, os.Getenv("PACA_LINUX_KERNEL"), filepath.Join(AssetDir(homeDir), KernelAssetName))
	initramfs := firstValue(initramfsFlag, os.Getenv("PACA_LINUX_INITRAMFS"), filepath.Join(AssetDir(homeDir), InitramfsName))
	if err := requireAssetFile(kernel, "Linux kernel"); err != nil {
		return Assets{}, fmt.Errorf("%w; run `paca assets install-linux`", err)
	}
	if err := requireAssetFile(initramfs, "Linux HCS initramfs"); err != nil {
		return Assets{}, fmt.Errorf("%w; run `paca assets install-linux`", err)
	}
	kernelAbs, err := filepath.Abs(kernel)
	if err != nil {
		return Assets{}, err
	}
	initramfsAbs, err := filepath.Abs(initramfs)
	if err != nil {
		return Assets{}, err
	}
	return Assets{KernelPath: kernelAbs, InitramfsPath: initramfsAbs}, nil
}

func firstValue(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func requireAssetFile(path, label string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%s missing at %s: %w", label, path, err)
	}
	if info.IsDir() || info.Size() == 0 {
		return fmt.Errorf("%s %s is not a non-empty file", label, path)
	}
	return nil
}

// Install downloads Alpine's linux-virt kernel and modules and builds the
// product HCS initramfs with the embedded Linux agent and paca-init binaries.
func Install(ctx context.Context, homeDir string, options InstallOptions) (Assets, error) {
	log := options.Log
	if log == nil {
		log = func(string) {}
	}
	repo := options.RepoURL
	if repo == "" {
		repo = os.Getenv("PACA_ALPINE_HCS_REPO")
	}
	if repo == "" {
		repo = DefaultAlpineRepo
	}
	repo = strings.TrimRight(repo, "/")
	dir := AssetDir(homeDir)
	kernelPath := filepath.Join(dir, KernelAssetName)
	initramfsPath := filepath.Join(dir, InitramfsName)
	if !options.Force {
		if _, err := Resolve(homeDir, "", ""); err == nil {
			log("Linux HCS assets already installed under " + dir)
			return Resolve(homeDir, "", "")
		}
	}
	initBinary, err := agentbin.LinuxInitAMD64Binary()
	if err != nil {
		return Assets{}, fmt.Errorf("no embedded Linux paca-init: %w; build Paca with scripts/build-agents.sh", err)
	}
	agentBinary, err := agentbin.LinuxAMD64.Binary()
	if err != nil {
		return Assets{}, fmt.Errorf("no embedded Linux agent: %w; build Paca with scripts/build-agents.sh", err)
	}
	netBinary, err := agentbin.LinuxNetAMD64Binary()
	if err != nil {
		return Assets{}, fmt.Errorf("no embedded Linux paca-net: %w; build Paca with scripts/build-agents.sh", err)
	}
	client := options.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Minute}
	}

	log("fetching Alpine package index from " + repo)
	index, err := fetchPackageIndex(ctx, client, repo)
	if err != nil {
		return Assets{}, err
	}
	version, err := parsePackageVersion(index, "linux-virt")
	if err != nil {
		return Assets{}, err
	}
	packageURL := repo + "/linux-virt-" + version + ".apk"
	log("fetching " + packageURL)
	kernelData, kernelVersion, modules, err := fetchLinuxVirt(ctx, client, packageURL, hcsModules)
	if err != nil {
		return Assets{}, err
	}
	toolFiles, err := fetchMkfsFiles(ctx, client, repo, index, "amd64")
	if err != nil {
		return Assets{}, err
	}
	initramfsData, err := buildInitramfs(initBinary, agentBinary, netBinary, kernelVersion, modules, toolFiles)
	if err != nil {
		return Assets{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Assets{}, err
	}
	if err := writeFileAtomic(kernelPath, kernelData, 0o644); err != nil {
		return Assets{}, err
	}
	if err := writeFileAtomic(initramfsPath, initramfsData, 0o644); err != nil {
		return Assets{}, err
	}
	manifest := Manifest{
		Repo:            repo,
		Package:         "linux-virt",
		Version:         version,
		KernelVersion:   kernelVersion,
		KernelSHA256:    hexSum(kernelData),
		InitramfsSHA256: hexSum(initramfsData),
		Modules:         append([]string(nil), hcsModules...),
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
	}
	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Assets{}, err
	}
	if err := writeFileAtomic(filepath.Join(dir, assetsManifest), manifestData, 0o644); err != nil {
		return Assets{}, err
	}
	log(fmt.Sprintf("installed Linux kernel %s (%s) and product initramfs", kernelVersion, manifest.KernelSHA256[:12]))
	return Assets{KernelPath: kernelPath, InitramfsPath: initramfsPath}, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tmpName, path)
}

func hexSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fetchPackageIndex(ctx context.Context, client *http.Client, repo string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, repo+"/APKINDEX.tar.gz", nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch Alpine package index: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch Alpine package index: HTTP %d", response.StatusCode)
	}
	gz, err := gzip.NewReader(response.Body)
	if err != nil {
		return nil, fmt.Errorf("decode Alpine package index: %w", err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read Alpine package index: %w", err)
		}
		if path.Base(strings.TrimPrefix(header.Name, "./")) != "APKINDEX" {
			continue
		}
		return io.ReadAll(reader)
	}
	return nil, errors.New("alpine package index has no APKINDEX entry")
}

// fetchMkfsFiles downloads the packages whose files are needed by mke2fs and
// returns guest-path -> contents. Symlinks inside packages (for example
// libblkid.so.1 -> libblkid.so.1.1.0) are resolved to regular file contents so
// the initramfs writer does not need symlink support.
type apkFile struct {
	path string
	mode uint32
	data []byte
}

func fetchMkfsFiles(ctx context.Context, client *http.Client, repo string, index []byte, arch string) (map[string]apkFile, error) {
	result := map[string]apkFile{}
	for _, pkg := range mkfsPackagesForArch(arch) {
		version, err := parsePackageVersion(index, pkg.name)
		if err != nil {
			return nil, err
		}
		if err := fetchAPKFiles(ctx, client, repo+"/"+pkg.name+"-"+version+".apk", pkg.paths, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func fetchAPKFiles(ctx context.Context, client *http.Client, packageURL string, wanted []string, result map[string]apkFile) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, packageURL, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("download %s: %w", packageURL, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", packageURL, response.StatusCode)
	}
	gz, err := gzip.NewReader(response.Body)
	if err != nil {
		return fmt.Errorf("decode %s: %w", packageURL, err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	files := map[string]apkFile{}
	links := map[string]string{}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", packageURL, err)
		}
		name := strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(header.Name, "./")), "/")
		if name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeSymlink:
			links[name] = path.Clean(path.Join(path.Dir(name), header.Linkname))
		case tar.TypeReg:
			data, err := io.ReadAll(reader)
			if err != nil {
				return fmt.Errorf("read %s from %s: %w", name, packageURL, err)
			}
			files[name] = apkFile{path: name, mode: 0100000 | uint32(header.Mode&0o7777), data: data}
		}
	}
	for _, target := range wanted {
		clean := path.Clean(target)
		name := clean
		for hops := 0; hops < 8; hops++ {
			if next, ok := links[name]; ok {
				name = next
				continue
			}
			break
		}
		file, ok := files[name]
		if !ok {
			return fmt.Errorf("alpine package %s does not contain %s", path.Base(packageURL), target)
		}
		file.path = clean
		result[clean] = file
	}
	return nil
}

func parsePackageVersion(index []byte, packageName string) (string, error) {
	for _, paragraph := range strings.Split(strings.ReplaceAll(string(index), "\r\n", "\n"), "\n\n") {
		name, version := "", ""
		for _, line := range strings.Split(paragraph, "\n") {
			switch {
			case strings.HasPrefix(line, "P:"):
				name = strings.TrimPrefix(line, "P:")
			case strings.HasPrefix(line, "V:"):
				version = strings.TrimPrefix(line, "V:")
			}
		}
		if name == packageName && version != "" {
			return version, nil
		}
	}
	return "", fmt.Errorf("alpine package index has no %s package", packageName)
}

type moduleFile struct {
	guestPath string
	data      []byte
}

func fetchLinuxVirt(ctx context.Context, client *http.Client, packageURL string, needed []string) ([]byte, string, []moduleFile, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, packageURL, nil)
	if err != nil {
		return nil, "", nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, "", nil, fmt.Errorf("download %s: %w", packageURL, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, "", nil, fmt.Errorf("download %s: HTTP %d", packageURL, response.StatusCode)
	}
	gz, err := gzip.NewReader(response.Body)
	if err != nil {
		return nil, "", nil, fmt.Errorf("decode %s: %w", packageURL, err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	wanted := make(map[string]bool, len(needed))
	for _, name := range needed {
		wanted[name] = true
	}
	found := map[string]moduleFile{}
	var kernel []byte
	var kernelVersion string
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", nil, fmt.Errorf("read %s: %w", packageURL, err)
		}
		name := filepath.ToSlash(strings.TrimPrefix(header.Name, "./"))
		if name == "boot/vmlinuz-virt" {
			kernel, err = io.ReadAll(reader)
			if err != nil {
				return nil, "", nil, err
			}
			continue
		}
		if !strings.HasPrefix(name, "lib/modules/") || (!strings.HasSuffix(name, ".ko.gz") && !strings.HasSuffix(name, ".ko")) {
			continue
		}
		parts := strings.Split(name, "/")
		if len(parts) < 4 {
			continue
		}
		if kernelVersion == "" {
			kernelVersion = parts[2]
		}
		base := path.Base(name)
		moduleName := strings.TrimSuffix(strings.TrimSuffix(base, ".gz"), ".ko")
		if !wanted[moduleName] {
			continue
		}
		if _, seen := found[moduleName]; seen {
			continue
		}
		raw, err := io.ReadAll(reader)
		if err != nil {
			return nil, "", nil, err
		}
		if strings.HasSuffix(name, ".ko.gz") {
			moduleGz, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				return nil, "", nil, fmt.Errorf("decode module %s: %w", name, err)
			}
			raw, err = io.ReadAll(moduleGz)
			moduleGz.Close()
			if err != nil {
				return nil, "", nil, fmt.Errorf("decode module %s: %w", name, err)
			}
		}
		found[moduleName] = moduleFile{guestPath: "/" + strings.TrimSuffix(name, ".gz"), data: raw}
	}
	if len(kernel) == 0 {
		return nil, "", nil, errors.New("linux-virt package has no boot/vmlinuz-virt")
	}
	if kernelVersion == "" {
		return nil, "", nil, errors.New("linux-virt package has no kernel modules")
	}
	modules := make([]moduleFile, 0, len(needed))
	for _, name := range needed {
		module, ok := found[name]
		if !ok {
			return nil, "", nil, fmt.Errorf("linux-virt package is missing kernel module %s", name)
		}
		modules = append(modules, module)
	}
	return kernel, kernelVersion, modules, nil
}

type cpioEntry struct {
	name    string
	mode    uint32
	data    []byte
	dirMode bool
}

func buildInitramfs(initBinary, agentBinary, netBinary []byte, kernelVersion string, modules []moduleFile, tools map[string]apkFile) ([]byte, error) {
	return buildProductInitramfs(initBinary, agentBinary, netBinary, kernelVersion, modules, tools, true)
}

func buildProductInitramfs(initBinary, agentBinary, netBinary []byte, kernelVersion string, modules []moduleFile, tools map[string]apkFile, includeNet bool) ([]byte, error) {
	if len(initBinary) == 0 || len(agentBinary) == 0 || (includeNet && len(netBinary) == 0) {
		return nil, errors.New("initramfs needs paca-init, paca-agent and paca-net binaries")
	}
	entries := map[string]cpioEntry{}
	addDir := func(name string) {
		if name == "" || name == "." {
			return
		}
		entries[name] = cpioEntry{name: name, mode: 0040755, dirMode: true}
	}
	addFile := func(name string, mode uint32, data []byte) {
		entries[name] = cpioEntry{name: name, mode: mode, data: data}
	}
	for _, dir := range []string{"dev", "etc", "proc", "sys", "lib", "lib/modules", "lib/modules/" + kernelVersion} {
		addDir(dir)
	}
	addFile("init", 0100755, initBinary)
	addFile("paca-agent", 0100755, agentBinary)
	if includeNet {
		addFile("paca-net", 0100755, netBinary)
	}
	var moduleManifest strings.Builder
	for _, module := range modules {
		guestPath := path.Clean(module.guestPath)
		moduleManifest.WriteString(guestPath + "\n")
		for dir := path.Dir(guestPath); dir != "/" && dir != "."; dir = path.Dir(dir) {
			addDir(strings.TrimPrefix(dir, "/"))
		}
		addFile(strings.TrimPrefix(guestPath, "/"), 0100644, module.data)
	}
	addFile("etc/paca-modules", 0100644, []byte(moduleManifest.String()))
	for name, file := range tools {
		for dir := path.Dir(name); dir != "/" && dir != "."; dir = path.Dir(dir) {
			addDir(dir)
		}
		mode := file.mode
		if mode&0100000 == 0 {
			mode |= 0100000
		}
		addFile(name, mode, file.data)
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	ordered := make([]cpioEntry, 0, len(names))
	for _, name := range names {
		ordered = append(ordered, entries[name])
	}
	return encodeInitramfs(ordered)
}

func encodeInitramfs(entries []cpioEntry) ([]byte, error) {
	var buffer bytes.Buffer
	if err := writeCPIO(&buffer, entries); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	gz, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	gz.ModTime = time.Time{}
	gz.OS = 255
	if _, err := gz.Write(buffer.Bytes()); err != nil {
		gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeCPIO(w io.Writer, entries []cpioEntry) error {
	writeHeader := func(name string, mode, size uint32, ino uint32) error {
		fields := []uint32{
			ino, mode, 0, 0, 1, 0, size, 0, 0, 0, 0,
			uint32(len(name) + 1), 0,
		}
		var header strings.Builder
		header.WriteString("070701")
		for _, field := range fields {
			fmt.Fprintf(&header, "%08X", field)
		}
		if _, err := io.WriteString(w, header.String()); err != nil {
			return err
		}
		if _, err := io.WriteString(w, name); err != nil {
			return err
		}
		if _, err := w.Write([]byte{0}); err != nil {
			return err
		}
		padded := (110 + len(name) + 1 + 3) &^ 3
		if padding := padded - (110 + len(name) + 1); padding > 0 {
			if _, err := w.Write(make([]byte, padding)); err != nil {
				return err
			}
		}
		return nil
	}
	var ino uint32 = 1
	for _, entry := range entries {
		size := uint32(len(entry.data))
		if err := writeHeader(entry.name, entry.mode, size, ino); err != nil {
			return err
		}
		ino++
		if size > 0 {
			if _, err := w.Write(entry.data); err != nil {
				return err
			}
		}
		if padding := (4 - int(size%4)) % 4; padding > 0 {
			if _, err := w.Write(make([]byte, padding)); err != nil {
				return err
			}
		}
	}
	if err := writeHeader("TRAILER!!!", 0, 0, ino); err != nil {
		return err
	}
	return nil
}
