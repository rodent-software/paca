//go:build linux && (amd64 || arm64)

package kvm

// An in-process 9P2000.L server for a single host directory. It is used by
// the direct KVM VMM's virtio-9p device and exposes one share (the rootfs or a
// `--share` directory) to the guest using fd-confined path resolution.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	p9Tlerror     = 6
	p9Rlerror     = 7
	p9Tstatfs     = 8
	p9Rstatfs     = 9
	p9Tlopen      = 12
	p9Rlopen      = 13
	p9Tlcreate    = 14
	p9Rlcreate    = 15
	p9Tsymlink    = 16
	p9Rsymlink    = 17
	p9Tmknod      = 18
	p9Rmknod      = 19
	p9Trename     = 20
	p9Rrename     = 21
	p9Treadlink   = 22
	p9Rreadlink   = 23
	p9Tgetattr    = 24
	p9Rgetattr    = 25
	p9Tsetattr    = 26
	p9Rsetattr    = 27
	p9Txattrwalk  = 30
	p9Rxattrwalk  = 31
	p9Txattrcreat = 32
	p9Rxattrcreat = 33
	p9Treaddir    = 40
	p9Rreaddir    = 41
	p9Tfsync      = 50
	p9Rfsync      = 51
	p9Tlock       = 52
	p9Rlock       = 53
	p9Tgetlock    = 54
	p9Rgetlock    = 55
	p9Tlink       = 70
	p9Rlink       = 71
	p9Tmkdir      = 72
	p9Rmkdir      = 73
	p9Trenameat   = 74
	p9Rrenameat   = 75
	p9Tunlinkat   = 76
	p9Runlinkat   = 77
	p9Tversion    = 100
	p9Rversion    = 101
	p9Tauth       = 102
	p9Rauth       = 103
	p9Tattach     = 104
	p9Rattach     = 105
	p9Terror      = 106
	p9Rerror      = 107
	p9Tflush      = 108
	p9Rflush      = 109
	p9Twalk       = 110
	p9Rwalk       = 111
	p9Topen       = 112
	p9Ropen       = 113
	p9Tcreate     = 114
	p9Rcreate     = 115
	p9Tread       = 116
	p9Rread       = 117
	p9Twrite      = 118
	p9Rwrite      = 119
	p9Tclunk      = 120
	p9Rclunk      = 121
	p9Tremove     = 122
	p9Rremove     = 123
	p9Tstat       = 124
	p9Rstat       = 125
	p9Twstat      = 126
	p9Rwstat      = 127

	p9NoFID = ^uint32(0)
	p9NoTag = ^uint16(0)

	p9QTDir     = 0x80
	p9QTSymlink = 0x02

	// POSIX open flags carried in 9P2000.L Tlopen/Tlcreate messages. These
	// are the 9P wire values, not the host's O_* values.
	p9DotlCreate    = 0o000100
	p9DotlExcl      = 0o000200
	p9DotlNoctty    = 0o000400
	p9DotlTrunc     = 0o001000
	p9DotlAppend    = 0o002000
	p9DotlNonblock  = 0o004000
	p9DotlDsync     = 0o010000
	p9DotlFasync    = 0o020000
	p9DotlDirect    = 0o040000
	p9DotlLargefile = 0o100000
	p9DotlDirectory = 0o200000
	p9DotlNofollow  = 0o400000
	p9DotlNoatime   = 0o1000000
	p9DotlCloexec   = 0o2000000
	p9DotlSync      = 0o4000000

	// 9P2000.L Tsetattr mask bits.
	p9SetMode     = 0x00000001
	p9SetUID      = 0x00000002
	p9SetGID      = 0x00000004
	p9SetSize     = 0x00000008
	p9SetATime    = 0x00000010
	p9SetMTime    = 0x00000020
	p9SetCTime    = 0x00000040
	p9SetATimeSet = 0x00000080
	p9SetMTimeSet = 0x00000100

	// P9_STATS_* bits used by Tgetattr.
	p9StatsBasic = 0x000007ff

	// Linux dirent d_type values returned in 9P2000.L directory entries.
	p9DTUnknown = 0
	p9DTFifo    = 1
	p9DTChr     = 2
	p9DTDir     = 4
	p9DTBlk     = 6
	p9DTReg     = 8
	p9DTLnk     = 10
	p9DTSock    = 12

	// Linux v9fs mounts with msize=262144; keep the server cap in sync so
	// large sequential writes avoid 64 KiB request fragmentation.
	p9MaxMessage = 256 << 10
	p9MaxWelem   = 16
)

type p9QID struct {
	Type    uint8
	Version uint32
	Path    uint64
}

type p9XattrCreate struct {
	name  string
	size  uint64
	flags uint32
	data  []byte
}

type p9Fid struct {
	id uint32

	mu      sync.Mutex
	dropped bool

	path   string // slash-separated path relative to the share root, "" = root
	fd     int
	opened bool
	flags  uint32

	xattrData   []byte         // set for a fid produced by Txattrwalk
	xattrCreate *p9XattrCreate // set for a fid produced by Txattrcreate
}

type p9Server struct {
	rootFD   int
	readOnly bool
	msize    uint32

	lifecycle sync.RWMutex // Held shared by Handle and exclusively by Close.

	mu   sync.Mutex // Protects fids and msize.
	fids map[uint32]*p9Fid
}

func newP9Server(dir string, readOnly bool) (*p9Server, error) {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("9p open share %s: %w", dir, err)
	}
	return &p9Server{
		rootFD:   fd,
		readOnly: readOnly,
		msize:    p9MaxMessage,
		fids:     make(map[uint32]*p9Fid),
	}, nil
}

