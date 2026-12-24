//go:build linux

package build

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

// Execute builds a Linux Paca image from a Pacafile. It uses a writable
// rootfs run, executes the steps through the agent, and saves the resulting
// directory as a new Paca artifact.
func Execute(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, cacheEnabled bool, options Options) error {
	if err := preflightBuild(plan, secretSources, homeDir); err != nil {
		return err
	}
	if options.Locked {
		if err := checkLockPrebuild(plan, homeDir, lockPath); err != nil {
			return err
		}
	}
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	log := options.logWriter()
	if plan.File.IsScratch() && cacheEnabled {
		for _, step := range plan.File.Build.Steps {
			if step.Cache {
				fmt.Fprintln(log, "paca: step caching is disabled for from: scratch Linux builds")
				break
			}
		}
		cacheEnabled = false
	}
	buildStart := time.Now()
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
	currentImage := baseName
	currentDir := baseDir
	tempImages := []string{}
	cleanupTemp := func() {
		for _, name := range tempImages {
			_ = os.RemoveAll(home.ImageDir(homeDir, name))
		}
	}
	defer cleanupTemp()

	secretTargets := map[string]string{}
	for _, secret := range plan.File.Build.Secrets {
		if _, ok := secretSources[secret.ID]; !ok {
			return fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		secretTargets[secret.ID] = secret.Target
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

	snapshotter := cache.IncrementalRootfsSnapshotter{
		Root: filepath.Join(homeDir, "cache", "build", "snapshots", "rootfs"),
	}
	var index cache.Store
	if cacheEnabled {
		index, err = cache.NewLocalStore(filepath.Join(homeDir, "cache", "build", "index"))
		if err != nil {
			return err
		}
	}
	stepCache := cache.StepCache{Store: index, Snapshots: snapshotter}

	secretSpecs, err := buildSecretSpecs(plan, secretSources)
	if err != nil {
		return err
	}
	runName := ""
	var activeRun atomic.Value
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			if name, _ := activeRun.Load().(string); name != "" {
				_ = runtime.Stop(homeDir, name, false)
				_ = runtime.Remove(homeDir, name, true)
			}
		case <-finished:
		}
	}()
	succeeded := false
	parent := baseDigest
	dirty := false
	rootfsMode := "copy"
	if plan.File.IsScratch() {
		rootfsMode = "disk"
	}
	startRun := func() error {
		if runName != "" {
			return nil
		}
		memory, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
		if err != nil {
			return fmt.Errorf("resources.memory: %w", err)
		}
		if _, err := runtime.Create(homeDir, currentImage, runtime.CreateOptions{
			Name:          "build-" + suffix,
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
		runName = "build-" + suffix
		activeRun.Store(runName)
		return nil
	}
	discardRun := func() error {
		if runName == "" {
			return nil
		}
		run := runName
		if err := runtime.Stop(homeDir, run, false); err != nil {
			return err
		}
		runName = ""
		activeRun.Store("")
		return runtime.Remove(homeDir, run, true)
	}
	defer func() {
		if succeeded || !options.Keep {
			_ = discardRun()
			return
		}
		if runName != "" {
			fmt.Fprintf(log, "paca: kept failed build VM %q; inspect with `paca exec %s -- <command>` and remove with `paca rm --force %s`\n", runName, runName, runName)
		}
	}()

	snapshotCurrent := func() (artifact.Digest, error) {
		dir := currentDir
		if runName != "" {
			if err := execInBuild(homeDir, runName, []string{"/bin/sync"}, 30*time.Second, log); err != nil {
				return "", err
			}
			dir = home.RunDir(homeDir, runName)
		}
		return snapshotter.SnapshotChild(ctx, dir, parent)
	}

	totalSteps := len(plan.File.Build.Steps)
	cacheHits := 0
	executed := 0
	for index, step := range plan.File.Build.Steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("build cancelled: %w", err)
		}
		total := stepTotal(plan, index)
		stepStart := logStepStart(log, plan, index, step)
		cacheable := cacheEnabled && step.Cache && len(step.Secrets) == 0 && len(step.Caches) == 0
		if cacheEnabled && step.Cache && !cacheable {
			logStepCacheDisabled(log, index, total, "for a step with secrets or cache mounts")
		}
		if cacheable && dirty {
			digest, err := snapshotCurrent()
			if err != nil {
				fmt.Fprintf(log, "    %s: cannot snapshot before cache lookup: %v\n", stepPrefix(index, total), err)
			} else {
				parent = digest
				dirty = false
			}
		}
		key, keyErr := linuxStepKey(parent, step, plan)
		if keyErr != nil {
			cacheable = false
		}
		if cacheable {
			entry, hit, err := stepCache.Lookup(ctx, key)
			if err != nil {
				fmt.Fprintf(log, "    %s: cache lookup: %v\n", stepPrefix(index, total), err)
			} else if hit {
				if err := discardRun(); err != nil {
					return err
				}
				restoredName := fmt.Sprintf("build-work-%s-%d", suffix, len(tempImages))
				restoredDir := home.ImageDir(homeDir, restoredName)
				if err := snapshotter.Restore(ctx, entry.Snapshot, restoredDir); err != nil {
					_ = os.RemoveAll(restoredDir)
					return fmt.Errorf("%s cache restore: %w", stepPrefix(index, total), err)
				}
				tempImages = append(tempImages, restoredName)
				currentImage, currentDir = restoredName, restoredDir
				parent = entry.Snapshot
				dirty = false
				cacheHits++
				logStepCacheHit(log, index, total, entry.Snapshot)
				continue
			}
			if keyErr != nil {
				fmt.Fprintf(log, "    %s: cache key: %v\n", stepPrefix(index, total), keyErr)
			}
			logStepCacheMiss(log, index, total)
		}
		if err := startRun(); err != nil {
			return err
		}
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
		executed++
		if cacheable {
			if err := execInBuild(homeDir, runName, []string{"/bin/sync"}, 30*time.Second, log); err != nil {
				fmt.Fprintf(log, "    %s: sync before cache save: %v\n", stepPrefix(index, total), err)
				dirty = true
			} else if entry, err := stepCache.Save(ctx, key, home.RunDir(homeDir, runName), nil); err != nil {
				fmt.Fprintf(log, "    %s: cache save: %v\n", stepPrefix(index, total), err)
				dirty = true
			} else {
				parent = entry.Snapshot
				dirty = false
				logStepCached(log, index, total, entry.Snapshot)
			}
		} else {
			dirty = true
		}
		logStepDone(log, index, total, time.Since(stepStart))
	}

	builtDir := currentDir
	if runName != "" {
		if plan.File.IsScratch() {
			committedName := "build-committed-" + suffix
			if err := runtime.Commit(homeDir, runName, committedName, true); err != nil {
				return err
			}
			run := runName
			if err := runtime.Stop(homeDir, run, false); err != nil {
				return err
			}
			activeRun.Store("")
			runName = ""
			if err := runtime.Remove(homeDir, run, true); err != nil {
				return err
			}
			builtDir = home.ImageDir(homeDir, committedName)
			defer os.RemoveAll(builtDir)
		} else {
			if err := runtime.Stop(homeDir, runName, false); err != nil {
				return err
			}
			activeRun.Store("")
			builtDir = home.RunDir(homeDir, runName)
			runName = ""
			defer os.RemoveAll(builtDir)
		}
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
	logBuildSummary(log, totalSteps, cacheHits, executed, time.Since(buildStart))
	succeeded = true
	reportBuildResult(options.outputWriter(), targetName, digest)
	return nil
}

func linuxStepKey(parent artifact.Digest, step pacafile.Step, plan pacafile.Plan) (cache.Key, error) {
	data, err := json.Marshal(struct {
		Step    pacafile.Step `json:"step"`
		Shell   string        `json:"shell,omitempty"`
		Workdir string        `json:"workdir,omitempty"`
		User    string        `json:"user,omitempty"`
		Network string        `json:"network,omitempty"`
	}{
		Step:    step,
		Shell:   plan.File.Build.Shell,
		Workdir: plan.File.Build.Workdir,
		User:    plan.File.Build.User,
		Network: plan.File.Build.Network,
	})
	if err != nil {
		return cache.Key{}, err
	}
	inputs := []artifact.Digest{artifact.FromBytes(data)}
	if step.Copy != nil {
		source := plan.File.ResolveCopySource(step.Copy.From)
		digest, err := cache.TreeDigest(source)
		if err != nil {
			return cache.Key{}, err
		}
		inputs = append(inputs, digest)
	}
	return cache.Key{
		Parent:   parent,
		Step:     artifact.FromBytes(data),
		Platform: "linux/" + plan.Platform.Arch,
		Builder:  linuxBuilderVersion,
		Inputs:   inputs,
	}, nil
}
