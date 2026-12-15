//go:build windows

package hcs

import (
	"encoding/json"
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
