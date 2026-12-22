// Package linuxassets installs and resolves the kernel and initramfs assets
// used by Paca's Linux guests. Release builds publish one archive per
// architecture; `paca assets install-linux` installs it explicitly and runtime
// paths fetch it lazily when a Linux guest is about to start.
package linuxassets

import (
	"archive/tar"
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
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	DefaultBaseURL = "https://rodent.software/paca"
	DefaultChannel = "stable"

	ManifestName      = "paca-linux-assets.json"
	legacyHCSManifest = "paca-hcs-assets.json"
	KernelVmlinuz     = "vmlinuz"
	KernelImage       = "Image"
	Initramfs         = "initramfs.cpio.gz"
	InitramfsNet      = "initramfs-net.cpio.gz"
	InitramfsHCS      = "paca-initramfs.cpio.gz"
	Scratch           = "scratch.ext4"
	ScratchSparse     = "scratch.ext4.sparse"
	EnvOffline        = "PACA_LINUX_ASSETS"
	EnvBaseURL        = "PACA_LINUX_ASSETS_BASE_URL"
	EnvVersion        = "PACA_LINUX_ASSETS_VERSION"
	maxArchiveSize    = 1 << 30
	maxSumsSize       = 4 << 20
	maxSparseSize     = 64 << 20
	archivePrefix     = "assets/linux/"
)

var (
	hostVersion string
	hostRelease bool
)

// SetHostVersion records the version and whether it was stamped by a release
// build. A source build has commit-like versions for which no release archive
// exists.
func SetHostVersion(version string, release bool) {
	hostVersion = normalizeVersion(version)
	hostRelease = release && hostVersion != ""
}

// HostVersion returns the version stamped on the host binary.
func HostVersion() string { return hostVersion }

// HostRelease reports whether the host version names a published release.
func HostRelease() bool { return hostRelease }

// AssetDir returns the Linux assets directory under a Paca home.
func AssetDir(homeDir string) string { return filepath.Join(homeDir, "assets", "linux") }

// BundleName returns the release archive name for one architecture.
func BundleName(arch string) string {
	return "paca-linux-assets-" + arch + ".tar.gz"
}

// Manifest records the installed assets and where they came from.
type Manifest struct {
	Version      string   `json:"version,omitempty"`
	Channel      string   `json:"channel,omitempty"`
	Arch         string   `json:"arch"`
	Asset        string   `json:"asset,omitempty"`
	BundleSHA256 string   `json:"bundleSha256,omitempty"`
	Files        []string `json:"files,omitempty"`
	InstalledAt  string   `json:"installedAt,omitempty"`
	Source       string   `json:"source,omitempty"`
}

// Options control an explicit or lazy asset installation.
type Options struct {
	Version string
	Channel string
	Arch    string
	BaseURL string
	Force   bool
	Log     func(string)
	Client  *http.Client
	GoOS    string
}

// InstallResult describes an Install call.
type InstallResult struct {
	Dir      string
	Changed  bool
	Manifest Manifest
}

// EnsureOptions control lazy asset provisioning before a Linux guest boots.
type EnsureOptions struct {
	Version string
	Channel string
	Arch    string
	BaseURL string
	Log     func(string)
	Client  *http.Client
	Offline bool
	GoOS    string
}

