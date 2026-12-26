package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	baseimages "rodent.software/paca/images"
	"rodent.software/paca/pacafile"
)

func imageBootstrapCommand(args []string) {
	var (
		name       string
		sourcePath string
		flagHome   string
		tag        string
		list       bool
		noCache    bool
		keep       bool
		check      bool
		printPlan  bool
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--list":
			list = true
		case args[i] == "--source":
			if i+1 >= len(args) {
				fail(errors.New("--source needs a local ISO/IPSW/rootfs path"))
			}
			i++
			sourcePath = args[i]
		case strings.HasPrefix(args[i], "--source="):
			sourcePath = strings.TrimPrefix(args[i], "--source=")
		case args[i] == "--home":
			if i+1 >= len(args) {
				fail(errors.New("--home needs a path"))
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case args[i] == "-t" || args[i] == "--tag":
			if i+1 >= len(args) {
				fail(fmt.Errorf("%s needs a reference", args[i]))
			}
			i++
			tag = args[i]
		case strings.HasPrefix(args[i], "--tag="):
			tag = strings.TrimPrefix(args[i], "--tag=")
		case args[i] == "--no-cache":
			noCache = true
		case args[i] == "--keep":
			keep = true
		case args[i] == "--check":
			check = true
		case args[i] == "--print-plan":
			printPlan = true
		case strings.HasPrefix(args[i], "-"):
			fail(fmt.Errorf("unknown option %q", args[i]))
		default:
			if name != "" {
				fail(errors.New("usage: paca image bootstrap <catalog-name> [--source <local-media>] [-t <name>] [--home <path>]"))
			}
			name = args[i]
		}
	}
	if list {
		printBootstrapCatalog()
		return
	}
	if name == "" {
		fail(errors.New("usage: paca image bootstrap <catalog-name> [--source <local-media>] [-t <name>] [--home <path>]\n       paca image bootstrap --list"))
	}
	entry, err := resolveCatalogEntry(name)
	if err != nil {
		fail(err)
	}
	source := pacafile.Source{Catalog: entry.Name}
	if sourcePath != "" {
		absolute, err := filepath.Abs(sourcePath)
		if err != nil {
			fail(err)
		}
		info, err := os.Stat(absolute)
		if err != nil {
			fail(fmt.Errorf("--source %s: %w", sourcePath, err))
		}
		if info.IsDir() {
			fail(fmt.Errorf("--source %s is a directory", sourcePath))
		}
		source = pacafile.Source{URL: fileURL(absolute), SHA256: entry.SHA256}
	}
	run := strings.TrimSpace(entry.Run)
	if run == "" {
		run = "echo ready"
	}
	resources := pacafile.Resources{}
	if entry.Kind == "macos" || entry.Kind == "windows" {
		resources.Disk = pacafile.Disk(entry.DiskSize)
	}
	file := pacafile.File{
		Name:      entry.Name,
		Platform:  &pacafile.Platform{OS: entry.OS, Arch: entry.Arch},
		Bootstrap: bootstrapForEntry(entry, source),
		Resources: resources,
		Build: pacafile.Build{
			Shell: entry.Shell,
			Steps: []pacafile.Step{{Run: &run}},
		},
	}
	data, err := yaml.Marshal(file)
	if err != nil {
		fail(err)
	}
	dir, err := os.MkdirTemp("", "paca-bootstrap-*")
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "Pacafile")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		fail(err)
	}
	buildArgs := []string{"-f", path}
	if flagHome != "" {
		buildArgs = append(buildArgs, "--home", flagHome)
	}
	if tag != "" {
		buildArgs = append(buildArgs, "-t", tag)
	}
	if noCache {
		buildArgs = append(buildArgs, "--no-cache")
	}
	if keep {
		buildArgs = append(buildArgs, "--keep")
	}
	if check {
		buildArgs = append(buildArgs, "--check")
	}
	if printPlan {
		buildArgs = append(buildArgs, "--print-plan")
	}
	fmt.Fprintf(os.Stderr, "paca: bootstrapping %s (%s/%s) from the built-in catalog\n", entry.Name, entry.OS, entry.Arch)
	buildCommand(buildArgs)
}

func bootstrapForEntry(entry baseimages.CatalogEntry, source pacafile.Source) *pacafile.Bootstrap {
	switch entry.Kind {
	case "linux", "macos":
		return &pacafile.Bootstrap{Catalog: source.Catalog, URL: source.URL, SHA256: source.SHA256}
	case "windows":
		index := entry.ImageIndex
		if index == 0 {
			index = 1
		}
		return &pacafile.Bootstrap{Catalog: source.Catalog, URL: source.URL, SHA256: source.SHA256, ImageIndex: index}
	default:
		return nil
	}
}

func printBootstrapCatalog() {
	fmt.Printf("%-40s %-16s %-14s %s\n", "NAME", "PLATFORM", "MEDIA", "USE")
	for _, entry := range baseimages.Entries() {
		media := entry.Kind + " media"
		switch entry.Kind {
		case "macos":
			media = "Apple IPSW"
		case "windows":
			media = "Windows ISO"
		case "linux":
			media = "rootfs archive"
		}
		fmt.Printf("%-40s %-16s %-14s paca image bootstrap %s\n", entry.Name, entry.OS+"/"+entry.Arch, media, entry.Name)
	}
}

func resolveCatalogEntry(value string) (baseimages.CatalogEntry, error) {
	if entry, ok := baseimages.Lookup(value); ok {
		return entry, nil
	}
	requested := strings.ToLower(strings.TrimSpace(value))
	var matches []baseimages.CatalogEntry
	for _, entry := range baseimages.Entries() {
		if entry.OS == requested || entry.Arch == requested || entry.OS+"/"+entry.Arch == requested {
			matches = append(matches, entry)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	var names []string
	for _, item := range baseimages.Entries() {
		names = append(names, item.Name)
	}
	if len(matches) > 1 {
		var matched []string
		for _, item := range matches {
			matched = append(matched, item.Name)
		}
		return baseimages.CatalogEntry{}, fmt.Errorf("%q is ambiguous; choose one of: %s", value, strings.Join(matched, ", "))
	}
	return baseimages.CatalogEntry{}, fmt.Errorf("unknown catalog image %q; available: %s", value, strings.Join(names, ", "))
}

func fileURL(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}
