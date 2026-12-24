//go:build darwin

package build

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

// executeLinuxBuildDarwin builds a Linux rootfs image on an Intel or Apple
// silicon Mac through Virtualization.framework. The guest runs a disk-backed
// or copied rootfs through the same agent protocol as KVM; step caching is not
// available for Linux guests on macOS yet, so cache: true steps run normally.
func executeLinuxBuildDarwin(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, cacheEnabled bool, options Options) error {
	if err := preflightBuild(plan, secretSources, homeDir); err != nil {
		return err
	}
	if options.Locked {
		if err := checkLockPrebuild(plan, homeDir, lockPath); err != nil {
			return err
		}
	}
	log := options.logWriter()
	if cacheEnabled {
		for _, step := range plan.File.Build.Steps {
			if step.Cache {
				fmt.Fprintln(log, "paca: step caching is not available for Linux guests on macOS; running every step")
				break
			}
		}
	}
	buildStart := time.Now()
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	contextDigest, err := buildContextDigest(plan, lockPath)
	if err != nil {
		return err
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var baseName, baseDir string
	var baseDigest artifact.Digest
	if plan.File.IsScratch() {
		base, err := scratchLinuxBase(ctx, plan, homeDir, suffix, log)
		if err != nil {
			return err
		}
		baseName, baseDir, baseDigest = base.Name, base.Dir, base.Digest
		defer base.Cleanup()
	} else {
		name, baseImage, digest, err := loadLocalBase(plan, homeDir)
		if err != nil {
			return err
		}
		baseName, baseDir, baseDigest = name, baseImage.Dir, digest
	}
	_ = baseDir
	baseImage, err := image.Load(home.ImageDir(homeDir, baseName))
	if err != nil {
		return fmt.Errorf("load base image %s: %w", baseName, err)
	}
	if baseImage.Config.OS != "linux" {
		return fmt.Errorf("base image %s is %s/%s, not linux", baseName, baseImage.Config.OS, baseImage.Config.Arch)
	}

	secretTargets := map[string]string{}
	for _, secret := range plan.File.Build.Secrets {
		if _, ok := secretSources[secret.ID]; !ok {
			return fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		secretTargets[secret.ID] = secret.Target
	}
	secretSpecs, err := buildSecretSpecs(plan, secretSources)
	if err != nil {
		return err
	}
	cacheShares := make([]run.Share, 0, len(plan.File.Build.Caches))
	for _, item := range plan.File.Build.Caches {
		cacheDir := filepath.Join(homeDir, "cache", "build", item.ID)
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			return err
		}
		cacheShares = append(cacheShares, run.Share{
			HostPath:   cacheDir,
			Tag:        "paca-cache-" + item.ID,
			MountPoint: item.Target,
			ReadOnly:   false,
		})
	}
	memory, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
	if err != nil {
		return fmt.Errorf("resources.memory: %w", err)
	}
	rootfsMode := "copy"
	if plan.File.IsScratch() {
		rootfsMode = "disk"
	}
	runName := "build-" + suffix
	if _, err := runtime.Create(homeDir, baseName, runtime.CreateOptions{
		Name:          runName,
		Network:       plan.File.Build.Network,
		NoImagePolicy: true,
		RootfsMode:    rootfsMode,
		CPUCount:      plan.File.Resources.CPU,
		MemoryMiB:     memory,
		Shares:        cacheShares,
		Secrets:       secretSpecs,
	}); err != nil {
		return err
	}
	committedName := "build-committed-" + suffix
	cleanupRun := true
	succeeded := false
	defer func() {
		if cleanupRun {
			_ = runtime.Stop(homeDir, runName, false)
			_ = runtime.Remove(homeDir, runName, true)
		}
		if succeeded || !options.Keep {
			_ = os.RemoveAll(home.ImageDir(homeDir, committedName))
		}
	}()

	totalSteps := len(plan.File.Build.Steps)
	for index, step := range plan.File.Build.Steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("build cancelled: %w", err)
		}
		total := stepTotal(plan, index)
		stepStart := logStepStart(log, plan, index, step)
		cleanup, err := stageSecrets(homeDir, runName, step.Secrets, secretTargets, secretSources, log)
		if err != nil {
			return fmt.Errorf("%s secrets: %w", stepPrefix(index, total), err)
		}
		stepErr := runBuildStep(homeDir, runName, plan, step, index, total, log)
		if cleanup != nil {
			if cleanupErr := cleanup(); stepErr == nil && cleanupErr != nil {
				stepErr = fmt.Errorf("%s secret cleanup: %w", stepPrefix(index, total), cleanupErr)
			}
		}
		if stepErr != nil {
			return stepErr
		}
		logStepDone(log, index, total, time.Since(stepStart))
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("build cancelled: %w", err)
	}

	var builtDir string
	if plan.File.IsScratch() {
		if err := runtime.Commit(homeDir, runName, committedName, true); err != nil {
			return err
		}
		if err := runtime.Stop(homeDir, runName, false); err != nil {
			return err
		}
		if err := runtime.Remove(homeDir, runName, true); err != nil {
			return err
		}
		cleanupRun = false
		builtDir = home.ImageDir(homeDir, committedName)
	} else {
		if err := runtime.Stop(homeDir, runName, false); err != nil {
			return err
		}
		cleanupRun = false
		builtDir = home.RunDir(homeDir, runName)
		defer os.RemoveAll(builtDir)
	}
	built, err := image.Load(builtDir)
	if err != nil {
		return fmt.Errorf("load built image: %w", err)
	}
	policyData, policyDigest, err := outputPolicy(plan, built)
	if err != nil {
		return err
	}
	targetName, digest, err := publishBuild(plan, homeDir, built, policyData, baseDigest, contextDigest, log)
	if err != nil {
		return err
	}
	builder, builderVersion := builderProvenance(plan)
	if err := writeBuildLock(lockPath, pacafile.Lock{
		APIVersion:     pacafile.APIVersion,
		Base:           lockBase(plan, baseDigest),
		Output:         digest.String(),
		Policy:         policyDigest.String(),
		Builder:        builder,
		BuilderVersion: builderVersion,
		Context:        contextDigest.String(),
		BuiltAt:        time.Now().UTC().Format(time.RFC3339),
	}, options.Locked); err != nil {
		return err
	}
	logBuildSummary(log, totalSteps, 0, totalSteps, time.Since(buildStart))
	succeeded = true
	reportBuildResult(options.outputWriter(), targetName, digest)
	return nil
}
