package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/internal/secretstore"
)

func sessionCommand(command string, args []string) {
	var err error
	switch command {
	case "run":
		err = runCommand(args)
	case "create":
		err = createCommand(args)
	case "exec":
		err = execCommand(args)
	case "cp":
		err = cpCommand(args)
	case "stop":
		err = stopCommand(args)
	case "rm":
		err = removeCommand(args)
	case "ps", "list":
		err = psCommand(command == "list", args)
	case "gc":
		err = gcCommand(args)
	case "ip":
		err = ipCommand(args)
	case "network":
		err = networkCommand(args)
	case "capabilities":
		err = capabilitiesCommand(args)
	case "__vmhost":
		err = vmhostCommand(args)
	case "pool", "__poolfill":
		err = platformSessionCommand(command, args)
	default:
		err = fmt.Errorf("unknown command %q", command)
	}
	if err != nil {
		fail(err)
	}
}

func capabilitiesCommand(args []string) error {
	asJSON := false
	for _, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown option %q", arg)
		default:
			return errors.New("usage: paca capabilities [--json]")
		}
	}
	caps := runtime.HostCapabilities()
	if asJSON {
		data, err := json.MarshalIndent(caps, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	fmt.Printf("backend    %s\n", caps.Backend)
	fmt.Printf("host       %s/%s, %d CPUs, %s memory\n",
		caps.OS, caps.Arch, caps.CPUs, humanBytes(int64(caps.MemoryBytes)))
	if caps.MaxGuests > 0 {
		guests := "guests"
		switch caps.Backend {
		case "vz":
			guests = "macOS/Linux guests"
			if caps.Windows {
				guests = "macOS/Windows/Linux guests"
			}
		case "hcs":
			guests = "Windows/Linux guests"
		}
		fmt.Printf("guests     %d concurrent %s\n", caps.MaxGuests, guests)
	} else {
		fmt.Printf("guests     no fixed limit\n")
	}
	fmt.Printf("network    %s\n", strings.Join(caps.Network, ", "))
	fmt.Printf("limits     %v (cpu, memory)\n", caps.Limits)
	fmt.Printf("services   %v\n", caps.Services)
	fmt.Printf("root       %v\n", caps.Root)
	fmt.Printf("warm pool  %v\n", caps.Pool)
	if caps.Snapshot {
		fmt.Printf("snapshots  %v\n", caps.Snapshot)
	}
	if caps.VTPM {
		fmt.Printf("vtpm       %v\n", caps.VTPM)
	}
	if caps.Linux {
		fmt.Printf("linux      %v\n", caps.Linux)
	}
	if caps.Windows {
		fmt.Printf("windows    %v\n", caps.Windows)
	}
	return nil
}

func nextValue(args []string, index *int, name string) error {
	if *index+1 >= len(args) {
		return fmt.Errorf("%s needs a value", name)
	}
	*index++
	return nil
}

func optionValue(args []string, index *int, name string) (string, error) {
	arg := args[*index]
	if strings.HasPrefix(arg, name+"=") {
		return strings.TrimPrefix(arg, name+"="), nil
	}
	if err := nextValue(args, index, name); err != nil {
		return "", err
	}
	return args[*index], nil
}

func optionIntValue(args []string, index *int, name string) (int, error) {
	raw, err := optionValue(args, index, name)
	if err != nil {
		return 0, err
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return value, nil
}

func optionBoolValue(args []string, index *int, name string) (bool, error) {
	arg := args[*index]
	if strings.HasPrefix(arg, name+"=") {
		value, err := strconv.ParseBool(strings.TrimPrefix(arg, name+"="))
		if err != nil {
			return false, fmt.Errorf("%s needs a boolean: %w", name, err)
		}
		return value, nil
	}
	return true, nil
}

func terminalStdin() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// imageCommitCommand is identical on every platform.
func imageCommitCommand(args []string) {
	var homePath string
	var force bool
	var values []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--force":
			force = true
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				fail(err)
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			values = append(values, args[i])
		}
	}
	if len(values) != 2 {
		fail(errors.New("usage: paca image commit <run> <image> [--force]"))
	}
	dir, err := homeDir(homePath)
	if err != nil {
		fail(err)
	}
	if err := runtime.Commit(dir, values[0], values[1], force); err != nil {
		fail(err)
	}
	fmt.Printf("committed %s to image %s\n", values[0], values[1])
}

