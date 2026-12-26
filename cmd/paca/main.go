// Command paca is the portable Go implementation.
//
// The image model is Paca-native: Pacafile definitions, Paca manifests and a
// generic artifact store. It implements the macOS VZ lifecycle (including
// Linux guests on VZ) and the Windows HCS runtime.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	baseimages "rodent.software/paca/images"
	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/build"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/linuxassets"
	"rodent.software/paca/pacafile"
)

// version is set by a release build with -X main.version=...
var version string

// exitProcess is os.Exit except in tests that exercise CLI error paths.
var exitProcess = os.Exit

// buildVersion is what `paca version` prints. A stamped build prints the
// release tag; a source build prints the commit Go recorded, with .dirty when
// the tree had uncommitted changes.
func buildVersion() string {
	if version != "" {
		return withoutV(version)
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "devel"
	}
	return versionFromBuildInfo(info)
}

func versionFromBuildInfo(info *debug.BuildInfo) string {
	revision, dirty := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			dirty = setting.Value == "true"
		}
	}
	revision = strings.TrimSpace(revision)
	if revision != "" {
		if len(revision) > 12 {
			revision = revision[:12]
		}
		if dirty {
			revision += ".dirty"
		}
		return revision
	}
	if value := strings.TrimSpace(info.Main.Version); value != "" && value != "(devel)" {
		return withoutV(value)
	}
	return "devel"
}

func withoutV(value string) string { return strings.TrimPrefix(strings.TrimSpace(value), "v") }

func main() {
	linuxassets.SetHostVersion(buildVersion(), version != "")
	if len(os.Args) < 2 {
		usage()
		return
	}
	switch os.Args[1] {
	case "version", "--version", "-v":
		fmt.Println("paca " + buildVersion())
	case "image":
		imageCommand(os.Args[2:])
	case "build":
		buildCommand(os.Args[2:])
	case "init":
		initCommand(os.Args[2:])
	case "source":
		if err := sourceCommand(os.Args[2:]); err != nil {
			fail(err)
		}
	case "agent":
		agentCommand(os.Args[2:])
	case "assets":
		if err := assetsCommand(os.Args[2:]); err != nil {
			fail(err)
		}
	case "run", "create", "exec", "cp", "stop", "rm", "ps", "list", "gc", "ip", "network", "capabilities", "__vmhost":
		sessionCommand(os.Args[1], os.Args[2:])
	case "snapshot":
		if err := snapshotCommand(os.Args[2:]); err != nil {
			fail(err)
		}
	case "secret":
		if err := secretCommand(os.Args[2:]); err != nil {
			fail(err)
		}
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "paca: unknown command %q\n", os.Args[1])
		usage()
		exitProcess(2)
	}
}

