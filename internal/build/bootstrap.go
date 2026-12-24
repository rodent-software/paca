//go:build linux || darwin || windows

package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"rodent.software/paca/artifact"
	baseimages "rodent.software/paca/images"
	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

type scratchBase struct {
	Name        string
	Dir         string
	Digest      artifact.Digest
	Materialize func()
	Cleanup     func()
}

// lockBase returns the lockfile base field for a build. Scratch builds record
// their bootstrap inputs instead of an artifact digest.
func lockBase(plan pacafile.Plan, digest artifact.Digest) string {
	if plan.File.IsScratch() {
		return "scratch:" + digest.String()
	}
	return digest.String()
}

// scratchBootstrapBase constructs a Linux rootfs image from the bootstrap
// source and installs the embedded agent.
func scratchLinuxBase(ctx context.Context, plan pacafile.Plan, homeDir, suffix string, log io.Writer) (scratchBase, error) {
	if plan.File.Bootstrap == nil || plan.File.Bootstrap.Linux == nil {
		return scratchBase{}, fmt.Errorf("Pacafile has no bootstrap.linux")
	}
	source, err := resolveBootstrapSource(ctx, homeDir, plan.File.Bootstrap.Linux.Rootfs, "Linux rootfs", log)
	if err != nil {
		return scratchBase{}, err
	}
	name := ".paca-scratch-" + suffix
	dir := home.ImageDir(homeDir, name)
	img, err := image.Import(homeDir, image.ImportOptions{
		Name:      name,
		OS:        "linux",
		Arch:      plan.Platform.Arch,
		RootfsTar: source,
		Force:     true,
	})
	if err != nil {
		return scratchBase{}, fmt.Errorf("import Linux rootfs: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if runtime.GOOS != "windows" {
		agent, err := agentbin.Linux().Binary()
		if err != nil {
			cleanup()
			return scratchBase{}, fmt.Errorf("no embedded Linux agent for scratch bootstrap: %w", err)
		}
		if err := image.InstallLinuxAgent(img.Dir, agent, image.LinuxAgentPort); err != nil {
			cleanup()
			return scratchBase{}, fmt.Errorf("install Linux agent in scratch image: %w", err)
		}
	}
	return scratchBase{
		Name:    name,
		Dir:     img.Dir,
		Digest:  plan.ScratchDigest,
		Cleanup: cleanup,
	}, nil
}

// resolveBootstrapSource returns a local path to the verified installation
// media. Catalog aliases are resolved to their pinned URL and SHA-256. Remote
// sources are cached under <home>/cache/bootstrap/<sha256>/ and interrupted
// downloads resume from a partial file.
func resolveBootstrapSource(ctx context.Context, homeDir string, source pacafile.Source, label string, log io.Writer) (string, error) {
	if log == nil {
		log = io.Discard
	}
	logf := func(format string, args ...any) { fmt.Fprintf(log, "paca: "+format+"\n", args...) }
	if catalog := strings.TrimSpace(source.Catalog); catalog != "" {
		entry, ok := baseimages.Lookup(catalog)
		if !ok {
			return "", fmt.Errorf("%s: unknown catalog source %q", label, catalog)
		}
		source.URL = entry.URL
		source.SHA256 = entry.SHA256
	}
	expected, err := pacafile.ParseSourceDigest(source.SHA256)
	if err != nil {
		return "", fmt.Errorf("%s checksum: %w", label, err)
	}
	parsed, err := url.Parse(strings.TrimSpace(source.URL))
	if err != nil {
		return "", fmt.Errorf("%s URL: %w", label, err)
	}
	if parsed.Scheme == "file" {
		path, err := fileURLPath(parsed)
		if err != nil {
			return "", err
		}
		logf("verifying %s (%s)", label, filepath.Base(path))
		if err := verifyFileDigest(path, expected); err != nil {
			return "", fmt.Errorf("%s: %w", label, err)
		}
		return path, nil
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", fmt.Errorf("%s URL must use https://, http:// or file://", label)
	}
	dir := filepath.Join(homeDir, "cache", "bootstrap", expected.Hex())
	if cached, ok := cachedBootstrapFile(dir); ok {
		return cached, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	partial := filepath.Join(dir, ".download.part")
	var offset int64
	if info, err := os.Stat(partial); err == nil && info.Mode().IsRegular() {
		offset = info.Size()
	}
	hasher := sha256.New()
	if offset > 0 {
		logf("resuming %s from %s", label, formatByteCount(offset))
		existing, err := os.Open(partial)
		if err != nil {
			return "", err
		}
		_, hashErr := io.Copy(hasher, existing)
		existing.Close()
		if hashErr != nil {
			return "", hashErr
		}
	}
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return "", err
	}
	defer file.Close()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "paca/"+pacaVersion())
	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	start := time.Now()
	logf("fetching %s from %s", label, source.URL)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", label, err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusPartialContent:
		if offset == 0 {
			return "", fmt.Errorf("download %s: server returned partial content without a range request", label)
		}
	case http.StatusOK:
		// The server ignored Range; start over.
		offset = 0
		hasher.Reset()
		if err := file.Truncate(0); err != nil {
			return "", err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
	case http.StatusRequestedRangeNotSatisfiable:
		// The partial file may already be complete. Verify it; otherwise restart.
		if err := verifyFileDigest(partial, expected); err == nil {
			target, err := cacheTargetPath(dir, response.Request.URL)
			if err != nil {
				return "", err
			}
			if err := os.Rename(partial, target); err != nil {
				return "", err
			}
			return target, nil
		}
		offset = 0
		hasher.Reset()
		if err := file.Truncate(0); err != nil {
			return "", err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		request2, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
		if err != nil {
			return "", err
		}
		request2.Header.Set("User-Agent", "paca/"+pacaVersion())
		response2, err := http.DefaultClient.Do(request2)
		if err != nil {
			return "", fmt.Errorf("download %s: %w", label, err)
		}
		response.Body.Close()
		response = response2
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return "", fmt.Errorf("download %s: %s returned HTTP %d", label, source.URL, response.StatusCode)
		}
	default:
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return "", fmt.Errorf("download %s: %s returned HTTP %d", label, source.URL, response.StatusCode)
		}
	}
	if offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return "", err
		}
	}
	total := response.ContentLength
	if total >= 0 {
		total += offset
	}
	progress := &downloadProgress{
		label: label, written: offset, total: total, start: start, last: start, logf: logf,
	}
	written, copyErr := io.Copy(io.MultiWriter(file, hasher, progress), response.Body)
	_ = written
	if copyErr != nil {
		return "", fmt.Errorf("download %s: %w", label, copyErr)
	}
	progress.report(true)
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if artifact.Digest("sha256:"+actual) != expected {
		_ = os.Remove(partial)
		return "", fmt.Errorf("%s checksum mismatch: got sha256:%s, want %s", label, actual, expected)
	}
	target, err := cacheTargetPath(dir, response.Request.URL)
	if err != nil {
		return "", err
	}
	if cached, ok := cachedBootstrapFile(dir); ok {
		_ = os.Remove(partial)
		return cached, nil
	}
	if err := os.Rename(partial, target); err != nil {
		return "", err
	}
	logf("fetched %s (%s in %s)", label, formatByteCount(offset+written), time.Since(start).Round(time.Second))
	return target, nil
}

