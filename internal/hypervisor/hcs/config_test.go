//go:build windows

package hcs

import (
	"encoding/json"
	"strings"
	"testing"

	"rodent.software/paca/internal/hvsocket"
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
