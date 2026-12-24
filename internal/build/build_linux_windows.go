//go:build windows

package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	pacaRuntime "rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

// executeLinuxBuildWindows builds a Linux rootfs Paca image through an HCS
// Linux guest. The base rootfs layers are extracted inside the guest, steps run
// through the product agent, and the committed rootfs is streamed back as a
// rootfs layer artifact without extracting symlinks or modes on NTFS.
func executeLinuxBuildWindows(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, cacheEnabled, push bool, options Options) error {
	if err := preflightBuild(plan, secretSources, homeDir); err != nil {
		return err
	}
	if options.Locked {
		if err := checkLockPrebuild(plan, homeDir, lockPath); err != nil {
			return err
		}
	}
	if err := validateLinuxBuildWindows(plan, secretSources, homeDir); err != nil {
		return err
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
	var base image.Image
	if plan.File.IsScratch() {
		scratch, err := scratchLinuxBase(ctx, plan, homeDir, suffix, log)
		if err != nil {
			return err
		}
		baseName, baseDigest = scratch.Name, scratch.Digest
		defer scratch.Cleanup()
		base, err = image.Load(scratch.Dir)
		if err != nil {
			return fmt.Errorf("load scratch base image: %w", err)
		}
	} else {
		from, err := artifact.ParseReference(plan.File.From)
		if err != nil {
			return err
		}
		baseManifest, err := store.Resolve(ctx, from)
		if err != nil {
			return fmt.Errorf("resolve base %s: %w", from, err)
		}
		baseName, err = ensureLinuxBaseImageWindows(ctx, store, baseManifest, homeDir, log)
		if err != nil {
			return err
		}
		baseDigest = baseManifest.Digest
		base, err = image.Load(home.ImageDir(homeDir, baseName))
		if err != nil {
			return fmt.Errorf("load base image: %w", err)
		}
	}
	if base.Config.OS != "linux" {
		return fmt.Errorf("base image %s is %s/%s, not linux", baseName, base.Config.OS, base.Config.Arch)
	}
	if base.Config.Arch == "" || base.Config.Arch != runtime.GOARCH {
		return fmt.Errorf("base image is linux/%s; this host builds linux/%s", base.Config.Arch, runtime.GOARCH)
	}
	if !base.IsRootfs() {
		return fmt.Errorf("base image %s is not a Linux rootfs image", baseName)
	}

	secretTargets := map[string]string{}
	for _, secret := range plan.File.Build.Secrets {
		secretTargets[secret.ID] = secret.Target
	}
	secretSpecs, err := buildSecretSpecs(plan, secretSources)
	if err != nil {
		return err
	}
	memory, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
	if err != nil {
		return fmt.Errorf("resources.memory: %w", err)
	}
	network := plan.File.Build.Network
	if network == "" {
		network = "none"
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
		})
	}

	var index cache.Store
	var stepCache cache.StepCache
	var snapshotter linuxWindowsRootfsSnapshotter
	if cacheEnabled {
		storeIndex, err := cache.NewLocalStore(filepath.Join(homeDir, "cache", "build", "index"))
		if err != nil {
			return err
		}
		index = storeIndex
		snapshotter = linuxWindowsRootfsSnapshotter{homeDir: homeDir, store: store, log: log}
		stepCache = cache.StepCache{Store: index, Snapshots: snapshotter}
	}

	runName := "build-" + suffix
	committedName := "build-committed-" + suffix
	finished := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = pacaRuntime.Remove(homeDir, runName, true)
			_ = os.RemoveAll(home.ImageDir(homeDir, committedName))
		case <-finished:
		}
	}()
	defer close(finished)
	succeeded := false
	activeRun := false
	defer func() {
		if succeeded || !options.Keep {
			_ = pacaRuntime.Remove(homeDir, runName, true)
			return
		}
		if activeRun {
			fmt.Fprintf(log, "paca: kept failed build VM %q; inspect with `paca exec %s -- <command>` and remove with `paca rm --force %s`\n", runName, runName, runName)
		}
	}()

	startRun := func(imageName string) error {
		_, err := pacaRuntime.Create(homeDir, imageName, pacaRuntime.CreateOptions{
			Name:          runName,
			Network:       network,
			NoImagePolicy: true,
			RootfsMode:    "copy",
			CPUCount:      plan.File.Resources.CPU,
			MemoryMiB:     memory,
			Shares:        cacheShares,
			Secrets:       secretSpecs,
		})
		return err
	}
	discardRun := func() error {
		if !activeRun {
			return nil
		}
		if err := pacaRuntime.Remove(homeDir, runName, true); err != nil {
			return err
		}
		activeRun = false
		return nil
	}
	imageForNextRun := baseName
	tempImages := []string{}
	materializeSnapshot := func(digest artifact.Digest) (string, error) {
		name := fmt.Sprintf(".paca-cache-restore-%s-%d", suffix, len(tempImages))
		dir := home.ImageDir(homeDir, name)
		if err := snapshotter.Restore(ctx, digest, dir); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
		tempImages = append(tempImages, name)
		return name, nil
	}
	defer func() {
		for _, name := range tempImages {
			_ = os.RemoveAll(home.ImageDir(homeDir, name))
		}
	}()

	parent := baseDigest
	dirty := false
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
			if !activeRun {
				dirty = false
			} else if digest, err := snapshotter.Snapshot(ctx, home.RunDir(homeDir, runName)); err != nil {
				fmt.Fprintf(log, "    %s: cannot snapshot before cache lookup: %v\n", stepPrefix(index, total), err)
			} else {
				parent = digest
				dirty = false
			}
		}
		key, keyErr := linuxWindowsStepKey(parent, step, plan, secretSources, homeDir)
		if keyErr != nil {
			cacheable = false
			fmt.Fprintf(log, "    %s: cache key: %v\n", stepPrefix(index, total), keyErr)
		}
		if cacheable {
			entry, hit, err := stepCache.Lookup(ctx, key)
			if err != nil {
				fmt.Fprintf(log, "    %s: cache lookup: %v\n", stepPrefix(index, total), err)
			} else if hit {
				name, restoreErr := materializeSnapshot(entry.Snapshot)
				if restoreErr != nil {
					fmt.Fprintf(log, "    %s: cache restore: %v\n", stepPrefix(index, total), restoreErr)
				} else {
					if err := discardRun(); err != nil {
						return err
					}
					imageForNextRun = name
					parent = entry.Snapshot
					dirty = false
					cacheHits++
					logStepCacheHit(log, index, total, entry.Snapshot)
					continue
				}
			}
			logStepCacheMiss(log, index, total)
		}
		if !activeRun {
			if err := startRun(imageForNextRun); err != nil {
				return err
			}
			activeRun = true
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
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("build cancelled: %w", err)
	}

	var built image.Image
	if activeRun {
		if err := pacaRuntime.Commit(homeDir, runName, committedName, true); err != nil {
			return err
		}
		defer os.RemoveAll(home.ImageDir(homeDir, committedName))
		built, err = image.Load(home.ImageDir(homeDir, committedName))
		if err != nil {
			return fmt.Errorf("load committed image: %w", err)
		}
	} else if imageForNextRun != baseName {
		built, err = image.Load(home.ImageDir(homeDir, imageForNextRun))
		if err != nil {
			return fmt.Errorf("load cached image: %w", err)
		}
	} else {
		if err := startRun(imageForNextRun); err != nil {
			return err
		}
		activeRun = true
		if err := pacaRuntime.Commit(homeDir, runName, committedName, true); err != nil {
			return err
		}
		defer os.RemoveAll(home.ImageDir(homeDir, committedName))
		built, err = image.Load(home.ImageDir(homeDir, committedName))
		if err != nil {
			return fmt.Errorf("load committed image: %w", err)
		}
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
	logBuildSummary(log, totalSteps, cacheHits, executed, time.Since(buildStart))
	succeeded = true
	reportBuildResult(options.outputWriter(), out, digest, localName)
	return nil
}

