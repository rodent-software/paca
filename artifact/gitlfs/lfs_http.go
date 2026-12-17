package gitlfs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"

	"rodent.software/paca/artifact"
)

const lfsMediaType = "application/vnd.git-lfs+json"

type httpLFSClient struct {
	repoURL  *url.URL
	endpoint *url.URL
	client   *http.Client

	initialCredential httpCredential
	credentialOnce    sync.Once
	credential        httpCredential
}

type httpCredential struct {
	username string
	password string
}

type batchRequest struct {
	Operation string        `json:"operation"`
	Transfers []string      `json:"transfers,omitempty"`
	HashAlgo  string        `json:"hash_algo,omitempty"`
	Objects   []batchObject `json:"objects"`
}

type batchObject struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

type batchResponse struct {
	Transfer string                `json:"transfer,omitempty"`
	HashAlgo string                `json:"hash_algo,omitempty"`
	Objects  []batchObjectResponse `json:"objects"`
}

type batchObjectResponse struct {
	OID     string                 `json:"oid"`
	Size    int64                  `json:"size"`
	Actions map[string]batchAction `json:"actions,omitempty"`
	Error   *batchObjectError      `json:"error,omitempty"`
}

type batchAction struct {
	Href   string            `json:"href"`
	Header map[string]string `json:"header,omitempty"`
}

type batchObjectError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func newHTTPLFSClient(options LFSOptions, remote string) (*LFSClient, error) {
	repoURL, embedded, err := parseHTTPRemote(remote)
	if err != nil {
		return nil, err
	}
	endpoint := *repoURL
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/") + "/info/lfs/objects/batch"
	endpoint.RawPath = ""
	endpoint.RawQuery = ""
	endpoint.Fragment = ""

	client := options.HTTPClient
	if client == nil {
		client = &http.Client{}
	} else {
		clone := *client
		client = &clone
	}
	if client.CheckRedirect == nil {
		client.CheckRedirect = stripCredentialOnCrossOriginRedirect
	}

	transport := &httpLFSClient{
		repoURL:  repoURL,
		endpoint: &endpoint,
		client:   client,
	}
	transport.initialCredential = resolveInitialCredential(repoURL, embedded, options)
	return &LFSClient{
		remote:        remote,
		httpTransport: transport,
	}, nil
}

// parseHTTPRemote returns the sanitized repository URL and any credentials
// embedded in it. The returned URL always has a .git suffix so the LFS API
// path works for remotes written either with or without it.
func parseHTTPRemote(remote string) (*url.URL, httpCredential, error) {
	raw := strings.TrimSpace(remote)
	u, err := url.Parse(raw)
	if err != nil {
		return nil, httpCredential{}, fmt.Errorf("%q is not a URL", redactCredentials(remote))
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return nil, httpCredential{}, fmt.Errorf("%q is not an HTTP remote", redactCredentials(remote))
	}
	if u.Hostname() == "" {
		return nil, httpCredential{}, fmt.Errorf("%q has no host", redactCredentials(remote))
	}
	path := strings.TrimSuffix(u.Path, "/")
	if path == "" || path == "." {
		return nil, httpCredential{}, fmt.Errorf("%q names no repository", redactCredentials(remote))
	}
	if !strings.HasSuffix(path, ".git") {
		path += ".git"
	}
	var embedded httpCredential
	if u.User != nil {
		embedded.username = u.User.Username()
		embedded.password, _ = u.User.Password()
	}
	repo := &url.URL{
		Scheme: scheme,
		Host:   u.Host,
		Path:   path,
	}
	return repo, embedded, nil
}

func resolveInitialCredential(repoURL *url.URL, embedded httpCredential, options LFSOptions) httpCredential {
	credential := embedded
	if options.Username != "" {
		credential.username = options.Username
	}
	if options.Token != "" {
		credential.password = options.Token
	}
	envUser := strings.TrimSpace(os.Getenv("PACA_LFS_USERNAME"))
	envToken := strings.TrimSpace(os.Getenv("PACA_LFS_TOKEN"))
	if envToken == "" {
		switch {
		case strings.Contains(strings.ToLower(repoURL.Hostname()), "github"):
			envToken = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
		case strings.Contains(strings.ToLower(repoURL.Hostname()), "gitlab"):
			envToken = strings.TrimSpace(os.Getenv("GITLAB_TOKEN"))
		}
	}
	if credential.password == "" {
		credential.password = envToken
	}
	if credential.username == "" {
		credential.username = envUser
	}
	if credential.password != "" && credential.username == "" {
		credential.username = defaultHTTPUsername(repoURL.Hostname())
	}
	return credential
}

func defaultHTTPUsername(host string) string {
	switch {
	case strings.Contains(strings.ToLower(host), "github"):
		return "x-access-token"
	case strings.Contains(strings.ToLower(host), "gitlab"):
		return "oauth2"
	default:
		return "git"
	}
}

func stripCredentialOnCrossOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if len(via) > 0 && !sameOrigin(req.URL, via[0].URL) {
		req.Header.Del("Authorization")
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Host, b.Host)
}

func (c *httpLFSClient) credentialFor(ctx context.Context) httpCredential {
	if c.initialCredential.password != "" {
		return c.initialCredential
	}
	c.credentialOnce.Do(func() {
		credential, ok := gitCredentialFill(ctx, c.repoURL)
		if ok {
			c.credential = credential
		}
	})
	if c.credential.password != "" {
		if c.credential.username == "" {
			c.credential.username = defaultHTTPUsername(c.repoURL.Hostname())
		}
		return c.credential
	}
	return c.initialCredential
}

func gitCredentialFill(ctx context.Context, repoURL *url.URL) (httpCredential, bool) {
	cmd := exec.CommandContext(ctx, "git", "credential", "fill")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	input := fmt.Sprintf("protocol=%s\nhost=%s\npath=%s\n\n",
		repoURL.Scheme, repoURL.Host, strings.TrimPrefix(repoURL.Path, "/"))
	cmd.Stdin = strings.NewReader(input)
	output, err := cmd.Output()
	if err != nil {
		return httpCredential{}, false
	}
	var credential httpCredential
	for _, line := range strings.Split(string(output), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "username":
			credential.username = value
		case "password":
			credential.password = value
		}
	}
	if credential.password == "" {
		return httpCredential{}, false
	}
	return credential, true
}

func (c *httpLFSClient) applyAuth(ctx context.Context, req *http.Request, target *url.URL) {
	if !sameOrigin(target, c.repoURL) {
		return
	}
	if req.Header.Get("Authorization") != "" {
		return
	}
	credential := c.credentialFor(ctx)
	if credential.password == "" {
		return
	}
	token := base64.StdEncoding.EncodeToString([]byte(credential.username + ":" + credential.password))
	req.Header.Set("Authorization", "Basic "+token)
}

func (c *httpLFSClient) batch(ctx context.Context, operation string, object batchObject) (batchObjectResponse, error) {
	payload, err := json.Marshal(batchRequest{
		Operation: operation,
		Transfers: []string{"basic"},
		HashAlgo:  "sha256",
		Objects:   []batchObject{object},
	})
	if err != nil {
		return batchObjectResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return batchObjectResponse{}, err
	}
	req.Header.Set("Content-Type", lfsMediaType)
	req.Header.Set("Accept", lfsMediaType)
	c.applyAuth(ctx, req, c.endpoint)
	resp, err := c.client.Do(req)
	if err != nil {
		return batchObjectResponse{}, fmt.Errorf("LFS batch %s: %w", operation, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := readResponseMessage(resp.Body)
		if resp.StatusCode == http.StatusNotFound && operation == "download" {
			return batchObjectResponse{}, statusError{Code: resp.StatusCode, Lines: []string{message}}
		}
		return batchObjectResponse{}, fmt.Errorf("LFS batch %s: %s%s", operation, resp.Status, messageSuffix(message))
	}
	var result batchResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return batchObjectResponse{}, fmt.Errorf("decode LFS batch %s response: %w", operation, err)
	}
	if len(result.Objects) != 1 {
		return batchObjectResponse{}, fmt.Errorf("LFS batch %s response has %d objects, want 1", operation, len(result.Objects))
	}
	obj := result.Objects[0]
	if obj.Error != nil {
		return batchObjectResponse{}, statusError{Code: obj.Error.Code, Lines: []string{obj.Error.Message}}
	}
	return obj, nil
}

func readResponseMessage(r io.Reader) string {
	data, _ := io.ReadAll(io.LimitReader(r, 4096))
	return strings.TrimSpace(string(data))
}

func messageSuffix(message string) string {
	if message == "" {
		return ""
	}
	return ": " + message
}

func (c *httpLFSClient) actionURL(href string) (*url.URL, error) {
	ref, err := url.Parse(href)
	if err != nil {
		return nil, fmt.Errorf("invalid LFS action URL %q: %w", href, err)
	}
	if ref.IsAbs() {
		return ref, nil
	}
	return c.repoURL.ResolveReference(ref), nil
}

func applyActionHeaders(req *http.Request, action batchAction) {
	for key, value := range action.Header {
		req.Header.Set(key, value)
	}
}

func (c *httpLFSClient) stat(ctx context.Context, digest artifact.Digest) (artifact.BlobInfo, error) {
	oid, err := digestOID(digest)
	if err != nil {
		return artifact.BlobInfo{}, err
	}
	obj, err := c.batch(ctx, "download", batchObject{OID: oid, Size: 0})
	if err != nil {
		if isNotFound(err) {
			return artifact.BlobInfo{}, artifact.ErrNotFound
		}
		return artifact.BlobInfo{}, err
	}
	if obj.Actions["download"].Href == "" {
		return artifact.BlobInfo{}, artifact.ErrNotFound
	}
	return artifact.BlobInfo{Digest: digest, Size: obj.Size}, nil
}

