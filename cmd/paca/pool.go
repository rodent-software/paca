//go:build darwin || windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/runtime"
)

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
		case args[i] == "--policy":
			value, err := next("--policy")
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.Policies = append(options.Policies, value)
		case strings.HasPrefix(args[i], "--policy="):
			options.Policies = append(options.Policies, strings.TrimPrefix(args[i], "--policy="))
		case args[i] == "--no-image-policy":
			options.NoImagePolicy = true
		case strings.HasPrefix(args[i], "--no-image-policy="):
			value, err := strconv.ParseBool(strings.TrimPrefix(args[i], "--no-image-policy="))
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.NoImagePolicy = value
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
		case args[i] == "--rootfs":
			value, err := next("--rootfs")
			if err != nil {
				return options, image, slots, homePath, err
			}
			options.RootfsMode = value
		case strings.HasPrefix(args[i], "--rootfs="):
			options.RootfsMode = strings.TrimPrefix(args[i], "--rootfs=")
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
