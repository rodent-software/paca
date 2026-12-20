// Package secretstore manages host-side secret values and resolves secret
// sources for read-only guest mounts.
//
// Values never cross into a guest through this package. Runtime code resolves
// values on the host, writes them to a per-run staging directory with
// permission 0600 and mounts that directory read-only into the guest.
package secretstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	// StoreEnv selects a secret store backend: auto, file, keychain,
	// secret-service or credential-manager.
	StoreEnv = "PACA_SECRET_STORE"
)

// Store is a host-side secret backend. List returns secret names, never values.
type Store interface {
	Get(name string) (string, error)
	Set(name, value string) error
	Delete(name string) error
	List() ([]string, error)
}

type backendStore interface {
	Get(name string) (string, error)
	Set(name, value string) error
	Delete(name string) error
}

// FileStore stores each secret in its own 0600 file in a 0700 directory.
type FileStore struct {
	Dir string
}

// NewFileStore returns a file store rooted in <homeDir>/secrets.
func NewFileStore(homeDir string) *FileStore {
	return &FileStore{Dir: filepath.Join(homeDir, "secrets")}
}

// ValidateName checks a secret name used as a store key or mount id.
func ValidateName(name string) error {
	if name == "" || len(name) > 128 {
		return errors.New("secret name must be 1-128 characters")
	}
	for i, r := range name {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !valid || (i == 0 && (r == '.' || r == '-')) {
			return fmt.Errorf("invalid secret name %q: use letters, digits, '.', '_' or '-'", name)
		}
	}
	if name == "." || name == ".." {
		return fmt.Errorf("invalid secret name %q", name)
	}
	return nil
}

func (s *FileStore) ensureDir() error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(s.Dir, 0o700)
}

func (s *FileStore) path(name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, name), nil
}

// Get returns the stored value, trimming no bytes.
func (s *FileStore) Get(name string) (string, error) {
	path, err := s.path(name)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("secret %q is not in the host store", name)
	}
	if err != nil {
		return "", fmt.Errorf("read secret %q: %w", name, err)
	}
	return string(data), nil
}

// Set writes a secret atomically into a 0600 file.
func (s *FileStore) Set(name, value string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	if err := s.ensureDir(); err != nil {
		return err
	}
	file, err := os.CreateTemp(s.Dir, ".set-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(temporary)
	}
	if err := file.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := file.WriteString(value); err != nil {
		cleanup()
		return err
	}
	if err := file.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return os.Chmod(path, 0o600)
}

// Delete removes a secret. A missing secret is not an error.
func (s *FileStore) Delete(name string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// List returns sorted secret names.
func (s *FileStore) List() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names, nil
}

// indexedStore records names set through the CLI for a backend whose native
// API cannot cheaply enumerate values. The index contains names only.
type indexedStore struct {
	backend backendStore
	homeDir string
}

func newIndexedStore(homeDir string, backend backendStore) Store {
	return &indexedStore{backend: backend, homeDir: homeDir}
}

func (s *indexedStore) indexPath() string { return filepath.Join(s.homeDir, "secrets", ".index") }