func usage() {
	fmt.Println(`paca — VM runtime for Paca images

Usage:
  paca version
  paca image list [--home <path>]
  paca image inspect <image> [--json] [--home <path>]
  paca image commit <run> <image> [--force] [--home <path>]
  paca image prepare <image> [--agent <path>] [--password <password>] [--force] [--vtpm]
  paca image prune [--images] [--age <seconds|duration>] [--dry-run] [--home <path>]
  paca image bootstrap <catalog-name> [--source <local-media>] [-t <name>] [--home <path>]
  paca image bootstrap --list
  paca build -f Pacafile [--check] [--print-plan] [--no-cache] [--keep] [--locked] [-t <name>] [--home <path>] [--secret id=env:VAR]... [--secret-file <path|->]...
  paca build --schema
  paca init [path] [--name <image-name>] [--scratch <catalog-name>]
  paca source list | paca source verify <catalog-name> | paca source prune [--home <path>]
  paca agent list
  paca agent extract <darwin/arm64|windows/amd64|linux/amd64|linux/arm64> <path>
  paca assets install-linux [--home <path>] [--force] [--channel <name>] [--version <tag>] [--base-url <url>]
  paca run <image> [--name <name>] [--agent <path>] [--kernel <path>] [--initramfs <path>]
             [--rootfs memory|disk|copy] [--cpu <n>]
             [--memory <MiB>] [--network none|nat] [--policy <preset|file>]... [--no-image-policy] [--user <user>] [--snapshot <name>]
             [--cwd <path>] [--env K=V]... [--publish <host>:<guest>]... [--vtpm]
             [--secret <id>=<source>[,target=<guest-path>]]...
             [--secret-file <path|->]...
             [--share <host>[:<tag>][:<guest-path>][:ro]]...
             [--boot-timeout <seconds>]
             [--timeout <seconds>] [--keep] [--timing]
             [-- <command>]
  paca create <image> [--name <name>] [--network none|nat] [--policy <preset|file>]... [--no-image-policy] [--rootfs memory|disk|copy] [--memory <MiB>]
              [--cpu <n>] [--boot-timeout <seconds>] [--publish <host>:<guest>]... [--snapshot <name>] [--vtpm]
              [--secret <id>=<source>[,target=<guest-path>]]...
              [--secret-file <path|->]...
             [--share <host>[:<tag>][:<guest-path>][:ro]]...
              [--kernel <path>] [--initramfs <path>] [--agent <path>]
  paca snapshot create <image> --name <name> [--cpu <n>] [--memory <MiB>] [-- <command>]
  paca snapshot list [--json] | paca snapshot inspect <name> [--json] | paca snapshot rm <name>
  paca secret set <name> | paca secret ls | paca secret rm <name>
  paca exec <run> [--cwd <path>] [--user <user>] [--env K=V]... [--stdin] -- <command>
  paca cp <host-path> <run>:<guest-path>   (or the reverse)
  paca stop [--force] <run> | paca rm [--force] <run> | paca ps [--format json] | paca gc
  paca network log <run>
  paca capabilities [--json]

This Go binary implements the Paca image model, the macOS VZ lifecycle
(macOS and Linux rootfs guests), host-local snapshot restore for macOS and
Windows guests, the Linux rootfs microVM (KVM, arm64 VZ on macOS, and amd64 HCS
on Windows), the embedded guest agents, and the Windows HCS runtime.`)
}

func buildCommand(args []string) {
	var (
		file       = "Pacafile"
		checkOnly  bool
		printPlan  bool
		showSchema bool
		tag        string
		flagHome   string
		secrets    = map[string]string{}
		noCache    bool
		keep       bool
		locked     bool
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-f" || args[i] == "--file":
			if i+1 >= len(args) {
				fail(fmt.Errorf("%s needs a path", args[i]))
			}
			i++
			file = args[i]
		case strings.HasPrefix(args[i], "--file="):
			file = strings.TrimPrefix(args[i], "--file=")
		case args[i] == "--check":
			checkOnly = true
		case args[i] == "--no-cache":
			noCache = true
		case args[i] == "--keep":
			keep = true
		case args[i] == "--locked" || args[i] == "--frozen":
			locked = true
		case args[i] == "--schema":
			showSchema = true
		case args[i] == "--secret":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--secret needs id=source"))
			}
			i++
			id, source, ok := strings.Cut(args[i], "=")
			if !ok || id == "" || source == "" {
				fail(fmt.Errorf("--secret needs id=source"))
			}
			secrets[id] = source
		case strings.HasPrefix(args[i], "--secret="):
			id, source, ok := strings.Cut(strings.TrimPrefix(args[i], "--secret="), "=")
			if !ok || id == "" || source == "" {
				fail(fmt.Errorf("--secret needs id=source"))
			}
			secrets[id] = source
		case args[i] == "--secret-file":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--secret-file needs a path or - for stdin"))
			}
			i++
			if err := appendBuildSecretFile(args[i], secrets); err != nil {
				fail(err)
			}
		case strings.HasPrefix(args[i], "--secret-file="):
			if err := appendBuildSecretFile(strings.TrimPrefix(args[i], "--secret-file="), secrets); err != nil {
				fail(err)
			}
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--home needs a path"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--print-plan":
			printPlan = true
		case args[i] == "-t" || args[i] == "--tag":
			if i+1 >= len(args) {
				fail(fmt.Errorf("%s needs a reference", args[i]))
			}
			i++
			tag = args[i]
		case strings.HasPrefix(args[i], "--tag="):
			tag = strings.TrimPrefix(args[i], "--tag=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			fail(fmt.Errorf("usage: paca build -f Pacafile [--check] [--print-plan] [--no-cache] [--locked] [-t <name>] [--home <path>] [--secret id=env:VAR]"))
		}
	}
	if showSchema {
		fmt.Print(pacafile.Schema())
		return
	}
	definition, err := pacafile.Load(file)
	if err != nil {
		fail(err)
	}
	hostOS, hostArch := pacafile.HostPlatform()
	plan, err := pacafile.ResolveWithOptions(definition, hostOS, hostArch, pacafile.ResolveOptions{
		Target: tag,
	})
	if err != nil {
		fail(err)
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	if checkOnly || printPlan {
		if checkOnly {
			if err := build.Preflight(plan, secrets, dir); err != nil {
				fail(err)
			}
		}
		if printPlan {
			if !checkOnly {
				if err := pacafile.CheckFiles(plan.File); err != nil {
					fail(err)
				}
			}
			baseDigest := plan.ScratchDigest.String()
			if err := printBuildPlan(os.Stdout, plan, baseDigest); err != nil {
				fail(err)
			}
		}
		if checkOnly {
			fmt.Printf("Pacafile %s is valid for %s/%s (%s)\n",
				definition.Name, plan.Platform.OS, plan.Platform.Arch, plan.Backend)
		}
		return
	}
	buildOptions := build.Options{
		Log:    os.Stderr,
		Output: os.Stdout,
		Keep:   keep,
		Locked: locked,
	}
	if err := build.Execute(plan, dir, secrets, file+".lock", !noCache, buildOptions); err != nil {
		fail(err)
	}
}

