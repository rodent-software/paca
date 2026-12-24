//go:build windows

package hcs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/hvsocket"
	"rodent.software/paca/internal/hypervisor"
)

func TestBuildConfigGen2NoNetworkAndHvSocket(t *testing.T) {
	cfg := buildConfig(Options{
		ID:        "paca-test",
		DiskPath:  `C:\paca-test\disk.vhdx`,
		MemoryMiB: 2048,
		CPUs:      4,
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"SchemaVersion":{"Major":2,"Minor":4}`,
		`"Owner":"paca"`,
		`"ShouldTerminateOnLastHandleClosed":true`,
		`"ApplySecureBootTemplate":"Apply"`,
		`"SecureBootTemplateId":"` + defaultSecureBootTemplate + `"`,
		`"DeviceType":"ScsiDrive"`,
		`"Path":"C:\\paca-test\\disk.vhdx"`,
		`"` + hvsocket.ServiceGUID + `"`,
		`"ConnectSecurityDescriptor":"` + defaultSecurityDescriptor + `"`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("document missing %s:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "NetworkAdapters") {
		t.Fatalf("document must not have a network adapter:\n%s", doc)
	}
	if strings.Contains(doc, "SecuritySettings") {
		t.Fatalf("document must omit SecuritySettings without a vTPM:\n%s", doc)
	}
}

func TestBuildConfigSecureBootSkipClearsTemplate(t *testing.T) {
	cfg := buildConfig(Options{
		ID:         "paca-test",
		DiskPath:   `C:\paca-test\disk.vhdx`,
		MemoryMiB:  2048,
		CPUs:       2,
		SecureBoot: "Skip",
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	if !strings.Contains(doc, `"ApplySecureBootTemplate":"Skip"`) {
		t.Fatalf("document missing Skip: %s", doc)
	}
	if strings.Contains(doc, `"SecureBootTemplateId"`) {
		t.Fatalf("Skip must clear the template id: %s", doc)
	}
}

func TestOptionsValidate(t *testing.T) {
	o := Options{ID: "id", DiskPath: `C:\disk.vhdx`, MemoryMiB: 512, CPUs: 1}
	o.setDefaults()
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	bad := o
	bad.SecureBoot = "Maybe"
	if err := bad.validate(); err == nil {
		t.Fatal("validate accepted an invalid secure boot mode")
	}
	empty := o
	empty.DiskPath = ""
	if err := empty.validate(); err == nil {
		t.Fatal("validate accepted an empty disk path")
	}
}

func TestBuildConfigWithVirtualSmbShares(t *testing.T) {
	cfg := buildConfig(Options{
		ID:        "paca-test",
		DiskPath:  `C:\paca-test\disk.vhdx`,
		MemoryMiB: 2048,
		CPUs:      2,
		Shares: []hypervisor.Share{
			{HostPath: `C:\host\work`, Tag: "work"},
			{HostPath: `C:\host\readonly`, Tag: "ro", ReadOnly: true},
		},
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"VirtualSmb":{"Shares":[`,
		`{"Name":"work","Path":"C:\\host\\work","Options":{}}`,
		`{"Name":"ro","Path":"C:\\host\\readonly","Options":{"ReadOnly":true}}`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("document missing %s:\n%s", want, doc)
		}
	}
}

func TestOptionsValidateShares(t *testing.T) {
	base := Options{ID: "id", DiskPath: `C:\disk.vhdx`, MemoryMiB: 512, CPUs: 1, Shares: []hypervisor.Share{{HostPath: `C:\host\dir`, Tag: "dir"}}}
	base.setDefaults()
	if err := base.validate(); err != nil {
		t.Fatal(err)
	}
	for name, shares := range map[string][]hypervisor.Share{
		"empty path": {{Tag: "dir"}},
		"empty tag":  {{HostPath: `C:\host\dir`}},
		"bad tag":    {{HostPath: `C:\host\dir`, Tag: "a/b"}},
		"duplicate":  {{HostPath: `C:\host\a`, Tag: "same"}, {HostPath: `C:\host\b`, Tag: "SAME"}},
	} {
		options := base
		options.Shares = shares
		if err := options.validate(); err == nil {
			t.Fatalf("%s shares accepted", name)
		}
	}
}

