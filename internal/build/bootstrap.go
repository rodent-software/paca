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
// media. Remote sources are cached under <home>/cache/bootstrap/<sha256>/.
func resolveBootstrapSource(ctx context.Context, homeDir string, source pacafile.Source, label string, log io.Writer) (string, error) {
	if log == nil {
		log = io.Discard
	}
	logf := func(format string, args ...any) { fmt.Fprintf(log, "paca: "+format+"\n", args...) }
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
	logf("fetching %s from %s", label, source.URL)
	start := time.Now()
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		tmp.Close()
		return "", err
	}
	request.Header.Set("User-Agent", "paca/"+pacaVersion())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		tmp.Close()
		return "", fmt.Errorf("download %s: %w", label, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		tmp.Close()
		return "", fmt.Errorf("download %s: %s returned HTTP %d", label, source.URL, response.StatusCode)
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), response.Body)
	closeErr := tmp.Close()
	if copyErr != nil {
		return "", fmt.Errorf("download %s: %w", label, copyErr)
	}
	if closeErr != nil {
		return "", closeErr
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if artifact.Digest("sha256:"+actual) != expected {
		return "", fmt.Errorf("%s checksum mismatch: got sha256:%s, want %s", label, actual, expected)
	}
	base := filepath.Base(response.Request.URL.Path)
	if base == "" || base == "." || base == "/" {
		base = "source"
	}
	target := filepath.Join(dir, base)
	if cached, ok := cachedBootstrapFile(dir); ok {
		return cached, nil
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", err
	}
	logf("fetched %s (%d bytes in %s)", label, written, time.Since(start).Round(time.Second))
	return target, nil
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
