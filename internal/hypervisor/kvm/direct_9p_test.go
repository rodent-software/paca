//go:build linux && (amd64 || arm64)

package kvm

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func p9TestRequest(typ uint8, tag uint16, payload []byte) []byte {
	return p9Message(typ, tag, payload)
}

func p9TestCall(t *testing.T, s *p9Server, typ uint8, tag uint16, payload []byte) (uint8, []byte) {
	t.Helper()
	resp := s.Handle(p9TestRequest(typ, tag, payload), 64<<10)
	if resp == nil || len(resp) < 7 {
		t.Fatalf("request type %d produced no response", typ)
	}
	if got := binary.LittleEndian.Uint16(resp[5:7]); got != tag {
		t.Fatalf("response tag = %d, want %d", got, tag)
	}
	return resp[4], resp[7:]
}

func p9TestOK(t *testing.T, s *p9Server, typ uint8, tag uint16, payload []byte, want uint8) []byte {
	t.Helper()
	got, body := p9TestCall(t, s, typ, tag, payload)
	if got != want {
		t.Fatalf("response type = %d, want %d (body %x)", got, want, body)
	}
	return body
}

func p9TestStr(s string) []byte { return p9PutString(nil, s) }

func TestP9ServerFileOperations(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := newP9Server(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// version
	ver := append(p9Put32(nil, 64<<10), p9TestStr("9P2000.L")...)
	body := p9TestOK(t, s, p9Tversion, p9NoTag, ver, p9Rversion)
	if got := binary.LittleEndian.Uint32(body[:4]); got != 64<<10 {
		t.Fatalf("msize = %d", got)
	}

	// attach root fid 1
	attach := p9Put32(nil, 1)
	attach = p9Put32(attach, p9NoFID)
	attach = append(attach, p9TestStr("root")...)
	attach = append(attach, p9TestStr("")...)
	attach = p9Put32(attach, 0)
	q := p9TestOK(t, s, p9Tattach, 1, attach, p9Rattach)
	if len(q) != 13 || q[0] != p9QTDir {
		t.Fatalf("root qid = %x", q)
	}

	// walk to hello.txt on fid 2
	walk := p9Put32(nil, 1)
	walk = p9Put32(walk, 2)
	walk = p9Put16(walk, 1)
	walk = append(walk, p9TestStr("hello.txt")...)
	w := p9TestOK(t, s, p9Twalk, 2, walk, p9Rwalk)
	if n := binary.LittleEndian.Uint16(w[:2]); n != 1 {
		t.Fatalf("walk count = %d", n)
	}

	// open fid 2 read-only
	body = p9TestOK(t, s, p9Tlopen, 3, p9Put32(p9Put32(nil, 2), 0), p9Rlopen)
	if len(body) != 17 {
		t.Fatalf("lopen body length = %d", len(body))
	}
	// read 5 bytes
	read := p9Put32(nil, 2)
	read = p9Put64(read, 0)
	read = p9Put32(read, 5)
	body = p9TestOK(t, s, p9Tread, 4, read, p9Rread)
	if got := string(body[4 : 4+binary.LittleEndian.Uint32(body[:4])]); got != "hello" {
		t.Fatalf("read = %q", got)
	}
	// getattr
	attr := p9TestOK(t, s, p9Tgetattr, 5, p9Put64(p9Put32(nil, 2), p9StatsBasic), p9Rgetattr)
	if len(attr) != 8+13+132 {
		t.Fatalf("getattr body length = %d, want %d", len(attr), 8+13+132)
	}
	// clunk
	p9TestOK(t, s, p9Tclunk, 6, p9Put32(nil, 2), p9Rclunk)

	// create new file in root: clone root fid 1 to fid 3, lcreate
	walk = p9Put32(nil, 1)
	walk = p9Put32(walk, 3)
	walk = p9Put16(walk, 0)
	p9TestOK(t, s, p9Twalk, 7, walk, p9Rwalk)
	create := p9Put32(nil, 3)
	create = append(create, p9TestStr("new.txt")...)
	create = p9Put32(create, 2) // O_RDWR
	create = p9Put32(create, 0o644)
	create = p9Put32(create, 0)
	body = p9TestOK(t, s, p9Tlcreate, 8, create, p9Rlcreate)
	if len(body) != 17 {
		t.Fatalf("lcreate body length = %d", len(body))
	}
	write := p9Put32(nil, 3)
	write = p9Put64(write, 0)
	write = p9Put32(write, 4)
	write = append(write, []byte("data")...)
	body = p9TestOK(t, s, p9Twrite, 9, write, p9Rwrite)
	if got := binary.LittleEndian.Uint32(body); got != 4 {
		t.Fatalf("write count = %d", got)
	}
	p9TestOK(t, s, p9Tclunk, 10, p9Put32(nil, 3), p9Rclunk)
	if got, err := os.ReadFile(filepath.Join(dir, "new.txt")); err != nil || string(got) != "data" {
		t.Fatalf("new.txt = %q, %v", got, err)
	}

	// readdir root fid 1 (walk clone to fid 4, open, readdir)
	walk = p9Put32(nil, 1)
	walk = p9Put32(walk, 4)
	walk = p9Put16(walk, 0)
	p9TestOK(t, s, p9Twalk, 11, walk, p9Rwalk)
	p9TestOK(t, s, p9Tlopen, 12, p9Put32(p9Put32(nil, 4), p9DotlDirectory), p9Rlopen)
	rd := p9Put32(nil, 4)
	rd = p9Put64(rd, 0)
	rd = p9Put32(rd, 4096)
	body = p9TestOK(t, s, p9Treaddir, 13, rd, p9Rreaddir)
	count := binary.LittleEndian.Uint32(body[:4])
	data := body[4 : 4+count]
	if len(data) == 0 {
		t.Fatal("empty readdir")
	}
	// parse entries and look for hello.txt/new.txt/sub
	names := map[string]uint8{}
	for off := 0; off < len(data); {
		if off+13+8+1+2 > len(data) {
			t.Fatalf("truncated dirent at %d", off)
		}
		qtype := data[off]
		_ = qtype
		off += 13
		off += 8
		dtype := data[off]
		off++
		n := int(binary.LittleEndian.Uint16(data[off : off+2]))
		off += 2
		name := string(data[off : off+n])
		off += n
		names[name] = dtype
	}
	if names["hello.txt"] != p9DTReg || names["sub"] != p9DTDir || names["new.txt"] != p9DTReg {
		t.Fatalf("dirent types = %+v", names)
	}
	p9TestOK(t, s, p9Tclunk, 14, p9Put32(nil, 4), p9Rclunk)

	// symlink in root, readlink it
	sym := p9Put32(nil, 1)
	sym = append(sym, p9TestStr("link")...)
	sym = append(sym, p9TestStr("hello.txt")...)
	sym = p9Put32(sym, 0)
	p9TestOK(t, s, p9Tsymlink, 15, sym, p9Rsymlink)
	walk = p9Put32(nil, 1)
	walk = p9Put32(walk, 5)
	walk = p9Put16(walk, 1)
	walk = append(walk, p9TestStr("link")...)
	p9TestOK(t, s, p9Twalk, 16, walk, p9Rwalk)
	body = p9TestOK(t, s, p9Treadlink, 17, p9Put32(nil, 5), p9Rreadlink)
	if n := binary.LittleEndian.Uint16(body[:2]); string(body[2:2+int(n)]) != "hello.txt" {
		t.Fatalf("readlink = %q", body[2:2+int(n)])
	}

	// rename new.txt -> renamed.txt via root fid 1 and new dir fid 1
	ren := p9Put32(nil, 1)
	ren = append(ren, p9TestStr("new.txt")...)
	ren = p9Put32(ren, 1)
	ren = append(ren, p9TestStr("renamed.txt")...)
	p9TestOK(t, s, p9Trenameat, 18, ren, p9Rrenameat)
	if _, err := os.Stat(filepath.Join(dir, "renamed.txt")); err != nil {
		t.Fatalf("renamed file: %v", err)
	}

	// mkdir sub2, unlink (rmdir) it
	mk := p9Put32(nil, 1)
	mk = append(mk, p9TestStr("sub2")...)
	mk = p9Put32(mk, 0o755)
	mk = p9Put32(mk, 0)
	body = p9TestOK(t, s, p9Tmkdir, 19, mk, p9Rmkdir)
	if len(body) != 13 || body[0] != p9QTDir {
		t.Fatalf("mkdir qid = %x", body)
	}
	un := p9Put32(nil, 1)
	un = append(un, p9TestStr("sub2")...)
	un = p9Put32(un, 0x200)
	p9TestOK(t, s, p9Tunlinkat, 20, un, p9Runlinkat)

	// statfs
	body = p9TestOK(t, s, p9Tstatfs, 21, p9Put32(nil, 1), p9Rstatfs)
	if len(body) != 4+4+8*6+4 {
		t.Fatalf("statfs body length = %d", len(body))
	}
}

func TestP9ServerReadOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newP9Server(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ver := append(p9Put32(nil, 64<<10), p9TestStr("9P2000.L")...)
	p9TestOK(t, s, p9Tversion, p9NoTag, ver, p9Rversion)
	attach := p9Put32(nil, 1)
	attach = p9Put32(attach, p9NoFID)
	attach = append(attach, p9TestStr("")...)
	attach = append(attach, p9TestStr("")...)
	attach = p9Put32(attach, 0)
	p9TestOK(t, s, p9Tattach, 1, attach, p9Rattach)
	create := p9Put32(nil, 1)
	create = append(create, p9TestStr("b")...)
	create = p9Put32(create, 2)
	create = p9Put32(create, 0o644)
	create = p9Put32(create, 0)
	typ, body := p9TestCall(t, s, p9Tlcreate, 2, create)
	if typ != p9Rlerror || binary.LittleEndian.Uint32(body) != uint32(30) { // EROFS
		t.Fatalf("readonly create = type %d body %x", typ, body)
	}
	// bad name must not escape the share
	walk := p9Put32(nil, 1)
	walk = p9Put32(walk, 2)
	walk = p9Put16(walk, 1)
	walk = append(walk, p9TestStr("../a")...)
	typ, body = p9TestCall(t, s, p9Twalk, 3, walk)
	if typ != p9Rlerror {
		t.Fatalf("escaping walk type = %d body %x", typ, body)
	}
}

func TestP9ServerConfinesSymlinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "abs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", filepath.Join(dir, "rel")); err != nil {
		t.Fatal(err)
	}
	s, err := newP9Server(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ver := append(p9Put32(nil, 64<<10), p9TestStr("9P2000.L")...)
	p9TestOK(t, s, p9Tversion, p9NoTag, ver, p9Rversion)
	attach := p9Put32(nil, 1)
	attach = p9Put32(attach, p9NoFID)
	attach = append(attach, p9TestStr("")...)
	attach = append(attach, p9TestStr("")...)
	attach = p9Put32(attach, 0)
	p9TestOK(t, s, p9Tattach, 1, attach, p9Rattach)
	for i, name := range []string{"abs", "rel"} {
		fid := uint32(10 + i*10)
		walk := p9Put32(nil, 1)
		walk = p9Put32(walk, fid)
		walk = p9Put16(walk, 1)
		walk = append(walk, p9TestStr(name)...)
		p9TestOK(t, s, p9Twalk, 2, walk, p9Rwalk)
		// Opening the symlink follows it; RESOLVE_IN_ROOT must keep the
		// lookup inside the share, so the host's /etc/hostname is unreachable.
		typ, body := p9TestCall(t, s, p9Tlopen, 3, p9Put32(p9Put32(nil, fid), 0))
		if typ != p9Rlerror {
			t.Fatalf("symlink %s opened: type %d body %x", name, typ, body)
		}
	}
}