// effectiveNetwork reports the network a build will use when the file omits it.
func effectiveNetwork(platform pacafile.Platform, network string) string {
	if network != "" {
		return network
	}
	if platform.OS == "macos" {
		return "nat"
	}
	return "none"
}

func effectiveCPU(platform pacafile.Platform, cpu int) string {
	if cpu > 0 {
		return strconv.Itoa(cpu)
	}
	if platform.OS == "linux" {
		return "2 (default)"
	}
	return "(image default)"
}

func effectiveMemory(platform pacafile.Platform, memory pacafile.Memory) string {
	if memory != "" {
		return string(memory)
	}
	if platform.OS == "linux" {
		return "512MiB (default)"
	}
	return "(image default)"
}

// initCommand writes a starter self-contained PacaFile from a catalog source.
func initCommand(args []string) {
	var path, name, catalog string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--from":
			fail(errors.New("--from was removed: every PacaFile is a complete image definition built from bootstrap media; use `paca init [path] --name <name>` (host default catalog) or `paca init [path] --scratch <catalog-name>`"))
		case strings.HasPrefix(args[i], "--from="):
			fail(errors.New("--from was removed: every PacaFile is a complete image definition built from bootstrap media; use `--name` and `--scratch <catalog-name>`"))
		case args[i] == "--name":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--name needs an image name"))
			}
			i++
			name = args[i]
		case strings.HasPrefix(args[i], "--name="):
			name = strings.TrimPrefix(args[i], "--name=")
		case args[i] == "--scratch" || args[i] == "--catalog" || args[i] == "--bootstrap":
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				catalog = args[i]
			}
		case strings.HasPrefix(args[i], "--scratch="):
			catalog = strings.TrimPrefix(args[i], "--scratch=")
		case strings.HasPrefix(args[i], "--catalog="):
			catalog = strings.TrimPrefix(args[i], "--catalog=")
		case strings.HasPrefix(args[i], "--bootstrap="):
			catalog = strings.TrimPrefix(args[i], "--bootstrap=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if path != "" {
				fail(errors.New("usage: paca init [path] [--name <image-name>] [--scratch <catalog-name>]"))
			}
			path = args[i]
		}
	}
	if path == "" {
		path = "Pacafile"
	}
	if _, err := os.Stat(path); err == nil {
		fail(fmt.Errorf("%s already exists", path))
	}
	var entry baseimages.CatalogEntry
	var err error
	if catalog != "" {
		entry, err = resolveCatalogEntry(catalog)
	} else {
		hostOS, hostArch := pacafile.HostPlatform()
		entry, err = defaultInitCatalog(hostOS, hostArch)
	}
	if err != nil {
		fail(err)
	}
	if name == "" {
		name = defaultInitName(path)
	}
	if err := pacafile.ValidateImageName(name); err != nil {
		fail(fmt.Errorf("--name: %w", err))
	}
	template := scratchInitTemplate(path, name, entry)
	if err := os.WriteFile(path, []byte(template), 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s\n", path)
	fmt.Printf("next: paca build -f %s --check\n", path)
	fmt.Printf("      paca build -f %s\n", path)
	fmt.Printf("      paca run %s -- /bin/sh\n", name)
}

