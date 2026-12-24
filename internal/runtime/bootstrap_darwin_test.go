//go:build darwin

package runtime

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/hypervisor/vz"
	"rodent.software/paca/internal/image"
)

func TestNewMacOSScratchConfig(t *testing.T) {
	result := vz.InstallMacOSResult{
		HardwareModel: "hardware-base64",
		ECID:          "ecid-base64",
		CPUCount:      6,
		MemoryBytes:   12 << 30,
	}
	config := newMacOSScratchConfig(result)
	if config.Version != 1 || config.OS != "darwin" || config.Arch != "arm64" ||
		config.Boot != "disk" || config.DiskFormat != "raw" {
		t.Fatalf("config = %+v", config)
	}
	if config.CPUCount != 6 || config.MemorySize != 12<<30 ||
		config.HardwareModel != "hardware-base64" || config.ECID != "ecid-base64" {
		t.Fatalf("install fields = %+v", config)
	}
	dir := t.TempDir()
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := image.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Config.OS != "darwin" || loaded.Config.HardwareModel != "hardware-base64" ||
		loaded.Config.ECID != "ecid-base64" || loaded.Config.MemorySize != 12<<30 {
		t.Fatalf("loaded config = %+v", loaded.Config)
	}
}

func TestCreateSparseRawDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.img")
	const size = uint64(16) << 30
	if err := createSparseRawDisk(path, size); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if uint64(info.Size()) != size {
		t.Fatalf("size = %d, want %d", info.Size(), size)
	}
	if err := createSparseRawDisk(path, 0); err == nil {
		t.Fatal("zero-size disk was accepted")
	}
}

func TestPrepareProvisioningDefaults(t *testing.T) {
	if got := prepareProvisioning(PrepareOptions{}); got != nil {
		t.Fatalf("non-fresh provisioning = %+v", got)
	}
	got := prepareProvisioning(PrepareOptions{Fresh: true, Password: "secret"})
	if got == nil || got.FullName != "Paca Admin" || got.Username != "admin" || got.Password != "secret" {
		t.Fatalf("fresh provisioning = %+v", got)
	}
	custom := prepareProvisioning(PrepareOptions{Fresh: true, FullName: " Builder ", Password: "pw"})
	if custom == nil || custom.FullName != "Builder" {
		t.Fatalf("custom provisioning = %+v", custom)
	}
}

func TestLaunchdPlistIsValidXML(t *testing.T) {
	plist := launchdPlist(8080)
	var document struct {
		Dict struct {
			Keys   []string `xml:"key"`
			String []string `xml:"string"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal([]byte(plist), &document); err != nil {
		t.Fatalf("launchd plist is not valid XML: %v\n%s", err, plist)
	}
	if !strings.Contains(plist, "<string>/usr/local/bin/paca-agent</string>") ||
		!strings.Contains(plist, "<string>8080</string>") {
		t.Fatalf("launchd plist is missing agent arguments:\n%s", plist)
	}
}
