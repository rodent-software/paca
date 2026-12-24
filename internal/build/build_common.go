//go:build linux || darwin || windows

package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

const (
	linuxBuilderVersion           = "linux-v3"
	windowsHCSLinuxBuilderVersion = "windows-hcs-linux-v1"
	macosBuilderVersion           = "paca-macos-vz-v4"
	windowsBuilderVersion         = "windows-hcs-v1"
)

func checkLockPrebuild(plan pacafile.Plan, homeDir, lockPath string) error {
	existing, err := pacafile.ReadLock(lockPath)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s is missing; run without --locked to create it", lockPath)
	}
	if err != nil {
		return err
	}
	store, err := artifact.NewLocalStore(home.Store(homeDir))
	if err != nil {
		return err
	}
	base := ""
	if plan.File.IsScratch() {
		if plan.ScratchDigest == "" {
			return errors.New("scratch Pacafile has no bootstrap digest; resolve it with pacafile.Resolve")
		}
		base = lockBase(plan, plan.ScratchDigest)
	} else {
		from, err := artifact.ParseReference(plan.File.From)
		if err != nil {
			return fmt.Errorf("from: %w", err)
		}
		manifest, err := store.Resolve(context.Background(), from)
		if err != nil {
			return fmt.Errorf("resolve base %s: %w", from, err)
		}
		base = manifest.Digest.String()
	}
	contextDigest, err := buildContextDigest(plan, lockPath)
	if err != nil {
		return err
	}
	builder, builderVersion := builderProvenance(plan)
	desired := pacafile.Lock{
		APIVersion:     pacafile.APIVersion,
		Base:           base,
		Policy:         existing.Policy,
		Builder:        builder,
		BuilderVersion: builderVersion,
		Context:        contextDigest.String(),
	}
	if plan.File.Image.Policy != "" {
		data, _, err := pacafile.ResolvePolicy(plan.File)
		if err != nil {
			return err
		}
		if len(data) > 0 {
			desired.Policy = artifact.FromBytes(data).String()
		} else {
			desired.Policy = ""
		}
	}
	if differences := lockPrebuildDifferences(existing, desired); len(differences) > 0 {
		return fmt.Errorf("%s is out of date (%s); run without --locked to update it", lockPath, strings.Join(differences, "; "))
	}
	return nil
}

func lockPrebuildDifferences(existing, desired pacafile.Lock) []string {
	var differences []string
	fields := []struct {
		name     string
		existing string
		desired  string
	}{
		{"apiVersion", existing.APIVersion, desired.APIVersion},
		{"base", existing.Base, desired.Base},
		{"policy", existing.Policy, desired.Policy},
		{"builder", existing.Builder, desired.Builder},
		{"builderVersion", existing.BuilderVersion, desired.BuilderVersion},
		{"context", existing.Context, desired.Context},
	}
	for _, field := range fields {
		if field.existing != field.desired {
			differences = append(differences, fmt.Sprintf("%s: lockfile %q, current %q", field.name, field.existing, field.desired))
		}
	}
	return differences
}

func writeBuildLock(lockPath string, lock pacafile.Lock, locked bool) error {
	if locked {
		existing, err := pacafile.ReadLock(lockPath)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s is missing; run without --locked to create it", lockPath)
		}
		if err != nil {
			return err
		}
		if differences := pacafile.LockDifferences(existing, lock); len(differences) > 0 {
			return fmt.Errorf("%s is out of date (%s); run without --locked to update it", lockPath, strings.Join(differences, "; "))
		}
		return nil
	}
	return pacafile.WriteLock(lockPath, lock)
}

func stepTotal(plan pacafile.Plan, index int) int {
	total := len(plan.File.Build.Steps)
	if total < index+1 {
		total = index + 1
	}
	return total
}

func stepPrefix(index, total int) string {
	return fmt.Sprintf("step %d/%d", index+1, total)
}

func summarizeStepText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	if limit > 0 && len(value) > limit {
		return value[:limit-3] + "..."
	}
	return value
}

func describeStep(step pacafile.Step) string {
	switch {
	case step.Run != nil:
		return "run: " + summarizeStepText(*step.Run, 80)
	case step.Copy != nil:
		description := fmt.Sprintf("copy: %s -> %s", step.Copy.From, step.Copy.To)
		if step.Copy.Mode != "" {
			description += " (mode " + step.Copy.Mode + ")"
		}
		if step.Copy.Owner != "" {
			description += " (owner " + step.Copy.Owner + ")"
		}
		return description
	case step.Reboot != nil:
		if step.Reboot.Timeout != "" {
			return "reboot (timeout " + step.Reboot.Timeout + ")"
		}
		return "reboot"
	default:
		return "unknown step"
	}
}

