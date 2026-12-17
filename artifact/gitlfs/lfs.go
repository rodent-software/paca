package gitlfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"rodent.software/paca/artifact"
)

// LFSOptions configure a Git LFS blob transport.
type LFSOptions struct {
	// Remote is the same Git remote used for the metadata branch. SSH remotes
	// use the pure-SSH git-lfs-transfer protocol; HTTP(S) remotes use the Git
	// LFS HTTP Batch API.
	Remote string
	// TempDir holds downloaded objects while a range reader is open. Empty
	// uses the operating system's temporary directory.
	TempDir string
	// Transport forces "ssh" or "http". Empty selects the transport from the
	// remote URL scheme. With "http", an SSH remote URL is mapped to its HTTPS
	// repository URL before opening the Batch API.
	Transport string
	// Username and Token override HTTP Basic credentials for the Batch API.
	// When empty, Paca uses PACA_LFS_USERNAME/PACA_LFS_TOKEN, a host token
	// such as GITHUB_TOKEN or GITLAB_TOKEN, URL credentials, or git's
	// credential helper.
	Username string
	Token    string
	// HTTPClient overrides the HTTP client used for Batch API requests.
	HTTPClient *http.Client
}

// LFSClient implements artifact.BlobStore over the Git LFS pure-SSH transfer
// protocol.
//
// Git LFS does not support range requests over this protocol, so Open downloads
// the whole object to a temporary file and serves the requested section from
// there. The temporary file is removed when the reader is closed.
type LFSClient struct {
	remote        string
	tempDir       string
	dial          func(ctx context.Context, op string) (*lfsSession, error)
	httpTransport *httpLFSClient
}

var _ artifact.BlobStore = (*LFSClient)(nil)

// NewLFSClient validates the remote and returns a lazy LFS transport. The
// network session starts on the first Stat, Open or Put.
func NewLFSClient(options LFSOptions) (*LFSClient, error) {
	if strings.TrimSpace(options.Remote) == "" {
		return nil, errors.New("LFS client needs a remote")
	}
	transport := strings.ToLower(strings.TrimSpace(options.Transport))
	if transport == "" {
		if isHTTPRemote(options.Remote) {
			transport = "http"
		} else {
			transport = "ssh"
		}
	}
	switch transport {
	case "http":
		remote := options.Remote
		if !isHTTPRemote(remote) {
			converted, err := httpRemoteFromSSH(remote)
			if err != nil {
				return nil, err
			}
			remote = converted
		}
		return newHTTPLFSClient(options, remote)
	case "ssh":
		if _, _, _, err := parseSSHRemote(options.Remote); err != nil {
			return nil, err
		}
		client := &LFSClient{
			remote:  options.Remote,
			tempDir: options.TempDir,
		}
		client.dial = func(ctx context.Context, op string) (*lfsSession, error) {
			return dialSSH(ctx, options.Remote, op)
		}
		return client, nil
	default:
		return nil, fmt.Errorf("unknown LFS transport %q: want http or ssh", options.Transport)
	}
}

func isHTTPRemote(remote string) bool {
	lower := strings.ToLower(strings.TrimSpace(remote))
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
}

func httpRemoteFromSSH(remote string) (string, error) {
	host, _, path, err := parseSSHRemote(remote)
	if err != nil {
		return "", err
	}
	if index := strings.LastIndex(host, "@"); index >= 0 {
		host = host[index+1:]
	}
	if host == "" || path == "" {
		return "", fmt.Errorf("%q does not name a repository", redactCredentials(remote))
	}
	return "https://" + host + path, nil
}

// Stat asks the server for a blob's size without downloading it.
func (c *LFSClient) Stat(ctx context.Context, digest artifact.Digest) (info artifact.BlobInfo, err error) {
	if c.httpTransport != nil {
		return c.httpTransport.stat(ctx, digest)
	}
	oid, err := digestOID(digest)
	if err != nil {
		return artifact.BlobInfo{}, err
	}
	session, err := c.dial(ctx, "download")
	if err != nil {
		return artifact.BlobInfo{}, err
	}
	defer closeSession(session, &err)

	size, err := session.stat(oid)
	if err != nil {
		if isNotFound(err) {
			return artifact.BlobInfo{}, artifact.ErrNotFound
		}
		return artifact.BlobInfo{}, err
	}
	return artifact.BlobInfo{Digest: digest, Size: size}, nil
}

