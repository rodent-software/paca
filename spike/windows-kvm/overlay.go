//go:build linux && amd64

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	overlayMagic          = "PACAOVL1"
	overlayVersion        = 1
	overlayHeaderSize     = 4096
	overlayDefaultCluster = 64 * 1024
)

// blockDisk is the byte-addressed disk backend used by virtio-blk-pci.
type blockDisk interface {
	ReadAt(p []byte, off int64) (int, error)
	WriteAt(p []byte, off int64) (int, error)
	Sync() error
	Size() uint64
}

type fileBlockDisk struct {
	file *os.File
	size uint64
}

func newFileBlockDisk(f *os.File) (*fileBlockDisk, error) {
	if f == nil {
		return nil, errors.New("nil disk file")
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return &fileBlockDisk{file: f, size: uint64(info.Size())}, nil
}

func (d *fileBlockDisk) Size() uint64 { return d.size }

func (d *fileBlockDisk) ReadAt(p []byte, off int64) (int, error) {
	n, err := d.file.ReadAt(p, off)
	if err == io.EOF && n == len(p) {
		err = nil
	}
	return n, err
}

func (d *fileBlockDisk) WriteAt(p []byte, off int64) (int, error) {
	return d.file.WriteAt(p, off)
}

func (d *fileBlockDisk) Sync() error { return d.file.Sync() }

// overlayDisk is a small in-process copy-on-write raw overlay: a bitmap of
// allocated clusters followed by cluster data, backed by a read-only base
// disk. It is deliberately simple and not QEMU/qcow2 compatible; it exists to
// validate per-run overlays and commit without qemu-img.
type overlayDisk struct {
	base        blockDisk
	file        *os.File
	size        uint64
	clusterSize uint64
	clusters    uint64
	bitmap      []byte
	dataOffset  uint64
	dirtyCount  int
	metaDirty   bool
}

func alignUp(v, a uint64) uint64 {
	if a == 0 {
		return v
	}
	return (v + a - 1) &^ (a - 1)
}

func newOverlayDisk(base blockDisk, path string, clusterSize uint64) (*overlayDisk, error) {
	if base == nil {
		return nil, errors.New("overlay: nil base disk")
	}
	if clusterSize == 0 || clusterSize&(clusterSize-1) != 0 || clusterSize > 1<<30 {
		return nil, fmt.Errorf("overlay: invalid cluster size %d", clusterSize)
	}
	size := base.Size()
	if size == 0 {
		return nil, errors.New("overlay: base disk is empty")
	}
	clusters := (size + clusterSize - 1) / clusterSize
	bitmapSize := (clusters + 7) / 8
	dataOffset := alignUp(overlayHeaderSize+bitmapSize, 4096)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	header := make([]byte, overlayHeaderSize)
	copy(header[0:8], overlayMagic)
	binary.LittleEndian.PutUint32(header[8:12], overlayVersion)
	binary.LittleEndian.PutUint32(header[12:16], uint32(clusterSize))
	binary.LittleEndian.PutUint64(header[16:24], size)
	binary.LittleEndian.PutUint64(header[24:32], dataOffset)
	binary.LittleEndian.PutUint32(header[32:36], uint32(bitmapSize))
	if _, err := file.WriteAt(header, 0); err != nil {
		_ = file.Close()
		return nil, err
	}
	return &overlayDisk{
		base:        base,
		file:        file,
		size:        size,
		clusterSize: clusterSize,
		clusters:    clusters,
		bitmap:      make([]byte, bitmapSize),
		dataOffset:  dataOffset,
	}, nil
}

func (d *overlayDisk) Size() uint64 { return d.size }

func (d *overlayDisk) DirtyClusters() int { return d.dirtyCount }

func (d *overlayDisk) allocated(idx uint64) bool {
	return d.bitmap[idx/8]&(1<<uint(idx%8)) != 0
}

func (d *overlayDisk) allocate(idx uint64) error {
	if d.allocated(idx) {
		return nil
	}
	buf := make([]byte, d.clusterSize)
	start := idx * d.clusterSize
	if start < d.size {
		want := d.clusterSize
		if start+want > d.size {
			want = d.size - start
		}
		n, err := d.base.ReadAt(buf[:want], int64(start))
		if err != nil && !(err == io.EOF && n == int(want)) {
			return fmt.Errorf("overlay copy base cluster %d: %w", idx, err)
		}
	}
	if _, err := d.file.WriteAt(buf, int64(d.dataOffset+start)); err != nil {
		return err
	}
	d.bitmap[idx/8] |= 1 << uint(idx%8)
	d.dirtyCount++
	d.metaDirty = true
	return nil
}

func (d *overlayDisk) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || uint64(off) > d.size || uint64(len(p)) > d.size-uint64(off) {
		return 0, io.ErrUnexpectedEOF
	}
	total := 0
	for len(p) > 0 {
		uoff := uint64(off)
		idx := uoff / d.clusterSize
		inCluster := uoff % d.clusterSize
		chunk := uint64(len(p))
		if rem := d.clusterSize - inCluster; chunk > rem {
			chunk = rem
		}
		var n int
		var err error
		if d.allocated(idx) {
			n, err = d.file.ReadAt(p[:chunk], int64(d.dataOffset+uoff))
		} else {
			n, err = d.base.ReadAt(p[:chunk], off)
		}
		if err != nil && !(err == io.EOF && n == int(chunk)) {
			return total + n, err
		}
		if n != int(chunk) {
			return total + n, io.ErrUnexpectedEOF
		}
		total += n
		p = p[chunk:]
		off += int64(chunk)
	}
	return total, nil
}

