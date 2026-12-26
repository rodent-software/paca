//go:build windows

package build

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/iso9660"

	"rodent.software/paca/internal/image"
)

func TestParseWindowsBootstrapDiskSize(t *testing.T) {
	size, err := parseWindowsDiskSize("")
	if err != nil {
		t.Fatal(err)
	}
	if size != 64<<30 {
		t.Fatalf("default disk size = %d, want 64GiB", size)
	}
	if size, err := parseWindowsDiskSize("128GiB"); err != nil || size != 128<<30 {
		t.Fatalf("128GiB = %d, %v", size, err)
	}
	for _, value := range []string{"0", "512MiB", "64.5GiB", "bogus"} {
		if _, err := parseWindowsDiskSize(value); err == nil {
			t.Fatalf("invalid disk size %q accepted", value)
		}
	}
}

func TestGenerateWindowsPassword(t *testing.T) {
	first, err := generateWindowsPassword()
	if err != nil {
		t.Fatal(err)
	}
	second, err := generateWindowsPassword()
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two generated passwords are identical")
	}
	if len(first) < 20 {
		t.Fatalf("password length = %d, want at least 20", len(first))
	}
	var lower, upper, digit, symbol bool
	for _, r := range first {
		if strings.ContainsRune("\r\n\"'<>&\\", r) || !unicode.IsPrint(r) {
			t.Fatalf("password contains unsafe character %q", r)
		}
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			symbol = true
		}
	}
	if !lower || !upper || !digit || !symbol {
		t.Fatalf("password %q is missing a character class (lower=%v upper=%v digit=%v symbol=%v)", first, lower, upper, digit, symbol)
	}
}

func TestWindowsAutounattendXML(t *testing.T) {
	data, err := windowsAutounattendXML(windowsAutounattendOptions{
		Username:   "paca",
		Password:   "P@ss<&word",
		ImageIndex: 5,
		ProductKey: "ABC<&",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	var parsed struct {
		Settings []struct {
			Pass string `xml:"pass,attr"`
		} `xml:"settings"`
	}
	if err := xml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("generated Autounattend.xml is not well formed: %v", err)
	}
	if len(parsed.Settings) != 3 {
		t.Fatalf("settings passes = %d, want 3", len(parsed.Settings))
	}
	for _, want := range []string{
		`<Value>5</Value>`,
		`<Key>ABC&lt;&amp;</Key>`,
		`<Value>P@ss&lt;&amp;word</Value>`,
		`<Name>paca</Name>`,
		`BypassTPMCheck`,
		`BypassSecureBootCheck`,
		`BypassRAMCheck`,
		`BypassStorageCheck`,
		`BypassCPUCheck`,
		`BypassDiskCheck`,
		`<Type>EFI</Type>`,
		`<Type>MSR</Type>`,
		`<Label>Windows</Label>`,
		`install-agent.ps1`,
		`PACATOOLS`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("Autounattend.xml missing %q", want)
		}
	}
	if strings.Contains(text, `<Key>ABC<&`) || strings.Contains(text, `<Value>P@ss<&`) {
		t.Fatal("Autounattend.xml contains unescaped password or product key")
	}
	withoutKey, err := windowsAutounattendXML(windowsAutounattendOptions{Password: "secret", ImageIndex: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withoutKey), "<ProductKey>") {
		t.Fatal("empty productKey generated a ProductKey block")
	}
}

func TestWindowsInstallAgentScript(t *testing.T) {
	script := string(windowsInstallAgentScript())
	for _, want := range []string{
		`'PACATOOLS'`,
		`'C:\Program Files\Paca'`,
		`'paca-agent.exe'`,
		`New-Service -Name 'paca-agent'`,
		`-StartupType Automatic`,
		`Start-Service -Name 'paca-agent'`,
		`C:\Windows\Panther`,
		`shutdown.exe /s /t 5 /f`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("install-agent.ps1 missing %q", want)
		}
	}
	if strings.Contains(script, "\n") && !strings.Contains(script, "\r\n") {
		t.Fatal("install-agent.ps1 does not use Windows line endings")
	}
}

