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
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/artifact/gitlfs"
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
		os.Exit(2)
	}
}

func usage() {
	fmt.Println(`paca — VM runtime for Paca artifacts

Usage:
  paca version
  paca image list [--home <path>]
  paca image inspect <image> [--json] [--home <path>]
  paca image commit <run> <image> [--force] [--home <path>]
  paca image prepare <image> [--agent <path>] [--password <password>] [--force] [--vtpm]
  paca image store [--home <path>]
  paca image save <image> [--to <reference>] [--home <path>]
  paca image push <image> [--to <reference>] [--prefix <prefix>] [--home <path>]
  paca image pull <reference> [--name <name>] [--force] [--prefix <prefix>] [--home <path>]
  paca image prune [--images] [--age <seconds|duration>] [--dry-run] [--home <path>]
  paca image import <name> (--rootfs <dir> | --rootfs-tar <file> | --disk <file>) [--os <os>] [--arch <arch>] [--nvram <file>] [--vtpm]
  paca image bootstrap <catalog-name> [--source <local-media>] [--push] [-t <reference>] [--home <path>]
  paca image bootstrap --list
  paca build -f Pacafile [--check] [--print-plan] [--no-cache] [--keep] [--locked] [--require-pinned] [--push] [-t <reference>] [--home <path>] [--secret id=env:VAR]... [--secret-file <path|->]...
  paca build --schema
  paca build -f Pacafile --pin [--home <path>]
  paca init [path] [--from <reference>] [--scratch <catalog-name>] [--home <path>]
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
		file          = "Pacafile"
		checkOnly     bool
		printPlan     bool
		showSchema    bool
		pin           bool
		tag           string
		flagHome      string
		secrets       = map[string]string{}
		noCache       bool
		requirePinned bool
		push          bool
		keep          bool
		locked        bool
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
		case args[i] == "--pin":
			pin = true
		case args[i] == "--require-pinned":
			requirePinned = true
		case args[i] == "--push":
			push = true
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
			fail(fmt.Errorf("usage: paca build -f Pacafile [--check] [--print-plan] [--no-cache] [--require-pinned] [--push] [-t <reference>] [--home <path>] [--secret id=env:VAR]"))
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
	if pin {
		pinBase(file, flagHome, definition)
		return
	}
	hostOS, hostArch := pacafile.HostPlatform()
	var buildLocator *directLocator
	if tag != "" {
		locator, ok, err := parseDirectLocator(tag)
		if err != nil {
			fail(err)
		}
		if ok {
			buildLocator = &locator
			tag = locator.Ref.String()
		}
	}
	plan, err := pacafile.ResolveWithOptions(definition, hostOS, hostArch, pacafile.ResolveOptions{
		RequirePinned: requirePinned,
		Target:        tag,
	})
	if err != nil {
		fail(err)
	}
	if plan.FloatingBase && !requirePinned {
		fmt.Fprintf(os.Stderr, "paca: from %q is not digest-pinned; the resolved digest will be written to %s.lock\n", definition.From, file)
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
			if err := checkBaseAvailable(plan, dir); err != nil {
				fail(err)
			}
		}
		if printPlan {
			if !checkOnly {
				if err := pacafile.CheckFiles(plan.File); err != nil {
					fail(err)
				}
			}
			baseDigest, err := resolveBaseForPlan(plan, dir)
			if err != nil {
				fail(err)
			}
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
	if push {
		out, err := artifact.ParseReference(plan.Target)
		if err != nil {
			fail(err)
		}
		if buildLocator != nil {
			if _, _, err := directStoreFor(*buildLocator, dir); err != nil {
				fail(err)
			}
		} else {
			if isLocalReference(out) {
				fail(errors.New("--push needs a remote -t, not a local reference"))
			}
			if _, _, err := remoteStoreFor(out, dir, ""); err != nil {
				fail(err)
			}
		}
	}
	buildOptions := build.Options{
		Log:    os.Stderr,
		Output: os.Stdout,
		Keep:   keep,
		Locked: locked,
		PushOutput: func(ctx context.Context, built image.Image, out artifact.Reference, options image.SaveOptions) (artifact.Digest, error) {
			if buildLocator != nil {
				store, rewritten, err := directStoreFor(*buildLocator, dir)
				if err != nil {
					return "", err
				}
				logical := buildLocator.Ref
				options.Reference = &logical
				return image.SaveWithOptions(ctx, built, rewritten, store, options)
			}
			return pushBuildOutput(ctx, dir, built, out, options)
		},
	}
	if err := build.Execute(plan, dir, secrets, file+".lock", !noCache, push, buildOptions); err != nil {
		fail(err)
	}
}

// checkBaseAvailable verifies that the base image resolves in the local
// artifact store so --check fails before a later build rather than after the
// user believes the Pacafile is ready.
func checkBaseAvailable(plan pacafile.Plan, homeDir string) error {
	if plan.File.IsScratch() {
		return nil
	}
	store, err := artifact.NewLocalStore(home.Store(homeDir))
	if err != nil {
		return err
	}
	from, err := artifact.ParseReference(plan.File.From)
	if err != nil {
		return fmt.Errorf("from: %w", err)
	}
	if _, err := store.Resolve(context.Background(), from); err != nil {
		if errors.Is(err, artifact.ErrNotFound) {
			return fmt.Errorf("base %s is not in the local store; pull it first with `paca image pull %s`", from, from)
		}
		return fmt.Errorf("resolve base %s: %w", from, err)
	}
	return nil
}

func resolveBaseForPlan(plan pacafile.Plan, homeDir string) (string, error) {
	if plan.File.IsScratch() {
		return plan.ScratchDigest.String(), nil
	}
	store, err := artifact.NewLocalStore(home.Store(homeDir))
	if err != nil {
		return "", err
	}
	from, err := artifact.ParseReference(plan.File.From)
	if err != nil {
		return "", fmt.Errorf("from: %w", err)
	}
	manifest, err := store.Resolve(context.Background(), from)
	if err != nil {
		if errors.Is(err, artifact.ErrNotFound) {
			return "", nil
		}
		return "", fmt.Errorf("resolve base %s: %w", from, err)
	}
	return manifest.Digest.String(), nil
}

// pinBase resolves the base image and rewrites the Pacafile's from field to the
// resolved digest.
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

func pinBase(file, flagHome string, definition pacafile.File) {
	if definition.IsScratch() {
		fail(errors.New("from: scratch has no base to pin; pin each bootstrap source sha256 instead"))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	from, err := artifact.ParseReference(definition.From)
	if err != nil {
		fail(err)
	}
	if from.Digest != "" && from.Tag == "" {
		fmt.Printf("%s is already pinned at %s\n", file, from.String())
		return
	}
	store, err := artifact.NewLocalStore(home.Store(dir))
	if err != nil {
		fail(err)
	}
	ctx := context.Background()
	manifest, err := store.Resolve(ctx, from)
	if err != nil && !isLocalReference(from) {
		if remote, rewritten, remoteErr := remoteStoreFor(from, dir, ""); remoteErr == nil {
			if remoteManifest, resolveErr := remote.Resolve(ctx, rewritten); resolveErr == nil {
				manifest = remoteManifest
				err = nil
			}
		}
	}
	if err != nil {
		fail(fmt.Errorf("resolve base %s: %w; pull it first with `paca image pull %s`", from, err, from))
	}
	from.Tag = ""
	from.Digest = manifest.Digest
	data, err := os.ReadFile(file)
	if err != nil {
		fail(err)
	}
	updated, err := pacafile.PinFrom(data, from.String())
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(file, updated, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("pinned %s\n", from.String())
}

// initCommand writes a starter Pacafile.
func initCommand(args []string) {
	var path, from, flagHome, scratch string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--from":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--from needs a reference"))
			}
			i++
			from = args[i]
		case strings.HasPrefix(args[i], "--from="):
			from = strings.TrimPrefix(args[i], "--from=")
		case args[i] == "--scratch":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--scratch needs a catalog name"))
			}
			i++
			scratch = args[i]
		case strings.HasPrefix(args[i], "--scratch="):
			scratch = strings.TrimPrefix(args[i], "--scratch=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--home needs a path"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if path != "" {
				fail(errors.New("usage: paca init [--from <reference>] [--scratch <catalog-name>] [--home <path>] [path]"))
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
	if scratch != "" {
		if from != "" {
			fail(errors.New("--scratch and --from are mutually exclusive"))
		}
		entry, err := resolveCatalogEntry(scratch)
		if err != nil {
			fail(err)
		}
		template := scratchInitTemplate(path, entry)
		if err := os.WriteFile(path, []byte(template), 0o644); err != nil {
			fail(err)
		}
		fmt.Printf("wrote %s\n", path)
		fmt.Printf("next: paca build -f %s --check\n", path)
		fmt.Printf("      paca build -f %s\n", path)
		fmt.Printf("      paca image bootstrap %s\n", entry.Name)
		return
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	var selected *image.Image
	if from == "" {
		images, err := image.List(dir)
		if err != nil {
			fail(err)
		}
		chosen, err := chooseInitBase(images)
		if err != nil {
			fail(err)
		}
		selected = &chosen
		from = pacafile.DefaultTarget(chosen.Name)
	}
	ref, err := artifact.ParseReference(from)
	if err != nil {
		fail(fmt.Errorf("--from: %w", err))
	}
	from = ref.String()
	name := filepath.Base(filepath.Dir(path))
	if name == "." || name == string(filepath.Separator) || name == "" {
		if wd, err := os.Getwd(); err == nil {
			name = filepath.Base(wd)
		}
	}
	if name == "." || name == "" {
		name = "my-image"
	}
	name = sanitizeName(name)
	platformYAML := ""
	if selected != nil {
		platformYAML = initPlatform(*selected)
	}
	template := initTemplate(path, name, from, platformYAML)
	if err := os.WriteFile(path, []byte(template), 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s\n", path)
	fmt.Printf("next: paca build -f %s --check\n", path)
	fmt.Printf("      paca build -f %s\n", path)
	fmt.Printf("      paca run %s -- /bin/sh\n", name)
}

func chooseInitBase(images []image.Image) (image.Image, error) {
	if len(images) == 0 {
		return image.Image{}, errors.New("no local base image found; pass --from <reference> or pull a base first with `paca image pull`")
	}
	if len(images) == 1 {
		return images[0], nil
	}
	for _, img := range images {
		if img.Name == "paca-quickstart" {
			return img, nil
		}
	}
	names := make([]string, 0, len(images))
	for _, img := range images {
		names = append(names, pacafile.DefaultTarget(img.Name))
	}
	return image.Image{}, fmt.Errorf("multiple local images found; pass --from with one of: %s", strings.Join(names, ", "))
}

func initPlatform(img image.Image) string {
	osName := img.Config.OS
	if osName == "darwin" {
		osName = "macos"
	}
	if osName == "" {
		return ""
	}
	arch := img.Config.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	return fmt.Sprintf("platform:\n  os: %s\n  arch: %s\n", osName, arch)
}

func initTemplate(path, name, from, platform string) string {
	return fmt.Sprintf(`# One Paca image definition. Validate without booting:
#   paca build -f %s --check
# Build and run:
#   paca build -f %s
#   paca run %s -- /bin/sh
# Publish with -t, for example:
#   paca build -f %s -t paca://forge.example.com/images/%s:latest --push
name: %s
from: %s
%sbuild:
  steps:
    - run: echo hello
`, path, path, name, path, name, name, from, platform)
}

func scratchInitTemplate(path string, entry baseimages.CatalogEntry) string {
	field := "rootfs"
	switch entry.Kind {
	case "macos":
		field = "restoreImage"
	case "windows":
		field = "iso"
	}
	sourceLine := fmt.Sprintf("    %s: %s\n", field, entry.Name)
	if entry.Kind == "macos" && entry.DiskSize != "" {
		sourceLine += fmt.Sprintf("    diskSize: %s\n", entry.DiskSize)
	}
	if entry.Kind == "windows" {
		if entry.DiskSize != "" {
			sourceLine += fmt.Sprintf("    diskSize: %s\n", entry.DiskSize)
		}
		index := entry.ImageIndex
		if index == 0 {
			index = 1
		}
		sourceLine += fmt.Sprintf("    imageIndex: %d\n", index)
	}
	run := strings.TrimSpace(entry.Run)
	if run == "" {
		run = "echo ready"
	}
	shell := ""
	if strings.TrimSpace(entry.Shell) != "" {
		shell = fmt.Sprintf("  shell: %q\n", entry.Shell)
	}
	return fmt.Sprintf(`# Scratch Pacafile generated from the built-in catalog.
# The catalog holds the vendor URL and pinned SHA-256; replace %s with
# an explicit url/sha256 mapping only to use a private mirror.
# Validate without downloading:
#   paca build -f %s --check
# Build and run:
#   paca build -f %s
# Or build the catalog image directly:
#   paca image bootstrap %s
name: %s
from: scratch
platform:
  os: %s
  arch: %s
bootstrap:
  %s:
%sbuild:
%s  steps:
    - run: %q
`, entry.Name, path, path, entry.Name, entry.Name, entry.OS, entry.Arch, entry.Kind, sourceLine, shell, run)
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
				fail(fmt.Errorf("%w; run scripts/build-agents.sh and use the tagged binary", err))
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
		fmt.Fprintln(os.Stderr, "usage: paca image <list|inspect|store|save|push|pull|prune|import|bootstrap|commit|prepare>")
		os.Exit(2)
	}
	switch args[0] {
	case "list":
		imageList(args[1:])
	case "inspect":
		imageInspect(args[1:])
	case "store":
		imageStore(args[1:])
	case "save":
		imageSave(args[1:])
	case "push":
		imagePush(args[1:])
	case "pull":
		imagePull(args[1:])
	case "prune":
		imagePrune(args[1:])
	case "import":
		imageImport(args[1:])
	case "bootstrap":
		imageBootstrapCommand(args[1:])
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
	if summary.AssembledAt != "" {
		fmt.Printf("assembled  %s (%d chunks)\n", summary.AssembledAt, summary.Chunks)
	}
	if summary.LegacyManifest {
		fmt.Println("manifest   legacy OCI/Docker manifest ignored; save the image to create a Paca artifact")
	}
}

func imageImport(args []string) {
	var (
		options  image.ImportOptions
		flagHome string
	)
	for i := 0; i < len(args); i++ {
		take := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		switch {
		case args[i] == "--home":
			value, err := take()
			if err != nil {
				fail(err)
			}
			flagHome = value
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "--name":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.Name = value
		case strings.HasPrefix(args[i], "--name="):
			options.Name = strings.TrimPrefix(args[i], "--name=")
		case args[i] == "--os":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.OS = value
		case strings.HasPrefix(args[i], "--os="):
			options.OS = strings.TrimPrefix(args[i], "--os=")
		case args[i] == "--arch":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.Arch = value
		case strings.HasPrefix(args[i], "--arch="):
			options.Arch = strings.TrimPrefix(args[i], "--arch=")
		case args[i] == "--boot":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.Boot = value
		case strings.HasPrefix(args[i], "--boot="):
			options.Boot = strings.TrimPrefix(args[i], "--boot=")
		case args[i] == "--disk-format":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.DiskFormat = value
		case strings.HasPrefix(args[i], "--disk-format="):
			options.DiskFormat = strings.TrimPrefix(args[i], "--disk-format=")
		case args[i] == "--rootfs":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.RootfsDir = value
		case strings.HasPrefix(args[i], "--rootfs="):
			options.RootfsDir = strings.TrimPrefix(args[i], "--rootfs=")
		case args[i] == "--rootfs-tar":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.RootfsTar = value
		case strings.HasPrefix(args[i], "--rootfs-tar="):
			options.RootfsTar = strings.TrimPrefix(args[i], "--rootfs-tar=")
		case args[i] == "--disk":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.Disk = value
		case strings.HasPrefix(args[i], "--disk="):
			options.Disk = strings.TrimPrefix(args[i], "--disk=")
		case args[i] == "--nvram":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.NVRAM = value
		case strings.HasPrefix(args[i], "--nvram="):
			options.NVRAM = strings.TrimPrefix(args[i], "--nvram=")
		case args[i] == "--vtpm":
			options.VTPM = true
		case args[i] == "--cpu":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.CPUCount, err = strconv.Atoi(value)
			if err != nil {
				fail(err)
			}
		case strings.HasPrefix(args[i], "--cpu="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--cpu="))
			if err != nil {
				fail(err)
			}
			options.CPUCount = value
		case args[i] == "--memory":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.MemoryMiB, err = strconv.Atoi(value)
			if err != nil {
				fail(err)
			}
		case strings.HasPrefix(args[i], "--memory="):
			value, err := strconv.Atoi(strings.TrimPrefix(args[i], "--memory="))
			if err != nil {
				fail(err)
			}
			options.MemoryMiB = value
		case args[i] == "--ecid":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.ECID = value
		case strings.HasPrefix(args[i], "--ecid="):
			options.ECID = strings.TrimPrefix(args[i], "--ecid=")
		case args[i] == "--hardware-model":
			value, err := take()
			if err != nil {
				fail(err)
			}
			options.HardwareModel = value
		case strings.HasPrefix(args[i], "--hardware-model="):
			options.HardwareModel = strings.TrimPrefix(args[i], "--hardware-model=")
		case args[i] == "--force":
			options.Force = true
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if options.Name != "" {
				fail(fmt.Errorf("usage: paca image import <name> (--rootfs <dir> | --rootfs-tar <file> | --disk <file>)"))
			}
			options.Name = args[i]
		}
	}
	if options.Name == "" {
		fail(fmt.Errorf("usage: paca image import <name> (--rootfs <dir> | --rootfs-tar <file> | --disk <file>)"))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	img, err := image.Import(dir, options)
	if err != nil {
		fail(err)
	}
	fmt.Printf("imported %s at %s\n", img.Name, img.Dir)
}

func imageSave(args []string) {
	var (
		imageName, to, flagHome string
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
				fail(fmt.Errorf("--home needs a path"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if imageName != "" {
				fail(fmt.Errorf("usage: paca image save <image> [--to <reference>]"))
			}
			imageName = args[i]
		}
	}
	if imageName == "" {
		fail(fmt.Errorf("usage: paca image save <image> [--to <reference>]"))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	img, err := image.Load(home.ImageDir(dir, imageName))
	if err != nil {
		fail(err)
	}
	if to == "" {
		to = "paca://local/" + imageName + ":latest"
	}
	ref, err := artifact.ParseReference(to)
	if err != nil {
		fail(err)
	}
	store, err := artifact.NewLocalStore(home.Store(dir))
	if err != nil {
		fail(err)
	}
	digest, err := image.Save(context.Background(), img, ref, store, func(message string) {
		fmt.Fprintln(os.Stderr, message)
	})
	if err != nil {
		fail(err)
	}
	fmt.Printf("saved %s as %s\n", img.Name, digest)
}

func imagePull(args []string) {
	var (
		reference, name, flagHome string
		prefix                    string
		force                     bool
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
		case args[i] == "--remote" || strings.HasPrefix(args[i], "--remote="):
			fail(errors.New("--remote has been removed; use a self-contained locator such as ssh://git@host/repo.git/images/name:tag, or configure PACA_REMOTE or <home>/remotes.json"))
		case args[i] == "--prefix":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--prefix needs a value"))
			}
			i++
			prefix = args[i]
		case strings.HasPrefix(args[i], "--prefix="):
			prefix = strings.TrimPrefix(args[i], "--prefix=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--home needs a value"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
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
		fail(fmt.Errorf("usage: paca image pull <reference> [--name <name>] [--force] [--prefix <prefix>]"))
	}
	var locator *directLocator
	if parsed, ok, err := parseDirectLocator(reference); err != nil {
		fail(err)
	} else if ok {
		if prefix != "" {
			fail(errors.New("--prefix cannot be combined with a direct locator; the locator already names the remote prefix"))
		}
		locator = &parsed
	}
	var ref artifact.Reference
	if locator != nil {
		ref = locator.Ref
	} else {
		var err error
		ref, err = artifact.ParseReference(reference)
		if err != nil {
			fail(err)
		}
	}
	if name == "" {
		name = path.Base(ref.Name)
	}
	if name == "" || name == "." || name == "/" {
		fail(fmt.Errorf("cannot derive a local image name from %s", reference))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	ctx := context.Background()
	var (
		store      artifact.Store
		resolvedAt = ref
	)
	if locator != nil {
		remote, rewritten, err := directStoreFor(*locator, dir)
		if err != nil {
			fail(err)
		}
		store = remote
		resolvedAt = rewritten
	} else if isLocalReference(ref) {
		local, err := artifact.NewLocalStore(home.Store(dir))
		if err != nil {
			fail(err)
		}
		store = local
	} else {
		remote, rewritten, err := remoteStoreFor(ref, dir, prefix)
		if err != nil {
			fail(fmt.Errorf("%w; use a direct locator, or configure a remote with PACA_REMOTE or <home>/remotes.json", err))
		}
		store = remote
		resolvedAt = rewritten
	}
	manifest, err := store.Resolve(ctx, resolvedAt)
	if err != nil {
		fail(err)
	}
	target := home.ImageDir(dir, name)
	source, err := image.MaterializeLocal(ctx, manifest, name, target, force, store, func(message string) {
		fmt.Fprintln(os.Stderr, message)
	})
	if err != nil {
		fail(err)
	}
	fmt.Printf("pulled %s as %s (%s)\n", source.Digest, name, source.Directory)
}

func imagePush(args []string) {
	var (
		imageName, to, flagHome string
		prefix                  string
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
		case args[i] == "--remote" || strings.HasPrefix(args[i], "--remote="):
			fail(errors.New("--remote has been removed; use a self-contained locator such as ssh://git@host/repo.git/images/name:tag, or configure PACA_REMOTE or <home>/remotes.json"))
		case args[i] == "--prefix":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--prefix needs a value"))
			}
			i++
			prefix = args[i]
		case strings.HasPrefix(args[i], "--prefix="):
			prefix = strings.TrimPrefix(args[i], "--prefix=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(fmt.Errorf("--home needs a path"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if imageName != "" {
				fail(fmt.Errorf("usage: paca image push <image> [--to <reference>] [--prefix <prefix>]"))
			}
			imageName = args[i]
		}
	}
	if imageName == "" {
		fail(fmt.Errorf("usage: paca image push <image> [--to <reference>] [--prefix <prefix>]"))
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		fail(err)
	}
	if to == "" {
		to, err = defaultPushReference(dir, imageName, prefix)
		if err != nil {
			fail(err)
		}
	}
	var locator *directLocator
	if parsed, ok, err := parseDirectLocator(to); err != nil {
		fail(err)
	} else if ok {
		if prefix != "" {
			fail(errors.New("--prefix cannot be combined with a direct locator; the locator already names the remote prefix"))
		}
		locator = &parsed
	}
	var ref artifact.Reference
	if locator != nil {
		ref = locator.Ref
	} else {
		var err error
		ref, err = artifact.ParseReference(to)
		if err != nil {
			fail(err)
		}
		if isLocalReference(ref) {
			fail(fmt.Errorf("paca image push needs a remote reference, not %s", to))
		}
	}
	img, err := image.Load(home.ImageDir(dir, imageName))
	if err != nil {
		fail(err)
	}
	var store *gitlfs.Store
	var rewritten artifact.Reference
	if locator != nil {
		store, rewritten, err = directStoreFor(*locator, dir)
	} else {
		store, rewritten, err = remoteStoreFor(ref, dir, prefix)
	}
	if err != nil {
		fail(err)
	}
	digest, err := image.SaveWithOptions(context.Background(), img, rewritten, store, image.SaveOptions{
		Log:       func(message string) { fmt.Fprintln(os.Stderr, message) },
		Reference: &ref,
	})
	if err != nil {
		fail(err)
	}
	fmt.Printf("pushed %s as %s\n", imageName, digest)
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
