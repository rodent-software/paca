package oci

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegistryResolveIndex(t *testing.T) {
	child := []byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","layers":[]}`)
	childDigest := FromBytes(child)
	index, _ := json.Marshal(Index{Manifests: []Descriptor{{
		MediaType: MediaTypeOCIManifest,
		Digest:    childDigest.String(),
		Size:      int64(len(child)),
		Platform:  &Platform{OS: "darwin", Architecture: "arm64"},
	}}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/repo/manifests/latest":
			w.Header().Set("Content-Type", MediaTypeOCIIndex)
			_, _ = w.Write(index)
		case "/v2/repo/manifests/" + childDigest.String():
			w.Header().Set("Content-Type", MediaTypeOCIManifest)
			_, _ = w.Write(child)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ref, err := ParseReference(strings.TrimPrefix(server.URL, "http://") + "/repo:latest")
	if err != nil {
		t.Fatal(err)
	}
	client := NewRegistryClient(ref, nil)
	client.Platform = Platform{OS: "darwin", Architecture: "arm64"}
	resolved, err := client.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Digest != childDigest || resolved.Platform == nil || resolved.Platform.OS != "darwin" {
		t.Fatalf("resolved = %+v", resolved)
	}
	if resolved.IndexDigest == nil {
		t.Fatal("index digest was not recorded")
	}
}

func TestRegistryBearerAuth(t *testing.T) {
	child := []byte(`{"schemaVersion":2}`)
	childDigest := FromBytes(child)
	var server *httptest.Server
	var tokenCalls int
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokenCalls++
			_, _ = w.Write([]byte(`{"token":"secret-token"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="test"`, server.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v2/repo/manifests/latest" {
			w.Header().Set("Content-Type", MediaTypeOCIManifest)
			_, _ = w.Write(child)
			return
		}
		if r.URL.Path == "/v2/repo/blobs/"+childDigest.String() {
			_, _ = w.Write([]byte("blob"))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	ref, err := ParseReference(strings.TrimPrefix(server.URL, "http://") + "/repo:latest")
	if err != nil {
		t.Fatal(err)
	}
	client := NewRegistryClient(ref, nil)
	resolved, err := client.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Digest != childDigest || tokenCalls != 1 {
		t.Fatalf("resolved = %+v, token calls = %d", resolved, tokenCalls)
	}
}

func TestRegistryFetchBlob(t *testing.T) {
	payload := []byte("hello blob")
	digest := FromBytes(payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/repo/blobs/"+digest.String() {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer server.Close()
	ref, err := ParseReference(strings.TrimPrefix(server.URL, "http://") + "/repo:latest")
	if err != nil {
		t.Fatal(err)
	}
	client := NewRegistryClient(ref, nil)
	got, err := client.FetchBlob(context.Background(), digest, int64(len(payload)))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("FetchBlob = %q, %v", got, err)
	}
	if _, err := client.FetchBlob(context.Background(), FromBytes([]byte("other")), 0); err == nil {
		t.Fatal("missing blob was accepted")
	}
}

func TestRegistryUploadBlob(t *testing.T) {
	payload := []byte("upload me")
	digest := FromBytes(payload)
	var uploaded []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/v2/repo/blobs/"+digest.String():
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/v2/repo/blobs/uploads/":
			w.Header().Set("Location", "/upload/1")
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPut && r.URL.Path == "/upload/1":
			if r.URL.Query().Get("digest") != digest.String() {
				http.Error(w, "wrong digest", http.StatusBadRequest)
				return
			}
			uploaded, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ref, err := ParseReference(strings.TrimPrefix(server.URL, "http://") + "/repo:latest")
	if err != nil {
		t.Fatal(err)
	}
	client := NewRegistryClient(ref, nil)
	sent, err := client.UploadBlob(context.Background(), digest, payload)
	if err != nil || !sent {
		t.Fatalf("UploadBlob = %v, %v", sent, err)
	}
	if string(uploaded) != string(payload) {
		t.Fatalf("uploaded = %q", uploaded)
	}
}

func TestRegistryPutManifest(t *testing.T) {
	manifest := []byte(`{"schemaVersion":2}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/v2/repo/manifests/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Docker-Content-Digest", FromBytes(manifest).String())
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	ref, err := ParseReference(strings.TrimPrefix(server.URL, "http://") + "/repo:latest")
	if err != nil {
		t.Fatal(err)
	}
	client := NewRegistryClient(ref, nil)
	got, err := client.PutManifest(context.Background(), manifest, "latest", MediaTypeOCIManifest)
	if err != nil || got != FromBytes(manifest) {
		t.Fatalf("PutManifest = %s, %v", got, err)
	}
}
