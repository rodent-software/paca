// Command paca is the portable Go implementation in progress.
//
// This first slice is the M1 foundation: image inspection and the OCI model.
// VM lifecycle drivers are added in later milestones.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/oci"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}
	switch os.Args[1] {
	case "version", "--version", "-v":
		fmt.Println("paca dev (go)")
	case "image":
		imageCommand(os.Args[2:])
	case "agent":
		agentCommand(os.Args[2:])
	case "run", "create", "exec", "cp", "stop", "rm", "ps", "list", "gc", "ip", "__vmhost":
		sessionCommand(os.Args[1], os.Args[2:])
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "paca: unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println(`paca — portable OCI VM runtime

Usage:
  paca version
  paca image list [--home <path>]
  paca image inspect <image> [--json] [--home <path>]
  paca image resolve <reference> [--username <user> --password <pass>]
  paca image pull <reference> [--name <name>] [--force] [--agent <path>] [--home <path>]
  paca image push <image> [--to <reference>] [--home <path>]
  paca image commit <run> <image> [--force] [--home <path>]
  paca image prepare <image> [--agent <path>] [--password <password>] [--force]
  paca image store [--home <path>]
  paca agent list
  paca agent extract <darwin/arm64|windows/amd64|linux/amd64|linux/arm64> <path>
  paca run <image|reference> [--name <name>] [--kernel <path>] [--initramfs <path>]
             [--cloud-hypervisor <path>] [--virtiofsd <path>] [--rootfs memory|disk|copy] [--cpu <n>]
             [--memory <MiB>] [--network none|nat] [--user <user>]
             [--cwd <path>] [--env K=V]... [--publish <host>:<guest>]...
             [--boot-timeout <seconds>]
             [--timeout <seconds>] [--keep]
             [-- <command>]
  paca create <image> [--name <name>] [--network none|nat|bridge] [--rootfs memory|disk|copy] [--memory <MiB>]
              [--cpu <n>] [--boot-timeout <seconds>] [--publish <host>:<guest>]...
              [--share <host>[:<tag>][:<guest-path>][:ro]]...
  paca exec <run> [--cwd <path>] [--user <user>] [--env K=V]... [--stdin] -- <command>
  paca cp <host-path> <run>:<guest-path>   (or the reverse)
  paca stop <run> | paca rm [--force] <run> | paca ps [--format json] | paca gc

This Go binary implements the image model, the Linux rootfs microVM (paca run
on a KVM host), and the embedded guest agents. The macOS VZ lifecycle and
Windows/HCS commands are still being ported.`)
}

func agentCommand(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: paca agent <list|extract>")
		os.Exit(2)
	}
	switch args[0] {
	case "list":
		fmt.Printf("%-16s %-20s %s\n", "PLATFORM", "FILENAME", "EMBEDDED")
		for _, platform := range agentbin.All() {
			fmt.Printf("%-16s %-20s %v\n", platform, platform.Filename(), agentbin.Available())
		}
	case "extract":
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: paca agent extract <darwin/arm64|windows/amd64|linux/amd64|linux/arm64> <path>")
			os.Exit(2)
		}
		var platform agentbin.Platform
		switch args[1] {
		case "darwin/arm64", "darwin":
			platform = agentbin.Darwin
		case "windows/amd64", "windows":
			platform = agentbin.Windows
		case "linux/amd64", "linux":
			platform = agentbin.LinuxAMD64
		case "linux/arm64":
			platform = agentbin.LinuxARM64
		default:
			fail(fmt.Errorf("unsupported guest agent platform %q", args[1]))
		}
		if err := platform.Extract(args[2]); err != nil {
			if errors.Is(err, agentbin.ErrNotEmbedded) {
				fail(fmt.Errorf("%w; run Scripts/build-agents.sh and use the tagged binary", err))
			}
			fail(err)
		}
		fmt.Printf("extracted %s agent to %s\n", platform, args[2])
	default:
		fmt.Fprintf(os.Stderr, "paca agent: unknown command %q\n", args[0])
		os.Exit(2)
	}
}

func imageCommand(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: paca image <list|inspect|store>")
		os.Exit(2)
	}
	switch args[0] {
	case "list":
		imageList(args[1:])
	case "inspect":
		imageInspect(args[1:])
	case "store":
		imageStore(args[1:])
	case "resolve":
		imageResolve(args[1:])
	case "pull":
		imagePull(args[1:])
	case "push":
		imagePush(args[1:])
	case "commit":
		imageCommitCommand(args[1:])
	case "prepare":
		imagePrepareCommand(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "paca image: unknown command %q\n", args[0])
		os.Exit(2)
	}
}

func homeDir(flagHome string) (string, error) {
	if flagHome != "" {
		return filepath.Abs(flagHome)
	}
	return home.Dir()
}

func imageList(args []string) {
	fs := flag.NewFlagSet("image list", flag.ExitOnError)
	flagHome := fs.String("home", "", "Paca home (defaults to PACA_HOME or ~/.paca)")
	_ = fs.Parse(args)
	dir, err := homeDir(*flagHome)
	if err != nil {
		fail(err)
	}
	images, err := image.List(dir)
	if err != nil {
		fail(err)
	}
	if len(images) == 0 {
		fmt.Printf("no local images in %s\n", home.VMs(dir))
		return
	}
	fmt.Printf("%-32s %-16s %-10s %10s  %s\n", "NAME", "PLATFORM", "STATE", "DISK", "REFERENCE")
	for _, img := range images {
		state := "unprepared"
		if img.Prepared() {
			state = "prepared"
		}
		reference := "-"
		if img.Source != nil {
			reference = img.Source.Reference
		}
		fmt.Printf("%-32s %-16s %-10s %10s  %s\n",
			img.Name, img.GuestPlatform().String(), state,
			humanBytes(img.Summary().DiskBytes), reference)
	}
}

func imageInspect(args []string) {
	// Accept both "inspect <image> --json" and "inspect --json <image>".
	var (
		flagHome string
		asJSON   bool
		name     string
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			asJSON = true
		case args[i] == "--home":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "paca image inspect: --home needs a path")
				os.Exit(2)
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			fmt.Fprintf(os.Stderr, "paca image inspect: unknown option %q\n", args[i])
			os.Exit(2)
		default:
			if name != "" {
				fmt.Fprintln(os.Stderr, "usage: paca image inspect <image> [--json]")
				os.Exit(2)
			}
			name = args[i]
		}
	}
	if name == "" {
		fmt.Fprintln(os.Stderr, "usage: paca image inspect <image> [--json]")
		os.Exit(2)
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	img, err := image.Load(home.ImageDir(dir, name))
	if err != nil {
		fail(err)
	}
	summary := img.Summary()
	if asJSON {
		data, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			fail(err)
		}
		fmt.Println(string(data))
		return
	}
	fmt.Printf("image      %s\n", summary.Name)
	if summary.Reference != "" {
		fmt.Printf("reference  %s\n", summary.Reference)
	}
	if summary.Digest != "" {
		fmt.Printf("digest     %s\n", summary.Digest)
	}
	fmt.Printf("platform   %s\n", imagePlatform(summary))
	fmt.Printf("driver     %s\n", summary.Driver)
	fmt.Printf("disk       %s (%s)\n", humanBytes(summary.DiskBytes), summary.DiskFormat)
	if summary.NVRAMBytes > 0 {
		fmt.Printf("nvram      %s\n", humanBytes(summary.NVRAMBytes))
	}
	if summary.Prepared {
		fmt.Printf("agent      prepared, protocol %d, port %d\n", summary.AgentProtocol, summary.AgentPort)
		if summary.InstalledAt != "" {
			fmt.Printf("installed  %s\n", summary.InstalledAt)
		}
	} else {
		fmt.Println("agent      not prepared")
	}
	if summary.AssembledAt != "" {
		fmt.Printf("assembled  %s (%d chunks)\n", summary.AssembledAt, summary.Chunks)
	}
}

func imageResolve(args []string) {
	var (
		username, password string
		reference          string
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--username":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--username needs a value"))
			}
			i++
			username = args[i]
		case strings.HasPrefix(args[i], "--username="):
			username = strings.TrimPrefix(args[i], "--username=")
		case args[i] == "--password":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--password needs a value"))
			}
			i++
			password = args[i]
		case strings.HasPrefix(args[i], "--password="):
			password = strings.TrimPrefix(args[i], "--password=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if reference != "" {
				fail(fmt.Errorf("usage: paca image resolve <reference>"))
			}
			reference = args[i]
		}
	}
	if reference == "" {
		fmt.Fprintln(os.Stderr, "usage: paca image resolve <reference> [--username <user> --password <pass>]")
		os.Exit(2)
	}
	ref, err := oci.ParseReference(reference)
	if err != nil {
		fail(err)
	}
	credentials, err := oci.LoadCredentials(ref.Registry, username, password, nil)
	if err != nil {
		fail(err)
	}
	client := oci.NewRegistryClient(ref, credentials)
	resolved, err := client.Resolve(context.Background())
	if err != nil {
		fail(err)
	}
	fmt.Printf("reference  %s\n", resolved.Reference)
	if resolved.Platform != nil {
		fmt.Printf("platform   %s\n", resolved.Platform)
	}
	fmt.Printf("manifest   %s (%s)\n", resolved.Digest, resolved.MediaType)
	if resolved.IndexDigest != nil {
		fmt.Printf("index      %s\n", resolved.IndexDigest)
	}
	if resolved.Manifest.Config != nil {
		fmt.Printf("config     %s (%s, %d bytes)\n", resolved.Manifest.Config.Digest,
			resolved.Manifest.Config.MediaType, resolved.Manifest.Config.Size)
	}
	for index, layer := range resolved.Manifest.Layers {
		fmt.Printf("layer %-3d  %s (%s, %d bytes)\n", index, layer.Digest,
			layer.MediaType, layer.Size)
	}
}

func imagePull(args []string) {
	var (
		name, flagHome, username, password, reference, agentPath string
		force                                                    bool
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--name":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--name needs a value"))
			}
			i++
			name = args[i]
		case strings.HasPrefix(args[i], "--name="):
			name = strings.TrimPrefix(args[i], "--name=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--home needs a value"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--username":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--username needs a value"))
			}
			i++
			username = args[i]
		case strings.HasPrefix(args[i], "--username="):
			username = strings.TrimPrefix(args[i], "--username=")
		case args[i] == "--password":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--password needs a value"))
			}
			i++
			password = args[i]
		case strings.HasPrefix(args[i], "--password="):
			password = strings.TrimPrefix(args[i], "--password=")
		case args[i] == "--agent":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--agent needs a path"))
			}
			i++
			agentPath = args[i]
		case strings.HasPrefix(args[i], "--agent="):
			agentPath = strings.TrimPrefix(args[i], "--agent=")
		case args[i] == "--force":
			force = true
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if reference != "" {
				fail(fmt.Errorf("usage: paca image pull <reference>"))
			}
			reference = args[i]
		}
	}
	if reference == "" {
		fmt.Fprintln(os.Stderr, "usage: paca image pull <reference> [--name <name>] [--force] [--agent <path>]")
		os.Exit(2)
	}
	ref, err := oci.ParseReference(reference)
	if err != nil {
		fail(err)
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	credentials, err := oci.LoadCredentials(ref.Registry, username, password, nil)
	if err != nil {
		fail(err)
	}
	var agent []byte
	if agentPath != "" {
		agent, err = os.ReadFile(agentPath)
		if err != nil {
			fail(err)
		}
	} else {
		agent, _ = agentbin.Linux().Binary()
	}
	fmt.Fprintf(os.Stderr, "resolving %s\n", ref)
	img, err := image.Pull(context.Background(), dir, reference, image.PullOptions{
		Name: name, Force: force, Credentials: credentials, Agent: agent,
		Log: func(message string) { fmt.Fprintln(os.Stderr, message) },
	})
	if err != nil {
		fail(err)
	}
	if img.IsRootfs() && !img.Prepared() {
		fmt.Fprintln(os.Stderr, "warning: no Linux agent was embedded or passed with --agent; `paca run` will need one")
	}
	fmt.Printf("pulled %s as %s\n", img.Source.Digest, img.Name)
}

func imagePush(args []string) {
	var (
		imageName, to, flagHome, username, password string
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--to":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--to needs a reference"))
			}
			i++
			to = args[i]
		case strings.HasPrefix(args[i], "--to="):
			to = strings.TrimPrefix(args[i], "--to=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--home needs a value"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--username":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--username needs a value"))
			}
			i++
			username = args[i]
		case strings.HasPrefix(args[i], "--username="):
			username = strings.TrimPrefix(args[i], "--username=")
		case args[i] == "--password":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--password needs a value"))
			}
			i++
			password = args[i]
		case strings.HasPrefix(args[i], "--password="):
			password = strings.TrimPrefix(args[i], "--password=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if imageName != "" {
				fail(fmt.Errorf("usage: paca image push <image> [--to <reference>]"))
			}
			imageName = args[i]
		}
	}
	if imageName == "" {
		fmt.Fprintln(os.Stderr, "usage: paca image push <image> [--to <reference>]")
		os.Exit(2)
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	img, err := image.Load(home.ImageDir(dir, imageName))
	if err != nil {
		fail(err)
	}
	reference := to
	if reference == "" {
		if img.Source == nil || img.Source.Reference == "" {
			fail(fmt.Errorf("image %s has no source reference; use --to", imageName))
		}
		reference = img.Source.Reference
	}
	ref, err := oci.ParseReference(reference)
	if err != nil {
		fail(err)
	}
	credentials, err := oci.LoadCredentials(ref.Registry, username, password, nil)
	if err != nil {
		fail(err)
	}
	store, err := oci.NewContentStore(home.Store(dir))
	if err != nil {
		fail(err)
	}
	client := oci.NewRegistryClient(ref, credentials)
	fmt.Fprintf(os.Stderr, "pushing %s -> %s\n", imageName, ref)
	outcome, err := image.Push(context.Background(), img, ref, store, client, func(message string) {
		fmt.Fprintln(os.Stderr, message)
	})
	if err != nil {
		fail(err)
	}
	fmt.Printf("pushed %s@%s (%d uploaded, %d already present, %d bytes)\n",
		ref, outcome.Digest, outcome.Uploaded, outcome.Skipped, outcome.Bytes)
}

func imageStore(args []string) {
	fs := flag.NewFlagSet("image store", flag.ExitOnError)
	flagHome := fs.String("home", "", "Paca home (defaults to PACA_HOME or ~/.paca)")
	_ = fs.Parse(args)
	dir, err := homeDir(*flagHome)
	if err != nil {
		fail(err)
	}
	fmt.Println(home.Store(dir))
}

func imagePlatform(summary image.Summary) string {
	return summary.OS + "/" + summary.Arch
}

func humanBytes(bytes int64) string {
	const (
		KiB = 1024
		MiB = 1024 * KiB
		GiB = 1024 * MiB
	)
	switch {
	case bytes >= GiB:
		return fmt.Sprintf("%.1f GiB", float64(bytes)/GiB)
	case bytes >= MiB:
		return fmt.Sprintf("%.1f MiB", float64(bytes)/MiB)
	case bytes >= KiB:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/KiB)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "paca:", err)
	os.Exit(1)
}
