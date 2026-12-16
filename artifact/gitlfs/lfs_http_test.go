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
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"rodent.software/paca/artifact"
)

type fakeLFS struct {
	t           *testing.T
	objects     map[string][]byte
	mu          sync.Mutex
	requireAuth string
	ignoreRange bool
	downloadURL func(oid string) string
	redirectURL string
	server      *httptest.Server
}

func newFakeLFS(t *testing.T) *fakeLFS {
	t.Helper()
	f := &fakeLFS{t: t, objects: map[string][]byte{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeLFS) remote() string {
	return f.server.URL + "/owner/repo"
}

func (f *fakeLFS) authHeader() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("user:token"))
}

func (f *fakeLFS) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	if f.requireAuth == "" {
		return true
	}
	if r.Header.Get("Authorization") != f.requireAuth {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (f *fakeLFS) serveHTTP(w http.ResponseWriter, r *http.Request) {
	const batchPath = "/owner/repo.git/info/lfs/objects/batch"
	switch {
	case r.URL.Path == batchPath:
		f.serveBatch(w, r)
	case strings.HasPrefix(r.URL.Path, "/upload/"):
		f.serveUpload(w, r)
	case strings.HasPrefix(r.URL.Path, "/verify/"):
		f.serveVerify(w, r)
	case strings.HasPrefix(r.URL.Path, "/download/"):
		f.serveDownload(w, r)
	case strings.HasPrefix(r.URL.Path, "/redirect/"):
		f.serveRedirect(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeLFS) serveBatch(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if got := r.Header.Get("Content-Type"); got != lfsMediaType {
		f.t.Errorf("batch Content-Type = %q, want %q", got, lfsMediaType)
	}
	var request batchRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(request.Objects) != 1 {
		http.Error(w, "want one object", http.StatusBadRequest)
		return
	}
	object := request.Objects[0]
	base := "http://" + r.Host
	response := batchResponse{Transfer: "basic", HashAlgo: "sha256"}
	result := batchObjectResponse{OID: object.OID, Size: object.Size}
	f.mu.Lock()
	data, exists := f.objects[object.OID]
	f.mu.Unlock()
	switch request.Operation {
	case "upload":
		if !exists {
			result.Actions = map[string]batchAction{
				"upload": {Href: base + "/upload/" + object.OID},
				"verify": {Href: base + "/verify/" + object.OID},
			}
		}
	case "download":
		if !exists {
			result.Error = &batchObjectError{Code: http.StatusNotFound, Message: "object not found"}
			result.Size = 0
		} else {
			result.Size = int64(len(data))
			href := base + "/download/" + object.OID
			if f.downloadURL != nil {
				href = f.downloadURL(object.OID)
			}
			result.Actions = map[string]batchAction{"download": {Href: href}}
		}
	default:
		http.Error(w, "bad operation", http.StatusBadRequest)
		return
	}
	response.Objects = []batchObjectResponse{result}
	w.Header().Set("Content-Type", lfsMediaType)
	_ = json.NewEncoder(w).Encode(response)
}

func (f *fakeLFS) serveUpload(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	if r.Method != http.MethodPut {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	oid := strings.TrimPrefix(r.URL.Path, "/upload/")
	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.objects[oid] = data
	f.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (f *fakeLFS) serveVerify(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	oid := strings.TrimPrefix(r.URL.Path, "/verify/")
	var object batchObject
	if err := json.NewDecoder(r.Body).Decode(&object); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if object.OID != oid {
		http.Error(w, "oid mismatch", http.StatusUnprocessableEntity)
		return
	}
	f.mu.Lock()
	data, exists := f.objects[oid]
	f.mu.Unlock()
	if !exists || int64(len(data)) != object.Size {
		http.Error(w, "missing or wrong size", http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (f *fakeLFS) serveDownload(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	oid := strings.TrimPrefix(r.URL.Path, "/download/")
	f.mu.Lock()
	data, exists := f.objects[oid]
	f.mu.Unlock()
	if !exists {
		http.NotFound(w, r)
		return
	}
	rangeHeader := r.Header.Get("Range")
	if rangeHeader == "" || f.ignoreRange {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	start, end, ok := parseByteRange(rangeHeader, int64(len(data)))
	if !ok {
		http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(data[start : end+1])
}

func (f *fakeLFS) serveRedirect(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	oid := strings.TrimPrefix(r.URL.Path, "/redirect/")
	http.Redirect(w, r, f.redirectURL+"/final/"+oid, http.StatusFound)
}

func parseByteRange(header string, size int64) (int64, int64, bool) {
	if !strings.HasPrefix(header, "bytes=") {
		return 0, 0, false
	}
	parts := strings.SplitN(strings.TrimPrefix(header, "bytes="), "-", 2)
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end := size - 1
	if len(parts) > 1 && parts[1] != "" {
		end, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil || end < start {
			return 0, 0, false
		}
		if end >= size {
			end = size - 1
		}
	}
	return start, end, true
}

func clearHTTPLFSEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PACA_LFS_TRANSPORT", "")
	t.Setenv("PACA_LFS_USERNAME", "")
	t.Setenv("PACA_LFS_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func newTestHTTPLFSClient(t *testing.T, remote string) *LFSClient {
	t.Helper()
	clearHTTPLFSEnv(t)
	client, err := NewLFSClient(LFSOptions{
		Remote:   remote,
		TempDir:  t.TempDir(),
		Username: "user",
		Token:    "token",
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestHTTPLFSClientRoundTrip(t *testing.T) {
	f := newFakeLFS(t)
	f.requireAuth = f.authHeader()
	client := newTestHTTPLFSClient(t, f.remote())
	ctx := context.Background()
	data := []byte("a small Linux rootfs layer, over HTTP\n")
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

func TestHTTPLFSClientMissingAndRangePastEnd(t *testing.T) {
	f := newFakeLFS(t)
	client := newTestHTTPLFSClient(t, f.remote())
	ctx := context.Background()
	missing := artifact.FromBytes([]byte("not uploaded"))
	if _, err := client.Stat(ctx, missing); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("Stat = %v, want ErrNotFound", err)
	}
	if _, err := client.Open(ctx, missing, 0, -1); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("Open = %v, want ErrNotFound", err)
	}
	data := []byte("short")
	digest := artifact.FromBytes(data)
	if _, err := client.Put(ctx, digest, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Open(ctx, digest, 99, -1); err == nil {
		t.Fatal("Open past the end succeeded")
	}
}

func TestHTTPLFSClientFallsBackWhenRangeIgnored(t *testing.T) {
	f := newFakeLFS(t)
	f.ignoreRange = true
	client := newTestHTTPLFSClient(t, f.remote())
	ctx := context.Background()
	data := []byte("0123456789")
	digest := artifact.FromBytes(data)
	if _, err := client.Put(ctx, digest, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	reader, err := client.Open(ctx, digest, 3, 4)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "3456" {
		t.Fatalf("range Open = %q, want %q", got, "3456")
	}
}

func TestHTTPLFSClientRequiresCredentials(t *testing.T) {
	f := newFakeLFS(t)
	f.requireAuth = f.authHeader()
	clearHTTPLFSEnv(t)
	client, err := NewLFSClient(LFSOptions{Remote: f.remote(), TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	digest := artifact.FromBytes([]byte("data"))
	if _, err := client.Stat(context.Background(), digest); err == nil {
		t.Fatal("Stat succeeded without credentials")
	}
}

func TestHTTPLFSClientStripsAuthOnCrossOriginRedirect(t *testing.T) {
	data := []byte("redirected content")
	digest := artifact.FromBytes(data)
	var finalAuthorization string
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		finalAuthorization = r.Header.Get("Authorization")
		_, _ = w.Write(data)
	}))
	defer final.Close()

	f := newFakeLFS(t)
	f.requireAuth = f.authHeader()
	f.objects[digest.Hex()] = data
	f.downloadURL = func(oid string) string {
		return f.server.URL + "/redirect/" + oid
	}
	f.redirectURL = final.URL

	client := newTestHTTPLFSClient(t, f.remote())
	reader, err := client.Open(context.Background(), digest, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("Open = %q, want %q", got, data)
	}
	if finalAuthorization != "" {
		t.Fatalf("cross-origin redirect carried Authorization %q", finalAuthorization)
	}
}

func TestHTTPLFSTransportSelectionAndPrefix(t *testing.T) {
	clearHTTPLFSEnv(t)
	client, err := NewLFSClient(LFSOptions{Remote: "https://github.com/acme/paca.git"})
	if err != nil {
		t.Fatal(err)
	}
	if client.httpTransport == nil || client.httpTransport.repoURL.String() != "https://github.com/acme/paca.git" {
		t.Fatalf("https remote did not select HTTP transport: %+v", client.httpTransport)
	}
	client, err = NewLFSClient(LFSOptions{Remote: "git@github.com:acme/paca.git", Transport: "http"})
	if err != nil {
		t.Fatal(err)
	}
	if client.httpTransport == nil || client.httpTransport.repoURL.String() != "https://github.com/acme/paca.git" {
		t.Fatalf("forced HTTP transport = %+v", client.httpTransport)
	}
	if _, err := NewLFSClient(LFSOptions{Remote: "ssh://git@github.com/acme/paca.git", Transport: "bogus"}); err == nil {
		t.Fatal("unknown transport accepted")
	}
	for remote, want := range map[string]string{
		"https://github.com/acme/paca.git":   "github.com/acme/paca",
		"https://github.com/acme/paca":       "github.com/acme/paca",
		"https://gitlab.com/group/sub/proj":  "gitlab.com/group/sub/proj",
		"https://git.example.com:8443/r.git": "git.example.com/r",
	} {
		got, err := RemotePrefix(remote)
		if err != nil {
			t.Errorf("RemotePrefix(%q): %v", remote, err)
			continue
		}
		if got != want {
			t.Errorf("RemotePrefix(%q) = %q, want %q", remote, got, want)
		}
	}
}

func TestHTTPLFSCredentialEnv(t *testing.T) {
	clearHTTPLFSEnv(t)
	t.Setenv("PACA_LFS_TOKEN", "env-token")
	client, err := NewLFSClient(LFSOptions{Remote: "https://github.com/acme/paca.git"})
	if err != nil {
		t.Fatal(err)
	}
	cred := client.httpTransport.credentialFor(context.Background())
	if cred.username != "x-access-token" || cred.password != "env-token" {
		t.Fatalf("credential = %+v, want x-access-token/env-token", cred)
	}
	clearHTTPLFSEnv(t)
	t.Setenv("GITLAB_TOKEN", "gitlab-token")
	client, err = NewLFSClient(LFSOptions{Remote: "https://gitlab.com/acme/paca.git"})
	if err != nil {
		t.Fatal(err)
	}
	cred = client.httpTransport.credentialFor(context.Background())
	if cred.username != "oauth2" || cred.password != "gitlab-token" {
		t.Fatalf("credential = %+v, want oauth2/gitlab-token", cred)
	}
}