// Open downloads a blob and returns the requested byte range. A negative length
// means "to the end".
func (c *LFSClient) Open(ctx context.Context, digest artifact.Digest, offset, length int64) (reader io.ReadCloser, err error) {
	if c.httpTransport != nil {
		return c.httpTransport.open(ctx, digest, offset, length)
	}
	oid, err := digestOID(digest)
	if err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, errors.New("negative blob offset")
	}
	session, err := c.dial(ctx, "download")
	if err != nil {
		return nil, err
	}
	defer closeSession(session, &err)

	size, data, err := session.get(oid)
	if err != nil {
		if isNotFound(err) {
			return nil, artifact.ErrNotFound
		}
		return nil, err
	}
	file, err := os.CreateTemp(c.tempDir, "paca-lfs-*")
	if err != nil {
		return nil, err
	}
	name := file.Name()
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(name)
	}
	copied, copyErr := io.Copy(file, data)
	if copyErr != nil {
		cleanup()
		return nil, copyErr
	}
	if copied != size {
		cleanup()
		return nil, fmt.Errorf("blob %s: downloaded %d bytes, server announced %d", digest, copied, size)
	}
	if offset > size {
		cleanup()
		return nil, fmt.Errorf("blob %s is %d bytes, offset %d is past the end", digest, size, offset)
	}
	remaining := size - offset
	if length < 0 || length > remaining {
		length = remaining
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		cleanup()
		return nil, err
	}
	return &tempReadCloser{
		file:   file,
		name:   name,
		reader: io.LimitReader(file, length),
	}, nil
}

// Put uploads a blob. Existing content is reported as not created.
func (c *LFSClient) Put(ctx context.Context, digest artifact.Digest, size int64, r io.Reader) (created bool, err error) {
	if c.httpTransport != nil {
		return c.httpTransport.put(ctx, digest, size, r)
	}
	oid, err := digestOID(digest)
	if err != nil {
		return false, err
	}
	if size < 0 {
		return false, errors.New("negative blob size")
	}
	if r == nil {
		return false, errors.New("nil blob reader")
	}
	session, err := c.dial(ctx, "upload")
	if err != nil {
		return false, err
	}
	defer closeSession(session, &err)

	action, serverSize, err := session.batch(oid, size)
	if err != nil {
		return false, err
	}
	if action == "noop" {
		// The batch answer only echoes the requested size. Verify the object
		// actually has the size the caller claims before reporting success.
		if err := session.verify(oid, size); err != nil {
			return false, err
		}
		return false, nil
	}
	if action != "upload" {
		return false, fmt.Errorf("server asked for %q on an upload session", action)
	}
	if serverSize >= 0 && serverSize != size {
		return false, fmt.Errorf("blob %s: local size %d, server expects %d", digest, size, serverSize)
	}
	if err := session.put(oid, size, r); err != nil {
		return false, err
	}
	if err := session.verify(oid, size); err != nil {
		return false, err
	}
	return true, nil
}

func digestOID(digest artifact.Digest) (string, error) {
	parsed, err := artifact.ParseDigest(string(digest))
	if err != nil {
		return "", err
	}
	return parsed.Hex(), nil
}

func closeSession(session *lfsSession, err *error) {
	if session == nil {
		return
	}
	if err != nil && *err != nil {
		_ = session.abort()
		return
	}
	_ = session.close()
}

type tempReadCloser struct {
	file   *os.File
	name   string
	reader io.Reader
}

func (t *tempReadCloser) Read(p []byte) (int, error) { return t.reader.Read(p) }
func (t *tempReadCloser) Close() error {
	err := t.file.Close()
	removeErr := os.Remove(t.name)
	if err != nil {
		return err
	}
	return removeErr
}