// Ensure makes sure usable Linux guest assets exist for a runtime path. Manual
// installs from source scripts remain accepted. Release builds auto-fetch a
// missing or stale archive unless PACA_LINUX_ASSETS=offline.
func Ensure(ctx context.Context, homeDir string, options EnsureOptions) error {
	version := normalizeVersion(firstNonEmpty(options.Version, os.Getenv(EnvVersion)))
	release := version != ""
	if version == "" && hostRelease {
		version = hostVersion
		release = true
	}
	arch := firstNonEmpty(options.Arch, runtime.GOARCH)
	if err := validateArch(arch); err != nil {
		return err
	}
	goos := goos(options.GoOS)
	dir := AssetDir(homeDir)
	present := runtimePresent(dir, goos, arch)
	manifest, manifestErr := loadManifest(dir)
	if manifestErr != nil {
		return manifestErr
	}
	stale := false
	if present {
		if manifest == nil {
			stale = legacyHCSManifestPresent(dir) && release
		} else if manifest.Arch != arch {
			stale = true
		} else if manifest.Version != "" && version != "" && manifest.Version != version {
			stale = true
		}
		if !stale {
			return nil
		}
	} else if !release {
		return fmt.Errorf("Linux guest assets are missing under %s; source builds can run scripts/build-linux-guest.sh and scripts/install-linux-assets.sh, or install a release archive with `paca assets install-linux --version <tag>`", dir)
	}
	if options.Offline || offlineEnv() {
		if present {
			return fmt.Errorf("installed Linux guest assets under %s do not match paca %s; auto-fetch is disabled by %s=offline, so run `paca assets install-linux --force`", dir, version, EnvOffline)
		}
		return fmt.Errorf("Linux guest assets are missing under %s and auto-fetch is disabled by %s=offline; run `paca assets install-linux`", dir, EnvOffline)
	}
	log := options.Log
	if log == nil {
		log = func(string) {}
	}
	if version != "" {
		log(fmt.Sprintf("fetching Linux guest assets %s for %s/%s", version, goos, arch))
	} else {
		log(fmt.Sprintf("fetching Linux guest assets for %s/%s", goos, arch))
	}
	channel := options.Channel
	if version == "" && channel == "" {
		channel = DefaultChannel
	}
	_, err := Install(ctx, homeDir, Options{
		Version: version,
		Channel: channel,
		Arch:    arch,
		BaseURL: options.BaseURL,
		Force:   present,
		Log:     log,
		Client:  options.Client,
		GoOS:    options.GoOS,
	})
	if err != nil {
		return fmt.Errorf("fetch Linux guest assets: %w; run `paca assets install-linux --force` to install them manually", err)
	}
	return nil
}

// Install downloads a release archive, verifies it against the release
// SHA256SUMS, and installs its files under <home>/assets/linux.
func Install(ctx context.Context, homeDir string, options Options) (InstallResult, error) {
	version := normalizeVersion(firstNonEmpty(options.Version, os.Getenv(EnvVersion)))
	if version != "" {
		if err := validateVersion(version); err != nil {
			return InstallResult{}, err
		}
	}
	channel := options.Channel
	if channel == "" {
		channel = DefaultChannel
	}
	if version == "" {
		if err := validateChannel(channel); err != nil {
			return InstallResult{}, err
		}
	}
	arch := firstNonEmpty(options.Arch, runtime.GOARCH)
	if err := validateArch(arch); err != nil {
		return InstallResult{}, err
	}
	goos := goos(options.GoOS)
	baseURL := strings.TrimRight(firstNonEmpty(options.BaseURL, os.Getenv(EnvBaseURL), DefaultBaseURL), "/")
	dir := AssetDir(homeDir)
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return InstallResult{}, err
	}
	log := options.Log
	if log == nil {
		log = func(string) {}
	}
	if !options.Force && requiredPresent(dir, goos, arch) {
		manifest, _ := loadManifest(dir)
		result := InstallResult{Dir: dir, Changed: false}
		if manifest != nil {
			result.Manifest = *manifest
		} else {
			result.Manifest = Manifest{Arch: arch}
		}
		return result, nil
	}
	releaseLock, err := acquireLock(parent)
	if err != nil {
		return InstallResult{}, err
	}
	defer releaseLock()
	if !options.Force && requiredPresent(dir, goos, arch) {
		manifest, _ := loadManifest(dir)
		result := InstallResult{Dir: dir, Changed: false}
		if manifest != nil {
			result.Manifest = *manifest
		} else {
			result.Manifest = Manifest{Arch: arch}
		}
		return result, nil
	}
	client := options.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Minute}
	}
	assetName := BundleName(arch)
	releaseBase := baseURL
	if version != "" {
		releaseBase += "/releases/v" + version + "/artifacts"
	} else {
		releaseBase += "/channels/" + channel
	}
	sumsURL := releaseBase + "/SHA256SUMS"
	archiveURL := releaseBase + "/" + assetName
	log("downloading " + archiveURL)
	expected, err := fetchExpectedSHA256(ctx, client, sumsURL, assetName)
	if err != nil {
		return InstallResult{}, err
	}
	stageDir, err := os.MkdirTemp(parent, ".linux-assets-*")
	if err != nil {
		return InstallResult{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stageDir)
		}
	}()
	archivePath := filepath.Join(stageDir, assetName)
	actual, err := downloadFile(ctx, client, archiveURL, archivePath, maxArchiveSize)
	if err != nil {
		return InstallResult{}, err
	}
	if !strings.EqualFold(actual, expected) {
		return InstallResult{}, fmt.Errorf("%s checksum mismatch: expected %s, got %s", assetName, expected, actual)
	}
	filesStage := filepath.Join(stageDir, "files")
	if err := os.MkdirAll(filesStage, 0o755); err != nil {
		return InstallResult{}, err
	}
	if err := extractArchive(archivePath, filesStage, goos); err != nil {
		return InstallResult{}, fmt.Errorf("extract %s: %w", assetName, err)
	}
	if !requiredPresent(filesStage, goos, arch) {
		return InstallResult{}, fmt.Errorf("%s is missing one or more required files under %s", assetName, archivePrefix)
	}
	files, err := listFiles(filesStage)
	if err != nil {
		return InstallResult{}, err
	}
	manifest := Manifest{
		Version:      version,
		Arch:         arch,
		Asset:        assetName,
		BundleSHA256: actual,
		Files:        files,
		InstalledAt:  time.Now().UTC().Format(time.RFC3339),
		Source:       archiveURL,
	}
	if version == "" {
		manifest.Channel = channel
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return InstallResult{}, err
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := os.WriteFile(filepath.Join(filesStage, ManifestName), manifestBytes, 0o644); err != nil {
		return InstallResult{}, err
	}
	_ = os.Remove(archivePath)
	if err := os.RemoveAll(dir); err != nil {
		return InstallResult{}, err
	}
	if err := os.Rename(filesStage, dir); err != nil {
		return InstallResult{}, err
	}
	ok = true
	_ = os.RemoveAll(stageDir)
	log("installed Linux guest assets in " + dir)
	return InstallResult{Dir: dir, Changed: true, Manifest: manifest}, nil
}

