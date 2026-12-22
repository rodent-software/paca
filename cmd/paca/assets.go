package main

import (
	"errors"
	"fmt"
	"strings"
)

const (
	defaultAssetsBaseURL = "https://rodent.software/paca"
	defaultAssetsChannel = "stable"
	assetsUsage          = "usage: paca assets install-linux [--home <path>] [--force] [--channel <name>] [--version <tag>] [--repo <url>]"
)

type assetsOptions struct {
	Home    string
	Force   bool
	Channel string
	Version string
	BaseURL string
	Repo    string
}

func assetsCommand(args []string) error {
	if len(args) == 0 {
		return errors.New(assetsUsage)
	}
	switch args[0] {
	case "install-linux":
		return assetsInstallLinux(args[1:])
	default:
		return fmt.Errorf("unknown assets command %q", args[0])
	}
}

func assetsInstallLinux(args []string) error {
	opts := assetsOptions{
		Channel: defaultAssetsChannel,
		BaseURL: defaultAssetsBaseURL,
	}
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home":
			if err := nextValue(args, &i, "--home"); err != nil {
				return err
			}
			opts.Home = args[i]
		case strings.HasPrefix(args[i], "--home="):
			opts.Home = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--force":
			opts.Force = true
		case args[i] == "--channel":
			if err := nextValue(args, &i, "--channel"); err != nil {
				return err
			}
			opts.Channel = args[i]
		case strings.HasPrefix(args[i], "--channel="):
			opts.Channel = strings.TrimPrefix(args[i], "--channel=")
		case args[i] == "--version":
			if err := nextValue(args, &i, "--version"); err != nil {
				return err
			}
			opts.Version = args[i]
		case strings.HasPrefix(args[i], "--version="):
			opts.Version = strings.TrimPrefix(args[i], "--version=")
		case args[i] == "--base-url":
			if err := nextValue(args, &i, "--base-url"); err != nil {
				return err
			}
			opts.BaseURL = args[i]
		case strings.HasPrefix(args[i], "--base-url="):
			opts.BaseURL = strings.TrimPrefix(args[i], "--base-url=")
		case args[i] == "--repo":
			if err := nextValue(args, &i, "--repo"); err != nil {
				return err
			}
			opts.Repo = args[i]
		case strings.HasPrefix(args[i], "--repo="):
			opts.Repo = strings.TrimPrefix(args[i], "--repo=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			return errors.New(assetsUsage)
		}
	}
	if opts.Channel == "" || strings.IndexFunc(opts.Channel, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-')
	}) >= 0 {
		return fmt.Errorf("invalid channel name %q", opts.Channel)
	}
	if opts.Version != "" {
		if !strings.HasPrefix(opts.Version, "v") {
			opts.Version = "v" + opts.Version
		}
		if strings.ContainsAny(opts.Version, "/ ") {
			return fmt.Errorf("invalid release version %q", opts.Version)
		}
	}
	opts.BaseURL = strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if opts.BaseURL == "" {
		return errors.New("--base-url cannot be empty")
	}
	dir, err := homeDir(opts.Home)
	if err != nil {
		return err
	}
	return installLinuxAssets(dir, opts)
}
