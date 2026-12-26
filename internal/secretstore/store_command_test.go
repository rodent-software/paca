//go:build linux || darwin

package secretstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeCommand(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestRunHostCommandAndTrim(t *testing.T) {
	if got := trimOneNewline([]byte("value\n")); got != "value" {
		t.Fatalf("trimOneNewline = %q", got)
	}
	if got := trimOneNewline([]byte("value\r\n")); got != "value" {
		t.Fatalf("trimOneNewline CRLF = %q", got)
	}
	if got := trimOneNewline([]byte("value")); got != "value" {
		t.Fatalf("trimOneNewline no newline = %q", got)
	}
	out, err := runHostCommand(context.Background(), []byte("stdin"), "sh", "-c", "cat; echo done")
	if err != nil || !strings.Contains(string(out), "stdin") || !strings.Contains(string(out), "done") {
		t.Fatalf("runHostCommand = %q, %v", out, err)
	}
	if _, err := runHostCommand(context.Background(), nil, "sh", "-c", "echo secret-on-stderr >&2; exit 3"); err == nil || strings.Contains(err.Error(), "secret-on-stderr") {
		t.Fatalf("failing command = %v", err)
	}
}

func TestKeychainStoreCommands(t *testing.T) {
	store := &keychainStore{homeDir: t.TempDir()}
	if _, err := store.Get("bad/name"); err == nil {
		t.Fatal("invalid name accepted by Get")
	}
	if err := store.Set("bad/name", "x"); err == nil {
		t.Fatal("invalid name accepted by Set")
	}
	if err := store.Delete("bad/name"); err == nil {
		t.Fatal("invalid name accepted by Delete")
	}

	fakeCommand(t, "security", `case "$1" in
find-generic-password) printf 'keychain-value\n';;
add-generic-password) exit 0;;
delete-generic-password) exit 0;;
*) exit 2;;
esac`)
	value, err := store.Get("token")
	if err != nil || value != "keychain-value" {
		t.Fatalf("keychain Get = %q, %v", value, err)
	}
	if err := store.Set("token", "new"); err != nil {
		t.Fatalf("keychain Set = %v", err)
	}
	if err := store.Delete("token"); err != nil {
		t.Fatalf("keychain Delete = %v", err)
	}

	fakeCommand(t, "security", `case "$1" in
find-generic-password) exit 1;;
add-generic-password) exit 1;;
delete-generic-password) exit 44;;
esac`)
	if _, err := store.Get("missing"); err == nil || !strings.Contains(err.Error(), "not in the keychain") {
		t.Fatalf("missing keychain secret = %v", err)
	}
	if err := store.Set("token", "new"); err == nil || !strings.Contains(err.Error(), "security failed") {
		t.Fatalf("failing keychain set = %v", err)
	}
	if err := store.Delete("token"); err != nil {
		t.Fatalf("keychain delete exit 44 = %v", err)
	}
	fakeCommand(t, "security", `exit 9`)
	if err := store.Delete("token"); err == nil {
		t.Fatal("keychain delete failure accepted")
	}
	if !hasCommand("security") {
		t.Fatal("fake security not found")
	}
}

func TestSecretServiceStoreThroughIndex(t *testing.T) {
	home := t.TempDir()
	fakeCommand(t, "secret-tool", `case "$1" in
lookup) printf 'svc-value\n'; exit 0;;
store) cat >/dev/null; exit 0;;
clear) exit 0;;
*) exit 2;;
esac`)
	store := newSecretServiceStore(home)
	if runtime.GOOS == "linux" {
		if store == nil {
			t.Fatal("fake secret-tool did not create a store")
		}
		if value, err := store.Get("token"); err != nil || value != "svc-value" {
			t.Fatalf("secret-service Get = %q, %v", value, err)
		}
		if err := store.Set("token", "value"); err != nil {
			t.Fatal(err)
		}
		if err := store.Set("token", "value2"); err != nil {
			t.Fatalf("idempotent Set = %v", err)
		}
		names, err := store.List()
		if err != nil || len(names) != 1 || names[0] != "token" {
			t.Fatalf("secret-service List = %v, %v", names, err)
		}
		if err := store.Delete("token"); err != nil {
			t.Fatal(err)
		}
		names, err = store.List()
		if err != nil || len(names) != 0 {
			t.Fatalf("secret-service List after delete = %v, %v", names, err)
		}
		if _, err := store.Get("bad/name"); err == nil {
			t.Fatal("secret-service accepted invalid name")
		}
	} else if store != nil {
		t.Fatalf("newSecretServiceStore returned %T on %s", store, runtime.GOOS)
	}

	// Direct methods cover the unavailable command and error branches.
	direct := &secretServiceStore{homeDir: home}
	if _, err := direct.Get("bad/name"); err == nil {
		t.Fatal("direct Get accepted invalid name")
	}
	if err := direct.Set("bad/name", "x"); err == nil {
		t.Fatal("direct Set accepted invalid name")
	}
	if err := direct.Delete("bad/name"); err == nil {
		t.Fatal("direct Delete accepted invalid name")
	}
	fakeCommand(t, "secret-tool", `exit 1`)
	if _, err := direct.Get("token"); err == nil || !strings.Contains(err.Error(), "not in the secret service") {
		t.Fatalf("failing secret-service Get = %v", err)
	}
	if err := direct.Set("token", "x"); err == nil {
		t.Fatal("failing secret-service Set accepted")
	}
	if err := direct.Delete("token"); err == nil {
		t.Fatal("failing secret-service Delete accepted")
	}
	// Delete treats a missing executable as success.
	t.Setenv("PATH", t.TempDir())
	if err := direct.Delete("token"); err != nil {
		t.Fatalf("missing secret-tool delete = %v", err)
	}
}

func TestPlatformStoreSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv(StoreEnv, "file")
	t.Setenv("PATH", t.TempDir())
	// No platform helper commands: auto falls back to the file store, and the
	// named platform stores report that they are unavailable.
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.(*FileStore); !ok {
		t.Fatalf("Open auto fallback = %T", store)
	}
	for _, kind := range []string{"keychain", "secret-service", "credential-manager"} {
		if _, err := namedPlatformStore(home, kind); err == nil {
			t.Errorf("namedPlatformStore(%q) succeeded without its command", kind)
		}
	}
	if _, err := namedPlatformStore(home, "bogus"); err == nil {
		t.Fatal("unknown named platform store accepted")
	}
	if trimOneNewline(nil) != "" {
		t.Fatal("trimOneNewline nil")
	}
}

