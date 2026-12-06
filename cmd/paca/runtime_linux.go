//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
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
	default:
		err = fmt.Errorf("unknown command %q", command)
	}
	if err != nil {
		fail(err)
	}
}

func runCommand(args []string) error {
	var (
		target, flagHome string
		command          []string
		options          runtime.RunOptions
	)
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			command = append(command, args[i+1:]...)
			break
		}
		switch {
		case args[i] == "--name":
			if err := nextValue(args, &i, "--name"); err != nil {
				return err
			}
			options.Name = args[i]
		case strings.HasPrefix(args[i], "--name="):
			options.Name = strings.TrimPrefix(args[i], "--name=")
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
		case args[i] == "--user":
			if err := nextValue(args, &i, "--user"); err != nil {
				return err
			}
			options.User = args[i]
		case strings.HasPrefix(args[i], "--user="):
			options.User = strings.TrimPrefix(args[i], "--user=")
		case args[i] == "--cwd":
			if err := nextValue(args, &i, "--cwd"); err != nil {
				return err
			}
			options.Cwd = args[i]
		case strings.HasPrefix(args[i], "--cwd="):
			options.Cwd = strings.TrimPrefix(args[i], "--cwd=")
		case args[i] == "--env":
			if err := nextValue(args, &i, "--env"); err != nil {
				return err
			}
			options.Env = append(options.Env, args[i])
		case strings.HasPrefix(args[i], "--env="):
			options.Env = append(options.Env, strings.TrimPrefix(args[i], "--env="))
		case args[i] == "--cpu":
			if err := nextValue(args, &i, "--cpu"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			options.CPUCount = value
		case strings.HasPrefix(args[i], "--cpu="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--cpu="))
			if err != nil {
				return err
			}
			options.CPUCount = value
		case args[i] == "--memory":
			if err := nextValue(args, &i, "--memory"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			options.MemoryMiB = value
		case strings.HasPrefix(args[i], "--memory="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--memory="))
			if err != nil {
				return err
			}
			options.MemoryMiB = value
		case args[i] == "--network":
			if err := nextValue(args, &i, "--network"); err != nil {
				return err
			}
			options.Network = args[i]
		case strings.HasPrefix(args[i], "--network="):
			options.Network = strings.TrimPrefix(args[i], "--network=")
		case args[i] == "--publish":
			if err := nextValue(args, &i, "--publish"); err != nil {
				return err
			}
			options.Publish = append(options.Publish, args[i])
		case strings.HasPrefix(args[i], "--publish="):
			options.Publish = append(options.Publish, strings.TrimPrefix(args[i], "--publish="))
		case args[i] == "--timeout":
			if err := nextValue(args, &i, "--timeout"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			options.Timeout = time.Duration(value) * time.Second
		case strings.HasPrefix(args[i], "--timeout="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--timeout="))
			if err != nil {
				return err
			}
			options.Timeout = time.Duration(value) * time.Second
		case args[i] == "--boot-timeout":
			if err := nextValue(args, &i, "--boot-timeout"); err != nil {
				return err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return err
			}
			options.BootTimeout = time.Duration(value) * time.Second
		case strings.HasPrefix(args[i], "--boot-timeout="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--boot-timeout="))
			if err != nil {
				return err
			}
			options.BootTimeout = time.Duration(value) * time.Second
		case args[i] == "--keep":
			options.Keep = true
		case args[i] == "--timing":
			options.Timing = true
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			if target != "" {
				return errors.New("usage: paca run <image> [-- <command>]")
			}
			target = args[i]
		}
	}
	if target == "" {
		return errors.New("usage: paca run <image> [-- <command>]")
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		return err
	}
	options.Stdout = os.Stdout
	options.Stderr = os.Stderr
	options.Log = func(message string) { fmt.Fprintln(os.Stderr, "paca:", message) }
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	status, err := runtime.Run(ctx, dir, target, options, command)
	if err != nil {
		return err
	}
	if status != 0 {
		os.Exit(int(status))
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

func imagePrepareCommand(args []string) {
	var (
		name, flagHome, agentPath string
		force                     bool
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--agent":
			if err := nextValue(args, &i, "--agent"); err != nil {
				fail(err)
			}
			agentPath = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			agentPath = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				fail(err)
			}
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--force":
			force = true
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if name != "" {
				fail(errors.New("usage: paca image prepare <image> [--agent <path>] [--force]"))
			}
			name = args[i]
		}
	}
	if name == "" {
		fail(errors.New("usage: paca image prepare <image> [--agent <path>] [--force]"))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	img, err := image.Load(home.ImageDir(dir, name))
	if err != nil {
		fail(err)
	}
	if !img.IsRootfs() {
		fail(fmt.Errorf("%s is not a Linux rootfs image", name))
	}
	if img.Agent != nil && !force {
		fmt.Printf("%s is already prepared; use --force\n", name)
		return
	}
	var agent []byte
	if agentPath != "" {
		agent, err = os.ReadFile(agentPath)
	} else {
		agent, err = agentbin.Linux().Binary()
		if err != nil {
			fail(fmt.Errorf("no embedded Linux agent: %w; pass --agent", err))
		}
	}
	if err != nil {
		fail(err)
	}
	if err := image.InstallLinuxAgent(img.Dir, agent, 0); err != nil {
		fail(err)
	}
	fmt.Printf("prepared %s with the Linux agent\n", name)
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
		shares                         []run.Share
		publish                        []string
		options                        runtime.CreateOptions
	)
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
	state, err := runtime.Create(dir, image, options)
	if err != nil {
		return err
	}
	fmt.Printf("created %s (pid %d, image %s)\n", state.Name, state.PID, state.Image)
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
	var signalMu sync.Mutex
	var sendSignal func(int32) error
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			signalMu.Lock()
			send := sendSignal
			signalMu.Unlock()
			if send == nil {
				continue
			}
			if value, ok := sig.(syscall.Signal); ok {
				_ = send(int32(value))
			}
		}
	}()
	status, err := runtime.Exec(dir, name, runtime.ExecOptions{
		Command: command, Cwd: cwd, User: user, Env: env,
		Timeout: time.Duration(timeout) * time.Second, Stdin: stdin,
		Stdout: os.Stdout, Stderr: os.Stderr,
		OnSignal: func(send func(int32) error) {
			signalMu.Lock()
			sendSignal = send
			signalMu.Unlock()
		},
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
	return runtime.GC(dir, dry)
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
		default:
			return fmt.Errorf("unknown option %q", args[i])
		}
	}
	if runDir == "" {
		return errors.New("__vmhost needs --run-dir")
	}
	return runtime.Daemon(filepath.Clean(runDir), time.Duration(boot)*time.Second)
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
	mount := "/mnt/" + tag
	if index == 0 {
		mount = "/workspace"
	}
	if len(parts) > 2 && strings.HasPrefix(parts[2], "/") {
		mount = parts[2]
	}
	return run.Share{HostPath: host, Tag: tag, MountPoint: mount, ReadOnly: readOnly}, nil
}
