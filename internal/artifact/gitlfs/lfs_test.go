package gitlfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/artifact/storetest"
)

func TestLFSClientRoundTrip(t *testing.T) {
	objects := map[string][]byte{}
	client := testLFSClient(t, objects)
	ctx := context.Background()
	data := []byte("a small Linux rootfs layer, conceptually\n")
	digest := artifact.FromBytes(data)

	created, err := client.Put(ctx, digest, int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if !created {
		t.Fatal("first Put reported existing content")
	}
	created, err = client.Put(ctx, digest, int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("second Put: %v", err)
	}
	if created {
		t.Fatal("second Put reported new content")
	}

	info, err := client.Stat(ctx, digest)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Digest != digest || info.Size != int64(len(data)) {
		t.Fatalf("Stat = %+v, want digest %s size %d", info, digest, len(data))
	}

	reader, err := client.Open(ctx, digest, 0, -1)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := io.ReadAll(reader)
	reader.Close()
	if err != nil {
		t.Fatalf("read Open: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("Open = %q, want %q", got, data)
	}

	reader, err = client.Open(ctx, digest, 2, 5)
	if err != nil {
		t.Fatalf("range Open: %v", err)
	}
	got, err = io.ReadAll(reader)
	reader.Close()
	if err != nil {
		t.Fatalf("read range Open: %v", err)
	}
	if string(got) != string(data[2:7]) {
		t.Fatalf("range Open = %q, want %q", got, data[2:7])
	}
}

func TestLFSClientMissingObject(t *testing.T) {
	client := testLFSClient(t, map[string][]byte{})
	digest := artifact.FromBytes([]byte("not uploaded"))
	ctx := context.Background()
	if _, err := client.Stat(ctx, digest); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("Stat = %v, want ErrNotFound", err)
	}
	if _, err := client.Open(ctx, digest, 0, -1); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("Open = %v, want ErrNotFound", err)
	}
}

func TestLFSClientRangePastEnd(t *testing.T) {
	objects := map[string][]byte{}
	client := testLFSClient(t, objects)
	ctx := context.Background()
	data := []byte("short")
	digest := artifact.FromBytes(data)
	if _, err := client.Put(ctx, digest, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Open(ctx, digest, 99, -1); err == nil {
		t.Fatal("Open past the end succeeded")
	}
}

func TestParseSSHRemote(t *testing.T) {
	cases := []struct {
		remote, host, port, path string
		wantErr                  bool
	}{
		{remote: "ssh://git@example.com/demo.git", host: "git@example.com", path: "/demo.git"},
		{remote: "ssh://git@example.com:2299/demo.git", host: "git@example.com", port: "2299", path: "/demo.git"},
		{remote: "git@example.com:demo.git", host: "git@example.com", path: "/demo.git"},
		{remote: "ssh://example.com", wantErr: true},
		{remote: "https://example.com/demo.git", wantErr: true},
	}
	for _, c := range cases {
		host, port, path, err := parseSSHRemote(c.remote)
		if c.wantErr {
			if err == nil {
				t.Errorf("%q parsed as %s %s %s, want an error", c.remote, host, port, path)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.remote, err)
			continue
		}
		if host != c.host || port != c.port || path != c.path {
			t.Errorf("%q -> host=%q port=%q path=%q, want %q %q %q",
				c.remote, host, port, path, c.host, c.port, c.path)
		}
	}
}

func TestSSHArgsUsesPacaPolicy(t *testing.T) {
	t.Setenv("PACA_SSH_COMMAND", "ssh -i /tmp/key")
	t.Setenv("PACA_KNOWN_HOSTS", "/tmp/known_hosts")
	t.Setenv("PACA_INSECURE_HOST_KEY", "")
	args, err := sshArgs("ssh://git@example.com:2299/acme.git", "upload")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"ssh -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/tmp/known_hosts -i /tmp/key",
		"-p 2299 git@example.com git-lfs-transfer /acme.git upload",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("sshArgs = %q, want %q", joined, want)
		}
	}
}

func testLFSClient(t *testing.T, objects map[string][]byte) *LFSClient {
	t.Helper()
	client := &LFSClient{tempDir: t.TempDir()}
	client.dial = func(_ context.Context, op string) (*lfsSession, error) {
		clientConn, serverConn := net.Pipe()
		go serveLFS(serverConn, objects, op)
		session := newLFSSession(clientConn)
		if err := session.hello(); err != nil {
			_ = clientConn.Close()
			return nil, err
		}
		return session, nil
	}
	return client
}

