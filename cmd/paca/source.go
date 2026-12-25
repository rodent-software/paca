package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	baseimages "rodent.software/paca/images"
	"rodent.software/paca/pacafile"
)

func sourceCommand(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: paca source <list|verify|prune> [--home <path>]")
	}
	action := args[0]
	args = args[1:]
	var flagHome, name string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--home":
			if i+1 >= len(args) {
				return fmt.Errorf("--home needs a path")
			}
			i++
			flagHome = args[i]
		case strings.HasPrefix(args[i], "--home="):
			flagHome = strings.TrimPrefix(args[i], "--home=")
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %q", args[i])
		default:
			if name != "" {
				return fmt.Errorf("usage: paca source <list|verify|prune> [--home <path>]")
			}
			name = args[i]
		}
	}
	dir, err := homeDir(flagHome)
	if err != nil {
		return err
	}
	switch action {
	case "list":
		return listBootstrapSources(dir)
	case "verify":
		if name == "" {
			return fmt.Errorf("usage: paca source verify <catalog-name> [--home <path>]")
		}
		return verifyBootstrapSource(dir, name)
	case "prune":
		return pruneBootstrapSources(dir)
	default:
		return fmt.Errorf("paca source: unknown command %q", action)
	}
}

func cacheRoot(homeDir string) string {
	return filepath.Join(homeDir, "cache", "bootstrap")
}

func catalogNamesForDigest(digest string) string {
	var names []string
	for _, entry := range baseimages.Entries() {
		parsed, err := pacafile.ParseSourceDigest(entry.SHA256)
		if err == nil && parsed.Hex() == digest {
			names = append(names, entry.Name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ",")
}

func listBootstrapSources(homeDir string) error {
	root := cacheRoot(homeDir)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) || len(entries) == 0 {
		fmt.Println("no cached bootstrap media")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Printf("%-28s %-72s %12s %s\n", "CATALOG", "SHA256", "SIZE", "PATH")
	var total int64
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		file, ok := findCachedFile(dir)
		if !ok {
			continue
		}
		info, err := os.Stat(file)
		if err != nil {
			continue
		}
		total += info.Size()
		fmt.Printf("%-28s %-72s %12s %s\n", catalogNamesForDigest(entry.Name()), "sha256:"+entry.Name(), formatSize(info.Size()), file)
	}
	fmt.Printf("total: %s\n", formatSize(total))
	return nil
}

func verifyBootstrapSource(homeDir, name string) error {
	entry, ok := baseimages.Lookup(name)
	if !ok {
		return fmt.Errorf("unknown catalog image %q", name)
	}
	expected, err := pacafile.ParseSourceDigest(entry.SHA256)
	if err != nil {
		return err
	}
	dir := filepath.Join(cacheRoot(homeDir), expected.Hex())
	file, ok := findCachedFile(dir)
	if !ok {
		return fmt.Errorf("%s is not cached; build it with `paca image bootstrap %s` or pass --source", name, name)
	}
	fmt.Fprintf(os.Stderr, "paca: verifying %s (%s)\n", name, file)
	handle, err := os.Open(file)
	if err != nil {
		return err
	}
	defer handle.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, handle); err != nil {
		return err
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if "sha256:"+actual != expected.String() {
		return fmt.Errorf("%s checksum mismatch: got sha256:%s, want %s", file, actual, expected)
	}
	fmt.Printf("%s: verified (sha256:%s)\n", name, actual)
	return nil
}

func pruneBootstrapSources(homeDir string) error {
	root := cacheRoot(homeDir)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) || len(entries) == 0 {
		fmt.Println("no cached bootstrap media to prune")
		return nil
	}
	if err != nil {
		return err
	}
	var reclaimed int64
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		reclaimed += treeFileSize(path)
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	fmt.Printf("reclaimed %s from %s\n", formatSize(reclaimed), root)
	return nil
}

func findCachedFile(dir string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, true
		}
	}
	return "", false
}

func treeFileSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func formatSize(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}
