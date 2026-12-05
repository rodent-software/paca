package oci

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
)

// RegistryClient is a small OCI distribution client. It supports anonymous or
// explicit credentials, bearer-token and basic auth, manifest resolution,
// blob download and upload, and manifest push.
type RegistryClient struct {
	Reference   Reference
	Credentials *Credentials
	HTTP        *http.Client
	Platform    Platform
	Env         map[string]string

	token string
	basic string
}

func NewRegistryClient(reference Reference, credentials *Credentials) *RegistryClient {
	return &RegistryClient{
		Reference:   reference,
		Credentials: credentials,
		HTTP:        http.DefaultClient,
		Platform:    Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH},
		Env:         environment(),
	}
}

func (r *RegistryClient) scheme() string { return schemeFor(r.Reference.APIHost(), r.Env) }

func (r *RegistryClient) baseURL(path string) string {
	return fmt.Sprintf("%s://%s/v2/%s/%s", r.scheme(), r.Reference.APIHost(),
		r.Reference.Repository, path)
}

// Resolve resolves a tag or digest to a concrete manifest. An index selects the
// client's target platform.
func (r *RegistryClient) Resolve(ctx context.Context) (ResolvedImage, error) {
	bytes, contentType, err := r.fetchManifest(ctx, r.Reference.ReferenceOrTag())
	if err != nil {
		return ResolvedImage{}, err
	}
	digest := FromBytes(bytes)
	if pinned := r.Reference.Digest; pinned != nil && *pinned != digest {
		return ResolvedImage{}, MismatchError{Expected: *pinned, Actual: digest}
	}
	if IsIndex(contentType, bytes) {
		var index Index
		if err := json.Unmarshal(bytes, &index); err != nil {
			return ResolvedImage{}, fmt.Errorf("invalid manifest index: %w", err)
		}
		descriptor, err := SelectPlatform(index, r.Platform, r.Reference.String())
		if err != nil {
			return ResolvedImage{}, err
		}
		expected, err := ParseDigest(descriptor.Digest)
		if err != nil {
			return ResolvedImage{}, fmt.Errorf("selected descriptor has bad digest: %w", err)
		}
		childBytes, childType, err := r.fetchManifest(ctx, descriptor.Digest)
		if err != nil {
			return ResolvedImage{}, err
		}
		childDigest := FromBytes(childBytes)
		if childDigest != expected {
			return ResolvedImage{}, MismatchError{Expected: expected, Actual: childDigest}
		}
		var manifest Manifest
		if err := json.Unmarshal(childBytes, &manifest); err != nil {
			return ResolvedImage{}, fmt.Errorf("invalid image manifest: %w", err)
		}
		platform := descriptor.Platform
		return ResolvedImage{
			Reference: r.Reference, Platform: platform, MediaType: childType,
			Digest: childDigest, Manifest: manifest, ManifestBytes: childBytes,
			IndexDigest: &digest,
		}, nil
	}
	var manifest Manifest
	if err := json.Unmarshal(bytes, &manifest); err != nil {
		return ResolvedImage{}, fmt.Errorf("invalid image manifest: %w", err)
	}
	return ResolvedImage{
		Reference: r.Reference, MediaType: contentType, Digest: digest,
		Manifest: manifest, ManifestBytes: bytes,
	}, nil
}

func (r *RegistryClient) fetchManifest(ctx context.Context, name string) ([]byte, string, error) {
	headers := map[string]string{
		"Accept": strings.Join([]string{
			MediaTypeOCIIndex, MediaTypeOCIManifest, MediaTypeDockerList, MediaTypeDockerV2,
		}, ", "),
	}
	body, status, responseHeaders, err := r.authorized(ctx, http.MethodGet,
		r.baseURL("manifests/"+name), headers, nil, "pull")
	if err != nil {
		return nil, "", err
	}
	if status != http.StatusOK {
		return nil, "", registryHTTPError(status, body)
	}
	contentType := strings.TrimSpace(strings.Split(responseHeaders.Get("Content-Type"), ";")[0])
	return body, contentType, nil
}

// FetchBlob downloads and verifies one blob. The whole blob is held in memory;
// large disk assembly should use FetchBlobTo once the assembler needs streaming.
func (r *RegistryClient) FetchBlob(ctx context.Context, digest Digest, expectedSize int64) ([]byte, error) {
	body, status, _, err := r.authorized(ctx, http.MethodGet,
		r.baseURL("blobs/"+digest.String()), nil, nil, "pull")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, registryHTTPError(status, body)
	}
	actual := FromBytes(body)
	if actual != digest {
		return nil, MismatchError{Expected: digest, Actual: actual}
	}
	if expectedSize > 0 && int64(len(body)) != expectedSize {
		return nil, fmt.Errorf("blob %s is %d bytes, manifest says %d", digest, len(body), expectedSize)
	}
	return body, nil
}

