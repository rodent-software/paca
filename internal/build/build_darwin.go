//go:build darwin

package build

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/cache/macossnapshot"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

// Execute builds a macOS Paca image by booting a clone of the base image,
// provisioning it through the agent, committing the disk/NVRAM, and saving the
// result as a Paca artifact.
func Execute(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, useCache, push bool, options Options) error {
	if plan.Platform.OS != "macos" {
		return fmt.Errorf("the darwin builder only builds macOS guests, got %s", plan.Platform.OS)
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
	store, err := artifact.NewLocalStore(home.Store(homeDir))
	if err != nil {
		return err
	}
	contextDigest, err := buildContextDigest(plan, lockPath)
	if err != nil {
		return err
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var baseName string
	var baseDigest artifact.Digest
	if plan.File.IsScratch() {
		base, err := scratchMacOSBase(ctx, plan, homeDir, suffix, log)
		if err != nil {
			return err
		}
		baseName, baseDigest = base.Name, base.Digest
		defer base.Cleanup()
	} else {
		from, err := artifact.ParseReference(plan.File.From)
		if err != nil {
			return err
		}
		manifest, err := store.Resolve(ctx, from)
		if err != nil {
			return fmt.Errorf("resolve base %s: %w", from, err)
		}
		baseName, err = ensureBaseImage(ctx, store, manifest, homeDir, log)
		if err != nil {
			return err
		}
		baseDigest = manifest.Digest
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
	out, err := artifact.ParseReference(plan.Target)
	if err != nil {
		return err
	}
	saveOptions := image.SaveOptions{
		Log:         func(message string) { fmt.Fprintln(log, message) },
		Annotations: buildAnnotations(plan, baseDigest, contextDigest),
		Agent:       outputAgent(built),
		Policy:      policyData,
	}
	digest, err := image.SaveWithOptions(ctx, built, out, store, saveOptions)
	if err != nil {
		return err
	}
	localName, err := materializeBuildTarget(ctx, homeDir, store, out, digest, log)
	if err != nil {
		return err
	}
	if push {
		pushed, err := options.push(ctx, built, out, saveOptions)
		if err != nil {
			return err
		}
		if pushed != digest {
			return fmt.Errorf("pushed digest %s differs from local digest %s", pushed, digest)
		}
		fmt.Fprintf(options.outputWriter(), "pushed %s (%s)\n", out.String(), pushed)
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
	logBuildSummary(log, len(plan.File.Build.Steps), build.hits, build.executed, time.Since(buildStart))
	succeeded = true
	reportBuildResult(options.outputWriter(), out, digest, localName)
	return nil
}

// ensureBaseImage materializes a base artifact once and reuses it for later
// builds. The directory is hidden from `paca image list`; runtime.Create APFS
// clones it into the per-build run. Reusing the materialized base avoids
// writing another full macOS disk for every build and keeps cache restores from
// pinning an extra base copy.
func ensureBaseImage(ctx context.Context, store artifact.Store, manifest artifact.Manifest, homeDir string, log io.Writer) (string, error) {
	name := ".paca-base-" + manifest.Digest.Hex()
	directory := home.ImageDir(homeDir, name)
	valid := func() bool {
		base, err := image.Load(directory)
		if err != nil || base.Source == nil || base.Source.Digest != manifest.Digest.String() {
			return false
		}
		if _, err := os.Stat(base.DiskPath()); err != nil {
			return false
		}
		_, err = os.Stat(filepath.Join(directory, "nvram.bin"))
		return err == nil
	}
	if valid() {
		return name, nil
	}
	if err := os.MkdirAll(filepath.Dir(directory), 0o755); err != nil {
		return "", err
	}
	lock, err := os.OpenFile(directory+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return "", err
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	if valid() {
		return name, nil
	}
	if _, err := image.Materialize(ctx, manifest, name, directory, true, store, func(message string) {
		fmt.Fprintln(log, message)
	}); err != nil {
		return "", err
	}
	return name, nil
}
