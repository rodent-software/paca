package image

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// RootfsLayersDirectory holds rootfs layers that are not extracted on the
// host. It is the local Linux rootfs representation on Windows, where NTFS
// cannot preserve symlinks and POSIX modes for an unprivileged user.
const RootfsLayersDirectory = "rootfs-layers"

// RootfsLayers returns the local rootfs layer files in apply order. An image
// stored as an extracted rootfs tree has no layer files and returns nil.
func (i Image) RootfsLayers() ([]string, error) {
	dir := filepath.Join(i.Dir, RootfsLayersDirectory)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	layers := make([]string, 0, len(names))
	for _, name := range names {
		layers = append(layers, filepath.Join(dir, name))
	}
	return layers, nil
}

// NormalizeRootfsArchive rewrites a rootfs tar (gzip, xz or plain) as a
// reproducible gzip layer: same content, modes, ownership and links, with
// normalized names and mtimes. It validates entry names without extracting
// anything on the host.
var reproducibleMtime = time.Unix(0, 0).UTC()

func NormalizeRootfsArchive(source io.Reader, destination io.Writer) error {
	reader := bufio.NewReader(source)
	stream, closer, err := decompressTar(reader)
	if err != nil {
		return err
	}
	if closer != nil {
		defer closer.Close()
	}
	tarReader := tar.NewReader(stream)
	gz := gzip.NewWriter(destination)
	gz.Header.ModTime = time.Time{}
	gz.Header.OS = 255
	tarWriter := tar.NewWriter(gz)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			tarWriter.Close()
			gz.Close()
			return err
		}
		name, err := secureName(header.Name)
		if err != nil {
			tarWriter.Close()
			gz.Close()
			return err
		}
		if name == "." {
			continue
		}
		out := *header
		out.Name = name
		if header.Typeflag == tar.TypeDir && !strings.HasSuffix(out.Name, "/") {
			out.Name += "/"
		}
		out.ModTime = reproducibleMtime
		out.AccessTime = time.Time{}
		out.ChangeTime = time.Time{}
		out.PAXRecords = nil
		if err := tarWriter.WriteHeader(&out); err != nil {
			tarWriter.Close()
			gz.Close()
			return err
		}
		if header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			if _, err := io.Copy(tarWriter, tarReader); err != nil {
				tarWriter.Close()
				gz.Close()
				return err
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		gz.Close()
		return err
	}
	return gz.Close()
}

func normalizeRootfsTarFile(sourcePath, destinationPath string) error {
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	out, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err := NormalizeRootfsArchive(source, out); err != nil {
		out.Close()
		os.Remove(destinationPath)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