// RequiredFiles returns the file names a runtime platform needs before it can
// boot a Linux guest. Unix arm64 accepts either the uncompressed Image or the
// compressed vmlinuz kernel.
func RequiredFiles(goosName, arch string) []string {
	if goosName == "windows" {
		return []string{KernelVmlinuz, InitramfsHCS}
	}
	kernel := KernelVmlinuz
	if arch == "arm64" {
		kernel = KernelImage
	}
	return []string{kernel, Initramfs, InitramfsNet, Scratch}
}

// runtimePresent checks the files a boot needs. The scratch template is
// optional for memory-mode runs, so a source install without it can still boot;
// --rootfs disk reports the missing template and points at --force.
func runtimePresent(dir, goosName, arch string) bool {
	if goosName == "windows" {
		return requiredPresent(dir, goosName, arch)
	}
	kernelOK := nonEmptyFile(filepath.Join(dir, KernelVmlinuz))
	if arch == "arm64" {
		kernelOK = nonEmptyFile(filepath.Join(dir, KernelImage)) || kernelOK
	}
	if !kernelOK {
		return false
	}
	// initramfs and initramfs-net are both produced by the source scripts.
	// Windows uses its own single HCS initramfs instead.
	for _, name := range []string{Initramfs, InitramfsNet} {
		if !nonEmptyFile(filepath.Join(dir, name)) {
			return false
		}
	}
	return true
}

func requiredPresent(dir, goosName, arch string) bool {
	if goosName == "windows" {
		for _, name := range RequiredFiles(goosName, arch) {
			if !nonEmptyFile(filepath.Join(dir, name)) {
				return false
			}
		}
		return true
	}
	kernelOK := nonEmptyFile(filepath.Join(dir, KernelVmlinuz))
	if arch == "arm64" {
		kernelOK = nonEmptyFile(filepath.Join(dir, KernelImage)) || kernelOK
	}
	if !kernelOK {
		return false
	}
	for _, name := range []string{Initramfs, InitramfsNet, Scratch} {
		if !nonEmptyFile(filepath.Join(dir, name)) {
			return false
		}
	}
	return true
}

func nonEmptyFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func loadManifest(dir string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("read %s: %w", ManifestName, err)
	}
	return &manifest, nil
}

func legacyHCSManifestPresent(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, legacyHCSManifest))
	return err == nil && !info.IsDir()
}

