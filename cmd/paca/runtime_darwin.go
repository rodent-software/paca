//go:build darwin

package main

import (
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

const (
	vmhostDefaultBoot       = 180
	vmhostSupportsParentPID = false
)

func createCommand(args []string) error {
	pool := os.Getenv("PACA_POOL") != "" && os.Getenv("PACA_POOL") != "0"
	state, err := parseCreateArgs(args, 180, func(args []string, index *int, state *createParseState) (bool, error) {
		switch {
		case args[*index] == "--vtpm" || strings.HasPrefix(args[*index], "--vtpm="):
			value, err := optionBoolValue(args, index, "--vtpm")
			if err != nil {
				return false, err
			}
			state.Options.VTPM = value
			return true, nil
		case args[*index] == "--pool":
			state.Options.Pool = true
			return true, nil
		case args[*index] == "--pool-target" || strings.HasPrefix(args[*index], "--pool-target="):
			value, err := optionIntValue(args, index, "--pool-target")
			if err != nil {
				return false, err
			}
			state.Options.PoolTarget = value
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if pool {
		state.Options.Pool = true
	}
	return finishCreate(state)
}

func platformSessionCommand(command string, args []string) error {
	switch command {
	case "pool":
		return poolCommand(args)
	case "__poolfill":
		return poolFillCommand(args)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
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