func defaultInitCatalog(hostOS, hostArch string) (baseimages.CatalogEntry, error) {
	switch {
	case hostOS == "windows" && hostArch == "amd64":
		if entry, ok := baseimages.Lookup("windows-11-enterprise-eval-amd64"); ok {
			return entry, nil
		}
	case hostOS == "darwin" && hostArch == "arm64":
		if entry, ok := baseimages.Lookup("macos-27.3.1-arm64"); ok {
			return entry, nil
		}
	}
	if entry, ok := baseimages.Lookup("ubuntu-24.04.5-" + hostArch); ok {
		return entry, nil
	}
	for _, entry := range baseimages.Entries() {
		if entry.Kind == "linux" && entry.Arch == hostArch {
			return entry, nil
		}
	}
	names := make([]string, 0, len(baseimages.Entries()))
	for _, entry := range baseimages.Entries() {
		names = append(names, entry.Name)
	}
	return baseimages.CatalogEntry{}, fmt.Errorf("no built-in catalog image matches %s/%s; pass --scratch with one of: %s", hostOS, hostArch, strings.Join(names, ", "))
}

func defaultInitName(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if base != "" && base != "Pacafile" && base != "PacaFile" {
		return sanitizeName(base)
	}
	if dir := filepath.Dir(path); dir != "." && dir != string(filepath.Separator) && dir != "" {
		return sanitizeName(filepath.Base(dir))
	}
	if wd, err := os.Getwd(); err == nil {
		return sanitizeName(filepath.Base(wd))
	}
	return "my-image"
}

func scratchInitTemplate(path, name string, entry baseimages.CatalogEntry) string {
	run := strings.TrimSpace(entry.Run)
	if run == "" {
		run = "echo ready"
	}
	shell := ""
	if strings.TrimSpace(entry.Shell) != "" {
		shell = fmt.Sprintf("  shell: %q\n", entry.Shell)
	}
	return fmt.Sprintf(`# One self-contained Paca image definition. The catalog source supplies the
# platform and installation media (with its pinned checksum); it builds on
# this host with no prebuilt base image.
# Validate without downloading:
#   paca build -f %s --check
# Build and run:
#   paca build -f %s
#   paca run %s -- /bin/sh
name: %s
bootstrap: %s
build:
%s  steps:
    - run: %q
`, path, path, name, name, entry.Name, shell, run)
}

// sanitizeName turns a directory name into a valid image name.
func sanitizeName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-', r == '/':
			return r
		default:
			return '-'
		}
	}, name)
	name = strings.Trim(name, "-._/")
	if name == "" {
		return "my-image"
	}
	return name
}

func agentCommand(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: paca agent <list|extract>")
		exitProcess(2)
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
			exitProcess(2)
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
				fail(fmt.Errorf("%w; run scripts/build-agents.sh and use the tagged binary", err))
			}
			fail(err)
		}
		fmt.Printf("extracted %s agent to %s\n", platform, args[2])
	default:
		fmt.Fprintf(os.Stderr, "paca agent: unknown command %q\n", args[0])
		exitProcess(2)
	}
}

