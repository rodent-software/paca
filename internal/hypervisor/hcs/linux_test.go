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
	for _, unwanted := range []string{`"Uefi"`, `"Scsi"`, `"SecuritySettings"`, `"BootThis"`} {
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
		Directory: t.TempDir(),
		Linux: &hypervisor.LinuxConfig{
			KernelPath:    `C:\kernel`,
			InitramfsPath: `C:\initrd`,
			KernelCmdline: "console=ttyS0",
		},
		Shares: []hypervisor.Share{{HostPath: t.TempDir(), Tag: "paca-root"}},
	}
	if _, err := NewMachine(spec); err != nil {
		t.Fatalf("Linux machine rejected: %v", err)
	}
	multi := spec
	multi.Shares = append(append([]hypervisor.Share(nil), spec.Shares...), hypervisor.Share{HostPath: t.TempDir(), Tag: "work", ReadOnly: true})
	if _, err := NewMachine(multi); err != nil {
		t.Fatalf("Linux machine with multiple shares rejected: %v", err)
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
	if _, err := NewMachine(natSpec); err == nil || !strings.Contains(err.Error(), "endpoint") {
		t.Fatalf("Linux nat without endpoint error = %v", err)
	}
	natSpec.HCS = &hypervisor.HCSConfig{EndpointID: "endpoint-id", MACAddress: "02-15-5D-00-00-01"}
	if _, err := NewMachine(natSpec); err != nil {
		t.Fatalf("Linux nat with endpoint rejected: %v", err)
	}
	diskSpec := spec
	diskSpec.HCS = &hypervisor.HCSConfig{DiskPath: `C:\disk.vhdx`}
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

func TestBuildLinuxConfigWithScratchDisk(t *testing.T) {
	cfg := buildConfig(Options{
		ID:              "paca-linux",
		Linux:           true,
		KernelPath:      `C:\assets\vmlinuz`,
		MemoryMiB:       1024,
		CPUs:            2,
		Shares:          []hypervisor.Share{{HostPath: `C:\run\transport`, Tag: "paca-root", ReadOnly: true}},
		ScratchDiskPath: `C:\run\scratch.vhdx`,
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	if !strings.Contains(doc, `"Scsi":{"Scratch disk":{"Attachments":{"0":{"Type":"VirtualDisk","Path":"C:\\run\\scratch.vhdx"}}}}`) {
		t.Fatalf("Linux HCS document missing scratch SCSI disk:\n%s", doc)
	}
}

func TestBuildLinuxConfigWithNetworkAndShares(t *testing.T) {
	cfg := buildConfig(Options{
		ID:            "paca-linux",
		Linux:         true,
		KernelPath:    `C:\assets\vmlinuz`,
		InitramfsPath: `C:\assets\initramfs.cpio.gz`,
		MemoryMiB:     1024,
		CPUs:          2,
		EndpointID:    "endpoint-1",
		MACAddress:    "02-15-5D-00-00-01",
		Shares: []hypervisor.Share{
			{HostPath: `C:\run\transport`, Tag: "paca-root", ReadOnly: true},
			{HostPath: `C:\work`, Tag: "work"},
		},
	})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`"NetworkAdapters":{"Default":{"EndpointId":"endpoint-1","MacAddress":"02-15-5D-00-00-01"}}`,
		`"Name":"paca-root","AccessName":"paca-root","Path":"C:\\run\\transport","Port":50001,"Flags":12`,
		`"Name":"work","AccessName":"work","Path":"C:\\work","Port":50002,"Flags":12`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("Linux HCS document missing %s:\n%s", want, doc)
		}
	}
}
