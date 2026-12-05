package oci

import (
	"encoding/base64"
	"testing"
)

func TestAuthChallengeParse(t *testing.T) {
	challenge := ParseAuthChallenge(`Bearer realm="https://ghcr.io/token",service="ghcr.io",scope="repository:cirruslabs/macos-tahoe-base:pull"`)
	if challenge == nil || challenge.Scheme != "Bearer" {
		t.Fatalf("challenge = %+v", challenge)
	}
	want := map[string]string{
		"realm":   "https://ghcr.io/token",
		"service": "ghcr.io",
		"scope":   "repository:cirruslabs/macos-tahoe-base:pull",
	}
	for key, value := range want {
		if challenge.Parameters[key] != value {
			t.Errorf("%s = %q, want %q", key, challenge.Parameters[key], value)
		}
	}
	if got := ParseAuthChallenge("Basic"); got == nil || got.Scheme != "Basic" || len(got.Parameters) != 0 {
		t.Fatalf("Basic = %+v", got)
	}
	if ParseAuthChallenge("") != nil {
		t.Fatal("empty challenge was accepted")
	}
	if got := ParseAuthChallenge("Bearer   realm=\"https://auth.docker.io/token\", service=\"registry.docker.io\""); got.Parameters["service"] != "registry.docker.io" {
		t.Fatalf("spacing challenge = %+v", got)
	}
}

func TestParseDockerConfig(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("user:secret"))
	data := []byte(`{"auths":{"https://ghcr.io":{"auth":"` + encoded + `"},"https://index.docker.io/v1/":{"auth":"` + encoded + `"}}}`)
	parsed := ParseDockerConfig(data)
	if got := parsed["ghcr.io"]; got == nil || got.Username != "user" || got.Password != "secret" {
		t.Fatalf("ghcr.io = %+v", got)
	}
	if got := parsed["docker.io"]; got == nil || got.Password != "secret" {
		t.Fatalf("docker.io = %+v", got)
	}
	if got := parsed["index.docker.io"]; got == nil {
		t.Fatal("index.docker.io alias missing")
	}
}

func TestLoadCredentials(t *testing.T) {
	env := map[string]string{
		"PACA_REGISTRY_USERNAME": "env-user",
		"PACA_REGISTRY_PASSWORD": "env-pass",
	}
	creds, err := LoadCredentials("ghcr.io", "", "", env)
	if err != nil || creds == nil || creds.Username != "env-user" {
		t.Fatalf("env credentials = %+v, %v", creds, err)
	}
	if _, err := LoadCredentials("ghcr.io", "user", "", env); err == nil {
		t.Fatal("partial explicit flags were accepted")
	}
	creds, err = LoadCredentials("ghcr.io", "flag-user", "flag-pass", env)
	if err != nil || creds.Username != "flag-user" {
		t.Fatalf("flag credentials = %+v, %v", creds, err)
	}
}