// serveLFS is the server side of the subset of the transfer protocol Paca's
// client uses. It is a test fixture: the production server is Vole.
func serveLFS(conn net.Conn, objects map[string][]byte, op string) {
	defer conn.Close()
	p := newPktConn(conn, conn)
	_ = p.pkt("version=1")
	_ = p.flush()
	for {
		data, kind, err := p.next()
		if err != nil {
			return
		}
		if kind != pktData {
			continue
		}
		line := strings.TrimSpace(string(data))
		switch {
		case line == "version 1":
			_, _ = readUntilFlush(p)
			_ = p.statusLines(200, nil, nil)
		case line == "quit":
			_, _ = readUntilFlush(p)
			_ = p.statusLines(200, nil, nil)
			return
		case line == "batch":
			args, _ := readUntilDelim(p)
			_ = args
			lines, _ := readUntilFlush(p)
			response := make([]string, 0, len(lines))
			for _, objectLine := range lines {
				fields := strings.Fields(objectLine)
				if len(fields) < 2 {
					continue
				}
				oid := fields[0]
				_, exists := objects[oid]
				switch {
				case op == "upload" && exists:
					response = append(response, objectLine+" noop")
				case op == "upload":
					response = append(response, objectLine+" upload")
				case exists:
					response = append(response, oid+" "+itoa(int64(len(objects[oid])))+" download")
				}
			}
			_ = p.statusLines(200, []string{"hash-algo=sha256"}, response)
		case strings.HasPrefix(line, "put-object "):
			oid := strings.TrimSpace(strings.TrimPrefix(line, "put-object "))
			_, _ = readUntilDelim(p)
			body, _ := io.ReadAll(&connDataReader{p: p})
			objects[oid] = body
			_ = p.statusLines(200, nil, nil)
		case strings.HasPrefix(line, "get-object "):
			oid := strings.TrimSpace(strings.TrimPrefix(line, "get-object "))
			_, _ = readUntilFlush(p)
			body, exists := objects[oid]
			if !exists {
				_ = p.statusLines(404, nil, []string{"object not found"})
				continue
			}
			_ = p.statusData(200, []string{"size=" + itoa(int64(len(body)))})
			_ = p.data(body)
			_ = p.flush()
		case strings.HasPrefix(line, "verify-object "):
			oid := strings.TrimSpace(strings.TrimPrefix(line, "verify-object "))
			args, _ := readUntilFlush(p)
			body, exists := objects[oid]
			if !exists {
				_ = p.statusLines(404, nil, []string{"object not found"})
				continue
			}
			verified := false
			for _, arg := range args {
				value, ok := strings.CutPrefix(arg, "size=")
				if !ok {
					continue
				}
				if value != itoa(int64(len(body))) {
					_ = p.statusLines(422, nil, []string{"size mismatch"})
					verified = true
					break
				}
			}
			if !verified {
				_ = p.statusLines(200, nil, nil)
			}
		default:
			_, _ = readUntilFlush(p)
			_ = p.statusLines(400, nil, []string{"unsupported command"})
		}
	}
}

func readUntilDelim(p *pktConn) ([]string, error) {
	var out []string
	for {
		data, kind, err := p.next()
		if err != nil {
			return nil, err
		}
		switch kind {
		case pktDelim:
			return out, nil
		case pktData:
			out = append(out, strings.TrimRight(string(data), "\n"))
		case pktFlush:
			return out, nil
		}
	}
}

func readUntilFlush(p *pktConn) ([]string, error) {
	var out []string
	for {
		data, kind, err := p.next()
		if err != nil {
			return nil, err
		}
		switch kind {
		case pktFlush:
			return out, nil
		case pktData:
			out = append(out, strings.TrimRight(string(data), "\n"))
		}
	}
}

type connDataReader struct {
	p   *pktConn
	buf []byte
}

func (r *connDataReader) Read(b []byte) (int, error) {
	for len(r.buf) == 0 {
		data, kind, err := r.p.next()
		if err != nil {
			return 0, err
		}
		if kind == pktFlush {
			return 0, io.EOF
		}
		if kind == pktData {
			r.buf = data
		}
	}
	n := copy(b, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (p *pktConn) statusLines(code int, args, lines []string) error {
	if err := p.pkt("status " + itoa(int64(code))); err != nil {
		return err
	}
	for _, arg := range args {
		if err := p.pkt(arg); err != nil {
			return err
		}
	}
	if err := p.delim(); err != nil {
		return err
	}
	for _, line := range lines {
		if err := p.pkt(line); err != nil {
			return err
		}
	}
	return p.flush()
}

func (p *pktConn) statusData(code int, args []string) error {
	if err := p.pkt("status " + itoa(int64(code))); err != nil {
		return err
	}
	for _, arg := range args {
		if err := p.pkt(arg); err != nil {
			return err
		}
	}
	return p.delim()
}

func itoa(n int64) string {
	return fmt.Sprintf("%d", n)
}

func TestGitLFSStoreConformance(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	if output, err := exec.Command("git", "init", "--bare", remote).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v: %s", err, output)
	}
	client := testLFSClient(t, map[string][]byte{})
	repository, err := NewGitRepository(GitOptions{
		Remote: remote,
		Dir:    filepath.Join(t.TempDir(), "metadata"),
		Blobs:  client,
	})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Run(t, func(t *testing.T) artifact.Store {
		return New(repository)
	})
}

func TestRemotePrefix(t *testing.T) {
	cases := []struct {
		remote, want string
	}{
		{remote: "ssh://git@forge.example.com/paca/acme.git", want: "forge.example.com/paca/acme"},
		{remote: "ssh://git@forge.example.com:2299/paca/acme", want: "forge.example.com/paca/acme"},
		{remote: "git@forge.example.com:paca/acme.git", want: "forge.example.com/paca/acme"},
	}
	for _, c := range cases {
		got, err := RemotePrefix(c.remote)
		if err != nil {
			t.Errorf("%q: %v", c.remote, err)
			continue
		}
		if got != c.want {
			t.Errorf("%q -> %q, want %q", c.remote, got, c.want)
		}
	}
}

func TestPushConflictDetection(t *testing.T) {
	for _, output := range []string{
		" ! [rejected]        paca -> paca (non-fast-forward)",
		"! [rejected] paca -> paca (fetch first)",
	} {
		if !pushConflict([]byte(output)) {
			t.Errorf("did not detect conflict in %q", output)
		}
	}
	if pushConflict([]byte("Permission denied (publickey)")) {
		t.Error("auth failure was treated as a metadata conflict")
	}
}
