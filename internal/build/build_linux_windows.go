//go:build windows

package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	pacaRuntime "rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

// executeLinuxBuildWindows builds a Linux rootfs Paca image through an HCS
// Linux guest. The base rootfs layers are extracted inside the guest, steps run
// through the product agent, and the committed rootfs is streamed back as a
// rootfs layer artifact without extracting symlinks or modes on NTFS.
func executeLinuxBuildWindows(plan pacafile.Plan, homeDir string, secretSources map[string]string, lockPath string, cacheEnabled, push bool, options Options) error {
	if err := validateLinuxBuildWindows(plan, secretSources); err != nil {
		return err
	}
	log := options.logWriter()
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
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
	if cacheEnabled {
		fmt.Fprintln(log, "paca: step caching is disabled for Linux builds on Windows")
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	baseName, err := ensureLinuxBaseImageWindows(ctx, store, baseManifest, homeDir, log)
	if err != nil {
		return err
	}
	base, err := image.Load(home.ImageDir(homeDir, baseName))
	if err != nil {
		return fmt.Errorf("load base image: %w", err)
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
	memory, err := pacafile.ParseMemoryMiB(string(plan.File.Resources.Memory))
	if err != nil {
		return fmt.Errorf("resources.memory: %w", err)
	}
	network := plan.File.Build.Network
	if network == "" {
		network = "none"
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
	if _, err := pacaRuntime.Create(homeDir, baseName, pacaRuntime.CreateOptions{
		Name:       runName,
		Network:    network,
		RootfsMode: "copy",
		CPUCount:   plan.File.Resources.CPU,
		MemoryMiB:  memory,
	}); err != nil {
		return err
	}
	defer func() { _ = pacaRuntime.Remove(homeDir, runName, true) }()

	for index, step := range plan.File.Build.Steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("build cancelled: %w", err)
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
	out, err := artifact.ParseReference(plan.Target)
	if err != nil {
		return err
	}
	saveOptions := image.SaveOptions{
		Log:         func(message string) { fmt.Fprintln(log, message) },
		Annotations: buildAnnotations(plan, baseManifest.Digest, contextDigest),
		Agent:       outputAgent(built),
	}
	digest, err := image.SaveWithOptions(ctx, built, out, store, saveOptions)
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
		fmt.Fprintf(options.outputWriter(), "pushed %s\n", pushed)
	}
	builder, builderVersion := builderProvenance(plan)
	if err := pacafile.WriteLock(lockPath, pacafile.Lock{
		APIVersion:     pacafile.APIVersion,
		Base:           baseManifest.Digest.String(),
		Output:         digest.String(),
		Builder:        builder,
		BuilderVersion: builderVersion,
		Context:        contextDigest.String(),
		BuiltAt:        time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		return err
	}
	fmt.Fprintf(options.outputWriter(), "built %s\n", digest)
	return nil
}

func validateLinuxBuildWindows(plan pacafile.Plan, secretSources map[string]string) error {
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
	if len(plan.File.Build.Caches) > 0 {
		return errors.New("build.caches are not supported by the Linux builder on Windows yet")
	}
	targets := map[string]string{}
	for _, secret := range plan.File.Build.Secrets {
		spec, ok := secretSources[secret.ID]
		if !ok {
			return fmt.Errorf("secret %q has no --secret source", secret.ID)
		}
		if err := checkSecretSource(spec); err != nil {
			return fmt.Errorf("secret %q: %w", secret.ID, err)
		}
		targets[secret.ID] = secret.Target
	}
	for index, step := range plan.File.Build.Steps {
		if step.Reboot != nil {
			return fmt.Errorf("step %d: reboot is not supported by the Linux builder on Windows", index)
		}
		if step.Copy != nil && step.Copy.Mode != "" {
			if _, err := pacafile.ParseMode(step.Copy.Mode); err != nil {
				return fmt.Errorf("step %d copy: %w", index, err)
			}
		}
		for _, id := range step.Secrets {
			if _, ok := targets[id]; !ok {
				return fmt.Errorf("step %d: unknown secret %q", index, id)
			}
			if _, ok := secretSources[id]; !ok {
				return fmt.Errorf("secret %q has no --secret source", id)
			}
		}
	}
	return nil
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
