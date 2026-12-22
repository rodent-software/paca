//go:build !windows

package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const maxLinuxAssetsArchive = 1 << 30

func installLinuxAssets(dir string, opts assetsOptions) error {
	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" {
		return fmt.Errorf("Linux guest assets are available for amd64 and arm64, not %s", arch)
	}
	assetDir := filepath.Join(dir, "assets", "linux")
	if !opts.Force && linuxAssetsInstalled(assetDir, arch) {
		fmt.Fprintf(os.Stderr, "paca: Linux guest assets already installed under %s (use --force to replace them)\n", assetDir)
		return printInstalledLinuxAssets(assetDir, arch)
	}
	baseURL := opts.BaseURL
	if opts.Version != "" {
		baseURL += "/releases/" + opts.Version + "/artifacts"
	} else {
		baseURL += "/channels/" + opts.Channel
	}
	client := &http.Client{Timeout: 15 * time.Minute}
	if err := installLinuxAssetsFromRelease(context.Background(), client, baseURL, arch, dir, opts.Force, func(message string) {
		fmt.Fprintln(os.Stderr, "paca:", message)
	}); err != nil {
		return err
	}
	return printInstalledLinuxAssets(assetDir, arch)
}

func printInstalledLinuxAssets(assetDir, arch string) error {
	kernel := filepath.Join(assetDir, "vmlinuz")
	if arch == "arm64" {
		if _, err := os.Stat(filepath.Join(assetDir, "Image")); err == nil {
			kernel = filepath.Join(assetDir, "Image")
		}
	}
	fmt.Printf("installed Linux guest assets\nkernel     %s\ninitramfs  %s\nnetwork    %s\nscratch    %s\n",
		kernel,
		filepath.Join(assetDir, "initramfs.cpio.gz"),
		filepath.Join(assetDir, "initramfs-net.cpio.gz"),
		filepath.Join(assetDir, "scratch.ext4"))
	return nil
}

func linuxAssetsInstalled(assetDir, arch string) bool {
	kernelNames := []string{"vmlinuz"}
	if arch == "arm64" {
		kernelNames = []string{"Image", "vmlinuz"}
	}
	hasKernel := false
	for _, name := range kernelNames {
		if nonEmptyFile(filepath.Join(assetDir, name)) {
			hasKernel = true
			break
		}
	}
	return hasKernel &&
		nonEmptyFile(filepath.Join(assetDir, "initramfs.cpio.gz")) &&
		nonEmptyFile(filepath.Join(assetDir, "initramfs-net.cpio.gz")) &&
		nonEmptyFile(filepath.Join(assetDir, "scratch.ext4"))
}

func nonEmptyFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func linuxAssetsArchiveName(arch string) string {
	return "paca-linux-assets-" + arch + ".tar.gz"
}

func installLinuxAssetsFromRelease(ctx context.Context, client *http.Client, baseURL, arch, home string, force bool, log func(string)) error {
	if log == nil {
		log = func(string) {}
	}
	assetDir := filepath.Join(home, "assets", "linux")
	if !force && linuxAssetsInstalled(assetDir, arch) {
		log("Linux guest assets already installed under " + assetDir)
		return nil
	}
	name := linuxAssetsArchiveName(arch)
	archiveURL := strings.TrimRight(baseURL, "/") + "/" + name
	sumsURL := strings.TrimRight(baseURL, "/") + "/SHA256SUMS"
	log("downloading " + archiveURL)
	archive, err := fetchAsset(ctx, client, archiveURL, maxLinuxAssetsArchive)
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	sums, err := fetchAsset(ctx, client, sumsURL, 4<<20)
	if err != nil {
		return fmt.Errorf("download SHA256SUMS: %w", err)
	}
	want, err := checksumFor(sums, name)
	if err != nil {
		return err
	}
	got := sha256.Sum256(archive)
	if hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("%s checksum mismatch: expected %s, got %s", name, want, hex.EncodeToString(got[:]))
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(home, ".linux-assets-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := extractLinuxAssetsArchive(archive, stage); err != nil {
		return fmt.Errorf("extract %s: %w", name, err)
	}
	stagedDir := filepath.Join(stage, "assets", "linux")
	if !linuxAssetsInstalled(stagedDir, arch) {
		return fmt.Errorf("%s is missing one or more required files under assets/linux", name)
	}
	if err := os.MkdirAll(filepath.Dir(assetDir), 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(assetDir); err != nil {
		return err
	}
	if err := os.Rename(stagedDir, assetDir); err != nil {
		return err
	}
	log("installed Linux guest assets in " + assetDir)
	return nil
}

func fetchAsset(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file is larger than %d bytes", limit)
	}
	return data, nil
}

func checksumFor(sums []byte, name string) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(sums))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		listed := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if listed == name {
			sum := strings.ToLower(fields[0])
			if len(sum) != 64 {
				return "", fmt.Errorf("SHA256SUMS has an invalid checksum for %s", name)
			}
			return sum, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("SHA256SUMS does not name %s", name)
}

func extractLinuxAssetsArchive(data []byte, dest string) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "./"))
		if name == "assets" || name == "assets/linux" {
			if header.Typeflag != tar.TypeDir {
				return fmt.Errorf("unexpected entry %s in Linux asset archive", header.Name)
			}
			continue
		}
		if !strings.HasPrefix(name, "assets/linux/") || path.Dir(name) != "assets/linux" {
			return fmt.Errorf("unexpected entry %s in Linux asset archive", header.Name)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA && header.Typeflag != tar.TypeGNUSparse {
			return fmt.Errorf("entry %s in Linux asset archive is not a regular file", header.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := extractSparseFile(tr, target, header.Size); err != nil {
			return err
		}
	}
	return nil
}

// extractSparseFile writes zero blocks by seeking instead of allocating them.
// scratch.ext4 is an 8 GiB sparse template, and extracting it byte-for-byte
// would materialize the holes on a runner host.
func extractSparseFile(r io.Reader, target string, size int64) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	buf := make([]byte, 64*1024)
	zero := make([]byte, len(buf))
	var offset int64
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			if bytes.Equal(buf[:n], zero[:n]) {
				offset += int64(n)
			} else {
				if _, err := tmp.WriteAt(buf[:n], offset); err != nil {
					tmp.Close()
					return err
				}
				offset += int64(n)
			}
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
