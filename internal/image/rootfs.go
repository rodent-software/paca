package image

// Rootfs import.
//
// A Linux image is a rootfs tree plus Paca's guest agent. The tree can arrive as
// a directory or a tar, and the tar is how `paca image commit` brings a live
// guest's merged rootfs back to the host. Neither path knows about OCI layers:
// the archive is one ordinary tar of one filesystem.
//
// The host runs as the unprivileged Paca user, so the imported tree is owned by
// that user. A setuid bit copied from the guest would make a binary run as the
// host user rather than as the guest's root; the bit is stripped. Sticky bits
// and ordinary permissions are kept, and /tmp and /var/tmp are made writable
// before the image can boot.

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
	"strings"
)

// extractRootfs writes one rootfs tar into dir. No path may escape dir, and
// device nodes are left to the guest's devtmpfs.
func extractRootfs(r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	reader := tar.NewReader(r)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := secureName(header.Name)
		if err != nil {
			return err
		}
		if name == "." {
			continue
		}
		dirName, _ := path.Split(name)
		dirName = strings.TrimSuffix(dirName, "/")
		mode := importedMode(header.FileInfo().Mode())
		perm := mode.Perm()
		switch header.Typeflag {
		case tar.TypeDir:
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			if err := root.MkdirAll(name, perm); err != nil {
				return err
			}
			if err := root.Chmod(name, mode); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if dirName != "" {
				if err := root.MkdirAll(dirName, 0o755); err != nil {
					return err
				}
			}
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, reader); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			_ = root.Chmod(name, mode)
		case tar.TypeSymlink:
			link, err := rootSymlink(name, header.Linkname)
			if err != nil {
				return err
			}
			if dirName != "" {
				if err := root.MkdirAll(dirName, 0o755); err != nil {
					return err
				}
			}
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			if err := root.Symlink(link, name); err != nil {
				return err
			}
		case tar.TypeLink:
			link, err := secureName(header.Linkname)
			if err != nil {
				return err
			}
			if dirName != "" {
				if err := root.MkdirAll(dirName, 0o755); err != nil {
					return err
				}
			}
			if err := replaceIfNotDir(root, name); err != nil {
				return err
			}
			if err := root.Link(link, name); err != nil {
				return err
			}
		case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			// The guest's devtmpfs owns device nodes.
			continue
		default:
			continue
		}
		if header.Typeflag == tar.TypeDir || header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			_ = root.Chtimes(name, header.AccessTime, header.ModTime)
		}
	}
}

// extractRootfsFile is extractRootfs for a tar on disk. A gzip stream is
// accepted because `image import --rootfs-tar` has always taken one.
func extractRootfsFile(name, dir string) error {
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	magic, _ := reader.Peek(2)
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			return err
		}
		defer gz.Close()
		return extractRootfs(gz, dir)
	}
	return extractRootfs(reader, dir)
}

// importedMode adjusts a tar mode for the unprivileged host that owns the
// imported tree. Sticky and ordinary bits survive; setuid and setgid on a
// regular file do not, because they would name the host user, not guest root.
func importedMode(mode os.FileMode) os.FileMode {
	if mode.IsRegular() {
		mode &^= os.ModeSetuid | os.ModeSetgid
	}
	return mode
}

// ensureRootfsDirs gives a Linux rootfs the directories its init and package
// managers write before anything else runs. The guest export excludes its
// tmpfs mounts, so the mount points have to be put back.
func ensureRootfsDirs(rootfs string) error {
	for _, name := range []string{"tmp", "var/tmp"} {
		dir := filepath.Join(rootfs, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(dir, os.ModeSticky|0o777); err != nil {
			return err
		}
	}
	return nil
}

// copyTreeModes restores the permissions a directory copy would otherwise lose
// to the process umask.
func copyTreeModes(destination string, info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	return os.Chmod(destination, importedMode(info.Mode()))
}

// rootfsImportError adds the import kind to a low-level read error.
func rootfsImportError(kind string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("import rootfs %s: %w", kind, err)
}
