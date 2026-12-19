//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"rodent.software/paca/internal/runtime"
)

func snapshotCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: paca snapshot <create|list|inspect|rm>")
	}
	switch args[0] {
	case "create":
		return snapshotCreateCommand(args[1:])
	case "list", "ls":
		return snapshotListCommand(args[1:])
	case "inspect", "show":
		return snapshotInspectCommand(args[1:])
	case "rm", "remove":
		return snapshotRemoveCommand(args[1:])
	default:
		return fmt.Errorf("unknown snapshot command %q", args[0])
	}
}

func snapshotCreateCommand(args []string) error {
	var (
		image, name, homePath string
		cpu, memory           int
		boot                  = 180
		command               []string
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
			name = args[i]
		case strings.HasPrefix(args[i], "--name="):
			name = strings.TrimPrefix(args[i], "--name=")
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
				return errors.New("usage: paca snapshot create <image> --name <name> [-- <command>]")
			}
			image = args[i]
		}
	}
	if image == "" || name == "" {
		return errors.New("usage: paca snapshot create <image> --name <name> [-- <command>]")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	record, err := runtime.MacOSSnapshotCreate(ctx, dir, image, runtime.SnapshotCreateOptions{
		Name: name, CPUCount: cpu, MemoryMiB: memory,
		BootTimeout: time.Duration(boot) * time.Second,
		Command:     command,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Log:         func(message string) { fmt.Fprintln(os.Stderr, "paca:", message) },
	})
	if err != nil {
		return err
	}
	fmt.Printf("created snapshot %s from %s (cpu %d, memory %d MiB, state %s, disk %s)\n",
		record.Name, record.Image, record.CPU, record.MemoryMiB,
		snapshotSize(record.StateBytes), snapshotSize(record.DiskBytes))
	return nil
}

func snapshotListCommand(args []string) error {
	homePath, asJSON := "", false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			asJSON = true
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
			return errors.New("usage: paca snapshot list [--json]")
		}
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	records, err := runtime.MacOSSnapshotList(dir)
	if err != nil {
		return err
	}
	if asJSON {
		data, err := json.MarshalIndent(records, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	if len(records) == 0 {
		fmt.Println("no snapshots")
		return nil
	}
	fmt.Printf("%-28s %-12s %-6s %-8s %-10s %s\n", "NAME", "IMAGE", "CPUS", "MEMORY", "STATE", "CREATED")
	for _, record := range records {
		fmt.Printf("%-28s %-12s %-6d %-8s %-10s %s\n",
			record.Name, record.Image, record.CPU, fmt.Sprintf("%d MiB", record.MemoryMiB),
			snapshotSize(record.StateBytes), record.CreatedAt)
	}
	return nil
}

func snapshotInspectCommand(args []string) error {
	homePath, asJSON, name := "", false, ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			asJSON = true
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
				return errors.New("usage: paca snapshot inspect <name> [--json]")
			}
			name = args[i]
		}
	}
	if name == "" {
		return errors.New("usage: paca snapshot inspect <name> [--json]")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	record, err := runtime.MacOSSnapshotLoad(dir, name)
	if err != nil {
		return err
	}
	if asJSON {
		data, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	fmt.Printf("name       %s\n", record.Name)
	fmt.Printf("image      %s\n", record.Image)
	fmt.Printf("created    %s\n", record.CreatedAt)
	fmt.Printf("cpu        %d\n", record.CPU)
	fmt.Printf("memory     %d MiB\n", record.MemoryMiB)
	fmt.Printf("network    %s\n", record.Network)
	fmt.Printf("state      %s\n", snapshotSize(record.StateBytes))
	fmt.Printf("disk       %s\n", snapshotSize(record.DiskBytes))
	fmt.Printf("nvram      %s\n", snapshotSize(record.NVRAMBytes))
	fmt.Printf("fingerprint %s\n", record.Fingerprint)
	return nil
}

func snapshotRemoveCommand(args []string) error {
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
			if name != "" {
				return errors.New("usage: paca snapshot rm <name>")
			}
			name = args[i]
		}
	}
	if name == "" {
		return errors.New("usage: paca snapshot rm <name>")
	}
	dir, err := homeDir(homePath)
	if err != nil {
		return err
	}
	if err := runtime.MacOSSnapshotRemove(dir, name); err != nil {
		return err
	}
	fmt.Printf("removed snapshot %s\n", name)
	return nil
}

func snapshotSize(bytes int64) string {
	if bytes <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1024*1024))
}
