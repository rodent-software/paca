package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"rodent.software/paca/internal/runtime"
)

func networkCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: paca network log <run>")
	}
	if args[0] != "log" {
		return fmt.Errorf("unknown network subcommand %q", args[0])
	}
	homePath, name := "", ""
	for i := 1; i < len(args); i++ {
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
			if name != "" {
				return errors.New("usage: paca network log <run> [--home <path>]")
			}
			name = args[i]
		}
	}
	if name == "" {
		return errors.New("usage: paca network log <run> [--home <path>]")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	path, err := runtime.NetworkLogPath(dir, name)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(data)
	return err
}
