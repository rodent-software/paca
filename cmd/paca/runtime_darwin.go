//go:build darwin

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
	fmt.Printf("guests     %d concurrent macOS\n", caps.MaxGuests)
	fmt.Printf("network    %s\n", strings.Join(caps.Network, ", "))
	fmt.Printf("limits     %v (cpu, memory)\n", caps.Limits)
	fmt.Printf("services   %v\n", caps.Services)
	fmt.Printf("root       %v\n", caps.Root)
	fmt.Printf("warm pool  %v\n", caps.Pool)
	return nil
}

func createCommand(args []string) error {
	var (
		image, name, network, homePath string
		kernel, initramfs, agentPath   string
		rootfs                         string
		boot                           = 180
		memory, cpu                    int
		poolTarget                     int
		pool                           bool
	)
	pool = os.Getenv("PACA_POOL") != "" && os.Getenv("PACA_POOL") != "0"
	var shareList []run.Share
	var publishList []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--name":
			if i+1 >= len(args) {
				return errors.New("--name needs a value")
			}
			i++
			name = args[i]
		case strings.HasPrefix(args[i], "--name="):
			name = strings.TrimPrefix(args[i], "--name=")
		case args[i] == "--network":
			if i+1 >= len(args) {
				return errors.New("--network needs a value")
			}
			i++
			network = args[i]
		case strings.HasPrefix(args[i], "--network="):
			network = strings.TrimPrefix(args[i], "--network=")
		case args[i] == "--boot-timeout":
			if i+1 >= len(args) {
				return errors.New("--boot-timeout needs a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			boot = v
		case strings.HasPrefix(args[i], "--boot-timeout="):
			v, err := strconv.Atoi(strings.TrimPrefix(args[i], "--boot-timeout="))
			if err != nil {
				return err
			}
			boot = v
		case args[i] == "--memory":
			if i+1 >= len(args) {
				return errors.New("--memory needs a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			memory = v
		case strings.HasPrefix(args[i], "--memory="):
			v, err := strconv.Atoi(strings.TrimPrefix(args[i], "--memory="))
			if err != nil {
				return err
			}
			memory = v
		case args[i] == "--cpu":
			if i+1 >= len(args) {
				return errors.New("--cpu needs a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			cpu = v
		case strings.HasPrefix(args[i], "--cpu="):
			v, err := strconv.Atoi(strings.TrimPrefix(args[i], "--cpu="))
			if err != nil {
				return err
			}
			cpu = v
		case args[i] == "--pool":
			pool = true
		case args[i] == "--pool-target":
			if i+1 >= len(args) {
				return errors.New("--pool-target needs a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			poolTarget = v
		case strings.HasPrefix(args[i], "--pool-target="):
			v, err := strconv.Atoi(strings.TrimPrefix(args[i], "--pool-target="))
			if err != nil {
				return err
			}
			poolTarget = v
		case args[i] == "--share":
			if i+1 >= len(args) {
				return errors.New("--share needs a value")
			}
			i++
			share, err := parseShare(args[i], len(shareList))
			if err != nil {
				return err
			}
			shareList = append(shareList, share)
		case strings.HasPrefix(args[i], "--share="):
			share, err := parseShare(strings.TrimPrefix(args[i], "--share="), len(shareList))
			if err != nil {
				return err
			}
			shareList = append(shareList, share)
		case args[i] == "--publish":
			if i+1 >= len(args) {
				return errors.New("--publish needs a value")
			}
			i++
			publishList = append(publishList, args[i])
		case strings.HasPrefix(args[i], "--publish="):
			publishList = append(publishList, strings.TrimPrefix(args[i], "--publish="))
		case args[i] == "--kernel":
			if i+1 >= len(args) {
				return errors.New("--kernel needs a value")
			}
			i++
			kernel = args[i]
		case strings.HasPrefix(args[i], "--kernel="):
			kernel = strings.TrimPrefix(args[i], "--kernel=")
		case args[i] == "--initramfs":
			if i+1 >= len(args) {
				return errors.New("--initramfs needs a value")
			}
			i++
			initramfs = args[i]
		case strings.HasPrefix(args[i], "--initramfs="):
			initramfs = strings.TrimPrefix(args[i], "--initramfs=")
		case args[i] == "--agent":
			if i+1 >= len(args) {
				return errors.New("--agent needs a value")
			}
			i++
			agentPath = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			agentPath = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--rootfs":
			if i+1 >= len(args) {
				return errors.New("--rootfs needs a value")
			}
			i++
			rootfs = args[i]
		case strings.HasPrefix(args[i], "--rootfs="):
			rootfs = strings.TrimPrefix(args[i], "--rootfs=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				return errors.New("--home needs a value")
			}
			i++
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
	state, err := runtime.Create(dir, image, runtime.CreateOptions{
		Name: name, Network: network, BootTimeout: time.Duration(boot) * time.Second,
		MemoryMiB: memory, CPUCount: cpu, Shares: shareList, Publish: publishList,
		Kernel: kernel, Initramfs: initramfs, AgentPath: agentPath, RootfsMode: rootfs,
		Pool: pool, PoolTarget: poolTarget,
	})
	if err != nil {
		return err
	}
	if state.PoolSlot != "" {
		fmt.Printf("created %s (pid %d, image %s, warm pool %s)\n", state.Name, state.PID, state.Image, state.PoolSlot)
	} else {
		fmt.Printf("created %s (pid %d, image %s)\n", state.Name, state.PID, state.Image)
	}
	for _, share := range state.Shares {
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
			if i+1 >= len(args) {
				return errors.New("--cwd needs a value")
			}
			i++
			cwd = args[i]
		case strings.HasPrefix(args[i], "--cwd="):
			cwd = strings.TrimPrefix(args[i], "--cwd=")
		case args[i] == "--user":
			if i+1 >= len(args) {
				return errors.New("--user needs a value")
			}
			i++
			user = args[i]
		case strings.HasPrefix(args[i], "--user="):
			user = strings.TrimPrefix(args[i], "--user=")
		case args[i] == "--env":
			if i+1 >= len(args) {
				return errors.New("--env needs a value")
			}
			i++
			env = append(env, args[i])
		case strings.HasPrefix(args[i], "--env="):
			env = append(env, strings.TrimPrefix(args[i], "--env="))
		case args[i] == "--timeout":
			if i+1 >= len(args) {
				return errors.New("--timeout needs a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			timeout = v
		case strings.HasPrefix(args[i], "--timeout="):
			v, err := strconv.Atoi(strings.TrimPrefix(args[i], "--timeout="))
			if err != nil {
				return err
			}
			timeout = v
		case args[i] == "--home":
			if i+1 >= len(args) {
				return errors.New("--home needs a value")
			}
			i++
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--stdin":
			// stdin is wired below when true.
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
	if terminalStdin() {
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
			if i+1 >= len(args) {
				return errors.New("--home needs a value")
			}
			i++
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
	homePath, name, force := "", "", false
	for _, arg := range args {
		switch {
		case arg == "--force":
			force = true
		case arg == "--home":
			return errors.New("--home needs a value")
		case strings.HasPrefix(arg, "--home="):
			homePath = strings.TrimPrefix(arg, "--home=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown option %q", arg)
		default:
			if name != "" {
				return errors.New("usage: paca stop <run>")
			}
			name = arg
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
	homePath, name, force := "", "", false
	for _, arg := range args {
		switch {
		case arg == "--force":
			force = true
		case strings.HasPrefix(arg, "--home="):
			homePath = strings.TrimPrefix(arg, "--home=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown option %q", arg)
		default:
			if name != "" {
				return errors.New("usage: paca rm [--force] <run>")
			}
			name = arg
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
			if i+1 >= len(args) {
				return errors.New("--format needs a value")
			}
			i++
			asJSON = args[i] == "json"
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
	for _, arg := range args {
		switch {
		case arg == "--dry-run":
			dry = true
		case strings.HasPrefix(arg, "--home="):
			homePath = strings.TrimPrefix(arg, "--home=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown option %q", arg)
		}
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	return runtime.GC(dir, dry)
}

func ipCommand(args []string) error {
	homePath, name := "", ""
	for _, arg := range args {
		switch {
		case strings.HasPrefix(arg, "--home="):
			homePath = strings.TrimPrefix(arg, "--home=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown option %q", arg)
		default:
			name = arg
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
	runDir, boot := "", 180
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--run-dir":
			if i+1 >= len(args) {
				return errors.New("--run-dir needs a value")
			}
			i++
			runDir = args[i]
		case strings.HasPrefix(args[i], "--run-dir="):
			runDir = strings.TrimPrefix(args[i], "--run-dir=")
		case args[i] == "--boot-timeout":
			if i+1 >= len(args) {
				return errors.New("--boot-timeout needs a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			boot = v
		case strings.HasPrefix(args[i], "--boot-timeout="):
			v, err := strconv.Atoi(strings.TrimPrefix(args[i], "--boot-timeout="))
			if err != nil {
				return err
			}
			boot = v
		default:
			return fmt.Errorf("unknown option %q", args[i])
		}
	}
	if runDir == "" {
		return errors.New("__vmhost needs --run-dir")
	}
	return runtime.Daemon(filepath.Clean(runDir), time.Duration(boot)*time.Second)
}

func poolCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: paca pool <status|drain|fill>")
	}
	switch args[0] {
	case "status":
		return poolStatusCommand(args[1:])
	case "drain":
		return poolDrainCommand(args[1:])
	case "fill":
		return poolFillShellCommand(args[1:])
	default:
		return fmt.Errorf("unknown pool command %q", args[0])
	}
}

func poolStatusCommand(args []string) error {
	homePath, asJSON := "", false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			asJSON = true
		case args[i] == "--home":
			if i+1 >= len(args) {
				return errors.New("--home needs a value")
			}
			i++
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			return errors.New("usage: paca pool status [--json]")
		}
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	slots, err := runtime.PoolStatus(dir)
	if err != nil {
		return err
	}
	if asJSON {
		data, err := json.MarshalIndent(slots, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	if len(slots) == 0 {
		fmt.Println("no warm pool slots")
		return nil
	}
	fmt.Printf("%-28s %-8s %-10s %-8s %s\n", "SLOT", "STATE", "IMAGE", "CPUS", "LEASE")
	for _, slot := range slots {
		lease := slot.Lease
		if lease == "" {
			lease = "-"
		}
		fmt.Printf("%-28s %-8s %-10s %-8d %s\n",
			slot.Slot, slot.State, slot.Profile.Image, slot.Profile.CPU, lease)
	}
	return nil
}

func poolDrainCommand(args []string) error {
	homePath := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home":
			if i+1 >= len(args) {
				return errors.New("--home needs a value")
			}
			i++
			homePath = args[i]
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			return errors.New("usage: paca pool drain")
		}
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	removed, err := runtime.PoolDrain(dir)
	if err != nil {
		return err
	}
	fmt.Printf("drained %d idle slot(s)\n", removed)
	return nil
}

func poolFillShellCommand(args []string) error {
	options, image, slots, homePath, err := parsePoolFill(args)
	if err != nil {
		return err
	}
	if image == "" {
		return errors.New("usage: paca pool fill --image <image> [--slots <n>]")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	if err := runtime.PoolFill(dir, image, options, slots); err != nil {
		return err
	}
	fmt.Printf("warm pool filled for %s\n", image)
	return nil
}

func poolFillCommand(args []string) error {
	options, image, slots, homePath, err := parsePoolFill(args)
	if err != nil {
		return err
	}
	if image == "" || homePath == "" {
		return errors.New("__poolfill needs --image and --home")
	}
	return runtime.PoolFill(homePath, image, options, slots)
}

func parsePoolFill(args []string) (runtime.CreateOptions, string, int, string, error) {
	var options runtime.CreateOptions
	var image, homePath string
	slots := 0
	for i := 0; i < len(args); i++ {
		next := func(name string) (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", name)
			}
			i++
			return args[i], nil
		}
		switch {
		case args[i] == "--image":
			value, err := next("--image")
			if err != nil {
				return options, image, slots, homePath, err
			}
			image = value
		case strings.HasPrefix(args[i], "--image="):
			image = strings.TrimPrefix(args[i], "--image=")
		case args[i] == "--home":
			value, err := next("--home")
			if err != nil {
				return options, image, slots, homePath, err
			}
			homePath = value
		case strings.HasPrefix(args[i], "--home="):
			homePath = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--network":
			value, err := next("--network")
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.Network = value
		case strings.HasPrefix(args[i], "--network="):
			options.Network = strings.TrimPrefix(args[i], "--network=")
		case args[i] == "--slots":
			value, err := next("--slots")
			if err != nil {
				return options, image, slots, homePath, err
			}
			slots, err = strconv.Atoi(value)
			if err != nil {
				return options, image, slots, homePath, err
			}
		case strings.HasPrefix(args[i], "--slots="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--slots="))
			if err != nil {
				return options, image, slots, homePath, err
			}
			slots = value
		case args[i] == "--cpu":
			value, err := next("--cpu")
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.CPUCount, err = strconv.Atoi(value)
			if err != nil {
				return options, image, slots, homePath, err
			}
		case strings.HasPrefix(args[i], "--cpu="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--cpu="))
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.CPUCount = value
		case args[i] == "--memory":
			value, err := next("--memory")
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.MemoryMiB, err = strconv.Atoi(value)
			if err != nil {
				return options, image, slots, homePath, err
			}
		case strings.HasPrefix(args[i], "--memory="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--memory="))
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.MemoryMiB = value
		case args[i] == "--boot-timeout":
			value, err := next("--boot-timeout")
			if err != nil {
				return options, image, slots, homePath, err
			}
			seconds, err := strconv.Atoi(value)
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.BootTimeout = time.Duration(seconds) * time.Second
		case strings.HasPrefix(args[i], "-"):
			return options, image, slots, homePath, fmt.Errorf("unknown option %q", args[i])
		default:
			return options, image, slots, homePath, errors.New("usage: paca pool fill --image <image> [--slots <n>]")
		}
	}
	return options, image, slots, homePath, nil
}

func parseShare(value string, index int) (run.Share, error) {
	parts := strings.Split(value, ":")
	readOnly := false
	if len(parts) > 1 && parts[len(parts)-1] == "ro" {
		readOnly = true
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 || !filepath.IsAbs(parts[0]) {
		return run.Share{}, fmt.Errorf("share path must be absolute: %s", value)
	}
	host := parts[0]
	info, err := os.Stat(host)
	if err != nil || !info.IsDir() {
		return run.Share{}, fmt.Errorf("share path is not a directory: %s", host)
	}
	tag := ""
	if len(parts) > 1 {
		tag = parts[1]
	}
	if tag == "" {
		tag = filepath.Base(host)
	}
	mount := "/Volumes/paca/" + tag
	if len(parts) > 2 && strings.HasPrefix(parts[2], "/") {
		mount = parts[2]
	}
	return run.Share{HostPath: host, Tag: tag, MountPoint: mount, ReadOnly: readOnly}, nil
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

func imagePrepareCommand(args []string) {
	var homePath, agentPath, password string
	var force, keep bool
	var port, timeout int
	var imageName string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--agent":
			if i+1 >= len(args) {
				fail(errors.New("--agent needs a value"))
			}
			i++
			agentPath = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			agentPath = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--password":
			if i+1 >= len(args) {
				fail(errors.New("--password needs a value"))
			}
			i++
			password = args[i]
		case strings.HasPrefix(args[i], "--password="):
			password = strings.TrimPrefix(args[i], "--password=")
		case args[i] == "--port":
			if i+1 >= len(args) {
				fail(errors.New("--port needs a value"))
			}
			i++
			port, _ = strconv.Atoi(args[i])
		case strings.HasPrefix(args[i], "--port="):
			port, _ = strconv.Atoi(strings.TrimPrefix(args[i], "--port="))
		case args[i] == "--timeout":
			if i+1 >= len(args) {
				fail(errors.New("--timeout needs a value"))
			}
			i++
			timeout, _ = strconv.Atoi(args[i])
		case strings.HasPrefix(args[i], "--timeout="):
			timeout, _ = strconv.Atoi(strings.TrimPrefix(args[i], "--timeout="))
		case args[i] == "--force":
			force = true
		case args[i] == "--keep":
			keep = true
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
			if imageName != "" {
				fail(errors.New("usage: paca image prepare <image>"))
			}
			imageName = args[i]
		}
	}
	if imageName == "" {
		fail(errors.New("usage: paca image prepare <image>"))
	}
	dir, err := homeDir(homePath)
	if err != nil {
		fail(err)
	}
	if timeout == 0 {
		timeout = 900
	}
	if port == 0 {
		port = 8080
	}
	if err := runtime.Prepare(dir, imageName, runtime.PrepareOptions{
		Password: password, Agent: agentPath, Port: uint32(port),
		Timeout: time.Duration(timeout) * time.Second, Force: force, Keep: keep,
	}); err != nil {
		fail(err)
	}
	fmt.Printf("prepared %s\n", imageName)
}
