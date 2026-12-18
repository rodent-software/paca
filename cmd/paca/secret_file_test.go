package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretFileParsing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets")
	content := "# declaration file\n\n" +
		"token=command:secret-command, target=/run/secrets/token\n" +
		"other=env:OTHER\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	runtimeSpecs, err := appendRuntimeSecretFile(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(runtimeSpecs) != 2 || runtimeSpecs[0].ID != "token" ||
		runtimeSpecs[0].Source != "command:secret-command" ||
		runtimeSpecs[0].Target != "/run/secrets/token" ||
		runtimeSpecs[1].ID != "other" || runtimeSpecs[1].Source != "env:OTHER" {
		t.Fatalf("runtime secrets = %+v", runtimeSpecs)
	}
	buildSecrets := map[string]string{}
	if err := appendBuildSecretFile(path, buildSecrets); err != nil {
		t.Fatal(err)
	}
	if buildSecrets["token"] != "command:secret-command" || buildSecrets["other"] != "env:OTHER" {
		t.Fatalf("build secrets = %+v", buildSecrets)
	}
	if err := os.WriteFile(path, []byte("missing-equals\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendBuildSecretFile(path, buildSecrets); err == nil || strings.Contains(err.Error(), "missing-equals") {
		t.Fatalf("bad build secret file error = %v", err)
	}
	if _, err := appendRuntimeSecretFile(path, nil); err == nil || strings.Contains(err.Error(), "missing-equals") {
		t.Fatalf("bad runtime secret file error = %v", err)
	}
}
