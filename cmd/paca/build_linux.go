//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/pacafile"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
)

// executeBuild builds a Linux Paca image from a Pacafile. It uses a writable
// rootfs run, executes the steps through the agent, and saves the resulting
// directory as a new Paca artifact.
func executeBuild(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string) error {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(home.Store(homeDir))
	if err != nil {
		return err
	}
	from, err := artifact.ParseReference(plan.File.Spec.From.Image)
	if err != nil {
		return err
	}
	manifest, err := store.Resolve(ctx, from)
	if err != nil {
		return fmt.Errorf("resolve base %s: %w", from, err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	baseName := "build-base-" + suffix
	baseDir := home.ImageDir(homeDir, baseName)
	if _, err := image.Materialize(ctx, manifest, baseName, baseDir, true, store, func(message string) {
		fmt.Fprintln(os.Stderr, message)
	}); err != nil {
		return err
	}
	defer os.RemoveAll(baseDir)

	secretTargets := map[string]string{}
	for _, secret := range plan.File.Spec.Build.Secrets {
		if _, ok := secretSources[secret.ID]; !ok {
			return fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		secretTargets[secret.ID] = secret.Target
	}
	cacheShares := make([]run.Share, 0, len(plan.File.Spec.Build.Caches))
	for _, cache := range plan.File.Spec.Build.Caches {
		cacheDir := filepath.Join(homeDir, "cache", "build", cache.ID)
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			return err
		}
		cacheShares = append(cacheShares, run.Share{
			HostPath:   cacheDir,
			Tag:        "paca-cache-" + cache.ID,
			MountPoint: cache.Target,
			ReadOnly:   false,
		})
	}

	runName := "build-" + suffix
	state, err := runtime.Create(homeDir, baseName, runtime.CreateOptions{
		Name:       runName,
		Network:    plan.File.Spec.Build.Network,
		RootfsMode: "copy",
		CPUCount:   plan.File.Spec.Resources.CPU,
		MemoryMiB:  memoryMiB(plan.File.Spec.Resources.Memory),
		Shares:     cacheShares,
	})
	if err != nil {
		return err
	}
	_ = state
	defer runtime.Remove(homeDir, runName, true)

	for index, step := range plan.File.Spec.Build.Steps {
		cleanup, err := stageSecrets(homeDir, runName, step.Secrets, secretTargets, secretSources)
		if err != nil {
			return fmt.Errorf("step %d secrets: %w", index, err)
		}
		stepErr := runBuildStep(homeDir, runName, plan, step, index)
		if cleanup != nil {
			cleanupErr := cleanup()
			if stepErr == nil && cleanupErr != nil {
				stepErr = fmt.Errorf("step %d secret cleanup: %w", index, cleanupErr)
			}
		}
		if stepErr != nil {
			return stepErr
		}
	}
	if err := runtime.Stop(homeDir, runName, false); err != nil {
		return err
	}
	built, err := image.Load(home.RunDir(homeDir, runName))
	if err != nil {
		return fmt.Errorf("load built image: %w", err)
	}
	out, err := artifact.ParseReference(plan.File.Spec.Output.Ref)
	if err != nil {
		return err
	}
	digest, err := image.SaveWithOptions(ctx, built, out, store, image.SaveOptions{
		Log: func(message string) { fmt.Fprintln(os.Stderr, message) },
		Annotations: map[string]string{
			"org.paca.pacafile": plan.File.Digest.String(),
			"org.paca.builder":  plan.Backend,
		},
	})
	if err != nil {
		return err
	}
	if err := pacafile.WriteLock(lockPath, pacafile.Lock{
		APIVersion: pacafile.APIVersion,
		Base:       manifest.Digest.String(),
		Output:     digest.String(),
		BuiltAt:    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		return err
	}
	fmt.Printf("built %s\n", digest)
	return nil
}