func imageCommand(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: paca image <list|inspect|prune|bootstrap|commit|prepare>")
		exitProcess(2)
	}
	switch args[0] {
	case "list":
		imageList(args[1:])
	case "inspect":
		imageInspect(args[1:])
	case "prune":
		imagePrune(args[1:])
	case "bootstrap":
		imageBootstrapCommand(args[1:])
	case "commit":
		imageCommitCommand(args[1:])
	case "prepare":
		imagePrepareCommand(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "paca image: unknown command %q\n", args[0])
		exitProcess(2)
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
	fmt.Printf("%-32s %-16s %-10s %10s  %s\n", "NAME", "PLATFORM", "STATE", "DISK", "DEFINITION")
	for _, img := range images {
		state := "unprepared"
		if img.Prepared() {
			state = "prepared"
		}
		recipe := "-"
		if img.Source != nil {
			recipe = img.Source.Definition
			if recipe == "" {
				recipe = img.Source.Reference
			}
		}
		fmt.Printf("%-32s %-16s %-10s %10s  %s\n",
			img.Name, img.GuestPlatform().String(), state,
			humanBytes(img.Summary().DiskBytes), recipe)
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
				exitProcess(2)
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			fmt.Fprintf(os.Stderr, "paca image inspect: unknown option %q\n", args[i])
			exitProcess(2)
		default:
			if name != "" {
				fmt.Fprintln(os.Stderr, "usage: paca image inspect <image> [--json]")
				exitProcess(2)
			}
			name = args[i]
		}
	}
	if name == "" {
		fmt.Fprintln(os.Stderr, "usage: paca image inspect <image> [--json]")
		exitProcess(2)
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
	if summary.VTPM {
		fmt.Println("vtpm       default enabled")
	}
	if summary.Prepared {
		fmt.Printf("agent      prepared, protocol %d, port %d\n", summary.AgentProtocol, summary.AgentPort)
		if summary.InstalledAt != "" {
			fmt.Printf("installed  %s\n", summary.InstalledAt)
		}
	} else {
		fmt.Println("agent      not prepared")
	}
	if summary.PolicyDigest != "" {
		fmt.Printf("policy     %s (default)\n", summary.PolicyDigest)
	}
	if summary.Definition != "" {
		fmt.Printf("definition %s\n", summary.Definition)
	}
	if summary.Base != "" {
		fmt.Printf("base       %s\n", summary.Base)
	}
	if summary.BuiltAt != "" {
		fmt.Printf("built      %s\n", summary.BuiltAt)
	}
}

func imagePrune(args []string) {
	var (
		flagHome string
		images   bool
		dryRun   bool
		age      time.Duration
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--images":
			images = true
		case args[i] == "--dry-run":
			dryRun = true
		case args[i] == "--age":
			if i+1 >= len(args) {
				fail(errors.New("--age needs a value"))
			}
			i++
			age = parseAge(args[i])
		case strings.HasPrefix(args[i], "--age="):
			age = parseAge(strings.TrimPrefix(args[i], "--age="))
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(errors.New("--home needs a value"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			fail(errors.New("usage: paca image prune [--images] [--age <seconds|duration>] [--dry-run]"))
		}
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	result, err := image.Prune(context.Background(), dir, image.PruneOptions{
		Images: images, Age: age, DryRun: dryRun,
		Log: func(message string) { fmt.Fprintln(os.Stderr, message) },
	})
	if err != nil {
		fail(err)
	}
	if dryRun {
		fmt.Printf("reclaimed 0 (dry run; %d image bytes would be freed)\n", result.ImageBytes)
		return
	}
	fmt.Printf("reclaimed %d\n", result.Reclaimed())
}

// parseAge accepts seconds, as Vole's executor sends, or a Go duration such as
// 24h. A bare number is seconds.
func parseAge(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		return time.Duration(seconds) * time.Second
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		fail(fmt.Errorf("invalid age %q", value))
	}
	return parsed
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
	exitProcess(1)
}