func (r *RegistryClient) applyAuthorization(headers http.Header) {
	if r.token != "" {
		headers.Set("Authorization", "Bearer "+r.token)
	} else if r.basic != "" {
		headers.Set("Authorization", r.basic)
	}
}

func (r *RegistryClient) authorized(
	ctx context.Context, method, target string, headers map[string]string, body []byte, actions string,
) ([]byte, int, http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, 0, nil, err
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	r.applyAuthorization(request.Header)
	response, err := r.HTTP.Do(request)
	if err != nil {
		return nil, 0, nil, err
	}
	if response.StatusCode != http.StatusUnauthorized {
		data, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		return data, response.StatusCode, response.Header, readErr
	}
	challenge := ParseAuthChallenge(response.Header.Get("WWW-Authenticate"))
	response.Body.Close()
	if challenge == nil {
		return nil, response.StatusCode, response.Header,
			fmt.Errorf("registry authentication failed: no WWW-Authenticate challenge")
	}
	authorization, err := r.authorization(ctx, challenge, actions)
	if err != nil {
		return nil, response.StatusCode, response.Header, err
	}
	request, err = http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, 0, nil, err
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	request.Header.Set("Authorization", authorization)
	response, err = r.HTTP.Do(request)
	if err != nil {
		return nil, 0, nil, err
	}
	data, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	return data, response.StatusCode, response.Header, readErr
}

func (r *RegistryClient) authorization(ctx context.Context, challenge *AuthChallenge, actions string) (string, error) {
	switch strings.ToLower(challenge.Scheme) {
	case "bearer":
		token, err := r.fetchToken(ctx, challenge, actions)
		if err != nil {
			return "", err
		}
		r.token = token
		return "Bearer " + token, nil
	case "basic":
		if r.Credentials == nil {
			return "", fmt.Errorf("registry authentication failed: registry requires credentials")
		}
		r.basic = r.Credentials.BasicHeader()
		return r.basic, nil
	default:
		return "", fmt.Errorf("registry authentication failed: unsupported challenge %q", challenge.Scheme)
	}
}

func (r *RegistryClient) fetchToken(ctx context.Context, challenge *AuthChallenge, actions string) (string, error) {
	realm := challenge.Parameters["realm"]
	if realm == "" {
		return "", fmt.Errorf("registry authentication failed: challenge has no realm")
	}
	parsed, err := url.Parse(realm)
	if err != nil {
		return "", fmt.Errorf("registry authentication failed: bad realm: %w", err)
	}
	query := parsed.Query()
	if service := challenge.Parameters["service"]; service != "" {
		query.Set("service", service)
	}
	scope := challenge.Parameters["scope"]
	if scope == "" {
		scope = "repository:" + r.Reference.Repository + ":" + actions
	}
	query.Set("scope", scope)
	if r.Credentials != nil && r.Credentials.Username != "" {
		query.Set("account", r.Credentials.Username)
	}
	parsed.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	if r.Credentials != nil {
		request.Header.Set("Authorization", r.Credentials.BasicHeader())
	}
	response, err := r.HTTP.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry token endpoint HTTP %d: %s",
			response.StatusCode, truncate(string(data), 300))
	}
	var payload struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", fmt.Errorf("registry token response: %w", err)
	}
	token := payload.Token
	if token == "" {
		token = payload.AccessToken
	}
	if token == "" {
		return "", fmt.Errorf("registry token response had no token")
	}
	return token, nil
}

// BlobExists reports whether the registry already has a blob.
func (r *RegistryClient) BlobExists(ctx context.Context, digest Digest) (bool, error) {
	body, status, _, err := r.authorized(ctx, http.MethodHead,
		r.baseURL("blobs/"+digest.String()), nil, nil, "pull,push")
	if err != nil {
		return false, err
	}
	switch status {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, registryHTTPError(status, body)
	}
}

// UploadBlob uploads a blob. It tries the monolithic PUT first and falls back
// to the chunked flow on a registry that rejects it. It returns false when the
// registry already had the blob.
func (r *RegistryClient) UploadBlob(ctx context.Context, digest Digest, data []byte) (bool, error) {
	exists, err := r.BlobExists(ctx, digest)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	start, err := r.beginUpload(ctx)
	if err != nil {
		return false, err
	}
	if err := r.finishUpload(ctx, digest, start, data); err == nil {
		return true, nil
	} else if !retryableUpload(err) {
		return false, err
	}
	_ = r.discardUpload(ctx, start)
	start, err = r.beginUpload(ctx)
	if err != nil {
		return false, err
	}
	chunkSize := 8 << 20
	if raw := r.Env["PACA_UPLOAD_CHUNK_SIZE"]; raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			chunkSize = parsed
		}
	}
	if err := r.chunkedUpload(ctx, digest, start, data, chunkSize); err != nil {
		return false, err
	}
	return true, nil
}

