//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

const (
	vmhostDefaultBoot       = 60
	vmhostSupportsParentPID = false
)

func platformSessionCommand(command string, _ []string) error {
	return fmt.Errorf("unknown command %q", command)
}

func createCommand(args []string) error {
	state, err := parseCreateArgs(args, 60, nil)
	if err != nil {
		return err
	}
	return finishCreate(state)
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