func (s *p9Server) Close() error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.mu.Lock()
	fids := make([]*p9Fid, 0, len(s.fids))
	for id, fid := range s.fids {
		delete(s.fids, id)
		fids = append(fids, fid)
	}
	rootFD := s.rootFD
	s.rootFD = -1
	s.mu.Unlock()
	var firstErr error
	for _, fid := range fids {
		fid.mu.Lock()
		if !fid.dropped {
			fid.dropped = true
			if fid.fd >= 0 {
				if err := unix.Close(fid.fd); err != nil && firstErr == nil {
					firstErr = err
				}
				fid.fd = -1
			}
		}
		fid.mu.Unlock()
	}
	if rootFD >= 0 {
		if err := unix.Close(rootFD); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func p9Put16(b []byte, v uint16) []byte { return append(b, byte(v), byte(v>>8)) }
func p9Put32(b []byte, v uint32) []byte {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], v)
	return append(b, raw[:]...)
}
func p9Put64(b []byte, v uint64) []byte {
	var raw [8]byte
	binary.LittleEndian.PutUint64(raw[:], v)
	return append(b, raw[:]...)
}
func p9PutString(b []byte, value string) []byte {
	b = p9Put16(b, uint16(len(value)))
	return append(b, value...)
}
func p9PutQID(b []byte, q p9QID) []byte {
	b = append(b, q.Type)
	b = p9Put32(b, q.Version)
	return p9Put64(b, q.Path)
}

type p9Decoder struct {
	b   []byte
	off int
	bad bool
}

func (d *p9Decoder) need(n int) bool {
	if d.bad || n < 0 || d.off+n > len(d.b) {
		d.bad = true
		return false
	}
	return true
}
func (d *p9Decoder) u8() uint8 {
	if !d.need(1) {
		return 0
	}
	v := d.b[d.off]
	d.off++
	return v
}
func (d *p9Decoder) u16() uint16 {
	if !d.need(2) {
		return 0
	}
	v := binary.LittleEndian.Uint16(d.b[d.off:])
	d.off += 2
	return v
}
func (d *p9Decoder) u32() uint32 {
	if !d.need(4) {
		return 0
	}
	v := binary.LittleEndian.Uint32(d.b[d.off:])
	d.off += 4
	return v
}
func (d *p9Decoder) u64() uint64 {
	if !d.need(8) {
		return 0
	}
	v := binary.LittleEndian.Uint64(d.b[d.off:])
	d.off += 8
	return v
}
func (d *p9Decoder) str() string {
	n := int(d.u16())
	if !d.need(n) {
		return ""
	}
	v := string(d.b[d.off : d.off+n])
	d.off += n
	return v
}
func (d *p9Decoder) bytes(n int) []byte {
	if !d.need(n) {
		return nil
	}
	v := d.b[d.off : d.off+n]
	d.off += n
	return v
}

func p9Message(typ uint8, tag uint16, payload []byte) []byte {
	out := make([]byte, 7+len(payload))
	binary.LittleEndian.PutUint32(out[0:4], uint32(len(out)))
	out[4] = typ
	binary.LittleEndian.PutUint16(out[5:7], tag)
	copy(out[7:], payload)
	return out
}

func p9Errno(err error) uint32 {
	if err == nil {
		return 0
	}
	var errno syscall.Errno
	if errors.As(err, &errno) && errno != 0 {
		return uint32(errno)
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return uint32(unix.ENOENT)
	case errors.Is(err, os.ErrExist):
		return uint32(unix.EEXIST)
	case errors.Is(err, os.ErrPermission):
		return uint32(unix.EACCES)
	case errors.Is(err, os.ErrInvalid):
		return uint32(unix.EINVAL)
	case errors.Is(err, io.EOF):
		return 0
	default:
		return uint32(unix.EIO)
	}
}

func p9RlerrorMsg(tag uint16, err error) []byte {
	return p9Message(p9Rlerror, tag, p9Put32(nil, p9Errno(err)))
}

func (s *p9Server) resolveFlags() uint64 {
	return unix.RESOLVE_IN_ROOT | unix.RESOLVE_NO_MAGICLINKS
}

func p9FsPath(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

func p9ValidName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

func p9JoinWalk(base, name string) (string, error) {
	switch name {
	case ".":
		return base, nil
	case "..":
		if base == "" {
			return "", nil
		}
		if i := strings.LastIndexByte(base, '/'); i >= 0 {
			return base[:i], nil
		}
		return "", nil
	}
	if !p9ValidName(name) {
		return "", unix.EINVAL
	}
	if base == "" {
		return name, nil
	}
	return base + "/" + name, nil
}

func p9Parent(path string) (parent, name string) {
	if path == "" {
		return "", ""
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[:i], path[i+1:]
	}
	return "", path
}

func (s *p9Server) openat(path string, flags int, mode uint32) (int, error) {
	return unix.Openat2(s.rootFD, p9FsPath(path), &unix.OpenHow{
		Flags:   uint64(flags),
		Mode:    uint64(mode),
		Resolve: s.resolveFlags(),
	})
}

func (s *p9Server) openDir(path string) (int, error) {
	return s.openat(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
}

func (s *p9Server) openParent(path string) (int, string, error) {
	if path == "" {
		return -1, "", unix.EPERM
	}
	parent, name := p9Parent(path)
	fd, err := s.openDir(parent)
	if err != nil {
		return -1, "", err
	}
	return fd, name, nil
}

func (s *p9Server) statPath(path string) (unix.Stat_t, error) {
	var st unix.Stat_t
	fd, err := s.openat(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return st, err
	}
	err = unix.Fstat(fd, &st)
	_ = unix.Close(fd)
	return st, err
}

func p9QIDFromStat(st unix.Stat_t) p9QID {
	q := p9QID{Path: st.Ino, Version: uint32(st.Mtim.Sec ^ st.Mtim.Nsec)}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		q.Type = p9QTDir
	case unix.S_IFLNK:
		q.Type = p9QTSymlink
	}
	return q
}

func p9DTFromMode(mode uint32) uint8 {
	switch mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return p9DTDir
	case unix.S_IFREG:
		return p9DTReg
	case unix.S_IFLNK:
		return p9DTLnk
	case unix.S_IFIFO:
		return p9DTFifo
	case unix.S_IFCHR:
		return p9DTChr
	case unix.S_IFBLK:
		return p9DTBlk
	case unix.S_IFSOCK:
		return p9DTSock
	default:
		return p9DTUnknown
	}
}