type createParseState struct {
	Image    string
	HomePath string
	Options  runtime.CreateOptions
}

type createFlagHandler func(args []string, index *int, state *createParseState) (bool, error)

func parseCreateArgs(args []string, defaultBoot int, extra createFlagHandler) (createParseState, error) {
	var state createParseState
	boot := defaultBoot
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--name" || strings.HasPrefix(arg, "--name="):
			value, err := optionValue(args, &i, "--name")
			if err != nil {
				return state, err
			}
			state.Options.Name = value
		case arg == "--network" || strings.HasPrefix(arg, "--network="):
			value, err := optionValue(args, &i, "--network")
			if err != nil {
				return state, err
			}
			state.Options.Network = value
		case arg == "--policy" || strings.HasPrefix(arg, "--policy="):
			value, err := optionValue(args, &i, "--policy")
			if err != nil {
				return state, err
			}
			state.Options.Policies = append(state.Options.Policies, value)
		case arg == "--no-image-policy" || strings.HasPrefix(arg, "--no-image-policy="):
			value, err := optionBoolValue(args, &i, "--no-image-policy")
			if err != nil {
				return state, err
			}
			state.Options.NoImagePolicy = value
		case arg == "--boot-timeout" || strings.HasPrefix(arg, "--boot-timeout="):
			value, err := optionIntValue(args, &i, "--boot-timeout")
			if err != nil {
				return state, err
			}
			boot = value
		case arg == "--memory" || strings.HasPrefix(arg, "--memory="):
			value, err := optionIntValue(args, &i, "--memory")
			if err != nil {
				return state, err
			}
			state.Options.MemoryMiB = value
		case arg == "--cpu" || strings.HasPrefix(arg, "--cpu="):
			value, err := optionIntValue(args, &i, "--cpu")
			if err != nil {
				return state, err
			}
			state.Options.CPUCount = value
		case arg == "--secret" || strings.HasPrefix(arg, "--secret="):
			value, err := optionValue(args, &i, "--secret")
			if err != nil {
				return state, err
			}
			id, source, target, err := secretstore.ParseMountSpec(value)
			if err != nil {
				return state, err
			}
			state.Options.Secrets = append(state.Options.Secrets, run.SecretSpec{ID: id, Source: source, Target: target})
		case arg == "--secret-file" || strings.HasPrefix(arg, "--secret-file="):
			value, err := optionValue(args, &i, "--secret-file")
			if err != nil {
				return state, err
			}
			secrets, err := appendRuntimeSecretFile(value, state.Options.Secrets)
			if err != nil {
				return state, err
			}
			state.Options.Secrets = secrets
		case arg == "--share" || strings.HasPrefix(arg, "--share="):
			value, err := optionValue(args, &i, "--share")
			if err != nil {
				return state, err
			}
			share, err := parseShare(value, len(state.Options.Shares))
			if err != nil {
				return state, err
			}
			state.Options.Shares = append(state.Options.Shares, share)
		case arg == "--publish" || strings.HasPrefix(arg, "--publish="):
			value, err := optionValue(args, &i, "--publish")
			if err != nil {
				return state, err
			}
			state.Options.Publish = append(state.Options.Publish, value)
		case arg == "--kernel" || strings.HasPrefix(arg, "--kernel="):
			value, err := optionValue(args, &i, "--kernel")
			if err != nil {
				return state, err
			}
			state.Options.Kernel = value
		case arg == "--initramfs" || strings.HasPrefix(arg, "--initramfs="):
			value, err := optionValue(args, &i, "--initramfs")
			if err != nil {
				return state, err
			}
			state.Options.Initramfs = value
		case arg == "--agent" || strings.HasPrefix(arg, "--agent="):
			value, err := optionValue(args, &i, "--agent")
			if err != nil {
				return state, err
			}
			state.Options.AgentPath = value
		case arg == "--rootfs" || strings.HasPrefix(arg, "--rootfs="):
			value, err := optionValue(args, &i, "--rootfs")
			if err != nil {
				return state, err
			}
			state.Options.RootfsMode = value
		case arg == "--home" || strings.HasPrefix(arg, "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return state, err
			}
			state.HomePath = value
		case strings.HasPrefix(arg, "-"):
			if extra != nil {
				handled, err := extra(args, &i, &state)
				if err != nil {
					return state, err
				}
				if handled {
					continue
				}
			}
			return state, fmt.Errorf("unknown option %q", arg)
		default:
			if state.Image != "" {
				return state, errors.New("usage: paca create <image> [--name <name>]")
			}
			state.Image = arg
		}
	}
	if state.Image == "" {
		return state, errors.New("usage: paca create <image> [--name <name>]")
	}
	state.Options.BootTimeout = time.Duration(boot) * time.Second
	return state, nil
}