func (d *overlayDisk) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || uint64(off) > d.size || uint64(len(p)) > d.size-uint64(off) {
		return 0, errors.New("overlay write out of range")
	}
	total := 0
	for len(p) > 0 {
		uoff := uint64(off)
		idx := uoff / d.clusterSize
		inCluster := uoff % d.clusterSize
		chunk := uint64(len(p))
		if rem := d.clusterSize - inCluster; chunk > rem {
			chunk = rem
		}
		if err := d.allocate(idx); err != nil {
			return total, err
		}
		n, err := d.file.WriteAt(p[:chunk], int64(d.dataOffset+uoff))
		if err != nil {
			return total + n, err
		}
		total += n
		p = p[chunk:]
		off += int64(chunk)
	}
	return total, nil
}

func (d *overlayDisk) Sync() error {
	if d.metaDirty {
		if _, err := d.file.WriteAt(d.bitmap, overlayHeaderSize); err != nil {
			return err
		}
		d.metaDirty = false
	}
	return d.file.Sync()
}

func (d *overlayDisk) Close() error {
	if d == nil || d.file == nil {
		return nil
	}
	err := d.Sync()
	if closeErr := d.file.Close(); err == nil {
		err = closeErr
	}
	d.file = nil
	return err
}

// Commit writes the merged logical disk (base plus allocated overlay clusters)
// to path. It does not modify the base disk or overlay.
func (d *overlayDisk) Commit(path string) error {
	if err := d.Sync(); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = out.Close()
		}
	}()
	buf := make([]byte, 1<<20)
	for off := uint64(0); off < d.size; {
		n := uint64(len(buf))
		if rem := d.size - off; n > rem {
			n = rem
		}
		if _, err := d.ReadAt(buf[:n], int64(off)); err != nil {
			return fmt.Errorf("commit read at %#x: %w", off, err)
		}
		if _, err := out.WriteAt(buf[:n], int64(off)); err != nil {
			return fmt.Errorf("commit write at %#x: %w", off, err)
		}
		off += n
	}
	if err := out.Truncate(int64(d.size)); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	ok = true
	return out.Close()
}