func TestCreateWindowsToolsISOMediaContents(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "paca-tools.iso")
	files := map[string][]byte{
		windowsAutounattendName:     []byte("<unattend/>"),
		"paca-agent.exe":            []byte("MZ fake agent payload"),
		windowsInstallAgentFilename: windowsInstallAgentScript(),
	}
	if err := createWindowsToolsISO(target, files, windowsToolsVolumeLabel); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(target); err != nil || info.Size() == 0 {
		t.Fatalf("tools ISO stat: %v size=%d", err, info)
	}
	input, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		t.Fatal(err)
	}
	fs, err := iso9660.Read(file.New(input, true), info.Size(), 0, 2048)
	if err != nil {
		t.Fatalf("read generated tools ISO: %v", err)
	}
	entries, err := fs.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		handle, err := fs.Open(entry.Name())
		if err != nil {
			t.Fatalf("open %s in ISO: %v", entry.Name(), err)
		}
		data, err := io.ReadAll(handle)
		_ = handle.Close()
		if err != nil {
			t.Fatalf("read %s in ISO: %v", entry.Name(), err)
		}
		want, ok := files[entry.Name()]
		if !ok {
			t.Fatalf("unexpected file %s in tools ISO", entry.Name())
		}
		if string(data) != string(want) {
			t.Fatalf("ISO file %s content mismatch", entry.Name())
		}
		found[entry.Name()] = true
	}
	for name := range files {
		if !found[name] {
			t.Fatalf("tools ISO is missing %s", name)
		}
	}
	// The generated media is stable for identical inputs.
	second := filepath.Join(dir, "paca-tools-2.iso")
	if err := createWindowsToolsISO(second, files, windowsToolsVolumeLabel); err != nil {
		t.Fatal(err)
	}
	firstHash, err := fileSHA256(target)
	if err != nil {
		t.Fatal(err)
	}
	secondHash, err := fileSHA256(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstHash != secondHash {
		t.Fatalf("generated tools ISO is not reproducible: %s != %s", firstHash, secondHash)
	}
}

func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func TestPromoteWindowsScratchImage(t *testing.T) {
	root := t.TempDir()
	sourceDisk := filepath.Join(root, "install.vhdx")
	if err := os.WriteFile(sourceDisk, []byte("vhdx placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}
	imageDir := filepath.Join(root, "vms", ".paca-scratch-test")
	if err := promoteWindowsScratchImage(imageDir, sourceDisk, "amd64", 4, 6144, 64<<30); err != nil {
		t.Fatal(err)
	}
	img, err := image.Load(imageDir)
	if err != nil {
		t.Fatal(err)
	}
	if img.Config.OS != "windows" || img.Config.Arch != "amd64" || img.Config.Boot != "disk" ||
		img.Config.DiskFormat != "vhdx" || img.Config.VTPM || img.Config.CPUCount != 4 ||
		img.Config.MemorySize != 6144<<20 || img.Config.DiskSize != 64<<30 {
		t.Fatalf("unexpected scratch config: %+v", img.Config)
	}
	if img.Agent == nil || img.Agent.GuestOS != "windows" || img.Agent.AgentPath != windowsAgentGuestPath ||
		img.Agent.Port == 0 || img.Agent.ProtocolVersion == 0 {
		t.Fatalf("unexpected agent marker: %+v", img.Agent)
	}
	if _, err := os.Stat(sourceDisk); !os.IsNotExist(err) {
		t.Fatalf("source disk still exists after promotion: %v", err)
	}
	disk, err := os.ReadFile(img.DiskPath())
	if err != nil || string(disk) != "vhdx placeholder" {
		t.Fatalf("promoted disk = %q, %v", disk, err)
	}
}

func TestHyperVCreateScriptQuotesAndBootOrder(t *testing.T) {
	script := hyperVCreateScript(hyperVInstallOptions{
		VMName:     "paca-bootstrap-1",
		WorkDir:    `C:\work`,
		DiskPath:   `C:\work\o'brien\install.vhdx`,
		WindowsISO: `C:\media\win11.iso`,
		ToolsISO:   `C:\work\paca-tools.iso`,
		MemoryMiB:  6144,
		CPUCount:   4,
	}, `C:\work\hyperv`)
	for _, want := range []string{
		`$vhd = 'C:\work\o''brien\install.vhdx'`,
		`-MemoryStartupBytes 6442450944`,
		`Set-VMProcessor -VMName $vmName -Count 4`,
		`Add-VMDvdDrive -VMName $vmName -Path $isoWindows`,
		`Add-VMDvdDrive -VMName $vmName -Path $isoTools`,
		`Set-VMFirmware -VMName $vmName -EnableSecureBoot On -SecureBootTemplate MicrosoftWindows`,
		`$bootOrder = @($disk) + $dvds`,
		`Start-VM -Name $vmName`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("Hyper-V create script missing %q:\n%s", want, script)
		}
	}
	if powershellQuote("a'b") != "'a''b'" {
		t.Fatalf("powershell quote = %s", powershellQuote("a'b"))
	}
}
