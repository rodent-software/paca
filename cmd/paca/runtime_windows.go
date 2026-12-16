//go:build windows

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

	"rodent.software/paca/internal/build"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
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
	case "__vmhost":
		err = vmhostCommand(args)
	case "capabilities":
		err = capabilitiesCommand(args)
	case "pool":
		err = poolCommand(args)
	case "__poolfill":
		err = poolFillCommand(args)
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
	fmt.Printf("guests     %d concurrent Windows/Linux\n", caps.MaxGuests)
	fmt.Printf("network    %s\n", strings.Join(caps.Network, ", "))
	fmt.Printf("limits     %v (cpu, memory)\n", caps.Limits)
	fmt.Printf("services   %v\n", caps.Services)
	fmt.Printf("root       %v\n", caps.Root)
	fmt.Printf("warm pool  %v\n", caps.Pool)
	fmt.Printf("snapshots  %v\n", caps.Snapshot)
	fmt.Printf("vtpm       %v\n", caps.VTPM)
	fmt.Printf("linux      %v\n", caps.Linux)
	return nil
}

func nextValue(args []string, index *int, name string) error {
	if *index+1 >= len(args) {
		return fmt.Errorf("%s needs a value", name)
	}
	*index++
	return nil
}

func imagePrepareCommand(args []string) {
	var (
		name, flagHome string
		guestAgent     = `C:\Program Files\Paca\paca-agent.exe`
		force          bool
		vtpm           bool
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--agent":
			if i+1 >= len(args) {
				fail(errors.New("--agent needs a guest path"))
			}
			i++
			guestAgent = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			guestAgent = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(errors.New("--home needs a value"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--force":
			force = true
		case args[i] == "--vtpm":
			vtpm = true
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if name != "" {
				fail(errors.New("usage: paca image prepare <image> [--agent <guest-path>] [--force] [--vtpm]"))
			}
			name = args[i]
		}
	}
	if name == "" {
		fail(errors.New("usage: paca image prepare <image> [--agent <guest-path>] [--force] [--vtpm]"))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	img, err := image.Load(home.ImageDir(dir, name))
	if err != nil {
		fail(err)
	}
	if img.Config.OS != "windows" {
		fail(fmt.Errorf("%s is %s/%s, not a Windows image", name, img.Config.OS, img.Config.Arch))
	}
	if _, err := os.Stat(img.DiskPath()); err != nil {
		fail(fmt.Errorf("%s has no VHDX disk: %w", name, err))
	}
	vtpmChanged := false
	if vtpm && !img.Config.VTPM {
		img.Config.VTPM = true
		configData, err := json.MarshalIndent(img.Config, "", "  ")
		if err != nil {
			fail(err)
		}
		if err := os.WriteFile(filepath.Join(img.Dir, "config.json"), configData, 0o644); err != nil {
			fail(err)
		}
		vtpmChanged = true
	}
	if img.Agent != nil && !force {
		if vtpmChanged {
			fmt.Printf("%s is marked for vTPM and already prepared\n", name)
		} else {
			fmt.Printf("%s is already prepared; use --force\n", name)
		}
		return
	}
	marker := image.AgentMarker{
		ProtocolVersion: protocol.Version,
		Port:            protocol.DefaultPort,
		User:            "",
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
		AgentPath:       guestAgent,
		GuestOS:         "windows",
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir, "agent.json"), data, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("prepared %s (agent %s; the Windows base VHDX must already have it installed as service paca-agent)\n", name, guestAgent)
}

func imageCommitCommand(args []string) {
	var homePath string
	var force bool
	var values []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--force":
			force = true
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(errors.New("--home needs a value"))
			}
			i++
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

func createCommand(args []string) error {
	var (
		image, name, network, homePath string
		boot                           = 60
		memory, cpu                    int
		poolTarget                     int
		pool                           bool
		poolExplicit                   bool
		shares                         []run.Share
		publish                        []string
		snapshot                       string
		vtpm                           bool
		options                        runtime.CreateOptions
	)
	pool = os.Getenv("PACA_POOL") != "" && os.Getenv("PACA_POOL") != "0"
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--name":
			if err := nextValue(args, &i, "--name"); err != nil {
				return err
			}
			name = args[i]
		case strings.HasPrefix(args[i], "--name="):
			name = strings.TrimPrefix(args[i], "--name=")
		case args[i] == "--network":
			if err := nextValue(args, &i, "--network"); err != nil {
				return err
			}
			network = args[i]
		case strings.HasPrefix(args[i], "--network="):
			network = strings.TrimPrefix(args[i], "--network=")
		case args[i] == "--boot-timeout":
			if err := nextValue(args, &i, "--boot-timeout"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			boot = value
		case strings.HasPrefix(args[i], "--boot-timeout="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--boot-timeout="))
			if err != nil {
				return err
			}
			boot = value
		case args[i] == "--memory":
			if err := nextValue(args, &i, "--memory"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			memory = value
		case strings.HasPrefix(args[i], "--memory="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--memory="))
			if err != nil {
				return err
			}
			memory = value
		case args[i] == "--cpu":
			if err := nextValue(args, &i, "--cpu"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			cpu = value
		case strings.HasPrefix(args[i], "--cpu="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--cpu="))
			if err != nil {
				return err
			}
			cpu = value
		case args[i] == "--vtpm":
			vtpm = true
		case strings.HasPrefix(args[i], "--vtpm="):
			value, err := strconv.ParseBool(strings.TrimPrefix(args[i], "--vtpm="))
			if err != nil {
				return fmt.Errorf("--vtpm needs a boolean: %w", err)
			}
			vtpm = value
		case args[i] == "--pool":
			pool = true
			poolExplicit = true
		case args[i] == "--pool-target":
			if err := nextValue(args, &i, "--pool-target"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			poolTarget = value
		case strings.HasPrefix(args[i], "--pool-target="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--pool-target="))
			if err != nil {
				return err
			}
			poolTarget = value
		case args[i] == "--share":
			if err := nextValue(args, &i, "--share"); err != nil {
				return err
			}
			share, err := parseShare(args[i], len(shares))
			if err != nil {
				return err
			}
			shares = append(shares, share)
		case strings.HasPrefix(args[i], "--share="):
			share, err := parseShare(strings.TrimPrefix(args[i], "--share="), len(shares))
			if err != nil {
				return err
			}
			shares = append(shares, share)
		case args[i] == "--publish":
			if err := nextValue(args, &i, "--publish"); err != nil {
				return err
			}
			publish = append(publish, args[i])
		case strings.HasPrefix(args[i], "--publish="):
			publish = append(publish, strings.TrimPrefix(args[i], "--publish="))
		case args[i] == "--snapshot":
			if err := nextValue(args, &i, "--snapshot"); err != nil {
				return err
			}
			snapshot = args[i]
		case strings.HasPrefix(args[i], "--snapshot="):
			snapshot = strings.TrimPrefix(args[i], "--snapshot=")
		case args[i] == "--kernel":
			if err := nextValue(args, &i, "--kernel"); err != nil {
				return err
			}
			options.Kernel = args[i]
		case strings.HasPrefix(args[i], "--kernel="):
			options.Kernel = strings.TrimPrefix(args[i], "--kernel=")
		case args[i] == "--initramfs":
			if err := nextValue(args, &i, "--initramfs"); err != nil {
				return err
			}
			options.Initramfs = args[i]
		case strings.HasPrefix(args[i], "--initramfs="):
			options.Initramfs = strings.TrimPrefix(args[i], "--initramfs=")
		case args[i] == "--cloud-hypervisor":
			if err := nextValue(args, &i, "--cloud-hypervisor"); err != nil {
				return err
			}
			options.CloudHypervisor = args[i]
		case strings.HasPrefix(args[i], "--cloud-hypervisor="):
			options.CloudHypervisor = strings.TrimPrefix(args[i], "--cloud-hypervisor=")
		case args[i] == "--virtiofsd":
			if err := nextValue(args, &i, "--virtiofsd"); err != nil {
				return err
			}
			options.VirtioFSD = args[i]
		case strings.HasPrefix(args[i], "--virtiofsd="):
			options.VirtioFSD = strings.TrimPrefix(args[i], "--virtiofsd=")
		case args[i] == "--agent":
			if err := nextValue(args, &i, "--agent"); err != nil {
				return err
			}
			options.AgentPath = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			options.AgentPath = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--rootfs":
			if err := nextValue(args, &i, "--rootfs"); err != nil {
				return err
			}
			options.RootfsMode = args[i]
		case strings.HasPrefix(args[i], "--rootfs="):
			options.RootfsMode = strings.TrimPrefix(args[i], "--rootfs=")
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			if image != "" {
				return errors.New("usage: paca create <image> [--name <name>]")
			}
			image = args[i]
		}
	}
	if image == "" {
		return errors.New("usage: paca create <image> [--name <name>]")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	options.Name = name
	options.Network = network
	options.BootTimeout = time.Duration(boot) * time.Second
	options.MemoryMiB = memory
	options.CPUCount = cpu
	options.Shares = shares
	options.Publish = publish
	options.Snapshot = snapshot
	options.VTPM = vtpm
	if snapshot != "" && !poolExplicit {
		pool = false
	}
	options.Pool = pool
	options.PoolTarget = poolTarget
	state, err := runtime.Create(dir, image, options)
	if err != nil {
		return err
	}
	if state.PoolSlot != "" {
		fmt.Printf("created %s (pid %d, image %s, warm pool %s)\n", state.Name, state.PID, state.Image, state.PoolSlot)
	} else if state.Snapshot != "" {
		fmt.Printf("created %s (pid %d, image %s, snapshot %s)\n", state.Name, state.PID, state.Image, state.Snapshot)
	} else {
		fmt.Printf("created %s (pid %d, image %s)\n", state.Name, state.PID, state.Image)
	}
	for _, share := range state.Shares {
		if share.Tag == "paca-root" {
			continue
		}
		mode := ""
		if share.ReadOnly {
			mode = " (read-only)"
		}
		fmt.Printf("share   %s%s %s -> %s\n", share.Tag, mode, share.HostPath, share.MountPoint)
	}
	fmt.Printf("exec    paca exec %s -- <command>\n", state.Name)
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
		case args[i] == "--cwd":
			if err := nextValue(args, &i, "--cwd"); err != nil {
				return err
			}
			cwd = args[i]
		case strings.HasPrefix(args[i], "--cwd="):
			cwd = strings.TrimPrefix(args[i], "--cwd=")
		case args[i] == "--user":
			if err := nextValue(args, &i, "--user"); err != nil {
				return err
			}
			user = args[i]
		case strings.HasPrefix(args[i], "--user="):
			user = strings.TrimPrefix(args[i], "--user=")
		case args[i] == "--env":
			if err := nextValue(args, &i, "--env"); err != nil {
				return err
			}
			env = append(env, args[i])
		case strings.HasPrefix(args[i], "--env="):
			env = append(env, strings.TrimPrefix(args[i], "--env="))
		case args[i] == "--timeout":
			if err := nextValue(args, &i, "--timeout"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			timeout = value
		case strings.HasPrefix(args[i], "--timeout="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--timeout="))
			if err != nil {
				return err
			}
			timeout = value
		case args[i] == "--stdin":
			useStdin = true
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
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
	status, err := runtime.Exec(dir, name, runtime.ExecOptions{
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

func terminalStdin() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func cpCommand(args []string) error {
	var homePath string
	var paths []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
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
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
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
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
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
		case args[i] == "--format":
			if err := nextValue(args, &i, "--format"); err != nil {
				return err
			}
			asJSON = args[i] == "json"
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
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
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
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
	return build.CleanupWindowsBuildCache(dir, dry)
}

func ipCommand(args []string) error {
	homePath, name := "", ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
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
	runDir, boot := "", 60
	var parentPID int32
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--run-dir":
			if err := nextValue(args, &i, "--run-dir"); err != nil {
				return err
			}
			runDir = args[i]
		case strings.HasPrefix(args[i], "--run-dir="):
			runDir = strings.TrimPrefix(args[i], "--run-dir=")
		case args[i] == "--boot-timeout":
			if err := nextValue(args, &i, "--boot-timeout"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			boot = value
		case strings.HasPrefix(args[i], "--boot-timeout="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--boot-timeout="))
			if err != nil {
				return err
			}
			boot = value
		case args[i] == "--parent-pid":
			if err := nextValue(args, &i, "--parent-pid"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			parentPID = int32(value)
		case strings.HasPrefix(args[i], "--parent-pid="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--parent-pid="))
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
	return runtime.Daemon(filepath.Clean(runDir), time.Duration(boot)*time.Second, parentPID)
}

func parseShare(value string, index int) (run.Share, error) {
	if value == "" {
		return run.Share{}, errors.New("share value is empty")
	}
	readOnly := false
	if strings.HasSuffix(strings.ToLower(value), ":ro") {
		readOnly = true
		value = value[:len(value)-3]
	}
	if len(value) < 3 || !isWindowsDriveLetter(value[0]) || value[1] != ':' || (value[2] != '\\' && value[2] != '/') {
		return run.Share{}, fmt.Errorf("share host path must be an absolute Windows path such as C:\\dir: %s", value)
	}
	host := value
	rest := ""
	if colon := strings.IndexByte(value[2:], ':'); colon >= 0 {
		host = value[:2+colon]
		rest = value[2+colon+1:]
	}
	host = filepath.Clean(host)
	info, err := os.Stat(host)
	if err != nil || !info.IsDir() {
		return run.Share{}, fmt.Errorf("share path is not a directory: %s", host)
	}
	fields := make([]string, 0, 3)
	for rest != "" {
		colon := strings.IndexByte(rest, ':')
		if colon < 0 {
			fields = append(fields, rest)
			break
		}
		field, remaining := rest[:colon], rest[colon+1:]
		if len(field) == 1 && isWindowsDriveLetter(field[0]) && len(remaining) > 0 && (remaining[0] == '\\' || remaining[0] == '/') {
			next := strings.IndexByte(remaining, ':')
			if next < 0 {
				fields = append(fields, field+":"+remaining)
				rest = ""
			} else {
				fields = append(fields, field+":"+remaining[:next])
				rest = remaining[next+1:]
			}
			continue
		}
		fields = append(fields, field)
		rest = remaining
	}
	tag := ""
	guestPath := ""
	for _, field := range fields {
		if field == "" {
			continue
		}
		if looksLikeWindowsAbsolute(field) || strings.HasPrefix(field, "/") {
			if guestPath != "" {
				return run.Share{}, fmt.Errorf("share has more than one guest path: %s", value)
			}
			guestPath = field
			continue
		}
		if tag != "" {
			return run.Share{}, fmt.Errorf("share has more than one tag: %s", value)
		}
		tag = field
	}
	if tag == "" {
		tag = defaultWindowsShareTag(filepath.Base(host))
	}
	if !validWindowsShareTag(tag) {
		return run.Share{}, fmt.Errorf("share tag %q must contain only letters, digits, '.', '_' or '-'", tag)
	}
	if guestPath == "" {
		if index == 0 {
			guestPath = "C:\\workspace"
		} else {
			guestPath = "C:\\paca\\" + tag
		}
	}
	mount := guestPath
	if !strings.HasPrefix(guestPath, "/") {
		mount, err = cleanWindowsGuestPath(guestPath)
		if err != nil {
			return run.Share{}, fmt.Errorf("share %s: %w", tag, err)
		}
	}
	return run.Share{HostPath: host, Tag: tag, MountPoint: mount, ReadOnly: readOnly}, nil
}

func isWindowsDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func looksLikeWindowsAbsolute(value string) bool {
	return len(value) >= 3 && isWindowsDriveLetter(value[0]) && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

func defaultWindowsShareTag(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "share"
	}
	return out
}

func validWindowsShareTag(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > 64 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func cleanWindowsGuestPath(value string) (string, error) {
	if !looksLikeWindowsAbsolute(value) {
		return "", fmt.Errorf("guest mount path must be an absolute drive path such as C:\\workspace: %s", value)
	}
	cleaned := filepath.Clean(value)
	if len(cleaned) <= 3 {
		return "", fmt.Errorf("guest mount path must not be a drive root: %s", value)
	}
	return strings.ToUpper(cleaned[:1]) + cleaned[1:], nil
}