func logStepStart(log io.Writer, plan pacafile.Plan, index int, step pacafile.Step) time.Time {
	fmt.Fprintf(log, "==> [%d/%d] %s\n", index+1, stepTotal(plan, index), describeStep(step))
	return time.Now()
}

func logStepDone(log io.Writer, index, total int, elapsed time.Duration) {
	fmt.Fprintf(log, "    [%d/%d] done in %s\n", index+1, total, elapsed.Round(time.Millisecond))
}

func logStepCacheHit(log io.Writer, index, total int, snapshot artifact.Digest) {
	fmt.Fprintf(log, "    %s: cache hit %s\n", stepPrefix(index, total), snapshot)
}

func logStepCacheMiss(log io.Writer, index, total int) {
	fmt.Fprintf(log, "    %s: cache miss; running step\n", stepPrefix(index, total))
}

func logStepCacheDisabled(log io.Writer, index, total int, reason string) {
	fmt.Fprintf(log, "    %s: caching disabled %s\n", stepPrefix(index, total), reason)
}

func logStepCached(log io.Writer, index, total int, snapshot artifact.Digest) {
	fmt.Fprintf(log, "    %s: cached %s\n", stepPrefix(index, total), snapshot)
}

func logBuildSummary(log io.Writer, total, hits, executed int, elapsed time.Duration) {
	fmt.Fprintf(log, "paca: %d steps: %d cache hit(s), %d executed in %s\n",
		total, hits, executed, elapsed.Round(time.Millisecond))
}

func runBuildStep(homeDir, runName string, plan pacafile.Plan, step pacafile.Step, index, total int, log io.Writer) error {
	prefix := stepPrefix(index, total)
	switch {
	case step.Copy != nil:
		source := plan.File.ResolveCopySource(step.Copy.From)
		if err := runtime.Copy(homeDir, source, runName+":"+step.Copy.To, 0); err != nil {
			return fmt.Errorf("%s copy %s -> %s: %w", prefix, step.Copy.From, step.Copy.To, err)
		}
		if step.Copy.Mode != "" {
			if _, err := pacafile.ParseMode(step.Copy.Mode); err != nil {
				return fmt.Errorf("%s copy: %w", prefix, err)
			}
			if err := execInBuild(homeDir, runName, []string{"chmod", step.Copy.Mode, step.Copy.To}, 0, log); err != nil {
				return fmt.Errorf("%s chmod %s: %w", prefix, step.Copy.Mode, err)
			}
		}
		if step.Copy.Owner != "" {
			if err := execInBuild(homeDir, runName, []string{"chown", step.Copy.Owner, step.Copy.To}, 0, log); err != nil {
				return fmt.Errorf("%s chown %s: %w", prefix, step.Copy.Owner, err)
			}
		}
		return nil
	case step.Run != nil:
		shell := step.Shell
		if shell == "" {
			shell = plan.File.Build.Shell
		}
		timeout := step.Timeout
		if timeout == "" {
			timeout = plan.File.Build.Timeout
		}
		duration, err := pacafile.ParseTimeout(timeout)
		if err != nil {
			return fmt.Errorf("%s: %w", prefix, err)
		}
		args := append(strings.Fields(shell), *step.Run)
		execOptions := runtime.ExecOptions{
			Command: args,
			Cwd:     step.Workdir,
			User:    step.User,
			Env:     envPairs(plan.File.Build.Env, step.Env),
			Stdout:  log,
			Stderr:  log,
			Timeout: duration,
		}
		if execOptions.Cwd == "" {
			execOptions.Cwd = plan.File.Build.Workdir
		}
		if execOptions.User == "" {
			execOptions.User = plan.File.Build.User
		}
		status, err := runtime.Exec(homeDir, runName, execOptions)
		if err != nil {
			return fmt.Errorf("%s run %q: %w", prefix, summarizeStepText(*step.Run, 80), err)
		}
		if status != 0 {
			return fmt.Errorf("%s run %q exited with status %d", prefix, summarizeStepText(*step.Run, 80), status)
		}
		return nil
	case step.Reboot != nil:
		return fmt.Errorf("%s: reboot is not supported by this builder", prefix)
	default:
		return fmt.Errorf("%s has no action", prefix)
	}
}