func p9IsDir(st unix.Stat_t) bool { return st.Mode&unix.S_IFMT == unix.S_IFDIR }

func (s *p9Server) fidExists(id uint32) bool {
	s.mu.Lock()
	_, ok := s.fids[id]
	s.mu.Unlock()
	return ok
}

func (s *p9Server) lockFid(id uint32) (*p9Fid, func(), error) {
	s.mu.Lock()
	fid, ok := s.fids[id]
	s.mu.Unlock()
	if !ok {
		return nil, nil, unix.EBADF
	}
	fid.mu.Lock()
	if fid.dropped {
		fid.mu.Unlock()
		return nil, nil, unix.EBADF
	}
	return fid, fid.mu.Unlock, nil
}

func (s *p9Server) lockFidPair(aID, bID uint32) (*p9Fid, *p9Fid, func(), error) {
	if aID == bID {
		fid, unlock, err := s.lockFid(aID)
		if err != nil {
			return nil, nil, nil, err
		}
		return fid, fid, unlock, nil
	}
	if aID < bID {
		a, unlockA, err := s.lockFid(aID)
		if err != nil {
			return nil, nil, nil, err
		}
		b, unlockB, err := s.lockFid(bID)
		if err != nil {
			unlockA()
			return nil, nil, nil, err
		}
		return a, b, func() { unlockB(); unlockA() }, nil
	}
	b, unlockB, err := s.lockFid(bID)
	if err != nil {
		return nil, nil, nil, err
	}
	a, unlockA, err := s.lockFid(aID)
	if err != nil {
		unlockB()
		return nil, nil, nil, err
	}
	return a, b, func() { unlockA(); unlockB() }, nil
}

func (s *p9Server) addFid(fid *p9Fid) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.fids[fid.id]; exists {
		return unix.EBUSY
	}
	s.fids[fid.id] = fid
	return nil
}

// dropFidLocked detaches fid from the table and closes it. The caller holds
// fid.mu.
func (s *p9Server) dropFidLocked(fid *p9Fid) error {
	s.mu.Lock()
	if s.fids[fid.id] == fid {
		delete(s.fids, fid.id)
	}
	s.mu.Unlock()
	fid.dropped = true
	if fid.fd >= 0 {
		fd := fid.fd
		fid.fd = -1
		return unix.Close(fd)
	}
	return nil
}

func (s *p9Server) closeAllFids() {
	s.mu.Lock()
	fids := make([]*p9Fid, 0, len(s.fids))
	for id, fid := range s.fids {
		delete(s.fids, id)
		fids = append(fids, fid)
	}
	s.mu.Unlock()
	for _, fid := range fids {
		fid.mu.Lock()
		if !fid.dropped {
			fid.dropped = true
			if fid.fd >= 0 {
				_ = unix.Close(fid.fd)
				fid.fd = -1
			}
		}
		fid.mu.Unlock()
	}
}

func (s *p9Server) isDirPath(path string) (bool, error) {
	st, err := s.statPath(path)
	if err != nil {
		return false, err
	}
	return p9IsDir(st), nil
}

// xattrProcPath returns a /proc/self/fd path rooted at an already-confined
// parent directory so L*xattr calls operate on the final component without
// allowing path resolution to escape the share.
func (s *p9Server) xattrProcPath(path string) (string, func(), error) {
	if path == "" {
		return fmt.Sprintf("/proc/self/fd/%d/.", s.rootFD), func() {}, nil
	}
	parent, name, err := s.openParent(path)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("/proc/self/fd/%d/%s", parent, name), func() { _ = unix.Close(parent) }, nil
}

func (s *p9Server) xattrwalk(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	newID := d.u32()
	name := d.str()
	if d.bad || newID == p9NoFID || strings.ContainsRune(name, 0) {
		return nil, 0, unix.EINVAL
	}
	old, unlockOld, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockOld()
	if old.opened || len(old.xattrData) > 0 || old.xattrCreate != nil {
		return nil, 0, unix.EINVAL
	}
	if newID == id || s.fidExists(newID) {
		return nil, 0, unix.EBUSY
	}
	path, cleanup, err := s.xattrProcPath(old.path)
	if err != nil {
		return nil, 0, err
	}
	defer cleanup()
	var data []byte
	if name == "" {
		size, err := unix.Llistxattr(path, nil)
		if err != nil {
			return nil, 0, err
		}
		data = []byte{}
		if size > 0 {
			data = make([]byte, size)
			n, err := unix.Llistxattr(path, data)
			if err != nil {
				return nil, 0, err
			}
			data = data[:n]
		}
	} else {
		size, err := unix.Lgetxattr(path, name, nil)
		if err != nil {
			return nil, 0, err
		}
		data = []byte{}
		if size > 0 {
			data = make([]byte, size)
			n, err := unix.Lgetxattr(path, name, data)
			if err != nil {
				return nil, 0, err
			}
			data = data[:n]
		}
	}
	if err := s.addFid(&p9Fid{id: newID, path: old.path, fd: -1, xattrData: data}); err != nil {
		return nil, 0, err
	}
	return p9Put64(nil, uint64(len(data))), p9Rxattrwalk, nil
}

