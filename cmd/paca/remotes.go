package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rodent.software/paca/artifact"
	"rodent.software/paca/artifact/gitlfs"
	"rodent.software/paca/internal/image"
)

const (
	remoteURLEnv    = "PACA_REMOTE"
	remotePrefixEnv = "PACA_PREFIX"
)

type remoteFile struct {
	Remotes map[string]string `json:"remotes"`
}

type remoteSpec struct {
	Prefix string
	URL    string
}

// remoteResolver builds the configured reference-prefix to Git LFS repository
// mapping. Configuration comes from --remote, then PACA_REMOTE, then
// <home>/remotes.json.
func remoteResolver(homeDir, remoteURL, prefix string) (gitlfs.Resolver, error) {
	specs, err := remoteSpecs(homeDir, remoteURL, prefix)
	if err != nil {
		return gitlfs.Resolver{}, err
	}
	if len(specs) == 0 {
		return gitlfs.Resolver{}, errors.New("no Git LFS remote configured; set --remote, PACA_REMOTE, or <home>/remotes.json")
	}
	resolver := gitlfs.Resolver{Prefixes: map[string]gitlfs.Repository{}}
	for _, spec := range specs {
		repository, err := newRemoteRepository(homeDir, spec)
		if err != nil {
			return gitlfs.Resolver{}, err
		}
		resolver.Prefixes[spec.Prefix] = repository
	}
	return resolver, nil
}

func remoteSpecs(homeDir, remoteURL, prefix string) ([]remoteSpec, error) {
	if remoteURL != "" {
		if prefix == "" {
			derived, err := gitlfs.RemotePrefix(remoteURL)
			if err != nil {
				return nil, err
			}
			prefix = derived
		}
		if err := validateRemotePrefix(prefix); err != nil {
			return nil, err
		}
		return []remoteSpec{{Prefix: prefix, URL: remoteURL}}, nil
	}
	if envURL := strings.TrimSpace(os.Getenv(remoteURLEnv)); envURL != "" {
		if prefix == "" {
			prefix = strings.TrimSpace(os.Getenv(remotePrefixEnv))
		}
		return remoteSpecs(homeDir, envURL, prefix)
	}
	if prefix != "" {
		return nil, errors.New("--prefix requires --remote or PACA_REMOTE")
	}
	path := filepath.Join(homeDir, "remotes.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var config remoteFile
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if len(config.Remotes) == 0 {
		return nil, fmt.Errorf("%s has no remotes", path)
	}
	specs := make([]remoteSpec, 0, len(config.Remotes))
	for prefix, remoteURL := range config.Remotes {
		if err := validateRemotePrefix(prefix); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if strings.TrimSpace(remoteURL) == "" {
			return nil, fmt.Errorf("%s: remote %q has no URL", path, prefix)
		}
		specs = append(specs, remoteSpec{Prefix: prefix, URL: remoteURL})
	}
	return specs, nil
}

func validateRemotePrefix(prefix string) error {
	if prefix == "" {
		return errors.New("remote prefix is empty")
	}
	if strings.HasPrefix(prefix, "/") || strings.HasSuffix(prefix, "/") {
		return fmt.Errorf("remote prefix %q must not start or end with /", prefix)
	}
	if strings.ContainsAny(prefix, "\x00\r\n") {
		return fmt.Errorf("remote prefix %q contains a control character", prefix)
	}
	for _, segment := range strings.Split(prefix, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("remote prefix %q has an invalid segment", prefix)
		}
	}
	return nil
}

func newRemoteRepository(homeDir string, spec remoteSpec) (gitlfs.Repository, error) {
	tempDir := filepath.Join(homeDir, "cache", "lfs")
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return nil, err
	}
	client, err := gitlfs.NewLFSClient(gitlfs.LFSOptions{
		Remote:    spec.URL,
		TempDir:   tempDir,
		Transport: strings.TrimSpace(os.Getenv("PACA_LFS_TRANSPORT")),
	})
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(spec.Prefix + "\x00" + spec.URL))
	repository, err := gitlfs.NewGitRepository(gitlfs.GitOptions{
		Remote: spec.URL,
		Dir:    filepath.Join(homeDir, "cache", "gitlfs", hex.EncodeToString(key[:8])),
		Blobs:  client,
	})
	if err != nil {
		return nil, err
	}
	return repository, nil
}

func defaultPushReference(homeDir, imageName, remoteURL, prefix string) (string, error) {
	if remoteURL != "" {
		if prefix == "" {
			derived, err := gitlfs.RemotePrefix(remoteURL)
			if err != nil {
				return "", err
			}
			prefix = derived
		}
		return "paca://" + prefix + "/" + imageName + ":latest", nil
	}
	specs, err := remoteSpecs(homeDir, "", prefix)
	if err != nil {
		return "", err
	}
	if len(specs) != 1 {
		if len(specs) == 0 {
			return "", errors.New("no Git LFS remote configured; set --remote, PACA_REMOTE, or <home>/remotes.json")
		}
		return "", errors.New("multiple Git LFS remotes are configured; use --to to choose one")
	}
	return "paca://" + specs[0].Prefix + "/" + imageName + ":latest", nil
}

func remoteStoreFor(ref artifact.Reference, homeDir, remoteURL, prefix string) (*gitlfs.Store, artifact.Reference, error) {
	resolver, err := remoteResolver(homeDir, remoteURL, prefix)
	if err != nil {
		return nil, artifact.Reference{}, err
	}
	store, rewritten, err := resolver.StoreFor(ref)
	if err != nil {
		return nil, artifact.Reference{}, err
	}
	return store, rewritten, nil
}

func isLocalReference(ref artifact.Reference) bool {
	return ref.Scheme == "file" || ref.Name == "local" || strings.HasPrefix(ref.Name, "local/")
}

// pushBuildOutput publishes a built image to the configured remote store. The
// local manifest keeps the user-facing output reference; the remote store
// indexes it under the repository's image key.
func pushBuildOutput(ctx context.Context, homeDir string, built image.Image, out artifact.Reference, options image.SaveOptions) (artifact.Digest, error) {
	if isLocalReference(out) {
		return "", errors.New("--push needs a remote output.ref, not a local reference")
	}
	store, rewritten, err := remoteStoreFor(out, homeDir, "", "")
	if err != nil {
		return "", err
	}
	options.Reference = &out
	return image.SaveWithOptions(ctx, built, rewritten, store, options)
}