func TestBuildConfigWithRestoreState(t *testing.T) {
	cfg := buildConfig(Options{
		ID:               "paca-test",
		DiskPath:         `C:\paca-test\disk.vhdx`,
		MemoryMiB:        2048,
		CPUs:             2,
		RestoreStatePath: `C:\paca-test\state.vmrs`,
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	if !strings.Contains(doc, `"RestoreState":{"SaveStateFilePath":"C:\\paca-test\\state.vmrs"}`) {
		t.Fatalf("document missing restore state:\n%s", doc)
	}
}

func TestBuildConfigWithVTPM(t *testing.T) {
	cfg := buildConfig(Options{
		ID:               "paca-test",
		DiskPath:         `C:\paca-test\disk.vhdx`,
		MemoryMiB:        2048,
		CPUs:             2,
		EnableTPM:        true,
		GuestStatePath:   `C:\paca-test\vm.vmgs`,
		RuntimeStatePath: `C:\paca-test\vm.vmrs`,
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"GuestState":{"GuestStateFilePath":"C:\\paca-test\\vm.vmgs","RuntimeStateFilePath":"C:\\paca-test\\vm.vmrs"}`,
		`"SecuritySettings":{"EnableTpm":true,"Isolation":{"IsolationType":"GuestStateOnly"}}`,
		`"ApplySecureBootTemplate":"Apply"`,
		`"SecureBootTemplateId":"` + defaultSecureBootTemplate + `"`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("document missing %s:\n%s", want, doc)
		}
	}
	for _, unwanted := range []string{`"BootThis"`, `"Backing"`, `"DeviceType":"ScsiDrive"`} {
		if strings.Contains(doc, unwanted) {
			t.Fatalf("vTPM document must omit %s:\n%s", unwanted, doc)
		}
	}
}

func TestOptionsValidateVTPM(t *testing.T) {
	base := Options{
		ID:               "id",
		DiskPath:         `C:\disk.vhdx`,
		MemoryMiB:        512,
		CPUs:             1,
		EnableTPM:        true,
		GuestStatePath:   `C:\vm.vmgs`,
		RuntimeStatePath: `C:\vm.vmrs`,
	}
	base.setDefaults()
	if err := base.validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Options){
		"missing guest state":   func(o *Options) { o.GuestStatePath = "" },
		"missing runtime state": func(o *Options) { o.RuntimeStatePath = "" },
		"paths without TPM":     func(o *Options) { o.EnableTPM = false },
	} {
		options := base
		mutate(&options)
		if err := options.validate(); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

func TestCreateEmptyGuestStateFileFixture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vm.vmgs")
	if err := CreateEmptyGuestStateFile(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != emptyGuestStateSize {
		t.Fatalf("guest state size = %d, want %d", info.Size(), emptyGuestStateSize)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data[:1024]), "EFI PART") {
		t.Fatal("guest state fixture is missing its GPT header")
	}
	if err := CreateEmptyGuestStateFile(filepath.Join(dir, "missing", "vm.vmgs")); err == nil {
		t.Fatal("guest state creation in a missing directory was accepted")
	}
}

func TestBuildConfigWithNetworkAdapter(t *testing.T) {
	cfg := buildConfig(Options{
		ID:         "paca-test",
		DiskPath:   `C:\paca-test\disk.vhdx`,
		MemoryMiB:  2048,
		CPUs:       2,
		EndpointID: "0f4a8230-769f-4584-af94-9cecc9e6c1bb",
		MACAddress: "02-15-5D-FA-A5-A1",
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"NetworkAdapters":{"Default":{"EndpointId":"0f4a8230-769f-4584-af94-9cecc9e6c1bb","MacAddress":"02-15-5D-FA-A5-A1"}}`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("document missing %s:\n%s", want, doc)
		}
	}
	o := Options{ID: "id", DiskPath: `C:\disk.vhdx`, MemoryMiB: 512, CPUs: 1, EndpointID: "only-endpoint"}
	o.setDefaults()
	if err := o.validate(); err == nil {
		t.Fatal("validate accepted endpoint without MAC")
	}
}

func TestBuildConfigWithISOMediaAndBootFromISO(t *testing.T) {
	cfg := buildConfig(Options{
		ID:          "paca-test",
		DiskPath:    `C:\paca-test\disk.vhdx`,
		ISOPaths:    []string{`C:\media\windows.iso`, `C:\media\tools.iso`},
		BootFromISO: true,
		MemoryMiB:   4096,
		CPUs:        2,
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"Scsi":{"Primary disk":{"Attachments":{"0":{"Type":"VirtualDisk","Path":"C:\\paca-test\\disk.vhdx"},"1":{"Type":"Iso","Path":"C:\\media\\windows.iso"},"2":{"Type":"Iso","Path":"C:\\media\\tools.iso"}}}}`,
		`"BootThis":{"DevicePath":"Primary disk","DiskNumber":1,"DeviceType":"ScsiDrive"}`,
		`"Backing":"Virtual"`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("document missing %s:\n%s", want, doc)
		}
	}
}

func TestBuildConfigWithISOMediaDiskBoot(t *testing.T) {
	cfg := buildConfig(Options{
		ID:        "paca-test",
		DiskPath:  `C:\paca-test\disk.vhdx`,
		ISOPaths:  []string{`C:\media\tools.iso`},
		MemoryMiB: 2048,
		CPUs:      2,
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	if !strings.Contains(doc, `"1":{"Type":"Iso","Path":"C:\\media\\tools.iso"}`) {
		t.Fatalf("document missing ISO attachment:\n%s", doc)
	}
	if !strings.Contains(doc, `"BootThis":{"DevicePath":"Primary disk","DiskNumber":0,"DeviceType":"ScsiDrive"}`) {
		t.Fatalf("disk boot entry changed:\n%s", doc)
	}
}

func TestOptionsValidateISOMedia(t *testing.T) {
	base := Options{ID: "id", DiskPath: `C:\disk.vhdx`, MemoryMiB: 512, CPUs: 1, ISOPaths: []string{`C:\media\win.iso`}}
	base.setDefaults()
	if err := base.validate(); err != nil {
		t.Fatalf("valid ISO options rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Options){
		"empty path":           func(o *Options) { o.ISOPaths = []string{" "} },
		"boot from ISO absent": func(o *Options) { o.BootFromISO = true; o.ISOPaths = nil },
		"linux ISO":            func(o *Options) { o.Linux = true; o.KernelPath = `C:\vmlinuz` },
		"vTPM ISO boot": func(o *Options) {
			o.BootFromISO = true
			o.EnableTPM = true
			o.GuestStatePath = `C:\vm.vmgs`
			o.RuntimeStatePath = `C:\vm.vmrs`
		},
	} {
		options := base
		if name == "linux ISO" {
			options.ISOPaths = base.ISOPaths
		}
		mutate(&options)
		if err := options.validate(); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}