func cacheTargetPath(dir string, finalURL *url.URL) (string, error) {
	base := "source"
	if finalURL != nil {
		if candidate := filepath.Base(finalURL.Path); candidate != "" && candidate != "." && candidate != "/" {
			base = candidate
		}
	}
	return filepath.Join(dir, base), nil
}

type downloadProgress struct {
	label   string
	written int64
	total   int64
	start   time.Time
	last    time.Time
	logf    func(string, ...any)
}

func (p *downloadProgress) Write(data []byte) (int, error) {
	p.written += int64(len(data))
	if time.Since(p.last) >= 4*time.Second {
		p.report(false)
	}
	return len(data), nil
}

func (p *downloadProgress) report(done bool) {
	p.last = time.Now()
	elapsed := time.Since(p.start)
	if elapsed <= 0 {
		elapsed = time.Second
	}
	rate := float64(p.written) / elapsed.Seconds()
	if p.total > 0 {
		percent := float64(p.written) * 100 / float64(p.total)
		remaining := ""
		if !done && rate > 0 && p.total > p.written {
			eta := time.Duration(float64(p.total-p.written) / rate * float64(time.Second))
			remaining = ", ETA " + eta.Round(time.Second).String()
		}
		p.logf("fetching %s: %s / %s (%.0f%%, %s/s%s)", p.label, formatByteCount(p.written), formatByteCount(p.total), percent, formatByteCount(int64(rate)), remaining)
		return
	}
	p.logf("fetching %s: %s (%s/s)", p.label, formatByteCount(p.written), formatByteCount(int64(rate)))
}

func formatByteCount(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

func cachedBootstrapFile(dir string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, true
		}
	}
	return "", false
}

func fileURLPath(parsed *url.URL) (string, error) {
	path := parsed.Path
	if parsed.Host != "" && parsed.Host != "localhost" {
		if runtime.GOOS == "windows" {
			path = "//" + parsed.Host + path
		} else {
			return "", fmt.Errorf("file URL host %q is not supported", parsed.Host)
		}
	}
	if runtime.GOOS == "windows" {
		path = strings.TrimPrefix(path, "/")
		path = filepath.FromSlash(path)
	}
	if path == "" {
		return "", fmt.Errorf("file URL has no path")
	}
	return path, nil
}

func verifyFileDigest(path string, expected artifact.Digest) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return err
	}
	actual := artifact.Digest("sha256:" + hex.EncodeToString(hasher.Sum(nil)))
	if actual != expected {
		return fmt.Errorf("%s checksum mismatch: got %s, want %s", path, actual, expected)
	}
	return nil
}

func pacaVersion() string {
	return "dev"
}