type failingBackend struct{}

func (failingBackend) Get(string) (string, error) { return "", errors.New("get failed") }
func (failingBackend) Set(string, string) error   { return errors.New("set failed") }
func (failingBackend) Delete(string) error        { return errors.New("delete failed") }

func TestIndexedStoreErrorsAndIndexFormat(t *testing.T) {
	home := t.TempDir()
	store := newIndexedStore(home, failingBackend{})
	if _, err := store.Get("x"); err == nil {
		t.Fatal("Get error swallowed")
	}
	if err := store.Set("x", "v"); err == nil {
		t.Fatal("Set error swallowed")
	}
	if err := store.Delete("x"); err == nil {
		t.Fatal("Delete error swallowed")
	}
	index := filepath.Join(home, "secrets", ".index")
	if err := os.MkdirAll(filepath.Dir(index), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index, []byte("b\n\n a \nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	names, err := store.List()
	if err != nil || len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("deduped List = %v, %v", names, err)
	}
	if err := os.WriteFile(index, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A backend that succeeds exercises the indexed Set/Delete write path.
	backend := &coverageMemoryBackend{values: map[string]string{}}
	store = newIndexedStore(home, backend)
	if err := store.Set("new", "v"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("new", "v2"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("new"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.List(); err != nil || len(got) != 1 || got[0] != "x" {
		t.Fatalf("index after delete = %v, %v", got, err)
	}
	if err := os.RemoveAll(filepath.Join(home, "secrets")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "secrets"), []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(); err == nil {
		t.Fatal("List accepted a non-directory index path")
	}
}

type coverageMemoryBackend struct{ values map[string]string }

func (m *coverageMemoryBackend) Get(name string) (string, error) { return m.values[name], nil }
func (m *coverageMemoryBackend) Set(name, value string) error {
	m.values[name] = value
	return nil
}
func (m *coverageMemoryBackend) Delete(name string) error {
	delete(m.values, name)
	return nil
}
