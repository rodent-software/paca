//go:build darwin || windows

package build

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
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
func stepInputs(plan pacafile.Plan, step pacafile.Step, secretSources map[string]string) ([]artifact.Digest, error) {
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
	for _, id := range step.Secrets {
		source, ok := secretSources[id]
		if !ok {
			return nil, fmt.Errorf("secret %q has no --secret source", id)
		}
		digest, err := secretFingerprint(source)
		if err != nil {
			return nil, fmt.Errorf("fingerprint secret %q: %w", id, err)
		}
		inputs = append(inputs, digest)
	}
	return inputs, nil
}

func secretFingerprint(spec string) (artifact.Digest, error) {
	switch {
	case strings.HasPrefix(spec, "env:"):
		name := strings.TrimPrefix(spec, "env:")
		value, ok := os.LookupEnv(name)
		if !ok {
			return "", fmt.Errorf("secret environment variable %s is unset", name)
		}
		return artifact.FromBytes([]byte("env\x00" + value)), nil
	case strings.HasPrefix(spec, "file:"):
		return fileFingerprint(strings.TrimPrefix(spec, "file:"))
	default:
		return fileFingerprint(spec)
	}
}

func fileFingerprint(path string) (artifact.Digest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return artifact.FromBytes(append([]byte("file\x00"), data...)), nil
}
