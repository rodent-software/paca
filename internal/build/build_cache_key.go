//go:build darwin || windows

package build

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	pacahome "rodent.software/paca/internal/home"
	"rodent.software/paca/internal/secretstore"
	"rodent.software/paca/pacafile"
)

// normalizedBuildStep is the stable part of a cache key. It deliberately omits
// the cache flag itself so turning caching on or off does not change the key.
type normalizedBuildStep struct {
	Platform  pacafile.Platform  `json:"platform"`
	Resources pacafile.Resources `json:"resources"`
	Workdir   string             `json:"workdir,omitempty"`
	User      string             `json:"user,omitempty"`
	Shell     string             `json:"shell,omitempty"`
	Network   string             `json:"network,omitempty"`
	Timeout   string             `json:"timeout,omitempty"`
	Env       map[string]string  `json:"env,omitempty"`
	Secrets   []pacafile.Secret  `json:"secrets,omitempty"`
	Caches    []pacafile.Cache   `json:"caches,omitempty"`
	Step      normalizedStep     `json:"step"`
}

type normalizedStep struct {
	Run     string               `json:"run,omitempty"`
	Copy    *pacafile.CopyStep   `json:"copy,omitempty"`
	Reboot  *pacafile.RebootStep `json:"reboot,omitempty"`
	Workdir string               `json:"workdir,omitempty"`
	User    string               `json:"user,omitempty"`
	Shell   string               `json:"shell,omitempty"`
	Timeout string               `json:"timeout,omitempty"`
	Env     map[string]string    `json:"env,omitempty"`
}

func normalizeBuildStep(plan pacafile.Plan, step pacafile.Step) (normalizedBuildStep, error) {
	secretIDs := map[string]bool{}
	for _, id := range step.Secrets {
		secretIDs[id] = true
	}
	cacheIDs := map[string]bool{}
	for _, id := range step.Caches {
		cacheIDs[id] = true
	}
	normalized := normalizedBuildStep{
		Platform:  plan.Platform,
		Resources: plan.File.Resources,
		Workdir:   plan.File.Build.Workdir,
		User:      plan.File.Build.User,
		Shell:     plan.File.Build.Shell,
		Network:   plan.File.Build.Network,
		Timeout:   plan.File.Build.Timeout,
		Env:       plan.File.Build.Env,
		Step: normalizedStep{
			Workdir: step.Workdir,
			User:    step.User,
			Shell:   step.Shell,
			Timeout: step.Timeout,
			Env:     step.Env,
		},
	}
	for _, secret := range plan.File.Build.Secrets {
		if secretIDs[secret.ID] {
			normalized.Secrets = append(normalized.Secrets, secret)
		}
	}
	for _, declared := range plan.File.Build.Caches {
		if cacheIDs[declared.ID] {
			normalized.Caches = append(normalized.Caches, declared)
		}
	}
	if step.Run != nil {
		normalized.Step.Run = *step.Run
	}
	if step.Copy != nil {
		copyStep := *step.Copy
		normalized.Step.Copy = &copyStep
	}
	if step.Reboot != nil {
		rebootStep := *step.Reboot
		normalized.Step.Reboot = &rebootStep
	}
	return normalized, nil
}

// stepInputs returns the content digests that influence a step. A copied
// context tree and every secret source are included. Declared caches are
// deliberately represented by their declaration, not their mutable contents.
// Resolving secrets through secretstore keeps env, file, store and command
// sources consistent with runtime mounts.
func stepInputs(plan pacafile.Plan, step pacafile.Step, secretSources map[string]string, homeDirs ...string) ([]artifact.Digest, error) {
	var inputs []artifact.Digest
	if step.Copy != nil {
		source := step.Copy.From
		if !filepath.IsAbs(source) {
			contextDir := plan.File.Context.Dir
			if contextDir == "" {
				contextDir = "."
			}
			source = filepath.Join(contextDir, source)
		}
		digest, err := cache.TreeDigest(source)
		if err != nil {
			return nil, fmt.Errorf("digest copy source %s: %w", source, err)
		}
		inputs = append(inputs, digest)
	}
	homeDir := ""
	if len(homeDirs) > 0 {
		homeDir = strings.TrimSpace(homeDirs[0])
	}
	for _, id := range step.Secrets {
		source, ok := secretSources[id]
		if !ok {
			return nil, fmt.Errorf("secret %q has no --secret source", id)
		}
		digest, err := secretFingerprint(source, homeDir)
		if err != nil {
			return nil, fmt.Errorf("fingerprint secret %q: %w", id, err)
		}
		inputs = append(inputs, digest)
	}
	return inputs, nil
}

var (
	secretCacheKeyMu    sync.Mutex
	secretCacheKeyCache = map[string][]byte{}
)

// secretCacheKey loads or creates a per-host random key used to HMAC secret
// values before they enter cache keys. The key file is owner-only and lives in
// the Paca home directory, not in user-visible lockfiles or cache metadata.
func secretCacheKey(homeDir string) ([]byte, error) {
	if strings.TrimSpace(homeDir) == "" {
		var err error
		homeDir, err = pacahome.Dir()
		if err != nil {
			return nil, err
		}
	}
	absolute, err := filepath.Abs(homeDir)
	if err != nil {
		return nil, err
	}
	secretCacheKeyMu.Lock()
	defer secretCacheKeyMu.Unlock()
	if key, ok := secretCacheKeyCache[absolute]; ok {
		return key, nil
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(absolute, "secret-cache.key")
	for attempt := 0; attempt < 50; attempt++ {
		data, err := os.ReadFile(path)
		if err == nil {
			if len(data) == 32 {
				secretCacheKeyCache[absolute] = data
				return data, nil
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return nil, err
		}
		if err := file.Chmod(0o600); err != nil {
			_ = file.Close()
			_ = os.Remove(path)
			return nil, err
		}
		_, writeErr := file.Write(key)
		syncErr := file.Sync()
		closeErr := file.Close()
		if writeErr != nil || syncErr != nil || closeErr != nil {
			_ = os.Remove(path)
			return nil, errors.Join(writeErr, syncErr, closeErr)
		}
		secretCacheKeyCache[absolute] = key
		return key, nil
	}
	return nil, errors.New("could not read or create the secret cache key")
}

// secretFingerprint resolves a secret exactly as the runtime mount path does
// and returns a keyed HMAC digest. A low-entropy secret cannot be guessed
// offline from cached metadata without the host key.
func secretFingerprint(spec string, homeDirs ...string) (artifact.Digest, error) {
	homeDir := ""
	if len(homeDirs) > 0 {
		homeDir = strings.TrimSpace(homeDirs[0])
	}
	if homeDir == "" {
		var err error
		homeDir, err = pacahome.Dir()
		if err != nil {
			return "", err
		}
	}
	value, err := secretstore.Resolve(context.Background(), homeDir, spec)
	if err != nil {
		return "", err
	}
	key, err := secretCacheKey(homeDir)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("paca-build-secret-v1\x00"))
	_, _ = mac.Write(value)
	return artifact.Digest("sha256:" + hex.EncodeToString(mac.Sum(nil))), nil
}
