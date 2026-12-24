//go:build windows

package build

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	pacaRuntime "rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

// Execute builds a Windows Paca image from a Pacafile. It boots a
// differencing clone of the prepared base VHDX, runs each step through the
// HvSocket agent, commits the disk, and saves the result as a Paca artifact.
func Execute(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, cacheEnabled, push bool, options Options) error {
	if plan.Platform.OS == "linux" {
		return executeLinuxBuildWindows(plan, homeDir, secretSources, lockPath, cacheEnabled, push, options)
	}
	if plan.Platform.OS != "windows" {
		return fmt.Errorf("the windows builder only builds Windows and Linux guests, got %s", plan.Platform.OS)
	}
	if err := preflightBuild(plan, secretSources, homeDir); err != nil {
		return err
	}
	if options.Locked {
		if err := checkLockPrebuild(plan, homeDir, lockPath); err != nil {
			return err
		}
	}
	if err := validateWindowsBuild(plan, secretSources, homeDir); err != nil {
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
		scratch, err := scratchWindowsBase(ctx, plan, homeDir, suffix, log)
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
		manifest, err := store.Resolve(ctx, from)
		if err != nil {
			return fmt.Errorf("resolve base %s: %w", from, err)
		}
		baseName, err = ensureWindowsBaseImage(ctx, store, manifest, homeDir, log)
		if err != nil {
			return err
		}
		baseDigest = manifest.Digest
		base, err = image.Load(home.ImageDir(homeDir, baseName))
		if err != nil {
			return fmt.Errorf("load base image: %w", err)
		}
	}
	if base.Config.OS != "windows" {
		return fmt.Errorf("base image %s is %s/%s, not windows", baseName, base.Config.OS, base.Config.Arch)
	}
	if base.Config.Arch != "" && base.Config.Arch != goruntime.GOARCH {
		return fmt.Errorf("base image is windows/%s; this host can run windows/%s", base.Config.Arch, goruntime.GOARCH)
	}
	if base.Config.Boot != "" && base.Config.Boot != "disk" {
		return fmt.Errorf("base image has boot %q; Windows builds require boot disk", base.Config.Boot)
	}
	if base.Config.DiskFormat != "vhdx" && base.Config.DiskFormat != "" {
		return fmt.Errorf("base image has disk format %q; Windows builds require vhdx", base.Config.DiskFormat)
	}
	if base.Agent == nil {
		return fmt.Errorf("base image %s has no prepared agent marker; install paca-agent.exe as service paca-agent and run `paca image prepare`", baseName)
	}

	secretTargets := map[string]string{}
	for _, secret := range plan.File.Build.Secrets {
		secretTargets[secret.ID] = secret.Target
	}
	secretSpecs, err := buildSecretSpecs(plan, secretSources)
	if err != nil {
		return err
	}
	cacheTargets := map[string]string{}
	for _, item := range plan.File.Build.Caches {
		cacheTargets[item.ID] = item.Target
		if err := os.MkdirAll(filepath.Join(homeDir, "cache", "build", item.ID), 0o755); err != nil {
			return err
		}
	}
	memory, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
	if err != nil {
		return fmt.Errorf("resources.memory: %w", err)
	}
	cpu := plan.File.Resources.CPU
	if cpu <= 0 {
		cpu = base.Config.CPUCount
	}
	if cpu <= 0 {
		cpu = 2
	}
	if memory <= 0 {
		memory = int(base.Config.MemorySize >> 20)
	}
	if memory <= 0 {
		memory = 4096
	}
	runName := "build-" + suffix
	committedName := "build-committed-" + suffix
	network := plan.File.Build.Network
	if network == "" {
		network = "none"
	}
	vtpm := plan.File.Build.VTPM || base.Config.VTPM
	if vtpm && cacheEnabled {
		fmt.Fprintln(log, "paca: step caching is disabled for vTPM builds")
	}
	var buildCache *windowsBuildCache
	if cacheEnabled && !vtpm {
		fingerprint, err := pacaRuntime.ImageFingerprint(base.Dir)
		if err != nil {
			return err
		}
		buildCache, err = newWindowsBuildCache(homeDir, windowsCacheProfile{
			Base:        baseDigest,
			Image:       baseName,
			Fingerprint: fingerprint,
			Host:        pacaRuntime.WindowsHostIdentity(),
			Network:     "none",
			CPU:         cpu,
			MemoryMiB:   memory,
		}, log)
		if err != nil {
			return err
		}
	}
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
	defer func() {
		if succeeded || !options.Keep {
			_ = pacaRuntime.Remove(homeDir, runName, true)
			return
		}
		fmt.Fprintf(log, "paca: kept failed build VM %q; inspect with `paca exec %s -- <command>` and remove with `paca rm --force %s`\n", runName, runName, runName)
	}()

	build := &windowsBuild{
		homeDir:       homeDir,
		runName:       runName,
		baseName:      baseName,
		plan:          plan,
		secretTargets: secretTargets,
		secretSources: secretSources,
		secretSpecs:   secretSpecs,
		cacheTargets:  cacheTargets,
		log:           log,
		cpu:           cpu,
		memoryMiB:     memory,
		network:       network,
		vtpm:          vtpm,
		cache:         buildCache,
		parent:        baseDigest,
		buildStart:    buildStart,
	}
	if err := build.runSteps(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("build cancelled: %w", err)
	}
	if err := build.ensure(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("build cancelled: %w", err)
	}
	if err := pacaRuntime.Commit(homeDir, runName, committedName, true); err != nil {
		return err
	}
	defer os.RemoveAll(home.ImageDir(homeDir, committedName))
	built, err := image.Load(home.ImageDir(homeDir, committedName))
	if err != nil {
		return fmt.Errorf("load committed image: %w", err)
	}
	if vtpm && !built.Config.VTPM {
		built.Config.VTPM = true
		configData, err := json.MarshalIndent(built.Config, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(built.Dir, "config.json"), configData, 0o644); err != nil {
			return err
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
	succeeded = true
	reportBuildResult(options.outputWriter(), out, digest, localName)
	return nil
}

func validateWindowsBuild(plan pacafile.Plan, secretSources map[string]string, homeDirs ...string) error {
	if plan.Platform.OS != "windows" {
		return fmt.Errorf("the windows builder only builds Windows guests, got %s", plan.Platform.OS)
	}
	if plan.Platform.Arch != "" && plan.Platform.Arch != goruntime.GOARCH {
		return fmt.Errorf("Windows guest is %s, host is %s", plan.Platform.Arch, goruntime.GOARCH)
	}
	switch plan.File.Build.Network {
	case "", "none", "nat":
	default:
		return fmt.Errorf("build.network %q is not supported for Windows guests; use none or nat", plan.File.Build.Network)
	}
	if plan.File.Build.User != "" {
		return fmt.Errorf("guest user selection is not supported on Windows yet")
	}
	for index, step := range plan.File.Build.Steps {
		if step.Reboot != nil {
			return fmt.Errorf("step %d: reboot is not supported by the Windows builder yet", index+1)
		}
		if step.User != "" {
			return fmt.Errorf("step %d: guest user selection is not supported on Windows yet", index+1)
		}
		if step.Copy != nil {
			if step.Copy.Mode != "" {
				return fmt.Errorf("step %d: copy.mode is not supported on Windows", index+1)
			}
			if step.Copy.Owner != "" {
				return fmt.Errorf("step %d: copy.owner is not supported on Windows", index+1)
			}
		}
		for _, id := range step.Secrets {
			if _, ok := secretSources[id]; !ok {
				return fmt.Errorf("secret %q has no --secret source", id)
			}
		}
	}
	for _, secret := range plan.File.Build.Secrets {
		spec, ok := secretSources[secret.ID]
		if !ok {
			return fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		if err := checkSecretSource(spec, homeDirs...); err != nil {
			return fmt.Errorf("secret %q: %w", secret.ID, err)
		}
	}
	return nil
}

// ensureWindowsBaseImage materializes a base artifact once and reuses it for
// later builds under a hidden name that `paca image list` skips.
func ensureWindowsBaseImage(ctx context.Context, store artifact.Store, manifest artifact.Manifest, homeDir string, log io.Writer) (string, error) {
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
		return base.Agent != nil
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
	if _, err := image.Materialize(ctx, manifest, name, directory, true, store, func(message string) {
		fmt.Fprintln(log, message)
	}); err != nil {
		return "", err
	}
	return name, nil
}

type windowsBuild struct {
	homeDir        string
	runName        string
	baseName       string
	plan           pacafile.Plan
	secretTargets  map[string]string
	secretSources  map[string]string
	secretSpecs    []run.SecretSpec
	cacheTargets   map[string]string
	log            io.Writer
	cpu            int
	memoryMiB      int
	network        string
	vtpm           bool
	cache          *windowsBuildCache
	parent         artifact.Digest
	parentSnapshot *windowsCacheSnapshotRecord
	dirty          bool
	runActive      bool
	buildStart     time.Time

	ensureRunFunc       func(context.Context) error
	executeStepFunc     func(int, pacafile.Step) error
	captureSnapshotFunc func(context.Context, artifact.Digest) (windowsCacheSnapshotRecord, error)
	discardRunFunc      func(context.Context) error
}

func (b *windowsBuild) executeStep(index int, step pacafile.Step) error {
	total := stepTotal(b.plan, index)
	if err := b.stageCaches(step); err != nil {
		return fmt.Errorf("%s cache: %w", stepPrefix(index, total), err)
	}
	cleanup, err := stageWindowsSecrets(b.homeDir, b.runName, step.Secrets, b.secretTargets, b.secretSources, b.log)
	if err != nil {
		return fmt.Errorf("%s secrets: %w", stepPrefix(index, total), err)
	}
	stepErr := runBuildStep(b.homeDir, b.runName, b.plan, step, index, total, b.log)
	if cleanup != nil {
		if cleanupErr := cleanup(); stepErr == nil && cleanupErr != nil {
			stepErr = fmt.Errorf("%s secret cleanup: %w", stepPrefix(index, total), cleanupErr)
		}
	}
	if stepErr != nil {
		return stepErr
	}
	if err := b.syncCachesOut(step); err != nil {
		return fmt.Errorf("%s cache sync: %w", stepPrefix(index, total), err)
	}
	return nil
}

func (b *windowsBuild) cacheDir(id string) string {
	return filepath.Join(b.homeDir, "cache", "build", id)
}

func (b *windowsBuild) stageCaches(step pacafile.Step) error {
	for _, id := range step.Caches {
		target, ok := b.cacheTargets[id]
		if !ok {
			return fmt.Errorf("unknown cache %q", id)
		}
		dir := b.cacheDir(id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := pacaRuntime.Copy(b.homeDir, dir, b.runName+":"+target, 0); err != nil {
			return fmt.Errorf("copy cache %s into guest: %w", id, err)
		}
	}
	return nil
}

func (b *windowsBuild) syncCachesOut(step pacafile.Step) error {
	for _, id := range step.Caches {
		target, ok := b.cacheTargets[id]
		if !ok {
			return fmt.Errorf("unknown cache %q", id)
		}
		dir := b.cacheDir(id)
		if err := pacaRuntime.Copy(b.homeDir, b.runName+":"+target, dir, 0); err != nil {
			return fmt.Errorf("copy cache %s out of guest: %w", id, err)
		}
	}
	return nil
}

func stageWindowsSecrets(homeDir, runName string, ids []string, targets, sources map[string]string, log io.Writer) (func() error, error) {
	for _, id := range ids {
		if _, ok := targets[id]; !ok {
			return nil, fmt.Errorf("unknown secret %q", id)
		}
		if _, ok := sources[id]; !ok {
			return nil, fmt.Errorf("secret %q has no --secret source", id)
		}
	}
	_ = log
	return nil, nil
}

func removeWindowsGuestPath(homeDir, runName, target string) error {
	script := "Remove-Item -LiteralPath '" + windowsBuildPSQuote(target) + "' -Force -ErrorAction SilentlyContinue"
	var stderr strings.Builder
	status, err := pacaRuntime.Exec(homeDir, runName, pacaRuntime.ExecOptions{
		Command: []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script},
		Timeout: 60 * time.Second,
		Stderr:  &stderr,
	})
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("remove secret failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func windowsBuildPSQuote(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}
