//go:build linux

package guestinit

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const archiveRoot = "/paca-rootfs"

// prepareArchivedRootfs extracts rootfs layer tars from the mounted transport
// share into a guest-local writable filesystem and installs the agent from the
// initramfs. It is used by the HCS Linux guest path, where the host cannot hold
// an extracted rootfs tree (NTFS symlinks and POSIX modes).
func prepareArchivedRootfs(share string, layers []string, scratch bool) (string, error) {
	if scratch {
		if err := os.MkdirAll(archiveRoot, 0o755); err != nil {
			return "", err
		}
		if err := mountScratchDisk(archiveRoot); err != nil {
			return "", err
		}
	} else {
		if err := os.MkdirAll(archiveRoot, 0o755); err != nil {
			return "", err
		}
		if err := unix.Mount("tmpfs", archiveRoot, "tmpfs", 0, "size=50%,mode=0755"); err != nil {
			return "", fmt.Errorf("tmpfs: %w", err)
		}
	}
	for _, relative := range layers {
		clean, err := secureArchivePath(relative)
		if err != nil {
			return "", err
		}
		full := filepath.Join(share, filepath.FromSlash(clean))
		if err := extractRootfsArchiveFile(full, archiveRoot); err != nil {
			return "", fmt.Errorf("extract rootfs layer %s: %w", relative, err)
		}
	}
	for _, name := range []string{"tmp", "var/tmp"} {
		dir := filepath.Join(archiveRoot, filepath.FromSlash(name))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		if err := os.Chmod(dir, os.ModeSticky|0o777); err != nil {
			return "", err
		}
	}
	if err := installArchivedAgent(archiveRoot); err != nil {
		return "", err
	}
	return archiveRoot, nil
}

func installArchivedAgent(root string) error {
	const targetName = "usr/local/bin/paca-agent"
	target := filepath.Join(root, filepath.FromSlash(targetName))
	data, err := os.ReadFile("/paca-agent")
	if err == nil {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o755); err != nil {
			return err
		}
		return os.Chmod(target, 0o755)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	info, statErr := os.Stat(target)
	if statErr != nil {
		return fmt.Errorf("rootfs has no %s and initramfs has no /paca-agent", targetName)
	}
	if info.Mode()&0o111 == 0 {
		return fmt.Errorf("rootfs agent %s is not executable", targetName)
	}
	return nil
}

func secureArchivePath(name string) (string, error) {
	clean := path.Clean(strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./"))
	if clean == "." {
		return ".", nil
	}
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("archive path %q escapes the rootfs", name)
	}
	return clean, nil
}

func extractRootfsArchiveFile(name, dest string) error {
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	return extractRootfsArchive(file, dest)
}

type archiveDirMode struct {
	name  string
	mode  os.FileMode
	atime time.Time
	mtime time.Time
	uid   int
	gid   int
}

// extractRootfsArchive applies one rootfs tar layer into dest. Paths are
// confined with os.Root; symlinks keep their guest-visible targets, and device
// nodes are left to the guest's devtmpfs.
func extractRootfsArchive(source io.Reader, dest string) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	buffered := bufio.NewReader(source)
	var stream io.Reader = buffered
	if magic, _ := buffered.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(buffered)
		if err != nil {
			return err
		}
		defer gz.Close()
		stream = gz
	}
	reader := tar.NewReader(stream)
	var dirs []archiveDirMode
	type hardlink struct {
		name   string
		target string
	}
	var links []hardlink
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name, err := secureArchivePath(header.Name)
		if err != nil {
			return err
		}
		if name == "." {
			continue
		}
		dirName, base := path.Split(name)
		dirName = strings.TrimSuffix(dirName, "/")
		mode := header.FileInfo().Mode()
		switch {
		case base == ".wh..wh..opq":
			if err := clearArchiveDir(root, dirName); err != nil {
				return err
			}
			continue
		case strings.HasPrefix(base, ".wh."):
			target := path.Join(dirName, strings.TrimPrefix(base, ".wh."))
			if target != "." {
				if err := root.RemoveAll(target); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := ensureArchiveParent(root, dirName); err != nil {
				return err
			}
			if info, err := root.Lstat(name); err == nil && !info.IsDir() {
				if err := root.RemoveAll(name); err != nil {
					return err
				}
			}
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
			dirs = append(dirs, archiveDirMode{
				name: name, mode: mode, atime: header.AccessTime, mtime: header.ModTime,
				uid: header.Uid, gid: header.Gid,
			})
		case tar.TypeReg, tar.TypeRegA:
			if err := ensureArchiveParent(root, dirName); err != nil {
				return err
			}
			if err := removeArchiveNonDir(root, name); err != nil {
				return err
			}
			file, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(file, reader); err != nil {
				file.Close()
				return err
			}
			if err := file.Close(); err != nil {
				return err
			}
			// Chown before chmod: on Linux chown clears setuid/setgid bits.
			_ = root.Chown(name, header.Uid, header.Gid)
			_ = root.Chmod(name, mode)
			_ = root.Chtimes(name, header.AccessTime, header.ModTime)
		case tar.TypeSymlink:
			if err := ensureArchiveParent(root, dirName); err != nil {
				return err
			}
			if err := removeArchiveNonDir(root, name); err != nil {
				return err
			}
			if err := root.Symlink(header.Linkname, name); err != nil {
				return err
			}
			_ = root.Lchown(name, header.Uid, header.Gid)
		case tar.TypeLink:
			target, err := secureArchivePath(header.Linkname)
			if err != nil {
				return err
			}
			if err := ensureArchiveParent(root, dirName); err != nil {
				return err
			}
			if err := removeArchiveNonDir(root, name); err != nil {
				return err
			}
			links = append(links, hardlink{name: name, target: target})
		case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			// Device nodes come from the guest's devtmpfs.
		default:
			continue
		}
	}
	for _, link := range links {
		if err := root.Remove(link.name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := root.Link(link.target, link.name); err != nil {
			return err
		}
	}
	// Apply directory modes after creating children, deepest paths first.
	sort.SliceStable(dirs, func(i, j int) bool {
		return strings.Count(dirs[i].name, "/") > strings.Count(dirs[j].name, "/")
	})
	for _, dir := range dirs {
		_ = root.Chown(dir.name, dir.uid, dir.gid)
		_ = root.Chmod(dir.name, dir.mode)
		_ = root.Chtimes(dir.name, dir.atime, dir.mtime)
	}
	return nil
}

func ensureArchiveParent(root *os.Root, dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	return root.MkdirAll(dir, 0o755)
}

func removeArchiveNonDir(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return root.RemoveAll(name)
	}
	return root.Remove(name)
}

func clearArchiveDir(root *os.Root, dir string) error {
	if dir == "" {
		dir = "."
	}
	file, err := root.Open(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, readErr := file.ReadDir(-1)
	file.Close()
	if readErr != nil {
		return readErr
	}
	for _, entry := range entries {
		target := entry.Name()
		if dir != "." {
			target = path.Join(dir, entry.Name())
		}
		if err := root.RemoveAll(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