func fetchExpectedSHA256(ctx context.Context, client *http.Client, url, assetName string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", url, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch %s: HTTP %d", url, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSumsSize+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", url, err)
	}
	if len(data) > maxSumsSize {
		return "", fmt.Errorf("%s is too large", url)
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name == assetName {
			if len(fields[0]) != 64 {
				return "", fmt.Errorf("%s has an invalid checksum for %s", url, assetName)
			}
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s does not name %s", url, assetName)
}

func downloadFile(ctx context.Context, client *http.Client, url, path string, limit int64) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", url, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch %s: HTTP %d", url, response.StatusCode)
	}
	file, err := os.Create(path)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	limited := io.LimitReader(response.Body, limit+1)
	written, copyErr := io.Copy(io.MultiWriter(file, hash), limited)
	closeErr := file.Close()
	if copyErr != nil {
		return "", fmt.Errorf("download %s: %w", url, copyErr)
	}
	if closeErr != nil {
		return "", closeErr
	}
	if written > limit {
		return "", fmt.Errorf("%s is larger than %d bytes", url, limit)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func extractArchive(archivePath, dest, goosName string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		original := header.Name
		name := path.Clean(strings.TrimPrefix(original, "./"))
		if name == "assets" || name == "assets/linux" {
			if header.Typeflag != tar.TypeDir {
				return fmt.Errorf("unexpected entry %s in Linux asset archive", original)
			}
			continue
		}
		if !strings.HasPrefix(name, archivePrefix) || path.Dir(name) != "assets/linux" {
			return fmt.Errorf("unexpected entry %s in Linux asset archive", original)
		}
		base := path.Base(name)
		if base == "." || base == ".." || base == "" {
			return fmt.Errorf("unexpected entry %s in Linux asset archive", original)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA && header.Typeflag != tar.TypeGNUSparse {
			return fmt.Errorf("entry %s in Linux asset archive is not a regular file", original)
		}
		if goosName == "windows" && (base == Scratch || base == ScratchSparse) {
			continue
		}
		if header.Size < 0 || header.Size > maxArchiveSize {
			return fmt.Errorf("entry %s in Linux asset archive is too large", original)
		}
		targetName := base
		if base == ScratchSparse {
			targetName = Scratch
		}
		target := filepath.Join(dest, targetName)
		if base == ScratchSparse {
			if header.Size > maxSparseSize {
				return fmt.Errorf("entry %s in Linux asset archive is too large", original)
			}
			data, err := io.ReadAll(reader)
			if err != nil {
				return err
			}
			if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := DecodeSparseFile(data, target); err != nil {
				return err
			}
			continue
		}
		if err := extractSparseFile(reader, target, header.Size); err != nil {
			return err
		}
	}
	return nil
}

// extractSparseFile writes zero blocks by seeking instead of allocating them.
// Older release archives carry scratch.ext4 as a GNUSparse tar entry; writing
// its holes back as holes keeps the 8 GiB template cheap on the host.
func extractSparseFile(r io.Reader, target string, size int64) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	buf := make([]byte, 64*1024)
	var offset int64
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			if !bytesEqualZero(buf[:n]) {
				if _, err := tmp.WriteAt(buf[:n], offset); err != nil {
					tmp.Close()
					return err
				}
			}
			offset += int64(n)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			tmp.Close()
			return readErr
		}
	}
	if offset != size {
		tmp.Close()
		return fmt.Errorf("%s: read %d bytes, tar header says %d", target, offset, size)
	}
	if err := tmp.Truncate(size); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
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
	return os.Rename(tmpName, target)
}

func bytesEqualZero(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}

func listFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names, nil
}

func acquireLock(dir string) (func(), error) {
	lockDir := filepath.Join(dir, ".linux-assets.lock")
	deadline := time.Now().Add(2 * time.Minute)
	for {
		err := os.Mkdir(lockDir, 0o700)
		if err == nil {
			return func() { _ = os.RemoveAll(lockDir) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, statErr := os.Stat(lockDir); statErr == nil && time.Since(info.ModTime()) > 10*time.Minute {
			_ = os.RemoveAll(lockDir)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for asset install lock %s", lockDir)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func normalizeVersion(value string) string {
	return strings.TrimPrefix(strings.TrimSpace(value), "v")
}

func validateVersion(version string) error {
	if version == "" {
		return errors.New("Linux guest asset version is empty")
	}
	for _, r := range version {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return fmt.Errorf("invalid Linux guest asset version %q", version)
		}
	}
	return nil
}

func validateChannel(channel string) error {
	if channel == "" {
		return errors.New("Linux guest asset channel is empty")
	}
	for _, r := range channel {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return fmt.Errorf("invalid Linux guest asset channel %q", channel)
		}
	}
	return nil
}

func validateArch(arch string) error {
	switch arch {
	case "amd64", "arm64":
		return nil
	default:
		return fmt.Errorf("unsupported Linux guest asset architecture %q", arch)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func offlineEnv() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(EnvOffline)))
	switch value {
	case "offline", "never", "0", "false", "no":
		return true
	default:
		return false
	}
}

func goos(value string) string {
	if value != "" {
		return value
	}
	return runtime.GOOS
}