func finishCreate(state createParseState) error {
	dir, err := homeDir(state.HomePath)
	if err != nil {
		return err
	}
	created, err := runtime.Create(dir, state.Image, state.Options)
	if err != nil {
		return err
	}
	switch {
	case created.PoolSlot != "":
		fmt.Printf("created %s (pid %d, image %s, warm pool %s)\n", created.Name, created.PID, created.Image, created.PoolSlot)
	case created.Snapshot != "":
		fmt.Printf("created %s (pid %d, image %s, snapshot %s)\n", created.Name, created.PID, created.Image, created.Snapshot)
	default:
		fmt.Printf("created %s (pid %d, image %s)\n", created.Name, created.PID, created.Image)
	}
	for _, share := range created.Shares {
		if share.Tag == "paca-root" {
			continue
		}
		mode := ""
		if share.ReadOnly {
			mode = " (read-only)"
		}
		fmt.Printf("share   %s%s %s -> %s\n", share.Tag, mode, share.HostPath, share.MountPoint)
	}
	for _, secret := range created.Secrets {
		fmt.Printf("secret  %s -> %s (read-only)\n", secret.ID, secret.Target)
	}
	fmt.Printf("exec    paca exec %s -- <command>\n", created.Name)
	return nil
}

func execCommand(args []string) error {
	var (
		name, cwd, user, homePath string
		env                       []string
		timeout                   = 600
		command                   []string
		useStdin                  bool
	)
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			command = append(command, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(args[i], "-") {
			if name == "" {
				name = args[i]
				continue
			}
			command = append(command, args[i])
			continue
		}
		switch {
		case args[i] == "--cwd" || strings.HasPrefix(args[i], "--cwd="):
			value, err := optionValue(args, &i, "--cwd")
			if err != nil {
				return err
			}
			cwd = value
		case args[i] == "--user" || strings.HasPrefix(args[i], "--user="):
			value, err := optionValue(args, &i, "--user")
			if err != nil {
				return err
			}
			user = value
		case args[i] == "--env" || strings.HasPrefix(args[i], "--env="):
			value, err := optionValue(args, &i, "--env")
			if err != nil {
				return err
			}
			env = append(env, value)
		case args[i] == "--timeout" || strings.HasPrefix(args[i], "--timeout="):
			value, err := optionIntValue(args, &i, "--timeout")
			if err != nil {
				return err
			}
			timeout = value
		case args[i] == "--stdin":
			useStdin = true
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		default:
			return fmt.Errorf("unknown option %q", args[i])
		}
	}
	if name == "" || len(command) == 0 {
		return errors.New("usage: paca exec <run> [--cwd <path>] [--user <user>] [--env K=V]... -- <command>")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	var stdin interface{ Read([]byte) (int, error) }
	if useStdin || terminalStdin() {
		stdin = os.Stdin
	}
	status, err := runExec(dir, name, runtime.ExecOptions{
		Command: command, Cwd: cwd, User: user, Env: env,
		Timeout: time.Duration(timeout) * time.Second, Stdin: stdin,
		Stdout: os.Stdout, Stderr: os.Stderr,
	})
	if err != nil {
		return err
	}
	if status != 0 {
		os.Exit(int(status))
	}
	return nil
}

func cpCommand(args []string) error {
	var homePath string
	var paths []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			paths = append(paths, args[i])
		}
	}
	if len(paths) != 2 {
		return errors.New("usage: paca cp <host-path> <run>:<guest-path> (or the reverse)")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	return runtime.Copy(dir, paths[0], paths[1], time.Hour)
}

