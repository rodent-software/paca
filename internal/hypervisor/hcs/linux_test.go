//go:build windows

package hcs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Microsoft/go-winio/pkg/guid"

	"rodent.software/paca/internal/hypervisor"
)

func TestBuildLinuxConfig(t *testing.T) {
	cfg := buildConfig(Options{
		ID:            "paca-linux",
		Linux:         true,
		KernelPath:    `C:\assets\vmlinuz`,
		InitramfsPath: `C:\assets\initramfs.cpio.gz`,
		KernelCmdline: "console=ttyS0 paca.rootfs_layers=rootfs.0000.tar.gz",
		SerialPipe:    `\\.\pipe\paca-linux-serial`,
		MemoryMiB:     2048,
		CPUs:          2,
		Shares:        []hypervisor.Share{{HostPath: `C:\run\transport`, Tag: "paca-root", ReadOnly: true}},
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"SchemaVersion":{"Major":2,"Minor":5}`,
		`"LinuxKernelDirect":{"KernelFilePath":"C:\\assets\\vmlinuz","InitRdPath":"C:\\assets\\initramfs.cpio.gz","KernelCmdLine":"console=ttyS0 paca.rootfs_layers=rootfs.0000.tar.gz"}`,
		`"Backing":"Virtual","SizeInMB":2048`,
		`"Plan9":{"Shares":[{"Name":"paca-root","AccessName":"paca-root","Path":"C:\\run\\transport","Port":50001,"Flags":12}]}`,
		`"ComPorts":{"0":{"NamedPipe":"\\\\.\\pipe\\paca-linux-serial"}}`,
		`"DefaultBindSecurityDescriptor":"` + defaultSecurityDescriptor + `"`,
		`"DefaultConnectSecurityDescriptor":"` + defaultSecurityDescriptor + `"`,
		`"Services":{"Shutdown":{}}`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("Linux HCS document missing %s:\n%s", want, doc)
		}
	}
	for _, unwanted := range []string{`"Uefi"`, `"Scsi"`, `"NetworkAdapters"`, `"SecuritySettings"`, `"BootThis"`} {
		if strings.Contains(doc, unwanted) {
			t.Fatalf("Linux HCS document must omit %s:\n%s", unwanted, doc)
		}
	}
}

func TestOptionsValidateLinux(t *testing.T) {
	o := Options{
		ID:            "id",
		Linux:         true,
		KernelPath:    `C:\kernel`,
		InitramfsPath: `C:\initrd`,
		MemoryMiB:     512,
		CPUs:          1,
		Shares:        []hypervisor.Share{{HostPath: `C:\share`, Tag: "paca-root"}},
	}
	o.setDefaults()
	if err := o.validate(); err != nil {
		t.Fatalf("valid Linux options rejected: %v", err)
	}
	missingKernel := o
	missingKernel.KernelPath = ""
	if err := missingKernel.validate(); err == nil {
		t.Fatal("Linux options without a kernel were accepted")
	}
	vtpm := o
	vtpm.EnableTPM = true
	vtpm.GuestStatePath = `C:\vm.vmgs`
	vtpm.RuntimeStatePath = `C:\vm.vmrs`
	if err := vtpm.validate(); err == nil {
		t.Fatal("Linux vTPM options were accepted")
	}
}

func TestNewMachineLinuxUsesGuidAndValidates(t *testing.T) {
	spec := hypervisor.Spec{
		Directory:     t.TempDir(),
		KernelPath:    `C:\kernel`,
		InitramfsPath: `C:\initrd`,
		KernelCmdline: "console=ttyS0",
		Shares:        []hypervisor.Share{{HostPath: t.TempDir(), Tag: "paca-root"}},
	}
	if _, err := NewMachine(spec); err != nil {
		t.Fatalf("Linux machine rejected: %v", err)
	}
	// A Linux machine ID must be a GUID because HCS uses it as RuntimeId and
	// AF_VSOCK addressing target.
	linuxSpec := spec
	linuxSpec.Shares = nil
	if _, err := NewMachine(linuxSpec); err == nil || !strings.Contains(err.Error(), "Plan9 share") {
		t.Fatalf("missing share error = %v", err)
	}
	natSpec := spec
	natSpec.Network = "nat"
	if _, err := NewMachine(natSpec); err == nil || !strings.Contains(err.Error(), "nat") {
		t.Fatalf("Linux nat error = %v", err)
	}
	diskSpec := spec
	diskSpec.DiskPath = `C:\disk.vhdx`
	if _, err := NewMachine(diskSpec); err == nil || !strings.Contains(err.Error(), "not a disk") {
		t.Fatalf("Linux disk error = %v", err)
	}
	made, err := NewMachine(spec)
	if err != nil {
		t.Fatal(err)
	}
	m := made.(*machine)
	if _, err := guid.FromString(m.id); err != nil {
		t.Fatalf("Linux machine id %q is not a GUID: %v", m.id, err)
	}
	if !m.linux {
		t.Fatal("Linux machine was not marked Linux")
	}
}
