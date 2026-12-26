package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"rodent.software/paca/internal/run"
	"rodent.software/paca/internal/runtime"
	"rodent.software/paca/internal/secretstore"
)

func parseRunArgs(args []string) (string, string, runtime.RunOptions, []string, error) {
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
			if err := runNextValue(args, &i, "--name"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Name = args[i]
		case strings.HasPrefix(args[i], "--name="):
			options.Name = strings.TrimPrefix(args[i], "--name=")
		case args[i] == "--kernel":
			if err := runNextValue(args, &i, "--kernel"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Kernel = args[i]
		case strings.HasPrefix(args[i], "--kernel="):
			options.Kernel = strings.TrimPrefix(args[i], "--kernel=")
		case args[i] == "--initramfs":
			if err := runNextValue(args, &i, "--initramfs"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Initramfs = args[i]
		case strings.HasPrefix(args[i], "--initramfs="):
			options.Initramfs = strings.TrimPrefix(args[i], "--initramfs=")
		case args[i] == "--agent":
			if err := runNextValue(args, &i, "--agent"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.AgentPath = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			options.AgentPath = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--rootfs":
			if err := runNextValue(args, &i, "--rootfs"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.RootfsMode = args[i]
		case strings.HasPrefix(args[i], "--rootfs="):
			options.RootfsMode = strings.TrimPrefix(args[i], "--rootfs=")
		case args[i] == "--user":
			if err := runNextValue(args, &i, "--user"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.User = args[i]
		case strings.HasPrefix(args[i], "--user="):
			options.User = strings.TrimPrefix(args[i], "--user=")
		case args[i] == "--cwd":
			if err := runNextValue(args, &i, "--cwd"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Cwd = args[i]
		case strings.HasPrefix(args[i], "--cwd="):
			options.Cwd = strings.TrimPrefix(args[i], "--cwd=")
		case args[i] == "--env":
			if err := runNextValue(args, &i, "--env"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Env = append(options.Env, args[i])
		case strings.HasPrefix(args[i], "--env="):
			options.Env = append(options.Env, strings.TrimPrefix(args[i], "--env="))
		case args[i] == "--cpu":
			if err := runNextValue(args, &i, "--cpu"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.CPUCount = value
		case strings.HasPrefix(args[i], "--cpu="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--cpu="))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.CPUCount = value
		case args[i] == "--memory":
			if err := runNextValue(args, &i, "--memory"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.MemoryMiB = value
		case strings.HasPrefix(args[i], "--memory="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--memory="))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.MemoryMiB = value
		case args[i] == "--network":
			if err := runNextValue(args, &i, "--network"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Network = args[i]
		case strings.HasPrefix(args[i], "--network="):
			options.Network = strings.TrimPrefix(args[i], "--network=")
		case args[i] == "--policy":
			if err := runNextValue(args, &i, "--policy"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Policies = append(options.Policies, args[i])
		case strings.HasPrefix(args[i], "--policy="):
			options.Policies = append(options.Policies, strings.TrimPrefix(args[i], "--policy="))
		case args[i] == "--no-image-policy":
			options.NoImagePolicy = true
		case strings.HasPrefix(args[i], "--no-image-policy="):
			value, err := strconv.ParseBool(strings.TrimPrefix(args[i], "--no-image-policy="))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, fmt.Errorf("--no-image-policy needs a boolean: %w", err)
			}
			options.NoImagePolicy = value
		case args[i] == "--secret":
			if err := runNextValue(args, &i, "--secret"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			spec, err := parseRuntimeSecret(args[i])
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Secrets = append(options.Secrets, spec)
		case strings.HasPrefix(args[i], "--secret="):
			spec, err := parseRuntimeSecret(strings.TrimPrefix(args[i], "--secret="))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Secrets = append(options.Secrets, spec)
		case args[i] == "--secret-file":
			if err := runNextValue(args, &i, "--secret-file"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			secrets, err := appendRuntimeSecretFile(args[i], options.Secrets)
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Secrets = secrets
		case strings.HasPrefix(args[i], "--secret-file="):
			secrets, err := appendRuntimeSecretFile(strings.TrimPrefix(args[i], "--secret-file="), options.Secrets)
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Secrets = secrets
		case args[i] == "--share":
			if err := runNextValue(args, &i, "--share"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			share, err := parseShare(args[i], len(options.Shares))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Shares = append(options.Shares, share)
		case strings.HasPrefix(args[i], "--share="):
			share, err := parseShare(strings.TrimPrefix(args[i], "--share="), len(options.Shares))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Shares = append(options.Shares, share)
		case args[i] == "--publish":
			if err := runNextValue(args, &i, "--publish"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Publish = append(options.Publish, args[i])
		case strings.HasPrefix(args[i], "--publish="):
			options.Publish = append(options.Publish, strings.TrimPrefix(args[i], "--publish="))
		case args[i] == "--vtpm":
			options.VTPM = true
		case strings.HasPrefix(args[i], "--vtpm="):
			value, err := strconv.ParseBool(strings.TrimPrefix(args[i], "--vtpm="))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, fmt.Errorf("--vtpm needs a boolean: %w", err)
			}
			options.VTPM = value
		case args[i] == "--snapshot":
			if err := runNextValue(args, &i, "--snapshot"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Snapshot = args[i]
		case strings.HasPrefix(args[i], "--snapshot="):
			options.Snapshot = strings.TrimPrefix(args[i], "--snapshot=")
		case args[i] == "--timeout":
			if err := runNextValue(args, &i, "--timeout"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Timeout = time.Duration(value) * time.Second
		case strings.HasPrefix(args[i], "--timeout="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--timeout="))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.Timeout = time.Duration(value) * time.Second
		case args[i] == "--boot-timeout":
			if err := runNextValue(args, &i, "--boot-timeout"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			value, err := strconv.Atoi(args[i])
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.BootTimeout = time.Duration(value) * time.Second
		case strings.HasPrefix(args[i], "--boot-timeout="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--boot-timeout="))
			if err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			options.BootTimeout = time.Duration(value) * time.Second
		case args[i] == "--keep":
			options.Keep = true
		case args[i] == "--timing":
			options.Timing = true
		case args[i] == "--home":
			if err := runNextValue(args, &i, "--home"); err != nil {
				return "", "", runtime.RunOptions{}, nil, err
			}
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			return "", "", runtime.RunOptions{}, nil, fmt.Errorf("unknown option %q", args[i])
		default:
			if target != "" {
				return "", "", runtime.RunOptions{}, nil, errors.New("usage: paca run <image> [-- <command>]")
			}
			target = args[i]
		}
	}
	if target == "" {
		return "", "", runtime.RunOptions{}, nil, errors.New("usage: paca run <image> [-- <command>]")
	}
	return target, flagHome, options, command, nil
}

func runCommand(args []string) error {
	target, flagHome, options, command, err := parseRunArgs(args)
	if err != nil {
		return err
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
		exitProcess(int(status))
	}
	return nil
}

func runNextValue(args []string, index *int, name string) error {
	if *index+1 >= len(args) {
		return fmt.Errorf("%s needs a value", name)
	}
	*index++
	return nil
}

func parseRuntimeSecret(value string) (run.SecretSpec, error) {
	id, source, target, err := secretstore.ParseMountSpec(value)
	if err != nil {
		return run.SecretSpec{}, err
	}
	return run.SecretSpec{ID: id, Source: source, Target: target}, nil
}

func appendRuntimeSecretFile(path string, specs []run.SecretSpec) ([]run.SecretSpec, error) {
	lines, err := readSecretFileLines(path)
	if err != nil {
		return nil, err
	}
	for _, line := range lines {
		spec, err := parseRuntimeSecret(line)
		if err != nil {
			return nil, fmt.Errorf("secret file: %w", err)
		}
		specs = append(specs, spec)
	}
	return specs, nil
}
