package pacafile

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestValidationHelpersAndGuards(t *testing.T) {
	for _, name := range []string{"demo", "my-app_1"} {
		if err := ValidateImageName(name); err != nil {
			t.Errorf("ValidateImageName(%q) = %v", name, err)
		}
	}
	for _, name := range []string{"", "bad name", "upper:Case", "a/b", "-lead"} {
		if err := ValidateImageName(name); err == nil {
			t.Errorf("ValidateImageName(%q) accepted", name)
		}
	}
	for value, want := range map[string]uint32{"0755": 0o755, "0o755": 0o755, "0O600": 0o600, "0": 0} {
		got, err := ParseMode(value)
		if err != nil || got != want {
			t.Errorf("ParseMode(%q) = %o, %v; want %o", value, got, err, want)
		}
	}
	for _, bad := range []string{"", "0999", "77777", "abc"} {
		if _, err := ParseMode(bad); err == nil {
			t.Errorf("ParseMode(%q) accepted", bad)
		}
	}
	if osName, arch := HostPlatform(); osName == "" || arch == "" {
		t.Fatalf("HostPlatform = %q/%q", osName, arch)
	}
	if guestOS("darwin") != "macos" || guestOS("windows") != "windows" || defaultBoot("linux") != "rootfs" || defaultBoot("windows") != "disk" || defaultShell("windows") != "cmd /c" || defaultShell("linux") != "/bin/sh -ec" {
		t.Fatal("platform helper defaults mismatch")
	}
	var nilBootstrap *Bootstrap
	if source := nilBootstrap.Source(); source != (Source{}) {
		t.Fatalf("nil Bootstrap.Source = %+v", source)
	}
	b := &Bootstrap{Catalog: "cat", URL: "https://x", SHA256: strings.Repeat("a", 64)}
	if source := b.Source(); source.Catalog != "cat" || source.URL != "https://x" || source.SHA256 != b.SHA256 {
		t.Fatalf("Bootstrap.Source = %+v", source)
	}

	// Source YAML forms.
	var source Source
	if err := yaml.Unmarshal([]byte("null"), &source); err != nil || source != (Source{}) {
		t.Fatalf("null source = %+v, %v", source, err)
	}
	if err := yaml.Unmarshal([]byte("ubuntu-24.04.5-amd64"), &source); err != nil || source.Catalog != "ubuntu-24.04.5-amd64" {
		t.Fatalf("scalar source = %+v, %v", source, err)
	}
	if err := yaml.Unmarshal([]byte("url: https://example.test/a\nsha256: abc\n"), &source); err != nil || source.URL != "https://example.test/a" || source.SHA256 != "abc" {
		t.Fatalf("mapping source = %+v, %v", source, err)
	}
	for _, bad := range []string{"[a, b]", "bad: 1"} {
		var value Source
		if err := yaml.Unmarshal([]byte(bad), &value); err == nil {
			t.Errorf("Source accepted %q", bad)
		}
	}
	for bad := range map[string]string{
		"non-scalar disk":       "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nresources:\n  disk: [1]\nbuild:\n  steps:\n    - run: true\n",
		"non-scalar memory":     "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nresources:\n  memory: [1]\nbuild:\n  steps:\n    - run: true\n",
		"bad context":           "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\ncontext: [1]\nbuild:\n  steps:\n    - run: true\n",
		"bad secrets scalar":    "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  secrets: nope\n  steps:\n    - run: true\n",
		"bad secrets seq":       "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  secrets:\n    - nope\n  steps:\n    - run: true\n",
		"bad step scalar":       "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - nope\n",
		"bad version":           "version: v1alpha2\nname: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - run: true\n",
		"missing name":          "bootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - run: true\n",
		"bad platform os":       "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: plan9/amd64\nbuild:\n  steps:\n    - run: true\n",
		"bad platform arch":     "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/mips\nbuild:\n  steps:\n    - run: true\n",
		"bad memory":            "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nresources:\n  memory: nope\nbuild:\n  steps:\n    - run: true\n",
		"bad disk":              "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nresources:\n  disk: nope\nbuild:\n  steps:\n    - run: true\n",
		"windows disk fraction": "name: x\nbootstrap: windows-11-enterprise-eval-amd64\nplatform: windows/amd64\nresources:\n  disk: 1536MiB\nbuild:\n  steps:\n    - run: cmd /c echo hi\n",
		"bad timeout":           "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  timeout: soon\n  steps:\n    - run: true\n",
		"bad network":           "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  network: bridge\n  steps:\n    - run: true\n",
		"bad build env":         "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  env:\n    BAD-NAME: x\n  steps:\n    - run: true\n",
		"bad secret fields":     "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  secrets:\n    - id: token\n  steps:\n    - run: true\n",
		"duplicate secret":      "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  secrets:\n    - id: token\n      target: /run/secrets/a\n    - id: token\n      target: /run/secrets/b\n  steps:\n    - run: true\n",
		"unknown secret step":   "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - run: true\n      secrets: [missing]\n",
		"empty run":             "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - run: ' '\n",
		"copy missing fields":   "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - copy:\n        from: x\n",
		"bad copy mode":         "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - copy:\n        from: x\n        to: /y\n        mode: '0999'\n",
		"copy owner whitespace": "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - copy:\n        from: x\n        to: /y\n        owner: 'a b'\n",
		"empty step":            "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - {}\n",
		"two actions":           "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - run: true\n      reboot: {}\n",
		"modifier on copy":      "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - copy:\n        from: x\n        to: /y\n      workdir: /tmp\n",
		"cached reboot":         "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - reboot: {}\n      cache: true\n",
		"bad reboot timeout":    "name: x\nbootstrap: ubuntu-24.04.5-amd64\nplatform: linux/amd64\nbuild:\n  steps:\n    - reboot:\n        timeout: soon\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s unexpectedly parsed", bad)
		}
	}
}