func (s *p9Server) xattrcreat(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	name := d.str()
	size := d.u64()
	flags := d.u32()
	if d.bad || name == "" || strings.ContainsRune(name, 0) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	if size > 1<<20 {
		return nil, 0, unix.E2BIG
	}
	if flags&^uint32(unix.XATTR_CREATE|unix.XATTR_REPLACE) != 0 {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if len(fid.xattrData) > 0 || fid.xattrCreate != nil {
		return nil, 0, unix.EINVAL
	}
	fid.xattrCreate = &p9XattrCreate{
		name:  name,
		size:  size,
		flags: flags,
		data:  make([]byte, size),
	}
	return nil, p9Rxattrcreat, nil
}

func (s *p9Server) commitXattr(fid *p9Fid) error {
	x := fid.xattrCreate
	if x == nil {
		return nil
	}
	path, cleanup, err := s.xattrProcPath(fid.path)
	if err != nil {
		return err
	}
	defer cleanup()
	if x.size == 0 {
		return unix.Lremovexattr(path, x.name)
	}
	return unix.Lsetxattr(path, x.name, x.data, int(x.flags))
}

// Handle processes one complete 9P request message and returns a complete
// response message. maxReply is the number of bytes available in the guest's
// reply buffer.
func (s *p9Server) Handle(req []byte, maxReply int) []byte {
	s.lifecycle.RLock()
	defer s.lifecycle.RUnlock()
	if len(req) < 7 {
		return nil
	}
	size := binary.LittleEndian.Uint32(req[0:4])
	if size < 7 || int(size) > len(req) {
		return nil
	}
	typ := req[4]
	tag := binary.LittleEndian.Uint16(req[5:7])
	dec := &p9Decoder{b: req[7:size]}
	if maxReply < 11 {
		maxReply = 11
	}

	payload, rtyp, err := s.dispatch(typ, dec, maxReply)
	if dec.bad && err == nil {
		err = unix.EINVAL
	}
	if err != nil {
		return p9RlerrorMsg(tag, err)
	}
	if rtyp == 0 {
		return nil
	}
	resp := p9Message(rtyp, tag, payload)
	if len(resp) > maxReply {
		// Fixed-size responses should always fit in the kernel client's
		// buffer; never overflow the guest descriptor chain if one does.
		return p9RlerrorMsg(tag, unix.EIO)
	}
	return resp
}

func (s *p9Server) dispatch(typ uint8, d *p9Decoder, maxReply int) ([]byte, uint8, error) {
	switch typ {
	case p9Tversion:
		return s.version(d)
	case p9Tauth:
		return nil, 0, unix.ENOSYS
	case p9Tattach:
		return s.attach(d)
	case p9Twalk:
		return s.walk(d)
	case p9Tlopen:
		return s.lopen(d)
	case p9Tlcreate:
		return s.lcreate(d)
	case p9Tread:
		return s.read(d, maxReply)
	case p9Treaddir:
		return s.readdir(d, maxReply)
	case p9Twrite:
		return s.write(d)
	case p9Tclunk:
		return s.clunk(d)
	case p9Tremove:
		return s.remove(d)
	case p9Tflush:
		return nil, p9Rflush, nil
	case p9Tgetattr:
		return s.getattr(d)
	case p9Tsetattr:
		return s.setattr(d)
	case p9Treadlink:
		return s.readlink(d)
	case p9Tsymlink:
		return s.symlink(d)
	case p9Tmkdir:
		return s.mkdir(d)
	case p9Tmknod:
		return s.mknod(d)
	case p9Trename:
		return s.rename(d)
	case p9Trenameat:
		return s.renameat(d)
	case p9Tunlinkat:
		return s.unlinkat(d)
	case p9Tlink:
		return s.link(d)
	case p9Tstatfs:
		return s.statfs(d)
	case p9Tfsync:
		return s.fsync(d)
	case p9Tlock:
		// A guest is one 9P client; the kernel already enforces local locks.
		// Accept advisory lock requests so guest applications do not fail.
		if !s.fidExists(d.u32()) {
			return nil, 0, unix.EBADF
		}
		d.u8()
		d.u32()
		d.u64()
		d.u64()
		d.u32()
		d.str()
		return []byte{0}, p9Rlock, nil
	case p9Tgetlock:
		if !s.fidExists(d.u32()) {
			return nil, 0, unix.EBADF
		}
		d.u8()
		d.u64()
		d.u64()
		d.u32()
		d.str()
		payload := []byte{2} // P9_LOCK_TYPE_UNLCK
		payload = p9Put64(payload, 0)
		payload = p9Put64(payload, 0)
		payload = p9Put32(payload, 0)
		payload = p9PutString(payload, "")
		return payload, p9Rgetlock, nil
	case p9Txattrwalk:
		return s.xattrwalk(d)
	case p9Txattrcreat:
		return s.xattrcreat(d)
	case p9Tcreate, p9Topen, p9Tstat, p9Twstat, p9Terror:
		return nil, 0, unix.ENOSYS
	default:
		return nil, 0, unix.ENOSYS
	}
}

func (s *p9Server) version(d *p9Decoder) ([]byte, uint8, error) {
	msize := d.u32()
	version := d.str()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !strings.HasPrefix(version, "9P2000.L") {
		return append(p9Put32(nil, p9MaxMessage), p9PutString(nil, "unknown")...), p9Rversion, nil
	}
	if msize == 0 || msize > p9MaxMessage {
		msize = p9MaxMessage
	}
	if msize < 1024 {
		msize = 1024
	}
	s.closeAllFids()
	s.mu.Lock()
	s.msize = msize
	s.mu.Unlock()
	payload := p9Put32(nil, msize)
	payload = p9PutString(payload, "9P2000.L")
	return payload, p9Rversion, nil
}

func (s *p9Server) attach(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	afid := d.u32()
	_ = afid
	_ = d.str()
	_ = d.str()
	_ = d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if id == p9NoFID {
		return nil, 0, unix.EINVAL
	}
	st, err := s.statPath("")
	if err != nil {
		return nil, 0, err
	}
	if err := s.addFid(&p9Fid{id: id, path: "", fd: -1}); err != nil {
		return nil, 0, err
	}
	return p9PutQID(nil, p9QIDFromStat(st)), p9Rattach, nil
}

func (s *p9Server) walk(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	newID := d.u32()
	n := int(d.u16())
	if n > p9MaxWelem {
		return nil, 0, unix.EINVAL
	}
	names := make([]string, 0, n)
	for i := 0; i < n; i++ {
		names = append(names, d.str())
	}
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if newID == p9NoFID {
		return nil, 0, unix.EINVAL
	}
	old, unlockOld, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockOld()
	if newID == id || s.fidExists(newID) {
		return nil, 0, unix.EBUSY
	}
	if old.opened || len(old.xattrData) > 0 || old.xattrCreate != nil {
		return nil, 0, unix.EINVAL
	}
	path := old.path
	if n == 0 {
		if _, err := s.statPath(path); err != nil {
			return nil, 0, err
		}
		if err := s.addFid(&p9Fid{id: newID, path: path, fd: -1}); err != nil {
			return nil, 0, err
		}
		return p9Put16(nil, 0), p9Rwalk, nil
	}
	var qids []p9QID
	for i, name := range names {
		next, err := p9JoinWalk(path, name)
		if err != nil {
			if i == 0 {
				return nil, 0, err
			}
			break
		}
		st, err := s.statPath(next)
		if err != nil {
			if i == 0 {
				return nil, 0, err
			}
			break
		}
		if i+1 < len(names) && !p9IsDir(st) {
			if i == 0 {
				return nil, 0, unix.ENOTDIR
			}
			break
		}
		qids = append(qids, p9QIDFromStat(st))
		path = next
	}
	payload := p9Put16(nil, uint16(len(qids)))
	for _, q := range qids {
		payload = p9PutQID(payload, q)
	}
	if len(qids) == len(names) {
		if err := s.addFid(&p9Fid{id: newID, path: path, fd: -1}); err != nil {
			return nil, 0, err
		}
	}
	return payload, p9Rwalk, nil
}

func (s *p9Server) openFlags(flags uint32) (int, error) {
	var out int
	switch flags & 3 {
	case 0:
		out = unix.O_RDONLY
	case 1:
		out = unix.O_WRONLY
	case 2:
		out = unix.O_RDWR
	default:
		return 0, unix.EINVAL
	}
	if flags&p9DotlCreate != 0 {
		out |= unix.O_CREAT
	}
	if flags&p9DotlExcl != 0 {
		out |= unix.O_EXCL
	}
	if flags&p9DotlNoctty != 0 {
		out |= unix.O_NOCTTY
	}
	if flags&p9DotlTrunc != 0 {
		out |= unix.O_TRUNC
	}
	if flags&p9DotlAppend != 0 {
		out |= unix.O_APPEND
	}
	if flags&p9DotlNonblock != 0 {
		out |= unix.O_NONBLOCK
	}
	if flags&p9DotlDsync != 0 {
		out |= unix.O_DSYNC
	}
	if flags&p9DotlDirect != 0 {
		out |= unix.O_DIRECT
	}
	if flags&p9DotlDirectory != 0 {
		out |= unix.O_DIRECTORY
	}
	if flags&p9DotlNofollow != 0 {
		out |= unix.O_NOFOLLOW
	}
	if flags&p9DotlNoatime != 0 {
		out |= unix.O_NOATIME
	}
	if flags&p9DotlSync != 0 {
		out |= unix.O_SYNC
	}
	out |= unix.O_CLOEXEC
	return out, nil
}

func (s *p9Server) lopen(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	flags := d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if fid.opened || len(fid.xattrData) > 0 || fid.xattrCreate != nil {
		return nil, 0, unix.EINVAL
	}
	hostFlags, err := s.openFlags(flags)
	if err != nil {
		return nil, 0, err
	}
	if s.readOnly && ((flags&3) != 0 || flags&(p9DotlTrunc|p9DotlAppend|p9DotlCreate) != 0) {
		return nil, 0, unix.EROFS
	}
	st, err := s.statPath(fid.path)
	if err != nil {
		return nil, 0, err
	}
	if p9IsDir(st) && (flags&3) != 0 {
		return nil, 0, unix.EISDIR
	}
	fd, err := s.openat(fid.path, hostFlags, 0)
	if err != nil {
		return nil, 0, err
	}
	var fst unix.Stat_t
	if err := unix.Fstat(fd, &fst); err != nil {
		_ = unix.Close(fd)
		return nil, 0, err
	}
	fid.fd = fd
	fid.opened = true
	fid.flags = flags
	payload := p9PutQID(nil, p9QIDFromStat(fst))
	payload = p9Put32(payload, 0)
	return payload, p9Rlopen, nil
}

func (s *p9Server) lcreate(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	name := d.str()
	flags := d.u32()
	mode := d.u32()
	_ = d.u32() // gid
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(name) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if fid.opened || len(fid.xattrData) > 0 || fid.xattrCreate != nil {
		return nil, 0, unix.EINVAL
	}
	isDir, err := s.isDirPath(fid.path)
	if err != nil {
		return nil, 0, err
	}
	if !isDir {
		return nil, 0, unix.ENOTDIR
	}
	hostFlags, err := s.openFlags(flags)
	if err != nil {
		return nil, 0, err
	}
	if hostFlags&unix.O_DIRECTORY != 0 {
		return nil, 0, unix.EINVAL
	}
	next := name
	if fid.path != "" {
		next = fid.path + "/" + name
	}
	fd, err := s.openat(next, hostFlags|unix.O_CREAT|unix.O_EXCL, mode&07777)
	if err != nil {
		return nil, 0, err
	}
	_ = unix.Fchmod(fd, mode&07777)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, 0, err
	}
	fid.path = next
	fid.fd = fd
	fid.opened = true
	fid.flags = flags
	payload := p9PutQID(nil, p9QIDFromStat(st))
	payload = p9Put32(payload, 0)
	return payload, p9Rlcreate, nil
}