func stopCommand(args []string) error {
	homePath, name := "", ""
	force := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--force":
			force = true
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			if name != "" {
				return errors.New("usage: paca stop <run>")
			}
			name = args[i]
		}
	}
	if name == "" {
		return errors.New("usage: paca stop <run>")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	if err := runtime.Stop(dir, name, force); err != nil {
		return err
	}
	fmt.Printf("stopped %s\n", name)
	return nil
}

func removeCommand(args []string) error {
	homePath, name := "", ""
	force := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--force":
			force = true
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			if name != "" {
				return errors.New("usage: paca rm [--force] <run>")
			}
			name = args[i]
		}
	}
	if name == "" {
		return errors.New("usage: paca rm [--force] <run>")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	if err := runtime.Remove(dir, name, force); err != nil {
		return err
	}
	fmt.Printf("removed %s\n", name)
	return nil
}

func psCommand(list bool, args []string) error {
	homePath, asJSON := "", false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--format=json":
			asJSON = true
		case args[i] == "--format" || strings.HasPrefix(args[i], "--format="):
			value, err := optionValue(args, &i, "--format")
			if err != nil {
				return err
			}
			asJSON = value == "json"
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		}
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	entries, states, err := runtime.List(dir)
	if err != nil {
		return err
	}
	if asJSON {
		data, err := json.Marshal(entries)
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	if list {
		fmt.Printf("%-32s %-8s %-10s %s\n", "ID", "PID", "STATUS", "CREATED")
		for _, entry := range entries {
			fmt.Printf("%-32s %-8d %-10s %s\n", entry.ID, entry.PID, entry.Status, entry.Created)
		}
		return nil
	}
	if len(states) == 0 {
		fmt.Println("no runs")
		return nil
	}
	for _, state := range states {
		status := "orphan"
		if state.IsAlive() {
			status = "booting"
			if state.IsReady() {
				status = "ready"
			}
		}
		ip := "-"
		if state.GuestIP != nil {
			ip = *state.GuestIP
		}
		fmt.Printf("%s\t%s\tpid %d\t%s\t%s\t%s\n", state.Name, status, state.PID, state.Image, ip, state.CreatedAt)
	}
	return nil
}

func gcCommand(args []string) error {
	homePath, dry := "", false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--dry-run":
			dry = true
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		}
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	if err := runtime.GC(dir, dry); err != nil {
		return err
	}
	return cleanupPlatformGC(dir, dry)
}

func ipCommand(args []string) error {
	homePath, name := "", ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home" || strings.HasPrefix(args[i], "--home="):
			value, err := optionValue(args, &i, "--home")
			if err != nil {
				return err
			}
			homePath = value
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			name = args[i]
		}
	}
	if name == "" {
		return errors.New("usage: paca ip <run>")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	address, err := runtime.IP(dir, name)
	if err != nil {
		return err
	}
	fmt.Println(address)
	return nil
}

func vmhostCommand(args []string) error {
	runDir := ""
	boot := vmhostDefaultBoot
	var parentPID int32
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--run-dir" || strings.HasPrefix(args[i], "--run-dir="):
			value, err := optionValue(args, &i, "--run-dir")
			if err != nil {
				return err
			}
			runDir = value
		case args[i] == "--boot-timeout" || strings.HasPrefix(args[i], "--boot-timeout="):
			value, err := optionIntValue(args, &i, "--boot-timeout")
			if err != nil {
				return err
			}
			boot = value
		case vmhostSupportsParentPID && (args[i] == "--parent-pid" || strings.HasPrefix(args[i], "--parent-pid=")):
			value, err := optionIntValue(args, &i, "--parent-pid")
			if err != nil {
				return err
			}
			parentPID = int32(value)
		default:
			return fmt.Errorf("unknown option %q", args[i])
		}
	}
	if runDir == "" {
		return errors.New("__vmhost needs --run-dir")
	}
	return runVMHost(filepath.Clean(runDir), time.Duration(boot)*time.Second, parentPID)
}