func retryableUpload(err error) bool {
	text := err.Error()
	for _, status := range []string{"HTTP 400", "HTTP 404", "HTTP 405", "HTTP 413", "HTTP 415", "HTTP 501"} {
		if strings.Contains(text, status) {
			return true
		}
	}
	return false
}

func (r *RegistryClient) beginUpload(ctx context.Context) (string, error) {
	body, status, headers, err := r.authorized(ctx, http.MethodPost,
		r.baseURL("blobs/uploads/"), nil, nil, "pull,push")
	if err != nil {
		return "", err
	}
	if status != http.StatusAccepted {
		return "", registryHTTPError(status, body)
	}
	location := headers.Get("Location")
	if location == "" {
		return "", fmt.Errorf("upload response has no Location")
	}
	start := r.baseURL("blobs/uploads/")
	parsed, err := url.Parse(location)
	if err != nil {
		return "", err
	}
	if !parsed.IsAbs() {
		base, _ := url.Parse(start)
		parsed = base.ResolveReference(parsed)
	}
	return parsed.String(), nil
}

func (r *RegistryClient) discardUpload(ctx context.Context, target string) error {
	_, _, _, err := r.authorized(ctx, http.MethodDelete, target, nil, nil, "pull,push")
	return err
}

func (r *RegistryClient) finishUpload(ctx context.Context, digest Digest, target string, data []byte) error {
	parsed, err := url.Parse(target)
	if err != nil {
		return err
	}
	query := parsed.Query()
	query.Set("digest", digest.String())
	parsed.RawQuery = query.Encode()
	body, status, _, err := r.authorized(ctx, http.MethodPut, parsed.String(),
		map[string]string{"Content-Type": "application/octet-stream"}, data, "pull,push")
	if err != nil {
		return err
	}
	if status != http.StatusCreated {
		return registryHTTPError(status, body)
	}
	return nil
}

func (r *RegistryClient) chunkedUpload(ctx context.Context, digest Digest, target string, data []byte, chunkSize int) error {
	location := target
	for offset := 0; offset < len(data); {
		end := offset + chunkSize
		if end > len(data) {
			end = len(data)
		}
		body, status, headers, err := r.authorized(ctx, http.MethodPatch, location,
			map[string]string{
				"Content-Type":  "application/octet-stream",
				"Content-Range": fmt.Sprintf("%d-%d", offset, end-1),
			}, data[offset:end], "pull,push")
		if err != nil {
			return err
		}
		if status != http.StatusAccepted && status != http.StatusCreated {
			return registryHTTPError(status, body)
		}
		if next := headers.Get("Location"); next != "" {
			parsed, err := url.Parse(next)
			if err != nil {
				return err
			}
			if !parsed.IsAbs() {
				base, _ := url.Parse(location)
				parsed = base.ResolveReference(parsed)
			}
			location = parsed.String()
		}
		offset = end
	}
	return r.finishUpload(ctx, digest, location, nil)
}

// PutManifest writes a manifest by tag or digest and verifies an echoed digest.
func (r *RegistryClient) PutManifest(ctx context.Context, bytes []byte, name, mediaType string) (Digest, error) {
	digest := FromBytes(bytes)
	target := fmt.Sprintf("%s://%s/v2/%s/manifests/%s",
		r.scheme(), r.Reference.APIHost(), r.Reference.Repository, name)
	body, status, headers, err := r.authorized(ctx, http.MethodPut, target,
		map[string]string{"Content-Type": mediaType}, bytes, "pull,push")
	if err != nil {
		return Digest{}, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return Digest{}, registryHTTPError(status, body)
	}
	if echoed := headers.Get("Docker-Content-Digest"); echoed != "" {
		expected, err := ParseDigest(echoed)
		if err != nil {
			return Digest{}, fmt.Errorf("registry echoed invalid digest: %w", err)
		}
		if expected != digest {
			return Digest{}, MismatchError{Expected: expected, Actual: digest}
		}
	}
	return digest, nil
}

// UploadChunkSize returns the configured upload chunk size.
func UploadChunkSize(env map[string]string) int {
	if env == nil {
		env = environment()
	}
	if raw := env["PACA_UPLOAD_CHUNK_SIZE"]; raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 8 << 20
}