func (s *p9Server) read(d *p9Decoder, maxReply int) ([]byte, uint8, error) {
	id := d.u32()
	offset := d.u64()
	count := int(d.u32())
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if count < 0 {
		return nil, 0, unix.EINVAL
	}
	maxData := maxReply - 11
	if maxData < 0 {
		maxData = 0
	}
	if count > maxData {
		count = maxData
	}
	if fid.xattrData != nil {
		if offset >= uint64(len(fid.xattrData)) {
			return p9Put32(nil, 0), p9Rread, nil
		}
		data := fid.xattrData[offset:]
		if len(data) > count {
			data = data[:count]
		}
		payload := p9Put32(nil, uint32(len(data)))
		return append(payload, data...), p9Rread, nil
	}
	if !fid.opened {
		return nil, 0, unix.EBADF
	}
	st, err := s.statFid(fid)
	if err != nil {
		return nil, 0, err
	}
	if p9IsDir(st) {
		return nil, 0, unix.EISDIR
	}
	payload := make([]byte, 4+count)
	data := payload[4:]
	n := 0
	if offset <= uint64(1<<62) {
		for n < len(data) {
			m, err := unix.Pread(fid.fd, data[n:], int64(offset)+int64(n))
			if err != nil {
				if err == unix.EINTR {
					continue
				}
				if n == 0 {
					return nil, 0, err
				}
				break
			}
			if m == 0 {
				break
			}
			n += m
		}
	}
	binary.LittleEndian.PutUint32(payload[:4], uint32(n))
	return payload[:4+n], p9Rread, nil
}

