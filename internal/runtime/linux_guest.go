package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
)

// guestEnvironment is the default PATH for a Linux guest command.
func guestEnvironment() map[string]string {
	return map[string]string{"PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
}

func parseEnv(values []string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	env := make(map[string]string, len(values))
	for _, value := range values {
		key, val, ok := strings.Cut(value, "=")
		if ok && key != "" {
			env[key] = val
		}
	}
	return env
}

func execRequest(img image.Image, options RunOptions, command []string) protocol.ExecRequest {
	if len(command) == 0 && img.Config.Process != nil {
		command = append(command, img.Config.Process.Entrypoint...)
		command = append(command, img.Config.Process.Cmd...)
	}
	if len(command) == 0 {
		command = []string{"/bin/sh"}
	}
	request := protocol.ExecRequest{Command: command, User: options.User, Cwd: options.Cwd}
	if img.Config.Process != nil {
		if request.User == "" {
			request.User = img.Config.Process.User
		}
		if request.Cwd == "" {
			request.Cwd = img.Config.Process.WorkingDir
		}
		request.Environment = parseEnv(img.Config.Process.Env)
	}
	if request.Environment == nil {
		request.Environment = map[string]string{}
	}
	for key, value := range parseEnv(options.Env) {
		request.Environment[key] = value
	}
	if _, ok := request.Environment["PATH"]; !ok {
		request.Environment["PATH"] = guestEnvironment()["PATH"]
	}
	return request
}

func validateLinuxLimits(cpu, memoryMiB int) error {
	if cpu > 0 && cpu > runtime.NumCPU() {
		return fmt.Errorf("cpu limit %d exceeds this host's %d CPUs", cpu, runtime.NumCPU())
	}
	if memoryMiB > 0 && memoryMiB < 128 {
		return fmt.Errorf("memory limit %d MiB is below the 128 MiB minimum", memoryMiB)
	}
	return nil
}

// validateLinuxRootfsImage checks the host-independent contract for a Linux
// rootfs guest: Linux OS, rootfs boot layout, and host architecture.
func validateLinuxRootfsImage(img image.Image) error {
	if img.Config.OS != "linux" {
		return fmt.Errorf("image %s is %s/%s; this host runs Linux rootfs guests, not %s",
			img.Name, img.Config.OS, img.Config.Arch, img.Config.OS)
	}
	if !img.IsRootfs() {
		return fmt.Errorf("%s is a Linux disk image; this host runs Linux rootfs images", img.Name)
	}
	if img.Config.Arch == "" {
		return fmt.Errorf("%s has no guest architecture in its config", img.Name)
	}
	if img.Config.Arch != runtime.GOARCH {
		return fmt.Errorf("image %s is linux/%s; this %s host can only run linux/%s rootfs guests (emulation is not supported)",
			img.Name, img.Config.Arch, runtime.GOARCH, runtime.GOARCH)
	}
	return nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func copyImageMetadata(source, destination string) error {
	for _, name := range []string{"config.json", "agent.json", "policy.yaml", "manifest.json", "source.json"} {
		data, err := os.ReadFile(filepath.Join(source, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(destination, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// linuxRun reports whether the named run is a Linux guest.
//
//nolint:unused // called by the darwin and windows runtime transitions
func linuxRun(homeDir, name string) bool {
	state, err := Find(homeDir, name)
	if err != nil {
		return false
	}
	img, err := image.Load(state.ImageDirectory)
	return err == nil && img.Config.OS == "linux"
}
