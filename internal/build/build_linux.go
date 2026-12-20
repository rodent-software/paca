//go:build linux

package build

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
func Execute(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, cacheEnabled, push bool, options Options) error {
	if err := preflightBuild(plan, secretSources, homeDir); err != nil {
		return err
	}
	ctx := context.Background()
	log := options.logWriter()
	store, err := artifact.NewLocalStore(home.Store(homeDir))
	if err != nil {
		return err
	}
	from, err := artifact.ParseReference(plan.File.From)
	if err != nil {
		return err
	}
	baseManifest, err := store.Resolve(ctx, from)
	if err != nil {
		return fmt.Errorf("resolve base %s: %w", from, err)
	}
	contextDigest, err := buildContextDigest(plan, lockPath)
	if err != nil {
		return err
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	baseName := "build-work-" + suffix
	baseDir := home.ImageDir(homeDir, baseName)
	if _, err := image.Materialize(ctx, baseManifest, baseName, baseDir, true, store, func(message string) {
		fmt.Fprintln(log, message)
	}); err != nil {
		return err
	}
	defer os.RemoveAll(baseDir)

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
		Store: store,
		Ref:   artifact.Reference{Scheme: "paca", Name: "cache/rootfs"},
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
	parent := baseManifest.Digest
	dirty := false
	startRun := func() error {
		if runName != "" {
			return nil
		}
		memory, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
		if err != nil {
			return fmt.Errorf("resources.memory: %w", err)
		}
		if _, err := runtime.Create(homeDir, baseName, runtime.CreateOptions{
			Name:          "build-" + suffix,
			Network:       plan.File.Build.Network,
			NoImagePolicy: true,
			RootfsMode:    "copy",
			CPUCount:      plan.File.Resources.CPU,
			MemoryMiB:     memory,
			Shares:        cacheShares,
			Secrets:       secretSpecs,
		}); err != nil {
			return err
		}
		runName = "build-" + suffix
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
		return runtime.Remove(homeDir, run, true)
	}
	defer func() { _ = discardRun() }()

	snapshotCurrent := func() (artifact.Digest, error) {
		dir := baseDir
		if runName != "" {
			if err := execInBuild(homeDir, runName, []string{"/bin/sync"}, 30*time.Second, log); err != nil {
				return "", err
			}
			dir = home.RunDir(homeDir, runName)
		}
		return snapshotter.SnapshotChild(ctx, dir, parent)
	}

	for index, step := range plan.File.Build.Steps {
		cacheable := cacheEnabled && step.Cache && len(step.Secrets) == 0 && len(step.Caches) == 0
		if cacheEnabled && step.Cache && !cacheable {
			fmt.Fprintf(log, "paca: step %d: caching disabled for a step with secrets or cache mounts\n", index)
		}
		if cacheable && dirty {
			digest, err := snapshotCurrent()
			if err != nil {
				fmt.Fprintf(log, "paca: step %d: cannot snapshot before cache lookup: %v\n", index, err)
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
				fmt.Fprintf(log, "paca: step %d: cache lookup: %v\n", index, err)
			} else if hit {
				if err := discardRun(); err != nil {
					return err
				}
				if err := snapshotter.Restore(ctx, entry.Snapshot, baseDir); err != nil {
					return fmt.Errorf("step %d cache restore: %w", index, err)
				}
				parent = entry.Snapshot
				dirty = false
				fmt.Fprintf(log, "paca: step %d: cache hit %s\n", index, entry.Snapshot)
				continue
			}
			if keyErr != nil {
				fmt.Fprintf(log, "paca: step %d: cache key: %v\n", index, keyErr)
			}
		}
		if err := startRun(); err != nil {
			return err
		}
		cleanup, err := stageSecrets(homeDir, runName, step.Secrets, secretTargets, secretSources, log)
		if err != nil {
			return fmt.Errorf("step %d secrets: %w", index, err)
		}
		stepErr := runBuildStep(homeDir, runName, plan, step, index, log)
		if cleanup != nil {
			if cleanupErr := cleanup(); stepErr == nil && cleanupErr != nil {
				stepErr = fmt.Errorf("step %d secret cleanup: %w", index, cleanupErr)
			}
		}
		if stepErr != nil {
			return stepErr
		}
		if cacheable {
			if err := execInBuild(homeDir, runName, []string{"/bin/sync"}, 30*time.Second, log); err != nil {
				fmt.Fprintf(log, "paca: step %d: sync before cache save: %v\n", index, err)
				dirty = true
			} else if entry, err := stepCache.Save(ctx, key, home.RunDir(homeDir, runName), nil); err != nil {
				fmt.Fprintf(log, "paca: step %d: cache save: %v\n", index, err)
				dirty = true
			} else {
				parent = entry.Snapshot
				dirty = false
				fmt.Fprintf(log, "paca: step %d: cached %s\n", index, entry.Snapshot)
			}
		} else {
			dirty = true
		}
	}

	builtDir := baseDir
	if runName != "" {
		if err := runtime.Stop(homeDir, runName, false); err != nil {
			return err
		}
		builtDir = home.RunDir(homeDir, runName)
	}
	built, err := image.Load(builtDir)
	if err != nil {
		return fmt.Errorf("load built image: %w", err)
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
		Annotations: buildAnnotations(plan, baseManifest.Digest, contextDigest),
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
	if err := pacafile.WriteLock(lockPath, pacafile.Lock{
		APIVersion:     pacafile.APIVersion,
		Base:           baseManifest.Digest.String(),
		Output:         digest.String(),
		Policy:         policyDigest.String(),
		Builder:        builder,
		BuilderVersion: builderVersion,
		Context:        contextDigest.String(),
		BuiltAt:        time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		return err
	}
	reportBuildResult(options.outputWriter(), out, digest, localName)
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
