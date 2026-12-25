package secretstore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type memoryBackend struct {
	values map[string]string
	err    error
}

func (m *memoryBackend) Get(name string) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	value, ok := m.values[name]
	if !ok {
		return "", errors.New("missing")
	}
	return value, nil
}
func (m *memoryBackend) Set(name, value string) error {
	if m.err != nil {
		return m.err
	}
	m.values[name] = value
	return nil
}
func (m *memoryBackend) Delete(name string) error {
	if m.err != nil {
		return m.err
	}
	delete(m.values, name)
	return nil
}

func TestIndexedStoreMaintainsSortedNameIndex(t *testing.T) {
	home := t.TempDir()
	backend := &memoryBackend{values: map[string]string{}}
	store := newIndexedStore(home, backend)
	if names, err := store.List(); err != nil || len(names) != 0 {
		t.Fatalf("empty List = %v, %v", names, err)
	}
	if err := store.Set("zeta", "1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("alpha", "2"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("alpha", "3"); err != nil {
		t.Fatal(err)
	}
	names, err := store.List()
	if err != nil || len(names) != 2 || names[0] != "alpha" || names[1] != "zeta" {
		t.Fatalf("List = %v, %v", names, err)
	}
	if value, err := store.Get("alpha"); err != nil || value != "3" {
		t.Fatalf("Get = %q, %v", value, err)
	}
	raw, err := os.ReadFile(filepath.Join(home, "secrets", ".index"))
	if err != nil || string(raw) != "alpha\nzeta\n" {
		t.Fatalf("index file = %q, %v", raw, err)
	}
	if err := store.Delete("alpha"); err != nil {
		t.Fatal(err)
	}
	names, err = store.List()
	if err != nil || len(names) != 1 || names[0] != "zeta" {
		t.Fatalf("List after delete = %v, %v", names, err)
	}
	if err := store.Delete("missing"); err != nil {
		t.Fatal(err)
	}
	if names, err := store.List(); err != nil || len(names) != 1 {
		t.Fatalf("List after missing delete = %v, %v", names, err)
	}
}

func TestIndexedStoreErrorsAndIndexCleanup(t *testing.T) {
	home := t.TempDir()
	backendErr := errors.New("backend failure")
	store := newIndexedStore(home, &memoryBackend{values: map[string]string{}, err: backendErr})
	if err := store.Set("x", "y"); !errors.Is(err, backendErr) {
		t.Fatalf("Set error = %v", err)
	}
	if err := store.Delete("x"); !errors.Is(err, backendErr) {
		t.Fatalf("Delete error = %v", err)
	}
	if _, err := store.Get("x"); !errors.Is(err, backendErr) {
		t.Fatalf("Get error = %v", err)
	}
	// The index reader ignores blank and duplicate lines and the writer removes a
	// stale index when the last name is deleted.
	dir := filepath.Join(home, "secrets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".index"), []byte("\n zeta \n\nalpha\nzeta\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok := newIndexedStore(home, &memoryBackend{values: map[string]string{}})
	names, err := ok.List()
	if err != nil || len(names) != 2 || names[0] != "alpha" || names[1] != "zeta" {
		t.Fatalf("deduplicated index = %v, %v", names, err)
	}
	if err := ok.Set("alpha", "v"); err != nil {
		t.Fatal(err)
	}
	if err := ok.Delete("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := ok.Delete("zeta"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".index"))
	if err != nil || strings.TrimSpace(string(raw)) != "" {
		t.Fatalf("empty index = %q, %v", raw, err)
	}
}
