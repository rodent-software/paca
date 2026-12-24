//go:build darwin

package build

import (
	"strings"
	"testing"

	"rodent.software/paca/pacafile"
)

const testScratchSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func scratchMacPlan(t *testing.T, diskSize, resources string) pacafile.Plan {
	t.Helper()
	yaml := "name: scratch-mac\nfrom: scratch\nplatform: {os: macos, arch: arm64}\nbootstrap:\n  macos:\n    restoreImage:\n      url: file:///tmp/macos.ipsw\n      sha256: " + testScratchSHA + "\n"
	if diskSize != "" {
		yaml += "    diskSize: " + diskSize + "\n"
	}
	yaml += resources
	yaml += "build:\n  steps:\n    - run: sw_vers\n"
	file, err := pacafile.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pacafile.Resolve(file, "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestMacOSScratchDiskSize(t *testing.T) {
	plan := scratchMacPlan(t, "", "")
	size, err := macOSScratchDiskSize(plan)
	if err != nil || size != 64<<30 {
		t.Fatalf("default size = %d, %v", size, err)
	}
	plan = scratchMacPlan(t, "96GiB", "")
	size, err = macOSScratchDiskSize(plan)
	if err != nil || size != 96<<30 {
		t.Fatalf("explicit size = %d, %v", size, err)
	}
	if _, err := macOSScratchDiskSize(pacafile.Plan{}); err == nil || !strings.Contains(err.Error(), "bootstrap.macos") {
		t.Fatalf("missing bootstrap error = %v", err)
	}
}

func TestMacOSScratchResources(t *testing.T) {
	plan := scratchMacPlan(t, "", "")
	cpu, memory, err := macOSScratchResources(plan)
	if err != nil || cpu != 4 || memory != 4<<30 {
		t.Fatalf("default resources = %d CPU, %d bytes, %v", cpu, memory, err)
	}
	plan = scratchMacPlan(t, "", "resources:\n  cpu: 6\n  memory: 12GiB\n")
	cpu, memory, err = macOSScratchResources(plan)
	if err != nil || cpu != 6 || memory != 12<<30 {
		t.Fatalf("explicit resources = %d CPU, %d bytes, %v", cpu, memory, err)
	}
}

func TestFormatBytes(t *testing.T) {
	if got := formatBytes(64 << 30); got != "64GiB" {
		t.Fatalf("formatBytes(64GiB) = %q", got)
	}
	if got := formatBytes(3 << 29); got != "1.5GiB" {
		t.Fatalf("formatBytes(1.5GiB) = %q", got)
	}
	if got := formatBytes(512 << 20); got != "536870912 bytes" {
		t.Fatalf("formatBytes(512MiB) = %q", got)
	}
}