func validateLinuxBuildWindows(plan pacafile.Plan, secretSources map[string]string, homeDirs ...string) error {
	if plan.Platform.OS != "linux" {
		return fmt.Errorf("the Linux builder only builds Linux guests, got %s", plan.Platform.OS)
	}
	if runtime.GOARCH != "amd64" {
		return fmt.Errorf("Linux guests on Windows HCS are amd64 only, host is %s", runtime.GOARCH)
	}
	if plan.Platform.Arch != "" && plan.Platform.Arch != runtime.GOARCH {
		return fmt.Errorf("Linux guest is %s, host is %s", plan.Platform.Arch, runtime.GOARCH)
	}
	switch plan.File.Build.Network {
	case "", "none":
	default:
		return fmt.Errorf("build.network %q is not supported for Linux guests on Windows yet; use none", plan.File.Build.Network)
	}
	if plan.File.Build.VTPM {
		return errors.New("build.vtpm is only supported for Windows guests")
	}
	seenCaches := map[string]bool{}
	seenTargets := map[string]bool{}
	for _, declared := range plan.File.Build.Caches {
		if declared.ID == "" {
			return errors.New("build.caches entries need an id")
		}
		for _, r := range declared.ID {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
				return fmt.Errorf("cache id %q must contain only letters, digits, '.', '_' or '-'", declared.ID)
			}
		}
		idKey := strings.ToLower(declared.ID)
		if seenCaches[idKey] {
			return fmt.Errorf("duplicate cache id %q", declared.ID)
		}
		seenCaches[idKey] = true
		target := declared.Target
		if !strings.HasPrefix(target, "/") {
			return fmt.Errorf("cache %q target must be an absolute Linux path: %s", declared.ID, target)
		}
		for _, segment := range strings.Split(target, "/") {
			if segment == ".." {
				return fmt.Errorf("cache %q target must not contain '..': %s", declared.ID, target)
			}
		}
		cleaned := path.Clean(target)
		if cleaned == "/" || cleaned == "." || cleaned == ".." {
			return fmt.Errorf("cache %q target is not allowed: %s", declared.ID, target)
		}
		for _, reserved := range []string{"/proc", "/sys", "/dev", "/run"} {
			if cleaned == reserved || strings.HasPrefix(cleaned, reserved+"/") {
				return fmt.Errorf("cache %q target %s is reserved", declared.ID, cleaned)
			}
		}
		if seenTargets[cleaned] {
			return fmt.Errorf("duplicate cache target %s", cleaned)
		}
		seenTargets[cleaned] = true
	}
	targets := map[string]string{}
	for _, secret := range plan.File.Build.Secrets {
		spec, ok := secretSources[secret.ID]
		if !ok {
			return fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		if err := checkSecretSource(spec, homeDirs...); err != nil {
			return fmt.Errorf("secret %q: %w", secret.ID, err)
		}
		targets[secret.ID] = secret.Target
	}
	for index, step := range plan.File.Build.Steps {
		if step.Reboot != nil {
			return fmt.Errorf("step %d: reboot is not supported by the Linux builder on Windows", index+1)
		}
		if step.Copy != nil && step.Copy.Mode != "" {
			if _, err := pacafile.ParseMode(step.Copy.Mode); err != nil {
				return fmt.Errorf("step %d copy: %w", index+1, err)
			}
		}
		for _, id := range step.Secrets {
			if _, ok := targets[id]; !ok {
				return fmt.Errorf("step %d: unknown secret %q", index+1, id)
			}
			if _, ok := secretSources[id]; !ok {
				return fmt.Errorf("secret %q has no --secret source", id)
			}
		}
	}
	return nil
}

