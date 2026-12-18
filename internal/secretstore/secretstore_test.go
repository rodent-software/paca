package secretstore

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileStoreRoundTripAndPermissions(t *testing.T) {
	home := t.TempDir()
	store := NewFileStore(home)
	if err := store.Set("token", "super-secret"); err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Stat(filepath.Join(home, "secrets"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("store dir mode = %o, want 0700", dirInfo.Mode().Perm())
	}
	fileInfo, err := os.Stat(filepath.Join(home, "secrets", "token"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %o, want 0600", fileInfo.Mode().Perm())
	}
	value, err := store.Get("token")
	if err != nil || value != "super-secret" {
		t.Fatalf("Get = %q, %v", value, err)
	}
	names, err := store.List()
	if err != nil || len(names) != 1 || names[0] != "token" {
		t.Fatalf("List = %v, %v", names, err)
	}
	if err := store.Delete("token"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("token"); err == nil {
		t.Fatal("deleted secret was still readable")
	}
	if err := store.Delete("missing"); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestSecretNameValidation(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../x", "a/b", "-bad", ".bad", "has space"} {
		if err := ValidateName(bad); err == nil {
			t.Errorf("ValidateName(%q) accepted", bad)
		}
	}
	for _, good := range []string{"token", "my-token.v2", "A1_b"} {
		if err := ValidateName(good); err != nil {
			t.Errorf("ValidateName(%q) = %v", good, err)
		}
	}
}

func TestResolveSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv(StoreEnv, "file")
	if err := NewFileStore(home).Set("stored", "from-store"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_TEST_SECRET", "from-env")
	filePath := filepath.Join(home, "secret.txt")
	if err := os.WriteFile(filePath, []byte("from-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for spec, want := range map[string]string{
		"store:stored":         "from-store",
		"env:PACA_TEST_SECRET": "from-env",
		"file:" + filePath:     "from-file",
		filePath:               "from-file",
	} {
		got, err := Resolve(ctx, home, spec)
		if err != nil || string(got) != want {
			t.Fatalf("Resolve(%q) = %q, %v; want %q", spec, got, err, want)
		}
	}
	if runtime.GOOS != "windows" {
		got, err := Resolve(ctx, home, "command:printf command-value")
		if err != nil || string(got) != "command-value" {
			t.Fatalf("command provider = %q, %v", got, err)
		}
	}
	if _, err := Resolve(ctx, home, "store:missing"); err == nil {
		t.Fatal("missing store secret resolved")
	}
	if _, err := Resolve(ctx, home, "command:exit 3"); err == nil && runtime.GOOS != "windows" {
		t.Fatal("failed command resolved")
	}
	errValue, _ := Resolve(ctx, home, "env:PACA_TEST_MISSING_SECRET")
	if len(errValue) != 0 {
		t.Fatalf("unexpected value on error: %q", errValue)
	}
}

func TestParseMountSpec(t *testing.T) {
	id, source, target, err := ParseMountSpec("token=store:my-token,target=/run/secrets/token")
	if err != nil || id != "token" || source != "store:my-token" || target != "/run/secrets/token" {
		t.Fatalf("ParseMountSpec = %q %q %q %v", id, source, target, err)
	}
	id, source, target, err = ParseMountSpec("token=env:TOKEN")
	if err != nil || id != "token" || source != "env:TOKEN" || target != "" {
		t.Fatalf("ParseMountSpec default = %q %q %q %v", id, source, target, err)
	}
	if _, _, _, err := ParseMountSpec("missing-equals"); err == nil {
		t.Fatal("bad mount spec accepted")
	}
}

func TestOpenSelectsFileStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv(StoreEnv, "file")
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("x", "y"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "secrets", "x")); err != nil {
		t.Fatalf("file store not used: %v", err)
	}
	t.Setenv(StoreEnv, "bogus")
	if _, err := Open(home); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("bogus store error = %v", err)
	}
}
