//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/pacafile"
	"rodent.software/paca/internal/runtime"
)

const (
	linuxBuilderVersion   = "linux-v1"
	macosBuilderVersion   = "paca-macos-vz-v2"
	windowsBuilderVersion = "windows-hcs-v1"
)

func runBuildStep(homeDir, runName string, plan pacafile.Plan, step pacafile.Step, index int) error {
	switch {
	case step.Copy != nil:
		source := step.Copy.From
		if !filepath.IsAbs(source) {
			contextDir := plan.File.Spec.Context.Dir
			if contextDir == "" {
				contextDir = "."
			}
			source = filepath.Join(contextDir, source)
		}
		if err := runtime.Copy(homeDir, source, runName+":"+step.Copy.To, 0); err != nil {
			return fmt.Errorf("step %d copy: %w", index, err)
		}
		if step.Copy.Mode != "" {
			if _, err := strconv.ParseUint(strings.TrimPrefix(step.Copy.Mode, "0o"), 8, 32); err != nil {
				return fmt.Errorf("step %d copy: invalid mode %q", index, step.Copy.Mode)
			}
			if err := execInBuild(homeDir, runName, []string{"chmod", step.Copy.Mode, step.Copy.To}, 0); err != nil {
				return fmt.Errorf("step %d chmod: %w", index, err)
			}
		}
		if step.Copy.Owner != "" {
			if err := execInBuild(homeDir, runName, []string{"chown", step.Copy.Owner, step.Copy.To}, 0); err != nil {
				return fmt.Errorf("step %d chown: %w", index, err)
			}
		}
		return nil
	case step.Run != nil:
		shell := step.Shell
		if shell == "" {
			shell = plan.File.Spec.Build.Shell
		}
		args := append(strings.Fields(shell), *step.Run)
		execOptions := runtime.ExecOptions{
			Command: args,
			Cwd:     step.Cwd,
			User:    step.User,
			Env:     envPairs(plan.File.Spec.Build.Env, step.Env),
			Stdout:  os.Stdout,
			Stderr:  os.Stderr,
			Timeout: parseTimeout(step.Timeout),
		}
		if execOptions.Cwd == "" {
			execOptions.Cwd = plan.File.Spec.Build.Workdir
		}
		if execOptions.User == "" {
			execOptions.User = plan.File.Spec.Build.User
		}
		status, err := runtime.Exec(homeDir, runName, execOptions)
		if err != nil {
			return fmt.Errorf("step %d run: %w", index, err)
		}
		if status != 0 {
			return fmt.Errorf("step %d run exited with status %d", index, status)
		}
		return nil
	case step.Reboot != nil:
		return errors.New("reboot is not supported by this builder")
	default:
		return fmt.Errorf("step %d has no action", index)
	}
}

func execInBuild(homeDir, runName string, command []string, timeout time.Duration) error {
	status, err := runtime.Exec(homeDir, runName, runtime.ExecOptions{
		Command: command,
		Stdout:  os.Stderr,
		Stderr:  os.Stderr,
		Timeout: timeout,
	})
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("command exited with status %d", status)
	}
	return nil
}