func (s *indexedStore) readIndex() ([]string, error) {
	data, err := os.ReadFile(s.indexPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var names []string
	for _, line := range strings.Split(string(data), "\n") {
		name := strings.TrimSpace(line)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (s *indexedStore) writeIndex(names []string) error {
	dir := filepath.Dir(s.indexPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	sort.Strings(names)
	data := ""
	if len(names) > 0 {
		data = strings.Join(names, "\n") + "\n"
	}
	file, err := os.CreateTemp(dir, ".index-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return err
	}
	if _, err := file.WriteString(data); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return os.Rename(temp, s.indexPath())
}

func (s *indexedStore) Get(name string) (string, error) { return s.backend.Get(name) }

func (s *indexedStore) Set(name, value string) error {
	if err := s.backend.Set(name, value); err != nil {
		return err
	}
	names, err := s.readIndex()
	if err != nil {
		return err
	}
	for _, existing := range names {
		if existing == name {
			return nil
		}
	}
	return s.writeIndex(append(names, name))
}

func (s *indexedStore) Delete(name string) error {
	if err := s.backend.Delete(name); err != nil {
		return err
	}
	names, err := s.readIndex()
	if err != nil {
		return err
	}
	kept := names[:0]
	for _, existing := range names {
		if existing != name {
			kept = append(kept, existing)
		}
	}
	return s.writeIndex(kept)
}

func (s *indexedStore) List() ([]string, error) { return s.readIndex() }

// Open selects the host secret store. An explicit PACA_SECRET_STORE value
// chooses a backend; otherwise the platform store is used when available and
// the permission-protected file store is the fallback.
func Open(homeDir string) (Store, error) {
	kind := strings.ToLower(strings.TrimSpace(os.Getenv(StoreEnv)))
	if kind == "" || kind == "auto" {
		if store := platformStore(homeDir); store != nil {
			return store, nil
		}
		return NewFileStore(homeDir), nil
	}
	switch kind {
	case "file":
		return NewFileStore(homeDir), nil
	case "keychain", "secret-service", "credential-manager":
		return namedPlatformStore(homeDir, kind)
	default:
		return nil, fmt.Errorf("unknown %s value %q; use auto, file, keychain, secret-service or credential-manager", StoreEnv, kind)
	}
}

type commandRunner func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)

func runHostCommand(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		// Do not include command stderr: a helper may echo secret material.
		return nil, fmt.Errorf("%s failed: %w", name, err)
	}
	return stdout.Bytes(), nil
}

// ValidateSource checks that a secret source specification is usable without
// executing command sources. Builders use it for preflight so missing files,
// unset environment variables and absent store entries fail before boot.
func ValidateSource(ctx context.Context, homeDir, spec string) error {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return errors.New("secret source is empty")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	switch {
	case strings.HasPrefix(spec, "store:"):
		name := strings.TrimPrefix(spec, "store:")
		if err := ValidateName(name); err != nil {
			return err
		}
		store, err := Open(homeDir)
		if err != nil {
			return err
		}
		if _, err := store.Get(name); err != nil {
			return err
		}
		return nil
	case strings.HasPrefix(spec, "env:"):
		name := strings.TrimPrefix(spec, "env:")
		if name == "" {
			return errors.New("secret environment variable name is empty")
		}
		if _, ok := os.LookupEnv(name); !ok {
			return fmt.Errorf("secret environment variable %s is unset", name)
		}
		return nil
	case strings.HasPrefix(spec, "file:"):
		_, err := ReadFile(strings.TrimPrefix(spec, "file:"))
		return err
	case strings.HasPrefix(spec, "command:"):
		if strings.TrimSpace(strings.TrimPrefix(spec, "command:")) == "" {
			return errors.New("secret command is empty")
		}
		return nil
	default:
		_, err := ReadFile(spec)
		return err
	}
}

// Resolve reads one secret source on the host. Sources:
//
//	store:NAME   host secret store
//	env:VAR      host environment variable
//	file:PATH    host file
//	command:CMD  host shell command's stdout (one trailing newline stripped)
//	PATH         legacy build-secret shorthand for file:PATH
func Resolve(ctx context.Context, homeDir, spec string) ([]byte, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, errors.New("secret source is empty")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	switch {
	case strings.HasPrefix(spec, "store:"):
		name := strings.TrimPrefix(spec, "store:")
		if err := ValidateName(name); err != nil {
			return nil, err
		}
		store, err := Open(homeDir)
		if err != nil {
			return nil, err
		}
		value, err := store.Get(name)
		if err != nil {
			return nil, err
		}
		return []byte(value), nil
	case strings.HasPrefix(spec, "env:"):
		name := strings.TrimPrefix(spec, "env:")
		if name == "" {
			return nil, errors.New("secret environment variable name is empty")
		}
		value, ok := os.LookupEnv(name)
		if !ok {
			return nil, fmt.Errorf("secret environment variable %s is unset", name)
		}
		return []byte(value), nil
	case strings.HasPrefix(spec, "file:"):
		path := strings.TrimPrefix(spec, "file:")
		return ReadFile(path)
	case strings.HasPrefix(spec, "command:"):
		command := strings.TrimPrefix(spec, "command:")
		if strings.TrimSpace(command) == "" {
			return nil, errors.New("secret command is empty")
		}
		cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(cmdCtx, "cmd", "/c", command)
		} else {
			cmd = exec.CommandContext(cmdCtx, "/bin/sh", "-c", command)
		}
		cmd.Env = append(os.Environ(), "PACA_HOME="+homeDir)
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = nil
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("secret command failed: %w", err)
		}
		return bytes.TrimRight(stdout.Bytes(), "\r\n"), nil
	default:
		return ReadFile(spec)
	}
}

// ReadFile reads a secret file from the host without logging its contents.
// The file must be a regular file, must not be a symlink or reparse point,
// and must be protected for the current user only.
func ReadFile(path string) ([]byte, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("secret file path is empty")
	}
	data, err := readSecretFile(path)
	if err != nil {
		return nil, fmt.Errorf("read secret file: %w", err)
	}
	return data, nil
}

// ParseMountSpec parses a --secret value: "id=source" with an optional
// ",target=<absolute-guest-path>" suffix.
func ParseMountSpec(value string) (id, source, target string, err error) {
	id, rest, ok := strings.Cut(value, "=")
	if !ok || strings.TrimSpace(id) == "" || strings.TrimSpace(rest) == "" {
		return "", "", "", errors.New("--secret needs id=source[,target=<guest-path>]")
	}
	id = strings.TrimSpace(id)
	if err := ValidateName(id); err != nil {
		return "", "", "", err
	}
	const targetMarker = "target="
	markerIndex, markerEnd := -1, -1
	for index := 0; index < len(rest); index++ {
		if rest[index] != ',' {
			continue
		}
		start := index + 1
		for start < len(rest) && (rest[start] == ' ' || rest[start] == '\t') {
			start++
		}
		if strings.HasPrefix(rest[start:], targetMarker) {
			markerIndex = index
			markerEnd = start + len(targetMarker)
		}
	}
	if markerIndex >= 0 {
		target = strings.TrimSpace(rest[markerEnd:])
		rest = rest[:markerIndex]
	}
	source = strings.TrimSpace(rest)
	if source == "" {
		return "", "", "", errors.New("--secret needs a source")
	}
	return id, source, target, nil
}