type linuxWindowsRootfsSnapshotter struct {
	homeDir string
	store   artifact.Store
	log     io.Writer
}

// Snapshot exports the running guest rootfs as a normalized streamed rootfs
// image and stores it in the local artifact store. The run keeps running so a
// cache save does not interrupt the build.
func (s linuxWindowsRootfsSnapshotter) Snapshot(ctx context.Context, runDir string) (artifact.Digest, error) {
	runName := filepath.Base(runDir)
	runImage, err := image.Load(runDir)
	if err != nil {
		return "", fmt.Errorf("load run image: %w", err)
	}
	rawDir, err := os.MkdirTemp(s.homeDir, ".cache-snapshot-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(rawDir)
	rawPath := filepath.Join(rawDir, "rootfs.tar")
	if err := pacaRuntime.ExportLinuxRootfsTar(s.homeDir, runName, rawPath); err != nil {
		return "", err
	}
	tempName := fmt.Sprintf(".paca-cache-snap-%d", time.Now().UnixNano())
	imported, err := image.Import(s.homeDir, image.ImportOptions{
		Name:      tempName,
		OS:        runImage.Config.OS,
		Arch:      runImage.Config.Arch,
		Boot:      "rootfs",
		CPUCount:  runImage.Config.CPUCount,
		MemoryMiB: int(runImage.Config.MemorySize >> 20),
		RootfsTar: rawPath,
		Force:     true,
	})
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(imported.Dir)
	for _, name := range []string{"config.json", "agent.json"} {
		data, readErr := os.ReadFile(filepath.Join(runDir, name))
		if readErr != nil {
			continue
		}
		if writeErr := os.WriteFile(filepath.Join(imported.Dir, name), data, 0o644); writeErr != nil {
			return "", writeErr
		}
	}
	snapshotImage, err := image.Load(imported.Dir)
	if err != nil {
		return "", err
	}
	digest, err := image.SaveWithOptions(ctx, snapshotImage, artifact.Reference{Scheme: "paca", Name: "cache/rootfs"}, s.store, image.SaveOptions{
		Annotations: map[string]string{"org.paca.cache.kind": "rootfs-full"},
		Log:         func(message string) { fmt.Fprintln(s.log, message) },
	})
	if err != nil {
		return "", err
	}
	return digest, nil
}

// Restore materializes a cached rootfs snapshot as a streamed local image
// directory that a new HCS Linux run can boot from.
func (s linuxWindowsRootfsSnapshotter) Restore(ctx context.Context, snapshot artifact.Digest, directory string) error {
	manifest, err := s.store.GetManifest(ctx, snapshot)
	if err != nil {
		return err
	}
	_, err = image.MaterializeStreamed(ctx, manifest, filepath.Base(directory), directory, true, s.store, nil)
	return err
}

func linuxWindowsStepKey(parent artifact.Digest, step pacafile.Step, plan pacafile.Plan, secretSources map[string]string, homeDirs ...string) (cache.Key, error) {
	normalized, err := normalizeBuildStep(plan, step)
	if err != nil {
		return cache.Key{}, err
	}
	stepDigest, err := cache.DigestJSON(normalized)
	if err != nil {
		return cache.Key{}, err
	}
	inputs, err := stepInputs(plan, step, secretSources, homeDirs...)
	if err != nil {
		return cache.Key{}, err
	}
	arch := plan.Platform.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	return cache.Key{
		Parent:   parent,
		Step:     stepDigest,
		Platform: "linux/" + arch,
		Builder:  windowsHCSLinuxBuilderVersion,
		Inputs:   inputs,
	}, nil
}

func ensureLinuxBaseImageWindows(ctx context.Context, store artifact.Store, manifest artifact.Manifest, homeDir string, log io.Writer) (string, error) {
	name := ".paca-base-" + manifest.Digest.Hex()
	directory := home.ImageDir(homeDir, name)
	valid := func() bool {
		base, err := image.Load(directory)
		if err != nil || base.Source == nil || base.Source.Digest != manifest.Digest.String() {
			return false
		}
		if !base.IsRootfs() {
			return false
		}
		layers, err := base.RootfsLayers()
		return err == nil && len(layers) > 0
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
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &overlapped); err != nil {
		return "", err
	}
	defer windows.UnlockFileEx(windows.Handle(lock.Fd()), 0, 1, 0, &overlapped)
	if valid() {
		return name, nil
	}
	if _, err := image.MaterializeLocal(ctx, manifest, name, directory, true, store, func(message string) {
		fmt.Fprintln(log, message)
	}); err != nil {
		return "", err
	}
	return name, nil
}
