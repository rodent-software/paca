package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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

// directLocator is a self-contained remote locator parsed from one argument.
// It carries both the Git+LFS repository endpoint and the logical Paca
// reference derived from it.
type directLocator struct {
	Spec remoteSpec
	Ref  artifact.Reference
}

// remoteResolver builds the configured reference-prefix to Git LFS repository
// mapping. Configuration comes from PACA_REMOTE, then <home>/remotes.json.
func remoteResolver(homeDir, prefix string) (gitlfs.Resolver, error) {
	specs, err := remoteSpecs(homeDir, prefix)
	if err != nil {
		return gitlfs.Resolver{}, err
	}
	if len(specs) == 0 {
		return gitlfs.Resolver{}, errors.New("no Git LFS remote configured; use a direct locator such as ssh://git@host/repo.git/images/name:tag, set PACA_REMOTE, or configure <home>/remotes.json")
	}
	return resolverForSpecs(homeDir, specs)
}

func resolverForSpecs(homeDir string, specs []remoteSpec) (gitlfs.Resolver, error) {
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

func remoteSpecs(homeDir, prefix string) ([]remoteSpec, error) {
	if envURL := strings.TrimSpace(os.Getenv(remoteURLEnv)); envURL != "" {
		if prefix == "" {
			prefix = strings.TrimSpace(os.Getenv(remotePrefixEnv))
		}
		spec, err := remoteSpecForURL(envURL, prefix)
		if err != nil {
			return nil, err
		}
		return []remoteSpec{spec}, nil
	}
	if prefix != "" {
		return nil, errors.New("--prefix requires PACA_REMOTE")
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

func remoteSpecForURL(remoteURL, prefix string) (remoteSpec, error) {
	if prefix == "" {
		derived, err := gitlfs.RemotePrefix(remoteURL)
		if err != nil {
			return remoteSpec{}, err
		}
		prefix = derived
	}
	if err := validateRemotePrefix(prefix); err != nil {
		return remoteSpec{}, err
	}
	return remoteSpec{Prefix: prefix, URL: remoteURL}, nil
}

// parseDirectLocator parses a self-contained Git+LFS locator. The explicit
// ".git/" boundary separates the repository remote from the image key:
//
//	ssh://git@forge.example.com/paca/acme.git/images/alpine:latest
//
// The bool result reports whether input looked like a remote locator. Logical
// paca:// and file:// references are left for artifact.ParseReference.
func parseDirectLocator(input string) (directLocator, bool, error) {
	value := strings.TrimSpace(input)
	if value == "" {
		return directLocator{}, false, nil
	}
	scheme, isURL := splitReferenceScheme(value)
	if isURL && (scheme == "paca" || scheme == "file") {
		return directLocator{}, false, nil
	}
	scpLike := !isURL && looksLikeSCPLocator(value)
	directScheme := isURL && (scheme == "ssh" || scheme == "http" || scheme == "https")

	boundary := strings.Index(value, ".git/")
	if boundary < 0 {
		if directScheme || scpLike {
			return directLocator{}, false, fmt.Errorf(
				"remote locator %q needs an explicit .git/ boundary between the repository URL and image key, for example ssh://git@forge.example.com/paca.git/images/alpine:latest",
				redactLocator(value))
		}
		return directLocator{}, false, nil
	}
	if isURL && !directScheme {
		return directLocator{}, false, fmt.Errorf(
			"unsupported remote locator scheme %q in %q: use ssh://, https://, or http://",
			scheme, redactLocator(value))
	}
	if !isURL && !scpLike {
		return directLocator{}, false, nil
	}
	remoteURL := value[:boundary+len(".git")]
	imageKey := value[boundary+len(".git/"):]
	if imageKey == "" {
		return directLocator{}, false, fmt.Errorf("remote locator %q has no image key after .git/", redactLocator(value))
	}
	spec, err := remoteSpecForURL(remoteURL, "")
	if err != nil {
		return directLocator{}, false, fmt.Errorf("remote locator %q: %w", redactLocator(value), err)
	}
	keyRef, err := artifact.ParseReference("paca://" + imageKey)
	if err != nil {
		return directLocator{}, false, fmt.Errorf("remote locator %q image key %q: %w", redactLocator(value), imageKey, err)
	}
	ref := artifact.Reference{
		Scheme: "paca",
		Name:   spec.Prefix + "/" + keyRef.Name,
		Tag:    keyRef.Tag,
		Digest: keyRef.Digest,
	}
	if _, err := artifact.ParseReference(ref.String()); err != nil {
		return directLocator{}, false, fmt.Errorf("remote locator %q: %w", redactLocator(value), err)
	}
	return directLocator{Spec: spec, Ref: ref}, true, nil
}

func splitReferenceScheme(value string) (string, bool) {
	index := strings.Index(value, "://")
	if index <= 0 {
		return "", false
	}
	return strings.ToLower(value[:index]), true
}

// looksLikeSCPLocator recognizes Git's user@host:path SSH shorthand. Requiring
// a slash after the colon keeps bare paca references with @sha256: digests from
// being mistaken for remote locators.
func looksLikeSCPLocator(value string) bool {
	colon := strings.Index(value, ":")
	if colon <= 0 || colon+1 >= len(value) {
		return false
	}
	left := value[:colon]
	right := value[colon+1:]
	if strings.Contains(left, "/") || strings.ContainsAny(left, " \t") {
		return false
	}
	at := strings.Index(left, "@")
	if at <= 0 || at == len(left)-1 {
		return false
	}
	return strings.Contains(right, "/")
}

func redactLocator(value string) string {
	if !strings.Contains(value, "://") {
		return value
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	return parsed.Redacted()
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

func defaultPushReference(homeDir, imageName, prefix string) (string, error) {
	specs, err := remoteSpecs(homeDir, prefix)
	if err != nil {
		return "", err
	}
	if len(specs) != 1 {
		if len(specs) == 0 {
			return "", errors.New("no Git LFS remote configured; use a direct locator such as ssh://git@host/repo.git/images/name:tag, set PACA_REMOTE, or configure <home>/remotes.json")
		}
		return "", errors.New("multiple Git LFS remotes are configured; use --to to choose one")
	}
	return "paca://" + specs[0].Prefix + "/" + imageName + ":latest", nil
}

func remoteStoreFor(ref artifact.Reference, homeDir, prefix string) (*gitlfs.Store, artifact.Reference, error) {
	resolver, err := remoteResolver(homeDir, prefix)
	if err != nil {
		return nil, artifact.Reference{}, err
	}
	store, rewritten, err := resolver.StoreFor(ref)
	if err != nil {
		return nil, artifact.Reference{}, err
	}
	return store, rewritten, nil
}

func directStoreFor(locator directLocator, homeDir string) (*gitlfs.Store, artifact.Reference, error) {
	resolver, err := resolverForSpecs(homeDir, []remoteSpec{locator.Spec})
	if err != nil {
		return nil, artifact.Reference{}, err
	}
	return resolver.StoreFor(locator.Ref)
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
	store, rewritten, err := remoteStoreFor(out, homeDir, "")
	if err != nil {
		return "", err
	}
	options.Reference = &out
	return image.SaveWithOptions(ctx, built, rewritten, store, options)
}