var urlPasswordPattern = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)([^/@\s:]+):([^/@\s]+)@`)

// redactCredentials masks passwords embedded in URLs before text is included in
// an error message.
func redactCredentials(text string) string {
	return urlPasswordPattern.ReplaceAllString(text, "${1}${2}:xxxxx@")
}

// RemotePrefix returns the Paca reference prefix for a Git remote. For
// example, ssh://git@forge.example.com/paca/acme.git maps to
// "forge.example.com/paca/acme".
func RemotePrefix(remote string) (string, error) {
	var host, path string
	if isHTTPRemote(remote) {
		parsed, err := url.Parse(strings.TrimSpace(remote))
		if err != nil {
			return "", fmt.Errorf("%q is not a URL", redactCredentials(remote))
		}
		if parsed.Hostname() == "" {
			return "", fmt.Errorf("%q has no host", redactCredentials(remote))
		}
		host = parsed.Hostname()
		path = parsed.Path
	} else {
		var err error
		host, _, path, err = parseSSHRemote(remote)
		if err != nil {
			return "", err
		}
		if index := strings.LastIndex(host, "@"); index >= 0 {
			host = host[index+1:]
		}
	}
	path = strings.TrimSuffix(strings.TrimPrefix(path, "/"), ".git")
	if host == "" || path == "" {
		return "", fmt.Errorf("%q does not name a repository", redactCredentials(remote))
	}
	return host + "/" + path, nil
}

// --- SSH transport --------------------------------------------------------

// parseSSHRemote turns a git remote URL into the pieces ssh needs. It accepts
// ssh:// URLs and git's scp-like shorthand.
func parseSSHRemote(remote string) (host, port, path string, err error) {
	if !strings.Contains(remote, "://") {
		index := strings.Index(remote, ":")
		if index < 0 {
			return "", "", "", fmt.Errorf("%q is not an SSH remote", redactCredentials(remote))
		}
		user, target := remote[:index], remote[index+1:]
		if user == "" || target == "" {
			return "", "", "", fmt.Errorf("%q is not an SSH remote", redactCredentials(remote))
		}
		return user, "", "/" + strings.TrimPrefix(target, "/"), nil
	}
	u, err := url.Parse(remote)
	if err != nil {
		return "", "", "", fmt.Errorf("%q is not a URL", redactCredentials(remote))
	}
	if u.Scheme != "ssh" {
		return "", "", "", fmt.Errorf("%q is not an SSH remote: Git LFS transfer uses SSH", redactCredentials(remote))
	}
	if u.Hostname() == "" {
		return "", "", "", fmt.Errorf("%q has no host", redactCredentials(remote))
	}
	user := u.User.Username()
	if user == "" {
		user = "git"
	}
	path = u.Path
	if path == "" {
		return "", "", "", fmt.Errorf("%q names no repository", redactCredentials(remote))
	}
	return user + "@" + u.Hostname(), u.Port(), path, nil
}

func dialSSH(ctx context.Context, remote, op string) (*lfsSession, error) {
	argv, err := sshArgs(remote, op)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh: %w", err)
	}
	conn := &sshConn{cmd: cmd, stdin: stdin, stdout: stdout, stderr: &stderr}
	session := newLFSSession(conn)
	if err := session.hello(); err != nil {
		_ = conn.Abort()
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return nil, fmt.Errorf("%w: %s", err, message)
		}
		return nil, err
	}
	return session, nil
}

func sshArgs(remote, op string) ([]string, error) {
	host, port, path, err := parseSSHRemote(remote)
	if err != nil {
		return nil, err
	}
	base := []string{"ssh"}
	for _, name := range []string{"PACA_SSH_COMMAND", "GIT_SSH_COMMAND"} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			base = strings.Fields(value)
			break
		}
	}
	if len(base) == 0 {
		return nil, errors.New("empty SSH command")
	}
	argv := []string{base[0]}
	if insecureHostKey() {
		argv = append(argv, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null")
	} else {
		argv = append(argv, "-o", "StrictHostKeyChecking=yes")
		if knownHosts := strings.TrimSpace(os.Getenv("PACA_KNOWN_HOSTS")); knownHosts != "" {
			argv = append(argv, "-o", "UserKnownHostsFile="+knownHosts)
		}
	}
	argv = append(argv, base[1:]...)
	argv = append(argv, "-T", "-o", "BatchMode=yes")
	if port != "" {
		argv = append(argv, "-p", port)
	}
	argv = append(argv, host, "git-lfs-transfer", path, op)
	return argv, nil
}

func insecureHostKey() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PACA_INSECURE_HOST_KEY"))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

type sshConn struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *bytes.Buffer
}

func (c *sshConn) Read(p []byte) (int, error)  { return c.stdout.Read(p) }
func (c *sshConn) Write(p []byte) (int, error) { return c.stdin.Write(p) }

func (c *sshConn) Close() error {
	_ = c.stdin.Close()
	err := c.cmd.Wait()
	_ = c.stdout.Close()
	if err != nil {
		if message := strings.TrimSpace(c.stderr.String()); message != "" {
			return fmt.Errorf("ssh: %w: %s", err, message)
		}
	}
	return err
}

func (c *sshConn) Abort() error {
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.stdin.Close()
	_ = c.stdout.Close()
	_ = c.cmd.Wait()
	return nil
}

// --- session --------------------------------------------------------------

type lfsSession struct {
	p      *pktConn
	conn   io.ReadWriteCloser
	closed bool
}

func newLFSSession(conn io.ReadWriteCloser) *lfsSession {
	return &lfsSession{p: newPktConn(conn, conn), conn: conn}
}

func (s *lfsSession) hello() error {
	var capabilities []string
	for {
		data, kind, err := s.p.next()
		if err != nil {
			return fmt.Errorf("read LFS capabilities: %w", err)
		}
		if kind == pktFlush {
			break
		}
		if kind == pktData {
			capabilities = append(capabilities, strings.TrimRight(string(data), "\n"))
		}
	}
	version := false
	for _, capability := range capabilities {
		if capability == "version=1" {
			version = true
			break
		}
	}
	if !version {
		return fmt.Errorf("server does not speak LFS transfer v1 (advertised %v)", capabilities)
	}
	if err := s.p.pkt("version 1"); err != nil {
		return err
	}
	if err := s.p.flush(); err != nil {
		return err
	}
	_, err := s.p.expect()
	return err
}

// batch asks whether one object needs transfer and returns its action and the
// size the server reports.
func (s *lfsSession) batch(oid string, size int64) (string, int64, error) {
	for _, arg := range []string{"batch", "transfer=ssh", "hash-algo=sha256"} {
		if err := s.p.pkt(arg); err != nil {
			return "", 0, err
		}
	}
	if err := s.p.delim(); err != nil {
		return "", 0, err
	}
	if err := s.p.pkt(fmt.Sprintf("%s %d", oid, size)); err != nil {
		return "", 0, err
	}
	if err := s.p.flush(); err != nil {
		return "", 0, err
	}
	lines, err := s.p.expect()
	if err != nil {
		return "", 0, err
	}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == oid {
			serverSize, err := parseInt(fields[1])
			if err != nil {
				return "", 0, fmt.Errorf("bad size in batch response %q", line)
			}
			return fields[2], serverSize, nil
		}
	}
	return "", 0, nil
}

func (s *lfsSession) stat(oid string) (int64, error) {
	action, size, err := s.batch(oid, 0)
	if err != nil {
		return 0, err
	}
	if action == "" {
		return 0, artifact.ErrNotFound
	}
	if action != "download" {
		return 0, fmt.Errorf("server asked for %q on a download session", action)
	}
	return size, nil
}

func (s *lfsSession) put(oid string, size int64, r io.Reader) error {
	if err := s.p.pkt("put-object " + oid); err != nil {
		return err
	}
	if err := s.p.pkt(fmt.Sprintf("size=%d", size)); err != nil {
		return err
	}
	if err := s.p.delim(); err != nil {
		return err
	}
	written, err := io.CopyN(pktDataWriter{p: s.p}, r, size)
	if err != nil {
		return fmt.Errorf("read blob: %w", err)
	}
	if written != size {
		return fmt.Errorf("read %d bytes, wanted %d", written, size)
	}
	if err := s.p.flush(); err != nil {
		return err
	}
	_, err = s.p.expect()
	return err
}

func (s *lfsSession) verify(oid string, size int64) error {
	if err := s.p.pkt("verify-object " + oid); err != nil {
		return err
	}
	if err := s.p.pkt(fmt.Sprintf("size=%d", size)); err != nil {
		return err
	}
	if err := s.p.flush(); err != nil {
		return err
	}
	_, err := s.p.expect()
	return err
}

func (s *lfsSession) get(oid string) (int64, io.Reader, error) {
	if err := s.p.pkt("get-object " + oid); err != nil {
		return 0, nil, err
	}
	if err := s.p.flush(); err != nil {
		return 0, nil, err
	}
	code, args, data, err := s.p.readStatusData()
	if err != nil {
		return 0, nil, err
	}
	if code/100 != 2 {
		return 0, nil, statusError{Code: code, Lines: args}
	}
	var size int64 = -1
	for _, arg := range args {
		if value, ok := strings.CutPrefix(arg, "size="); ok {
			size, err = parseInt(value)
			if err != nil {
				return 0, nil, fmt.Errorf("bad size in get response %q", arg)
			}
		}
	}
	if size < 0 {
		return 0, nil, errors.New("server get response has no size")
	}
	return size, data, nil
}

func (s *lfsSession) close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	if err := s.p.pkt("quit"); err != nil {
		return s.conn.Close()
	}
	_ = s.p.flush()
	_, _, _ = s.p.readStatus()
	return s.conn.Close()
}

func (s *lfsSession) abort() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	if aborter, ok := s.conn.(interface{ Abort() error }); ok {
		return aborter.Abort()
	}
	return s.conn.Close()
}

func parseInt(value string) (int64, error) {
	return strconv.ParseInt(value, 10, 64)
}

func isNotFound(err error) bool {
	var status statusError
	return errors.As(err, &status) && status.Code == 404
}