func (c *httpLFSClient) open(ctx context.Context, digest artifact.Digest, offset, length int64) (io.ReadCloser, error) {
	oid, err := digestOID(digest)
	if err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, errors.New("negative blob offset")
	}
	obj, err := c.batch(ctx, "download", batchObject{OID: oid, Size: 0})
	if err != nil {
		if isNotFound(err) {
			return nil, artifact.ErrNotFound
		}
		return nil, err
	}
	action, ok := obj.Actions["download"]
	if !ok || action.Href == "" {
		return nil, artifact.ErrNotFound
	}
	if obj.Size < 0 {
		return nil, fmt.Errorf("blob %s: LFS server reported negative size %d", digest, obj.Size)
	}
	if offset > obj.Size {
		return nil, fmt.Errorf("blob %s is %d bytes, offset %d is past the end", digest, obj.Size, offset)
	}
	remaining := obj.Size - offset
	if length < 0 || length > remaining {
		length = remaining
	}
	if length == 0 {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	target, err := c.actionURL(action.Href)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	applyActionHeaders(req, action)
	c.applyAuth(ctx, req, target)
	rangeRequested := offset > 0 || length != obj.Size
	if rangeRequested {
		if length < 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		} else {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
		}
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("LFS download %s: %w", digest, err)
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		var reader io.Reader = resp.Body
		if length >= 0 {
			reader = io.LimitReader(resp.Body, length)
		}
		return &httpReadCloser{reader: reader, closer: resp.Body}, nil
	case http.StatusOK:
		var reader io.Reader = resp.Body
		if offset > 0 {
			if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
				resp.Body.Close()
				return nil, fmt.Errorf("blob %s: skip %d bytes: %w", digest, offset, err)
			}
		}
		if length >= 0 {
			reader = io.LimitReader(resp.Body, length)
		}
		return &httpReadCloser{reader: reader, closer: resp.Body}, nil
	case http.StatusNotFound:
		resp.Body.Close()
		return nil, artifact.ErrNotFound
	default:
		message := readResponseMessage(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("LFS download %s: %s%s", digest, resp.Status, messageSuffix(message))
	}
}

func (c *httpLFSClient) put(ctx context.Context, digest artifact.Digest, size int64, r io.Reader) (bool, error) {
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
	obj, err := c.batch(ctx, "upload", batchObject{OID: oid, Size: size})
	if err != nil {
		return false, err
	}
	if obj.Size >= 0 && obj.Size != 0 && obj.Size != size {
		return false, fmt.Errorf("blob %s: local size %d, server expects %d", digest, size, obj.Size)
	}
	action, ok := obj.Actions["upload"]
	if !ok || action.Href == "" {
		info, err := c.stat(ctx, digest)
		if err != nil {
			return false, err
		}
		if info.Size >= 0 && info.Size != size {
			return false, fmt.Errorf("blob %s: local size %d, server has %d", digest, size, info.Size)
		}
		return false, nil
	}
	target, err := c.actionURL(action.Href)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.String(), &exactReader{reader: r, remaining: size})
	if err != nil {
		return false, err
	}
	req.ContentLength = size
	applyActionHeaders(req, action)
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	c.applyAuth(ctx, req, target)
	resp, err := c.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("LFS upload %s: %w", digest, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := readResponseMessage(resp.Body)
		resp.Body.Close()
		return false, fmt.Errorf("LFS upload %s: %s%s", digest, resp.Status, messageSuffix(message))
	}
	resp.Body.Close()
	if verify, ok := obj.Actions["verify"]; ok && verify.Href != "" {
		if err := c.verify(ctx, verify, oid, size); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (c *httpLFSClient) verify(ctx context.Context, action batchAction, oid string, size int64) error {
	target, err := c.actionURL(action.Href)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(batchObject{OID: oid, Size: size})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", lfsMediaType)
	req.Header.Set("Accept", lfsMediaType)
	applyActionHeaders(req, action)
	c.applyAuth(ctx, req, target)
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("LFS verify %s: %w", oid, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := readResponseMessage(resp.Body)
		return fmt.Errorf("LFS verify %s: %s%s", oid, resp.Status, messageSuffix(message))
	}
	return nil
}

type httpReadCloser struct {
	reader io.Reader
	closer io.Closer
}

func (h *httpReadCloser) Read(p []byte) (int, error) { return h.reader.Read(p) }
func (h *httpReadCloser) Close() error               { return h.closer.Close() }

type exactReader struct {
	reader    io.Reader
	remaining int64
}

func (e *exactReader) Read(p []byte) (int, error) {
	if e.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > e.remaining {
		p = p[:e.remaining]
	}
	n, err := e.reader.Read(p)
	e.remaining -= int64(n)
	if err == io.EOF && e.remaining > 0 {
		return n, io.ErrUnexpectedEOF
	}
	if n > 0 && e.remaining == 0 {
		return n, nil
	}
	return n, err
}