func stageSecrets(homeDir, runName string, ids []string, targets, sources map[string]string) (func() error, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var mounted []string
	var temporary []string
	cleanup := func() error {
		var firstErr error
		for _, target := range mounted {
			if err := execInBuild(homeDir, runName, []string{"/bin/rm", "-f", target}, 30*time.Second); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		for _, path := range temporary {
			_ = os.Remove(path)
		}
		return firstErr
	}
	for _, id := range ids {
		target, ok := targets[id]
		if !ok {
			_ = cleanup()
			return nil, fmt.Errorf("unknown secret %q", id)
		}
		path, temporaryPath, err := secretSource(sources[id])
		if err != nil {
			_ = cleanup()
			return nil, err
		}
		if temporaryPath != "" {
			temporary = append(temporary, temporaryPath)
		}
		if err := runtime.Copy(homeDir, path, runName+":"+target, 0); err != nil {
			_ = cleanup()
			return nil, fmt.Errorf("copy %s: %w", id, err)
		}
		mounted = append(mounted, target)
	}
	return cleanup, nil
}

func secretSource(spec string) (path, temporary string, err error) {
	switch {
	case strings.HasPrefix(spec, "env:"):
		value, ok := os.LookupEnv(strings.TrimPrefix(spec, "env:"))
		if !ok {
			return "", "", fmt.Errorf("secret environment variable is unset")
		}
		file, err := os.CreateTemp("", "paca-secret-*")
		if err != nil {
			return "", "", err
		}
		if err := file.Chmod(0o600); err != nil {
			file.Close()
			os.Remove(file.Name())
			return "", "", err
		}
		if _, err := file.WriteString(value); err != nil {
			file.Close()
			os.Remove(file.Name())
			return "", "", err
		}
		if err := file.Close(); err != nil {
			os.Remove(file.Name())
			return "", "", err
		}
		return file.Name(), file.Name(), nil
	case strings.HasPrefix(spec, "file:"):
		return strings.TrimPrefix(spec, "file:"), "", nil
	default:
		return spec, "", nil
	}
}

func envPairs(base, step map[string]string) []string {
	merged := map[string]string{}
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range step {
		merged[key] = value
	}
	out := make([]string, 0, len(merged))
	for key, value := range merged {
		out = append(out, key+"="+value)
	}
	return out
}

func parseTimeout(value string) time.Duration {
	if value == "" {
		return 0
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0
	}
	return duration
}

func memoryMiB(value string) int {
	if value == "" {
		return 0
	}
	var number int
	var unit string
	if _, err := fmt.Sscanf(value, "%d%s", &number, &unit); err != nil {
		return 0
	}
	switch strings.ToLower(unit) {
	case "gi", "gib", "g":
		return number * 1024
	case "mi", "mib", "m":
		return number
	}
	return 0
}

// pushBuildOutput saves the built image to the configured remote store. The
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

// builderProvenance returns the builder name and version recorded in the
// artifact and lockfile.
func builderProvenance(plan pacafile.Plan) (name, version string) {
	switch plan.Backend {
	case "linux-rootfs":
		return plan.Backend, linuxBuilderVersion
	case "macos-vz":
		return plan.Backend, macosBuilderVersion
	case "windows-hcs":
		return plan.Backend, windowsBuilderVersion
	default:
		return plan.Backend, "unknown"
	}
}

// buildContextDigest hashes the declared context when it can affect the build.
// A build with no context and only absolute copy sources has no context input.
func buildContextDigest(plan pacafile.Plan, lockPath string) (artifact.Digest, error) {
	contextDir := plan.File.Spec.Context.Dir
	used := contextDir != ""
	if !used {
		for _, step := range plan.File.Spec.Build.Steps {
			if step.Copy != nil && !filepath.IsAbs(step.Copy.From) {
				used = true
				break
			}
		}
	}
	if !used {
		return "", nil
	}
	if contextDir == "" {
		contextDir = "."
	}
	info, err := os.Stat(contextDir)
	if err != nil {
		return "", fmt.Errorf("build context %s: %w", contextDir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("build context %s is not a directory", contextDir)
	}
	digest, err := cache.TreeDigestExcluding(contextDir, lockPath)
	if err != nil {
		return "", fmt.Errorf("digest build context %s: %w", contextDir, err)
	}
	return digest, nil
}

// buildAnnotations returns the provenance annotations written to the output
// manifest.
func buildAnnotations(plan pacafile.Plan, base, context artifact.Digest) map[string]string {
	builder, version := builderProvenance(plan)
	annotations := map[string]string{
		artifact.AnnotationPacafile:       plan.File.Digest.String(),
		artifact.AnnotationBuilder:        builder,
		artifact.AnnotationBuilderVersion: version,
		artifact.AnnotationBase:           base.String(),
	}
	if context != "" {
		annotations[artifact.AnnotationContext] = context.String()
	}
	return annotations
}

// outputAgent returns an agent marker without the local install timestamp, so
// saving an unchanged build produces a stable artifact.
func outputAgent(img image.Image) *image.AgentMarker {
	if img.Agent == nil {
		return nil
	}
	marker := *img.Agent
	marker.InstalledAt = ""
	return &marker
}
