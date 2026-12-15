//go:build windows

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildVMConfigDocument(t *testing.T) {
	cfg := buildVMConfig(vmConfigOptions{
		ID:                   "paca-hvspike-test",
		Owner:                defaultOwner,
		DiskPath:             `C:\paca-spike\run\disk.vhdx`,
		MemoryMB:             4096,
		CPUs:                 2,
		ServiceGUID:          defaultServiceGUID,
		SecurityDescriptor:   defaultSecurityDescriptor,
		SecureBootTemplate:   "Apply",
		SecureBootTemplateID: defaultSecureBootTemplate,
		EnableTPM:            true,
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"Owner":"paca-spike"`,
		`"ShouldTerminateOnLastHandleClosed":true`,
		`"DeviceType":"ScsiDrive"`,
		`"Backing":"Virtual"`,
		`"SizeInMB":4096`,
		`"Type":"VirtualDisk"`,
		`"ApplySecureBootTemplate":"Apply"`,
		`"EnableTpm":true`,
		defaultServiceGUID,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("HCS document %s missing %s", doc, want)
		}
	}
	if cfg.VirtualMachine.Devices.HvSocket == nil {
		t.Fatal("HvSocket config missing")
	}
	if len(cfg.VirtualMachine.Devices.HvSocket.HvSocketConfig.ServiceTable) != 1 {
		t.Fatalf("service table has %d entries, want 1", len(cfg.VirtualMachine.Devices.HvSocket.HvSocketConfig.ServiceTable))
	}
}

func TestBuildVMConfigSkipsOptionalSecurity(t *testing.T) {
	cfg := buildVMConfig(vmConfigOptions{
		ID:                 "paca-hvspike-test",
		Owner:              defaultOwner,
		DiskPath:           `C:\paca-spike\run\disk.vhdx`,
		MemoryMB:           2048,
		CPUs:               1,
		ServiceGUID:        defaultServiceGUID,
		SecurityDescriptor: defaultSecurityDescriptor,
		SecureBootTemplate: "Skip",
	})
	if cfg.VirtualMachine.SecuritySettings != nil {
		t.Error("SecuritySettings should be omitted when TPM is disabled")
	}
	uefi := cfg.VirtualMachine.Chipset.Uefi
	if uefi.ApplySecureBootTemplate != "Skip" || uefi.SecureBootTemplateID != "" {
		t.Errorf("Secure Boot fields = %q / %q, want Skip / empty", uefi.ApplySecureBootTemplate, uefi.SecureBootTemplateID)
	}
}

func TestValidateVMConfigOptions(t *testing.T) {
	good := vmConfigOptions{ID: "id", DiskPath: `C:\x.vhdx`, MemoryMB: 1, CPUs: 1, ServiceGUID: defaultServiceGUID}
	if err := validateVMConfigOptions(good); err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}
	bad := good
	bad.CPUs = 0
	if err := validateVMConfigOptions(bad); err == nil {
		t.Fatal("zero CPUs accepted")
	}
}
