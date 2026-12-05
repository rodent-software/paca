package oci

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Credentials are a registry username and password.
type Credentials struct {
	Username string
	Password string
}

func (c Credentials) BasicHeader() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.Password))
}

// LoadCredentials resolves explicit flags, PACA_REGISTRY_* environment
// variables, then the Docker config and its credential helpers.
func LoadCredentials(registry, username, password string, env map[string]string) (*Credentials, error) {
	if username != "" || password != "" {
		if username == "" || password == "" {
			return nil, errors.New("--username and --password must be passed together")
		}
		return &Credentials{Username: username, Password: password}, nil
	}
	if user, pass, ok := envPair(env, "PACA_REGISTRY_USERNAME", "PACA_REGISTRY_PASSWORD"); ok {
		return &Credentials{Username: user, Password: pass}, nil
	}
	path := dockerConfigPath(env)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, nil
	}
	if helper := helperName(registry, object); helper != "" {
		if creds := runHelper(helper, helperServer(registry), env); creds != nil {
			return creds, nil
		}
	}
	parsed := ParseDockerConfig(data)
	return parsed[registry], nil
}

func envPair(env map[string]string, userKey, passKey string) (string, string, bool) {
	if env == nil {
		env = environment()
	}
	user, userOK := env[userKey]
	pass, passOK := env[passKey]
	if userOK && passOK {
		return user, pass, true
	}
	return "", "", false
}

func environment() map[string]string {
	env := make(map[string]string)
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok {
			env[key] = value
		}
	}
	return env
}

func dockerConfigPath(env map[string]string) string {
	if env == nil {
		env = environment()
	}
	if dir := env["DOCKER_CONFIG"]; dir != "" {
		return filepath.Join(dir, "config.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".docker", "config.json")
}

func helperServer(registry string) string {
	if registry == "docker.io" {
		return "https://index.docker.io/v1/"
	}
	return registry
}

func helperName(registry string, config map[string]any) string {
	if helpers, ok := config["credHelpers"].(map[string]any); ok {
		if value, ok := helpers[registry].(string); ok && value != "" {
			return value
		}
	}
	if value, ok := config["credsStore"].(string); ok {
		return value
	}
	return ""
}

func runHelper(helper, server string, env map[string]string) *Credentials {
	if env == nil {
		env = environment()
	}
	name := helper
	if !strings.HasPrefix(name, "docker-credential-") {
		name = "docker-credential-" + name
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return nil
	}
	cmd := exec.Command(path, "get")
	cmd.Env = flattenEnv(env)
	cmd.Stdin = strings.NewReader(server + "\n")
	output, err := cmd.Output()
	if err != nil {
		return nil
	}
	var object map[string]string
	if err := json.Unmarshal(output, &object); err != nil {
		return nil
	}
	if object["Username"] == "" {
		return nil
	}
	return &Credentials{Username: object["Username"], Password: object["Secret"]}
}

func flattenEnv(env map[string]string) []string {
	result := make([]string, 0, len(env))
	for key, value := range env {
		result = append(result, key+"="+value)
	}
	return result
}

// ParseDockerConfig reads auths entries, including the standard Docker Hub
// aliases. Credential helpers are not executed here.
func ParseDockerConfig(data []byte) map[string]*Credentials {
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return map[string]*Credentials{}
	}
	auths, ok := object["auths"].(map[string]any)
	if !ok {
		return map[string]*Credentials{}
	}
	result := make(map[string]*Credentials)
	for key, raw := range auths {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		encoded, _ := entry["auth"].(string)
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			continue
		}
		text := string(decoded)
		user, pass, ok := strings.Cut(text, ":")
		if !ok {
			continue
		}
		creds := &Credentials{Username: user, Password: pass}
		for _, alias := range credentialAliases(key) {
			result[alias] = creds
		}
	}
	return result
}

func credentialAliases(key string) []string {
	host := key
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimSuffix(host, "/v1/")
	host = strings.TrimSuffix(host, "/")
	if host == "index.docker.io" || host == "registry-1.docker.io" {
		return []string{"docker.io", "index.docker.io", "registry-1.docker.io"}
	}
	return []string{host}
}

// AuthChallenge is the subset of RFC 7235 registries use.
type AuthChallenge struct {
	Scheme     string
	Parameters map[string]string
}

func ParseAuthChallenge(header string) *AuthChallenge {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return nil
	}
	scheme, rest, ok := strings.Cut(trimmed, " ")
	if !ok {
		return &AuthChallenge{Scheme: trimmed, Parameters: map[string]string{}}
	}
	challenge := &AuthChallenge{Scheme: scheme, Parameters: map[string]string{}}
	var key, value strings.Builder
	inQuotes, hasValue := false, false
	commit := func() {
		if key.Len() > 0 {
			challenge.Parameters[strings.ToLower(key.String())] = value.String()
		}
		key.Reset()
		value.Reset()
		hasValue = false
	}
	for _, r := range rest {
		if inQuotes {
			if r == '"' {
				inQuotes = false
			} else {
				value.WriteRune(r)
			}
			continue
		}
		switch r {
		case '"':
			inQuotes = true
		case '=':
			hasValue = true
		case ',':
			commit()
		case ' ':
			continue
		default:
			if hasValue {
				value.WriteRune(r)
			} else {
				key.WriteRune(r)
			}
		}
	}
	commit()
	return challenge
}

// InsecureHosts returns registries explicitly allowed to use HTTP.
func InsecureHosts(env map[string]string) map[string]bool {
	if env == nil {
		env = environment()
	}
	result := make(map[string]bool)
	for _, host := range strings.FieldsFunc(env["PACA_INSECURE_REGISTRY"], func(r rune) bool {
		return r == ',' || r == ' '
	}) {
		result[host] = true
	}
	return result
}

func schemeFor(host string, env map[string]string) string {
	hostOnly := host
	if strings.HasPrefix(hostOnly, "localhost") || strings.HasPrefix(hostOnly, "127.") ||
		strings.HasPrefix(hostOnly, "[::1]") {
		return "http"
	}
	if InsecureHosts(env)[host] {
		return "http"
	}
	return "https"
}

func registryHTTPError(status int, body []byte) error {
	return fmt.Errorf("registry returned HTTP %d: %s", status, truncate(string(body), 500))
}

func truncate(text string, max int) string {
	if len(text) <= max {
		return text
	}
	return text[:max]
}
