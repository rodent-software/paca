//go:build windows

package hcs

import (
	"fmt"

	"rodent.software/paca/internal/hvsocket"
)

const (
	defaultOwner              = "paca"
	defaultSecureBootTemplate = "1734c6e8-3154-4dda-ba5f-a874cc483422"
	defaultSecurityDescriptor = "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-32-578)"
	defaultMemoryMiB          = 4096
	defaultCPUCount           = 2
)

type schemaVersion struct {
	Major int32 `json:"Major"`
	Minor int32 `json:"Minor"`
}

type computeSystem struct {
	SchemaVersion                     schemaVersion   `json:"SchemaVersion"`
	Owner                             string          `json:"Owner"`
	ShouldTerminateOnLastHandleClosed bool            `json:"ShouldTerminateOnLastHandleClosed"`
	VirtualMachine                    *virtualMachine `json:"VirtualMachine,omitempty"`
}

type virtualMachine struct {
	Chipset         *chipset         `json:"Chipset,omitempty"`
	ComputeTopology *computeTopology `json:"ComputeTopology,omitempty"`
	Devices         *devices         `json:"Devices,omitempty"`
}

type chipset struct {
	Uefi *uefi `json:"Uefi,omitempty"`
}

type uefi struct {
	BootThis                *uefiBootEntry `json:"BootThis,omitempty"`
	ApplySecureBootTemplate string         `json:"ApplySecureBootTemplate,omitempty"`
	SecureBootTemplateID    string         `json:"SecureBootTemplateId,omitempty"`
}

type uefiBootEntry struct {
	DevicePath string `json:"DevicePath"`
	DiskNumber int32  `json:"DiskNumber"`
	DeviceType string `json:"DeviceType"`
}

type computeTopology struct {
	Memory    *memory    `json:"Memory,omitempty"`
	Processor *processor `json:"Processor,omitempty"`
}

type memory struct {
	Backing  string `json:"Backing"`
	SizeInMB uint64 `json:"SizeInMB"`
}

type processor struct {
	Count uint32 `json:"Count"`
}

type devices struct {
	Scsi            map[string]scsi           `json:"Scsi,omitempty"`
	NetworkAdapters map[string]networkAdapter `json:"NetworkAdapters,omitempty"`
	HvSocket        *hvSocketDevice           `json:"HvSocket,omitempty"`
}

type networkAdapter struct {
	EndpointID string `json:"EndpointId"`
	MACAddress string `json:"MacAddress"`
}

type scsi struct {
	Attachments map[string]attachment `json:"Attachments,omitempty"`
}

type attachment struct {
	Type string `json:"Type"`
	Path string `json:"Path"`
}

type hvSocketDevice struct {
	HvSocketConfig *hvSocketConfig `json:"HvSocketConfig,omitempty"`
}

type hvSocketConfig struct {
	ServiceTable map[string]hvSocketService `json:"ServiceTable,omitempty"`
}

type hvSocketService struct {
	BindSecurityDescriptor    string `json:"BindSecurityDescriptor,omitempty"`
	ConnectSecurityDescriptor string `json:"ConnectSecurityDescriptor,omitempty"`
}

// Options describe one HCS VM: Gen2 Secure Boot, SCSI disk, HvSocket agent
// channel and an optional HCN network adapter.
type Options struct {
	ID                 string
	Owner              string
	DiskPath           string
	MemoryMiB          uint64
	CPUs               uint32
	ServiceGUID        string
	SecurityDescriptor string
	SecureBoot         string
	SecureBootTemplate string
	EndpointID         string
	MACAddress         string
}

func (o *Options) setDefaults() {
	if o.Owner == "" {
		o.Owner = defaultOwner
	}
	if o.MemoryMiB == 0 {
		o.MemoryMiB = defaultMemoryMiB
	}
	if o.CPUs == 0 {
		o.CPUs = defaultCPUCount
	}
	if o.ServiceGUID == "" {
		o.ServiceGUID = hvsocket.ServiceGUID
	}
	if o.SecurityDescriptor == "" {
		o.SecurityDescriptor = defaultSecurityDescriptor
	}
	if o.SecureBoot == "" {
		o.SecureBoot = "Apply"
	}
	if o.SecureBootTemplate == "" {
		o.SecureBootTemplate = defaultSecureBootTemplate
	}
}

func (o Options) validate() error {
	if o.ID == "" {
		return fmt.Errorf("compute system ID is empty")
	}
	if o.DiskPath == "" {
		return fmt.Errorf("disk path is empty")
	}
	if o.MemoryMiB == 0 {
		return fmt.Errorf("memory must be greater than zero")
	}
	if o.CPUs == 0 {
		return fmt.Errorf("CPU count must be greater than zero")
	}
	if o.ServiceGUID == "" {
		return fmt.Errorf("service GUID is empty")
	}
	if o.SecureBoot != "Apply" && o.SecureBoot != "Skip" {
		return fmt.Errorf("secure boot must be Apply or Skip, got %q", o.SecureBoot)
	}
	if (o.EndpointID == "") != (o.MACAddress == "") {
		return fmt.Errorf("network adapter needs both EndpointID and MACAddress")
	}
	return nil
}

func buildConfig(o Options) computeSystem {
	o.setDefaults()
	cfg := computeSystem{
		SchemaVersion:                     schemaVersion{Major: 2, Minor: 4},
		Owner:                             o.Owner,
		ShouldTerminateOnLastHandleClosed: true,
		VirtualMachine: &virtualMachine{
			Chipset: &chipset{
				Uefi: &uefi{
					BootThis: &uefiBootEntry{
						DevicePath: "Primary disk",
						DiskNumber: 0,
						DeviceType: "ScsiDrive",
					},
					ApplySecureBootTemplate: o.SecureBoot,
					SecureBootTemplateID:    o.SecureBootTemplate,
				},
			},
			ComputeTopology: &computeTopology{
				Memory: &memory{
					Backing:  "Virtual",
					SizeInMB: o.MemoryMiB,
				},
				Processor: &processor{Count: o.CPUs},
			},
			Devices: &devices{
				Scsi: map[string]scsi{
					"Primary disk": {
						Attachments: map[string]attachment{
							"0": {Type: "VirtualDisk", Path: o.DiskPath},
						},
					},
				},
				HvSocket: &hvSocketDevice{
					HvSocketConfig: &hvSocketConfig{
						ServiceTable: map[string]hvSocketService{
							o.ServiceGUID: {
								BindSecurityDescriptor:    o.SecurityDescriptor,
								ConnectSecurityDescriptor: o.SecurityDescriptor,
							},
						},
					},
				},
			},
		},
	}
	if o.SecureBoot == "Skip" {
		cfg.VirtualMachine.Chipset.Uefi.SecureBootTemplateID = ""
	}
	if o.EndpointID != "" {
		cfg.VirtualMachine.Devices.NetworkAdapters = map[string]networkAdapter{
			"Default": {EndpointID: o.EndpointID, MACAddress: o.MACAddress},
		}
	}
	return cfg
}