func (s *p9Server) write(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	offset := d.u64()
	count := int(d.u32())
	if d.bad || count < 0 {
		return nil, 0, unix.EINVAL
	}
	data := d.bytes(count)
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	if fid.xattrCreate != nil {
		x := fid.xattrCreate
		end := offset + uint64(len(data))
		if end < offset || end > x.size || end > uint64(len(x.data)) {
			return nil, 0, unix.EINVAL
		}
		copy(x.data[offset:end], data)
		return p9Put32(nil, uint32(len(data))), p9Rwrite, nil
	}
	if !fid.opened {
		return nil, 0, unix.EBADF
	}
	if fid.flags&3 == 0 {
		return nil, 0, unix.EBADF
	}
	if offset > uint64(1<<62) {
		return nil, 0, unix.EINVAL
	}
	n, err := unix.Pwrite(fid.fd, data, int64(offset))
	if err != nil && n == 0 {
		return nil, 0, err
	}
	return p9Put32(nil, uint32(n)), p9Rwrite, nil
}

func (s *p9Server) clunk(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	commitErr := s.commitXattr(fid)
	dropErr := s.dropFidLocked(fid)
	if dropErr != nil {
		return nil, 0, dropErr
	}
	if commitErr != nil {
		return nil, 0, commitErr
	}
	return nil, p9Rclunk, nil
}

func (s *p9Server) remove(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if fid.path == "" {
		return nil, 0, unix.EPERM
	}
	parent, name, err := s.openParent(fid.path)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(parent)
	st, statErr := s.statPath(fid.path)
	flags := 0
	if statErr == nil && p9IsDir(st) {
		flags = unix.AT_REMOVEDIR
	}
	err = unix.Unlinkat(parent, name, flags)
	_ = s.dropFidLocked(fid)
	return nil, p9Rremove, err
}

func (s *p9Server) statFid(fid *p9Fid) (unix.Stat_t, error) {
	var st unix.Stat_t
	if fid.fd >= 0 {
		err := unix.Fstat(fid.fd, &st)
		return st, err
	}
	return s.statPath(fid.path)
}

func (s *p9Server) getattr(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	_ = d.u64()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	st, err := s.statFid(fid)
	if err != nil {
		return nil, 0, err
	}
	qid := p9QIDFromStat(st)
	payload := p9Put64(nil, p9StatsBasic)
	payload = p9PutQID(payload, qid)
	payload = p9Put32(payload, st.Mode)
	payload = p9Put32(payload, st.Uid)
	payload = p9Put32(payload, st.Gid)
	payload = p9Put64(payload, uint64(st.Nlink)) //nolint:unconvert // Nlink is uint32 on Linux arm64
	payload = p9Put64(payload, st.Rdev)
	payload = p9Put64(payload, uint64(st.Size))
	payload = p9Put64(payload, uint64(st.Blksize))
	payload = p9Put64(payload, uint64(st.Blocks))
	payload = p9Put64(payload, uint64(st.Atim.Sec))
	payload = p9Put64(payload, uint64(st.Atim.Nsec))
	payload = p9Put64(payload, uint64(st.Mtim.Sec))
	payload = p9Put64(payload, uint64(st.Mtim.Nsec))
	payload = p9Put64(payload, uint64(st.Ctim.Sec))
	payload = p9Put64(payload, uint64(st.Ctim.Nsec))
	payload = p9Put64(payload, 0) // btime_sec
	payload = p9Put64(payload, 0) // btime_nsec
	payload = p9Put64(payload, 0) // gen
	payload = p9Put64(payload, 0) // data_version
	return payload, p9Rgetattr, nil
}