func execInBuild(homeDir, runName string, command []string, timeout time.Duration, log io.Writer) error {
	status, err := runtime.Exec(homeDir, runName, runtime.ExecOptions{
		Command: command,
		Stdout:  log,
		Stderr:  log,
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

// buildSecretSpecs turns the Pacafile secret declarations into runtime secret
// mounts. Values are resolved by the runtime only on the host.
func buildSecretSpecs(plan pacafile.Plan, secretSources map[string]string) ([]run.SecretSpec, error) {
	specs := make([]run.SecretSpec, 0, len(plan.File.Build.Secrets))
	for _, secret := range plan.File.Build.Secrets {
		source, ok := secretSources[secret.ID]
		if !ok || strings.TrimSpace(source) == "" {
			return nil, fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		if strings.TrimSpace(secret.Target) == "" {
			return nil, fmt.Errorf("secret %q has no target", secret.ID)
		}
		specs = append(specs, run.SecretSpec{ID: secret.ID, Source: source, Target: secret.Target})
	}
	return specs, nil
}

// stageSecrets is kept for the build step loop; secret values are mounted
// read-only when the build run starts, not copied into the guest filesystem.
func stageSecrets(homeDir, runName string, ids []string, targets, sources map[string]string, log io.Writer) (func() error, error) {
	for _, id := range ids {
		if _, ok := targets[id]; !ok {
			return nil, fmt.Errorf("unknown secret %q", id)
		}
		if _, ok := sources[id]; !ok {
			return nil, fmt.Errorf("secret %q has no --secret source", id)
		}
	}
	return nil, nil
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

// builderProvenance returns the builder name and version recorded in the
// artifact and lockfile.
func builderProvenance(plan pacafile.Plan) (name, version string) {
	switch plan.Backend {
	case "linux-rootfs":
		if plan.HostOS == "windows" {
			return plan.Backend, windowsHCSLinuxBuilderVersion
		}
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
	if _, _, err := pacafile.ResolvePolicy(plan.File); err != nil {
		return "", err
	}
	type input struct {
		label string
		path  string
	}
	inputs := make([]input, 0)
	seen := map[string]bool{}
	add := func(label, path string) {
		key := label + "\x00" + path
		if seen[key] {
			return
		}
		seen[key] = true
		inputs = append(inputs, input{label: label, path: path})
	}
	for _, step := range plan.File.Build.Steps {
		if step.Copy != nil && !filepath.IsAbs(step.Copy.From) {
			add("copy:"+step.Copy.From, plan.File.ResolveCopySource(step.Copy.From))
		}
	}
	if pacafile.PolicyUsesContext(plan.File) {
		add("policy:"+plan.File.Image.Policy, plan.File.ResolvePolicyPath(plan.File.Image.Policy))
	}
	if len(inputs) == 0 {
		return "", nil
	}
	sort.Slice(inputs, func(i, j int) bool {
		if inputs[i].label != inputs[j].label {
			return inputs[i].label < inputs[j].label
		}
		return inputs[i].path < inputs[j].path
	})
	hash := sha256.New()
	for _, item := range inputs {
		digest, err := cache.TreeDigestExcluding(item.path, lockPath)
		if err != nil {
			return "", fmt.Errorf("digest %s: %w", item.label, err)
		}
		fmt.Fprintf(hash, "%s\x00%s\n", item.label, digest)
	}
	return artifact.Digest("sha256:" + hex.EncodeToString(hash.Sum(nil))), nil
}

// outputPolicy resolves the default policy saved with a build. An explicit
// image.policy in the Pacafile overrides any policy inherited from the base
// image, and the policy is stored as a content-addressed artifact blob.
func outputPolicy(plan pacafile.Plan, built image.Image) ([]byte, artifact.Digest, error) {
	data, _, err := pacafile.ResolvePolicy(plan.File)
	if err != nil {
		return nil, "", err
	}
	if data == nil && len(built.Policy) > 0 {
		data = built.Policy
	}
	var digest artifact.Digest
	if len(data) > 0 {
		digest = artifact.FromBytes(data)
	}
	return data, digest, nil
}

// buildAnnotations returns the provenance annotations written to the output
// manifest.
func buildAnnotations(plan pacafile.Plan, base, context artifact.Digest) map[string]string {
	builder, version := builderProvenance(plan)
	baseValue := base.String()
	if plan.File.IsScratch() {
		baseValue = "scratch:" + base.String()
	}
	annotations := map[string]string{
		artifact.AnnotationPacafile:       plan.File.Digest.String(),
		artifact.AnnotationBuilder:        builder,
		artifact.AnnotationBuilderVersion: version,
		artifact.AnnotationBase:           baseValue,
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
