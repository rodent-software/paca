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

	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/cache/macossnapshot"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

// Execute builds a macOS Paca image from its bootstrap restore image, runs the
// build steps through the agent, commits the disk/NVRAM, and publishes the
// result as a local image.
func Execute(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, useCache bool, options Options) error {
	if plan.Platform.OS == "linux" {
		return executeLinuxBuildDarwin(plan, homeDir, secretSources, lockPath, useCache, options)
	}
	if plan.Platform.OS != "macos" {
		return fmt.Errorf("the darwin builder only builds macOS and Linux guests, got %s", plan.Platform.OS)
	}
	if err := preflightBuild(plan, secretSources, homeDir); err != nil {
		return err
	}
	if options.Locked {
		if err := checkLockPrebuild(plan, homeDir, lockPath); err != nil {
			return err
		}
	}
	log := options.logWriter()
	buildStart := time.Now()
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	contextDigest, err := buildContextDigest(plan, lockPath)
	if err != nil {
		return err
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	base, err := scratchMacOSBase(ctx, plan, homeDir, suffix, log)
	if err != nil {
		return err
	}
	baseName, baseDigest := base.Name, base.Digest
	defer base.Cleanup()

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
	var stepCache *macStepCache
	if useCache {
		cacheStore, err := cache.NewLocalStore(filepath.Join(homeDir, "cache", "build", "index"))
		if err != nil {
			return err
		}
		snapshotter := macossnapshot.New(filepath.Join(homeDir, "cache", "build", "snapshots"), homeDir, func(message string) {
			fmt.Fprintln(log, message)
		})
		stepCache = newMacStepCache(cacheStore, snapshotter, baseDigest,
			plan.Platform.OS+"/"+plan.Platform.Arch)
	}
	cacheShares := make([]run.Share, 0, len(plan.File.Build.Caches))
	for _, cache := range plan.File.Build.Caches {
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
	committedName := "build-committed-" + suffix
	// A freshly installed macOS image can take longer than the default boot
	// timeout to bring up launchd and the guest agent on its first normal boot.
	// Give build VMs a longer window; the other builders use the runtime default.
	const buildBootTimeout = 10 * time.Minute
	finished := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = runtime.Remove(homeDir, runName, true)
			_ = os.RemoveAll(home.ImageDir(homeDir, committedName))
		case <-finished:
		}
	}()
	defer close(finished)
	memory, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
	if err != nil {
		return fmt.Errorf("resources.memory: %w", err)
	}
	if _, err := runtime.Create(homeDir, baseName, runtime.CreateOptions{
		Name:          runName,
		Network:       plan.File.Build.Network,
		NoImagePolicy: true,
		BootTimeout:   buildBootTimeout,
		CPUCount:      plan.File.Resources.CPU,
		MemoryMiB:     memory,
		Shares:        cacheShares,
		Secrets:       secretSpecs,
	}); err != nil {
		return err
	}
	succeeded := false
	defer func() {
		if succeeded || !options.Keep {
			_ = runtime.Remove(homeDir, runName, true)
			return
		}
		fmt.Fprintf(log, "paca: kept failed build VM %q; inspect with `paca exec %s -- <command>` and remove with `paca rm --force %s`\n", runName, runName, runName)
	}()

	build := &macBuild{
		homeDir:       homeDir,
		runName:       runName,
		plan:          plan,
		secretTargets: secretTargets,
		secretSources: secretSources,
		cache:         stepCache,
		log:           log,
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("build cancelled: %w", err)
	}
	for index, step := range plan.File.Build.Steps {
		if err := build.runStep(ctx, index, step); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("build cancelled: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("build cancelled: %w", err)
	}
	if err := runtime.Commit(homeDir, runName, committedName, true); err != nil {
		return err
	}
	defer os.RemoveAll(home.ImageDir(homeDir, committedName))
	built, err := image.Load(home.ImageDir(homeDir, committedName))
	if err != nil {
		return fmt.Errorf("load committed image: %w", err)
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
		Base:           lockBase(baseDigest),
		Output:         digest.String(),
		Policy:         policyDigest.String(),
		Builder:        builder,
		BuilderVersion: builderVersion,
		Context:        contextDigest.String(),
		BuiltAt:        time.Now().UTC().Format(time.RFC3339),
	}, options.Locked); err != nil {
		return err
	}
	logBuildSummary(log, len(plan.File.Build.Steps), build.hits, build.executed, time.Since(buildStart))
	succeeded = true
	reportBuildResult(options.outputWriter(), targetName, digest)
	return nil
}