func (s *p9Server) setattr(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	valid := d.u32()
	mode := d.u32()
	uid := d.u32()
	gid := d.u32()
	size := d.u64()
	atimeSec := d.u64()
	atimeNsec := d.u64()
	mtimeSec := d.u64()
	mtimeNsec := d.u64()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if valid == 0 {
		return nil, p9Rsetattr, nil
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if valid&p9SetSize != 0 {
		fd := fid.fd
		owned := false
		if fd < 0 {
			fd, err = s.openat(fid.path, unix.O_WRONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				return nil, 0, err
			}
			owned = true
		}
		err := unix.Ftruncate(fd, int64(size))
		if owned {
			_ = unix.Close(fd)
		}
		if err != nil {
			return nil, 0, err
		}
	}
	if valid&p9SetMode != 0 {
		if fid.fd >= 0 {
			err = unix.Fchmod(fid.fd, mode&07777)
		} else {
			err = s.chmodPath(fid.path, mode&07777)
		}
		if err != nil {
			return nil, 0, err
		}
	}
	if valid&(p9SetUID|p9SetGID) != 0 {
		if fid.fd >= 0 {
			err = unix.Fchown(fid.fd, int(uid), int(gid))
		} else {
			err = s.chownPath(fid.path, int(uid), int(gid))
		}
		if err != nil {
			return nil, 0, err
		}
	}
	if valid&(p9SetATime|p9SetMTime|p9SetATimeSet|p9SetMTimeSet) != 0 {
		now := time.Now()
		nowTS := unix.Timespec{Sec: now.Unix(), Nsec: int64(now.Nanosecond())}
		times := make([]unix.Timespec, 2)
		switch {
		case valid&p9SetATimeSet != 0:
			times[0] = unix.Timespec{Sec: int64(atimeSec), Nsec: int64(atimeNsec)}
		case valid&p9SetATime != 0:
			times[0] = nowTS
		default:
			times[0] = unix.Timespec{Nsec: unix.UTIME_OMIT}
		}
		switch {
		case valid&p9SetMTimeSet != 0:
			times[1] = unix.Timespec{Sec: int64(mtimeSec), Nsec: int64(mtimeNsec)}
		case valid&p9SetMTime != 0:
			times[1] = nowTS
		default:
			times[1] = unix.Timespec{Nsec: unix.UTIME_OMIT}
		}
		if fid.fd >= 0 {
			err = unix.UtimesNanoAt(fid.fd, "", times, unix.AT_EMPTY_PATH)
		} else {
			err = s.utimesPath(fid.path, times)
		}
		if err != nil {
			return nil, 0, err
		}
	}
	return nil, p9Rsetattr, nil
}

func (s *p9Server) chmodPath(path string, mode uint32) error {
	fd, err := s.openat(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Fchmod(fd, mode)
}

func (s *p9Server) chownPath(path string, uid, gid int) error {
	if path == "" {
		return unix.Fchown(s.rootFD, uid, gid)
	}
	parent, name, err := s.openParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	return unix.Fchownat(parent, name, uid, gid, unix.AT_SYMLINK_NOFOLLOW)
}

func (s *p9Server) utimesPath(path string, times []unix.Timespec) error {
	if path == "" {
		return unix.UtimesNanoAt(s.rootFD, ".", times, unix.AT_SYMLINK_NOFOLLOW)
	}
	parent, name, err := s.openParent(path)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	return unix.UtimesNanoAt(parent, name, times, unix.AT_SYMLINK_NOFOLLOW)
}

func (s *p9Server) readlink(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if fid.path == "" {
		return nil, 0, unix.EINVAL
	}
	parent, name, err := s.openParent(fid.path)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(parent)
	buf := make([]byte, 256)
	for {
		n, err := unix.Readlinkat(parent, name, buf)
		if err == nil {
			return p9PutString(nil, string(buf[:n])), p9Rreadlink, nil
		}
		if err != unix.ERANGE || len(buf) >= 64<<10 {
			return nil, 0, err
		}
		buf = make([]byte, len(buf)*2)
	}
}

func (s *p9Server) symlink(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	name := d.str()
	target := d.str()
	_ = d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(name) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	isDir, err := s.isDirPath(fid.path)
	if err != nil {
		return nil, 0, err
	}
	if !isDir {
		return nil, 0, unix.ENOTDIR
	}
	dirFD, err := s.openDir(fid.path)
	if err != nil {
		return nil, 0, err
	}
	err = unix.Symlinkat(target, dirFD, name)
	_ = unix.Close(dirFD)
	if err != nil {
		return nil, 0, err
	}
	next, _ := p9JoinWalk(fid.path, name)
	st, err := s.statPath(next)
	if err != nil {
		return nil, 0, err
	}
	return p9PutQID(nil, p9QIDFromStat(st)), p9Rsymlink, nil
}

func (s *p9Server) mkdir(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	name := d.str()
	mode := d.u32()
	_ = d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(name) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	dirFD, err := s.openDir(fid.path)
	if err != nil {
		return nil, 0, err
	}
	err = unix.Mkdirat(dirFD, name, mode&07777)
	if err == nil {
		_ = unix.Fchmodat(dirFD, name, mode&07777, 0)
	}
	_ = unix.Close(dirFD)
	if err != nil {
		return nil, 0, err
	}
	next, _ := p9JoinWalk(fid.path, name)
	st, err := s.statPath(next)
	if err != nil {
		return nil, 0, err
	}
	return p9PutQID(nil, p9QIDFromStat(st)), p9Rmkdir, nil
}

func (s *p9Server) mknod(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	name := d.str()
	mode := d.u32()
	major := d.u32()
	minor := d.u32()
	_ = d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(name) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	dirFD, err := s.openDir(fid.path)
	if err != nil {
		return nil, 0, err
	}
	if mode&unix.S_IFMT == 0 {
		mode |= unix.S_IFREG
	}
	dev := unix.Mkdev(major, minor)
	err = unix.Mknodat(dirFD, name, mode, int(dev))
	_ = unix.Close(dirFD)
	if err != nil {
		return nil, 0, err
	}
	next, _ := p9JoinWalk(fid.path, name)
	st, err := s.statPath(next)
	if err != nil {
		return nil, 0, err
	}
	return p9PutQID(nil, p9QIDFromStat(st)), p9Rmknod, nil
}

func (s *p9Server) renameat(d *p9Decoder) ([]byte, uint8, error) {
	oldID := d.u32()
	oldName := d.str()
	newID := d.u32()
	newName := d.str()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(oldName) || !p9ValidName(newName) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	oldFid, newFid, unlockFids, err := s.lockFidPair(oldID, newID)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFids()
	oldDir, err := s.openDir(oldFid.path)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(oldDir)
	newDir, err := s.openDir(newFid.path)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(newDir)
	err = unix.Renameat(oldDir, oldName, newDir, newName)
	return nil, p9Rrenameat, err
}

func (s *p9Server) rename(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	newID := d.u32()
	newName := d.str()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(newName) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	oldFid, newFid, unlockFids, err := s.lockFidPair(id, newID)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFids()
	if oldFid.path == "" {
		return nil, 0, unix.EPERM
	}
	oldParentPath, oldName := p9Parent(oldFid.path)
	oldDir, err := s.openDir(oldParentPath)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(oldDir)
	newDir, err := s.openDir(newFid.path)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(newDir)
	err = unix.Renameat(oldDir, oldName, newDir, newName)
	return nil, p9Rrename, err
}

func (s *p9Server) unlinkat(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	name := d.str()
	flags := d.u32()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(name) || flags&^uint32(unix.AT_REMOVEDIR) != 0 {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	dirFD, err := s.openDir(fid.path)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(dirFD)
	err = unix.Unlinkat(dirFD, name, int(flags))
	return nil, p9Runlinkat, err
}

func (s *p9Server) link(d *p9Decoder) ([]byte, uint8, error) {
	dirID := d.u32()
	oldID := d.u32()
	name := d.str()
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	if !p9ValidName(name) {
		return nil, 0, unix.EINVAL
	}
	if s.readOnly {
		return nil, 0, unix.EROFS
	}
	dirFid, oldFid, unlockFids, err := s.lockFidPair(dirID, oldID)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFids()
	if oldFid.path == "" {
		return nil, 0, unix.EPERM
	}
	oldParentPath, oldName := p9Parent(oldFid.path)
	oldDir, err := s.openDir(oldParentPath)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(oldDir)
	newDir, err := s.openDir(dirFid.path)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(newDir)
	err = unix.Linkat(oldDir, oldName, newDir, name, 0)
	return nil, p9Rlink, err
}

func (s *p9Server) statfs(d *p9Decoder) ([]byte, uint8, error) {
	fid, unlockFid, err := s.lockFid(d.u32())
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	_ = fid
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	var st unix.Statfs_t
	if err := unix.Fstatfs(s.rootFD, &st); err != nil {
		return nil, 0, err
	}
	var fsid uint64
	for _, v := range st.Fsid.Val {
		fsid = fsid*31 + uint64(v)
	}
	payload := p9Put32(nil, uint32(st.Type))
	payload = p9Put32(payload, uint32(st.Bsize))
	payload = p9Put64(payload, st.Blocks)
	payload = p9Put64(payload, st.Bfree)
	payload = p9Put64(payload, st.Bavail)
	payload = p9Put64(payload, st.Files)
	payload = p9Put64(payload, st.Ffree)
	payload = p9Put64(payload, fsid)
	payload = p9Put32(payload, uint32(st.Namelen))
	return payload, p9Rstatfs, nil
}

func (s *p9Server) fsync(d *p9Decoder) ([]byte, uint8, error) {
	id := d.u32()
	_ = d.u32() // datasync
	if d.bad {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if !fid.opened {
		return nil, 0, unix.EINVAL
	}
	return nil, p9Rfsync, unix.Fsync(fid.fd)
}

type p9DirEntry struct {
	qid    p9QID
	offset uint64
	dtype  uint8
	name   string
}

func (s *p9Server) readdir(d *p9Decoder, maxReply int) ([]byte, uint8, error) {
	id := d.u32()
	offset := d.u64()
	count := int(d.u32())
	if d.bad || count < 0 {
		return nil, 0, unix.EINVAL
	}
	fid, unlockFid, err := s.lockFid(id)
	if err != nil {
		return nil, 0, err
	}
	defer unlockFid()
	if !fid.opened && fid.fd < 0 {
		return nil, 0, unix.EBADF
	}
	entries, err := s.dirEntries(fid)
	if err != nil {
		return nil, 0, err
	}
	maxData := maxReply - 11
	if maxData < 0 {
		maxData = 0
	}
	if count > maxData {
		count = maxData
	}
	if offset > uint64(len(entries)) {
		offset = uint64(len(entries))
	}
	start := int(offset)
	data := make([]byte, 0, count)
	for i := start; i < len(entries); i++ {
		e := entries[i]
		entry := make([]byte, 0, 32+len(e.name))
		entry = p9PutQID(entry, e.qid)
		entry = p9Put64(entry, e.offset)
		entry = append(entry, e.dtype)
		entry = p9PutString(entry, e.name)
		if len(data)+len(entry) > count {
			break
		}
		data = append(data, entry...)
	}
	payload := p9Put32(nil, uint32(len(data)))
	return append(payload, data...), p9Rreaddir, nil
}

func (s *p9Server) dirEntries(fid *p9Fid) ([]p9DirEntry, error) {
	st, err := s.statFid(fid)
	if err != nil {
		return nil, err
	}
	if !p9IsDir(st) {
		return nil, unix.ENOTDIR
	}
	parentPath, _ := p9Parent(fid.path)
	parentSt, err := s.statPath(parentPath)
	if err != nil {
		parentSt = st
	}
	entries := []p9DirEntry{
		{qid: p9QIDFromStat(st), offset: 1, dtype: p9DTDir, name: "."},
		{qid: p9QIDFromStat(parentSt), offset: 2, dtype: p9DTDir, name: ".."},
	}

	var dirFile *os.File
	if fid.fd >= 0 {
		dupFD, err := unix.Dup(fid.fd)
		if err != nil {
			return nil, err
		}
		if _, err := unix.Seek(dupFD, 0, 0); err != nil {
			_ = unix.Close(dupFD)
			return nil, err
		}
		dirFile = os.NewFile(uintptr(dupFD), "9pdir")
	} else {
		fd, err := s.openat(fid.path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		dirFile = os.NewFile(uintptr(fd), "9pdir")
	}
	osEntries, err := dirFile.ReadDir(-1)
	_ = dirFile.Close()
	if err != nil {
		return nil, err
	}
	for _, item := range osEntries {
		name := item.Name()
		if name == "." || name == ".." {
			continue
		}
		child, err := p9JoinWalk(fid.path, name)
		if err != nil {
			continue
		}
		cst, err := s.statPath(child)
		if err != nil {
			continue
		}
		entries = append(entries, p9DirEntry{
			qid:    p9QIDFromStat(cst),
			offset: uint64(len(entries) + 1),
			dtype:  p9DTFromMode(cst.Mode),
			name:   name,
		})
	}
	return entries, nil
}
