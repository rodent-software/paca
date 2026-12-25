//go:build darwin || windows

package build

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/secretstore"
	"rodent.software/paca/pacafile"
)

func secretTestPlan() (pacafile.Plan, pacafile.Step) {
	command := "true"
	step := pacafile.Step{Run: &command, Secrets: []string{"token"}}
	plan := pacafile.Plan{
		Platform: pacafile.Platform{OS: "windows", Arch: "amd64"},
		File: pacafile.File{
			Build: pacafile.Build{
				Secrets: pacafile.Secrets{{ID: "token", Target: `C:\token`}},
				Steps:   []pacafile.Step{step},
			},
		},
	}
	return plan, step
}

func secretInputDigest(t *testing.T, homeDir, source string) artifact.Digest {
	t.Helper()
	plan, step := secretTestPlan()
	inputs, err := stepInputs(plan, step, map[string]string{"token": source}, homeDir)
	if err != nil {
		t.Fatalf("stepInputs(%q) = %v", source, err)
	}
	if len(inputs) != 1 {
		t.Fatalf("inputs = %v", inputs)
	}
	return inputs[0]
}

func TestSecretFingerprintCoversAllSources(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv(secretstore.StoreEnv, "file")
	store := secretstore.NewFileStore(homeDir)

	// env:
	t.Setenv("PACA_TEST_CACHE_SECRET", "one")
	envOne := secretInputDigest(t, homeDir, "env:PACA_TEST_CACHE_SECRET")
	t.Setenv("PACA_TEST_CACHE_SECRET", "two")
	envTwo := secretInputDigest(t, homeDir, "env:PACA_TEST_CACHE_SECRET")
	if envOne == envTwo {
		t.Fatal("env secret change did not change fingerprint")
	}

	// file:
	filePath := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(filePath, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	hardenTestSecretFile(t, filePath)
	fileOne := secretInputDigest(t, homeDir, "file:"+filePath)
	if err := os.WriteFile(filePath, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileTwo := secretInputDigest(t, homeDir, "file:"+filePath)
	if fileOne == fileTwo {
		t.Fatal("file secret change did not change fingerprint")
	}

	// store:
	if err := store.Set("cache-token", "one"); err != nil {
		t.Fatal(err)
	}
	storeOne := secretInputDigest(t, homeDir, "store:cache-token")
	if err := store.Set("cache-token", "two"); err != nil {
		t.Fatal(err)
	}
	storeTwo := secretInputDigest(t, homeDir, "store:cache-token")
	if storeOne == storeTwo {
		t.Fatal("store secret change did not change fingerprint")
	}

	// command:
	commandOne := secretInputDigest(t, homeDir, "command:echo one")
	commandTwo := secretInputDigest(t, homeDir, "command:echo two")
	if commandOne == commandTwo {
		t.Fatal("command secret change did not change fingerprint")
	}

	plain := artifact.FromBytes([]byte("one"))
	for _, digest := range []artifact.Digest{envOne, fileOne, storeOne, commandOne} {
		if digest == plain || strings.Contains(string(digest), "one") {
			t.Fatalf("fingerprint %q exposes plaintext-derived digest", digest)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(homeDir, "secret-cache.key"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("secret cache key mode = %04o, want 0600", info.Mode().Perm())
		}
	}
}
