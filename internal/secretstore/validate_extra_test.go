package secretstore

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateSourceAndReadFileGuards(t *testing.T) {
	home := t.TempDir()
	t.Setenv(StoreEnv, "file")
	t.Setenv("PACA_VALIDATE_SECRET", "value")
	file := filepath.Join(home, "secret")
	writeTestSecretFile(t, file, []byte("value"))
	if err := ValidateSource(home, ""); err == nil {
		t.Fatal("empty source accepted")
	}
	if err := ValidateSource(home, "env:PACA_VALIDATE_SECRET"); err != nil {
		t.Fatalf("env source = %v", err)
	}
	if err := ValidateSource(home, "env:PACA_VALIDATE_MISSING"); err == nil {
		t.Fatal("missing env source accepted")
	}
	if err := ValidateSource(home, "env:"); err == nil {
		t.Fatal("empty env name accepted")
	}
	if err := ValidateSource(home, "file:"+file); err != nil {
		t.Fatalf("file source = %v", err)
	}
	if err := ValidateSource(home, "file:"+filepath.Join(home, "missing")); err == nil {
		t.Fatal("missing file source accepted")
	}
	if err := ValidateSource(home, "command:printf hi"); err != nil {
		t.Fatalf("command source = %v", err)
	}
	if err := ValidateSource(home, "command:"); err == nil {
		t.Fatal("empty command source accepted")
	}
	if err := ValidateSource(home, "store:missing"); err == nil {
		t.Fatal("missing store source accepted")
	}
	if err := ValidateSource(home, "store:bad/name"); err == nil {
		t.Fatal("invalid store name accepted")
	}
	if err := ValidateSource(home, file); err != nil {
		t.Fatalf("legacy file source = %v", err)
	}
	if _, err := ReadFile(""); err == nil {
		t.Fatal("empty ReadFile accepted")
	}
	link := filepath.Join(home, "link")
	if err := os.Symlink(file, link); err == nil {
		if _, err := ReadFile(link); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("ReadFile symlink = %v", err)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(file, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFile(file); err == nil {
			t.Fatal("ReadFile accepted a world-readable secret")
		}
		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := Resolve(t.Context(), home, "file:"+file); err != nil || string(data) != "value" {
		t.Fatalf("Resolve permissions = %q, %v", data, err)
	}
}
