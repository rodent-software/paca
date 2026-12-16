//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	fwcfgKeySignature   = 0x0000
	fwcfgKeyID          = 0x0001
	fwcfgKeyUUID        = 0x0002
	fwcfgKeyRAMSize     = 0x0003
	fwcfgKeyNoGraphic   = 0x0004
	fwcfgKeyNumCPUs     = 0x0005
	fwcfgKeyKernelSize  = 0x0008
	fwcfgKeyInitrdSize  = 0x000b
	fwcfgKeyBootMenu    = 0x000e
	fwcfgKeyMaxCPUs     = 0x000f
	fwcfgKeyCmdlineSize = 0x0014
	fwcfgKeyCmdlineData = 0x0015
	fwcfgKeySetupSize   = 0x0017
	fwcfgKeyFileDir     = 0x0019
	fwcfgKeyFileFirst   = 0x0020
	fwcfgFileEntrySize  = 64
	fwcfgFileNameSize   = 56
)

type fwcfgFile struct {
	name string
	key  uint16
	data []byte
}

type fwcfgDevice struct {
	files    []fwcfgFile
	byName   map[string]*fwcfgFile
	items    map[uint16][]byte
	sel      uint16
	off      int
	reads    map[uint16]int
	bytes    map[uint16]int
	order    []string
	curBytes int
}

func newFWCFG(cfg config, _ []byte) (*fwcfgDevice, error) {
	device := &fwcfgDevice{
		byName: make(map[string]*fwcfgFile),
		items:  make(map[uint16][]byte),
		reads:  make(map[uint16]int),
		bytes:  make(map[uint16]int),
	}
	loaded := make(map[string][]byte)
	for name, data := range buildNativeFWCFGFiles(cfg.memMB<<20, cfg.swtpmSocket != "") {
		loaded[name] = data
	}
	if cfg.fwcfgTree != "" {
		err := filepath.WalkDir(cfg.fwcfgTree, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(cfg.fwcfgTree, path)
			if err != nil {
				return err
			}
			name := filepath.ToSlash(rel)
			// The reference QEMU tree contains a bootorder pointing at a QEMU
			// option ROM we do not provide, and its own kernel/initrd blobs.
			if name == "bootorder" || strings.HasPrefix(name, "etc/boot/") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			loaded[name] = data
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("load fw_cfg tree: %w", err)
		}
	}
	if cfg.kernel != "" {
		data, err := os.ReadFile(cfg.kernel)
		if err != nil {
			return nil, fmt.Errorf("read kernel: %w", err)
		}
		loaded["etc/boot/kernel"] = data
	}
	if cfg.initrd != "" {
		data, err := os.ReadFile(cfg.initrd)
		if err != nil {
			return nil, fmt.Errorf("read initrd: %w", err)
		}
		loaded["etc/boot/initrd"] = data
	}
	loaded["etc/boot/cmdline"] = append([]byte(cfg.cmdline), 0)

	names := make([]string, 0, len(loaded))
	for name := range loaded {
		names = append(names, name)
	}
	sort.Strings(names)
	var dir bytes.Buffer
	_ = binary.Write(&dir, binary.BigEndian, uint32(len(names)))
	for i, name := range names {
		data := loaded[name]
		key := uint16(fwcfgKeyFileFirst + i)
		if len(name) >= fwcfgFileNameSize {
			return nil, fmt.Errorf("fw_cfg file name %q is too long", name)
		}
		f := fwcfgFile{name: name, key: key, data: data}
		device.files = append(device.files, f)
		device.byName[name] = &device.files[len(device.files)-1]
		device.items[key] = data
		_ = binary.Write(&dir, binary.BigEndian, uint32(len(data)))
		_ = binary.Write(&dir, binary.BigEndian, key)
		_ = binary.Write(&dir, binary.BigEndian, uint16(0))
		var fname [fwcfgFileNameSize]byte
		copy(fname[:], name)
		dir.Write(fname[:])
	}
	// Re-point byName because append may have moved the backing array.
	for i := range device.files {
		device.byName[device.files[i].name] = &device.files[i]
	}
	device.items[fwcfgKeyFileDir] = dir.Bytes()

	setU32 := func(key uint16, v uint32) {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		device.items[key] = b[:]
	}
	setU16 := func(key uint16, v uint16) {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		device.items[key] = b[:]
	}
	setU32(fwcfgKeySignature, 0x554d4551) // bytes "QEMU"
	setU32(fwcfgKeyID, 1)                 // interface version 1, no DMA
	device.items[fwcfgKeyUUID] = make([]byte, 16)
	var ram [8]byte
	binary.LittleEndian.PutUint64(ram[:], cfg.memMB<<20)
	device.items[fwcfgKeyRAMSize] = ram[:]
	device.items[fwcfgKeyNoGraphic] = []byte{1}
	setU16(fwcfgKeyNumCPUs, uint16(cfg.cpus))
	setU16(fwcfgKeyMaxCPUs, uint16(cfg.cpus))
	setU16(fwcfgKeyBootMenu, 0)
	setU32(fwcfgKeyKernelSize, 0)
	if data, ok := loaded["etc/boot/initrd"]; ok {
		setU32(fwcfgKeyInitrdSize, uint32(len(data)))
	}
	setU32(fwcfgKeyCmdlineSize, uint32(len(cfg.cmdline)+1))
	device.items[fwcfgKeyCmdlineData] = append([]byte(cfg.cmdline), 0)
	setU32(fwcfgKeySetupSize, 0)
	return device, nil
}

func (f *fwcfgDevice) selectItem(key uint16) {
	if len(f.order) > 0 && f.curBytes > 0 {
		f.order[len(f.order)-1] = fmt.Sprintf("%s bytes=%d", f.order[len(f.order)-1], f.curBytes)
	}
	f.sel = key
	f.off = 0
	f.reads[key]++
	f.curBytes = 0
	f.order = append(f.order, fmt.Sprintf("key=%#x", key))
}

func (f *fwcfgDevice) readByte() byte {
	data, ok := f.items[f.sel]
	if !ok || f.off < 0 || f.off >= len(data) {
		f.off++
		return 0
	}
	b := data[f.off]
	f.off++
	f.bytes[f.sel]++
	f.curBytes++
	return b
}

func (f *fwcfgDevice) dumpReads() string {
	var b bytes.Buffer
	keys := make([]int, 0, len(f.reads))
	for k := range f.reads {
		keys = append(keys, int(k))
	}
	sort.Ints(keys)
	for _, ki := range keys {
		k := uint16(ki)
		name := ""
		for _, file := range f.files {
			if file.key == k {
				name = file.name
				break
			}
		}
		fmt.Fprintf(&b, "  key=%#x %s selects=%d bytes=%d\n", k, name, f.reads[k], f.bytes[k])
	}
	return b.String()
}

func (f *fwcfgDevice) dumpOrder() string {
	var b strings.Builder
	for _, file := range f.files {
		fmt.Fprintf(&b, "FILE key=%#x name=%q size=%d\n", file.key, file.name, len(file.data))
	}
	b.WriteString(strings.Join(f.order, "\n"))
	return b.String()
}
