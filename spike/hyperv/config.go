//go:build windows

package main

import "fmt"

// defaultServiceGUID is the stable AF_HYPERV service GUID used by both halves
// of the spike. Keep spike/hyperv/guest's default in sync with this value.
const defaultServiceGUID = "b7f4b2d1-6a3c-4e8f-9d2a-1c5e7f9a0b3d"

const defaultOwner = "paca-spike"

type hcsVersion struct {
	Major int32 `json:"Major"`
	Minor int32 `json:"Minor"`
}

type hcsComputeSystem struct {
	SchemaVersion                     hcsVersion         `json:"SchemaVersion"`
	Owner                             string             `json:"Owner"`
	ShouldTerminateOnLastHandleClosed bool               `json:"ShouldTerminateOnLastHandleClosed"`
	VirtualMachine                    *hcsVirtualMachine `json:"VirtualMachine,omitempty"`
}

type hcsVirtualMachine struct {
	Chipset          *hcsChipset          `json:"Chipset,omitempty"`
	ComputeTopology  *hcsComputeTopology  `json:"ComputeTopology,omitempty"`
	Devices          *hcsDevices          `json:"Devices,omitempty"`
	GuestState       *hcsGuestState       `json:"GuestState,omitempty"`
	SecuritySettings *hcsSecuritySettings `json:"SecuritySettings,omitempty"`
}

type hcsGuestState struct {
	GuestStateFilePath   string `json:"GuestStateFilePath,omitempty"`
	RuntimeStateFilePath string `json:"RuntimeStateFilePath,omitempty"`
}

type hcsChipset struct {
	Uefi *hcsUefi `json:"Uefi,omitempty"`
}

type hcsUefi struct {
	BootThis                *hcsUefiBootEntry `json:"BootThis,omitempty"`
	ApplySecureBootTemplate string            `json:"ApplySecureBootTemplate,omitempty"`
	SecureBootTemplateID    string            `json:"SecureBootTemplateId,omitempty"`
}

type hcsUefiBootEntry struct {
	DevicePath string `json:"DevicePath"`
	DiskNumber int32  `json:"DiskNumber"`
	DeviceType string `json:"DeviceType"`
}

type hcsComputeTopology struct {
	Memory    *hcsMemory    `json:"Memory,omitempty"`
	Processor *hcsProcessor `json:"Processor,omitempty"`
}

type hcsMemory struct {
	Backing  string `json:"Backing"`
	SizeInMB uint64 `json:"SizeInMB"`
}

type hcsProcessor struct {
	Count uint32 `json:"Count"`
}

type hcsDevices struct {
	Scsi     map[string]hcsScsi `json:"Scsi,omitempty"`
	HvSocket *hcsHvSocketDevice `json:"HvSocket,omitempty"`
}

type hcsScsi struct {
	Attachments map[string]hcsAttachment `json:"Attachments,omitempty"`
}

type hcsAttachment struct {
	Type string `json:"Type"`
	Path string `json:"Path"`
}

type hcsHvSocketDevice struct {
	HvSocketConfig *hcsHvSocketConfig `json:"HvSocketConfig,omitempty"`
}

type hcsHvSocketConfig struct {
	ServiceTable map[string]hcsHvSocketService `json:"ServiceTable,omitempty"`
}

type hcsHvSocketService struct {
	BindSecurityDescriptor    string `json:"BindSecurityDescriptor,omitempty"`
	ConnectSecurityDescriptor string `json:"ConnectSecurityDescriptor,omitempty"`
}

type hcsIsolationSettings struct {
	IsolationType string `json:"IsolationType,omitempty"`
}

type hcsSecuritySettings struct {
	EnableTpm bool                  `json:"EnableTpm,omitempty"`
	Isolation *hcsIsolationSettings `json:"Isolation,omitempty"`
}

type vmConfigOptions struct {
	ID                   string
	Owner                string
	DiskPath             string
	MemoryMB             uint64
	CPUs                 uint32
	ServiceGUID          string
	SecurityDescriptor   string
	SecureBootTemplate   string
	SecureBootTemplateID string
	EnableTPM            bool
	GuestStateFilePath   string
	RuntimeStateFilePath string
	IsolationType        string
}

func buildVMConfig(o vmConfigOptions) hcsComputeSystem {
	cfg := hcsComputeSystem{
		SchemaVersion:                     hcsVersion{Major: 2, Minor: 4},
		Owner:                             o.Owner,
		ShouldTerminateOnLastHandleClosed: true,
		VirtualMachine: &hcsVirtualMachine{
			Chipset: &hcsChipset{
				Uefi: &hcsUefi{
					BootThis: &hcsUefiBootEntry{
						DevicePath: "Primary disk",
						DiskNumber: 0,
						DeviceType: "ScsiDrive",
					},
					ApplySecureBootTemplate: o.SecureBootTemplate,
					SecureBootTemplateID:    o.SecureBootTemplateID,
				},
			},
			ComputeTopology: &hcsComputeTopology{
				Memory: &hcsMemory{
					Backing:  "Virtual",
					SizeInMB: o.MemoryMB,
				},
				Processor: &hcsProcessor{Count: o.CPUs},
			},
			Devices: &hcsDevices{
				Scsi: map[string]hcsScsi{
					"Primary disk": {
						Attachments: map[string]hcsAttachment{
							"0": {
								Type: "VirtualDisk",
								Path: o.DiskPath,
							},
						},
					},
				},
				HvSocket: &hcsHvSocketDevice{
					HvSocketConfig: &hcsHvSocketConfig{
						ServiceTable: map[string]hcsHvSocketService{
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
	if o.SecureBootTemplate == "Skip" || o.SecureBootTemplate == "" {
		cfg.VirtualMachine.Chipset.Uefi.ApplySecureBootTemplate = "Skip"
		cfg.VirtualMachine.Chipset.Uefi.SecureBootTemplateID = ""
	}
	if o.GuestStateFilePath != "" || o.RuntimeStateFilePath != "" {
		cfg.VirtualMachine.GuestState = &hcsGuestState{
			GuestStateFilePath:   o.GuestStateFilePath,
			RuntimeStateFilePath: o.RuntimeStateFilePath,
		}
	}
	if o.EnableTPM {
		ss := &hcsSecuritySettings{EnableTpm: true}
		if o.IsolationType != "" {
			ss.Isolation = &hcsIsolationSettings{IsolationType: o.IsolationType}
		}
		cfg.VirtualMachine.SecuritySettings = ss
	}
	return cfg
}

func validateVMConfigOptions(o vmConfigOptions) error {
	if o.ID == "" {
		return fmt.Errorf("compute system ID is empty")
	}
	if o.DiskPath == "" {
		return fmt.Errorf("disk path is empty")
	}
	if o.MemoryMB == 0 {
		return fmt.Errorf("memory must be greater than zero")
	}
	if o.CPUs == 0 {
		return fmt.Errorf("CPU count must be greater than zero")
	}
	if o.ServiceGUID == "" {
		return fmt.Errorf("service GUID is empty")
	}
	return nil
}
