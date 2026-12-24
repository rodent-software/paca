//go:build windows

package hcs

import (
	"fmt"
	"strings"

	"rodent.software/paca/internal/hvsocket"
	"rodent.software/paca/internal/hypervisor"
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
	Chipset          *chipset          `json:"Chipset,omitempty"`
	ComputeTopology  *computeTopology  `json:"ComputeTopology,omitempty"`
	Devices          *devices          `json:"Devices,omitempty"`
	GuestState       *guestState       `json:"GuestState,omitempty"`
	SecuritySettings *securitySettings `json:"SecuritySettings,omitempty"`
	RestoreState     *restoreState     `json:"RestoreState,omitempty"`
	Services         *services         `json:"Services,omitempty"`
}

type guestState struct {
	GuestStateFilePath   string `json:"GuestStateFilePath,omitempty"`
	RuntimeStateFilePath string `json:"RuntimeStateFilePath,omitempty"`
}

type securitySettings struct {
	EnableTpm bool               `json:"EnableTpm,omitempty"`
	Isolation *isolationSettings `json:"Isolation,omitempty"`
}

type isolationSettings struct {
	IsolationType string `json:"IsolationType,omitempty"`
}

type restoreState struct {
	SaveStateFilePath string `json:"SaveStateFilePath,omitempty"`
	TemplateSystemID  string `json:"TemplateSystemId,omitempty"`
}

type chipset struct {
	Uefi              *uefi              `json:"Uefi,omitempty"`
	LinuxKernelDirect *linuxKernelDirect `json:"LinuxKernelDirect,omitempty"`
}

type linuxKernelDirect struct {
	KernelFilePath string `json:"KernelFilePath"`
	InitRdPath     string `json:"InitRdPath,omitempty"`
	KernelCmdLine  string `json:"KernelCmdLine,omitempty"`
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
	Backing  string `json:"Backing,omitempty"`
	SizeInMB uint64 `json:"SizeInMB"`
}

type processor struct {
	Count uint32 `json:"Count"`
}

type devices struct {
	Scsi            map[string]scsi           `json:"Scsi,omitempty"`
	NetworkAdapters map[string]networkAdapter `json:"NetworkAdapters,omitempty"`
	HvSocket        *hvSocketDevice           `json:"HvSocket,omitempty"`
	VirtualSmb      *virtualSmb               `json:"VirtualSmb,omitempty"`
	ComPorts        map[string]comPort        `json:"ComPorts,omitempty"`
	Plan9           *plan9Device              `json:"Plan9,omitempty"`
}

type comPort struct {
	NamedPipe string `json:"NamedPipe,omitempty"`
}

type plan9Device struct {
	Shares []plan9Share `json:"Shares,omitempty"`
}

type plan9Share struct {
	Name       string `json:"Name"`
	AccessName string `json:"AccessName"`
	Path       string `json:"Path"`
	Port       int32  `json:"Port"`
	Flags      int32  `json:"Flags,omitempty"`
}

type services struct {
	Shutdown *struct{} `json:"Shutdown,omitempty"`
}

type virtualSmb struct {
	Shares []virtualSmbShare `json:"Shares,omitempty"`
}

type virtualSmbShare struct {
	Name    string                  `json:"Name"`
	Path    string                  `json:"Path"`
	Options *virtualSmbShareOptions `json:"Options,omitempty"`
}

type virtualSmbShareOptions struct {
	ReadOnly bool `json:"ReadOnly,omitempty"`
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
	DefaultBindSecurityDescriptor    string                     `json:"DefaultBindSecurityDescriptor,omitempty"`
	DefaultConnectSecurityDescriptor string                     `json:"DefaultConnectSecurityDescriptor,omitempty"`
	ServiceTable                     map[string]hvSocketService `json:"ServiceTable,omitempty"`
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
	Shares             []hypervisor.Share
	RestoreStatePath   string
	EnableTPM          bool
	GuestStatePath     string
	RuntimeStatePath   string

	// Linux direct-boot fields (HCS Linux guests).
	Linux           bool
	KernelPath      string
	InitramfsPath   string
	KernelCmdline   string
	SerialPipe      string
	ScratchDiskPath string

	// ISO/CD-ROM media on the primary SCSI controller.
	ISOPaths    []string
	BootFromISO bool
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
	if o.Linux {
		if o.KernelPath == "" {
			return fmt.Errorf("Linux kernel path is empty")
		}
		if o.EnableTPM {
			return fmt.Errorf("vTPM is not supported for Linux HCS guests")
		}
	} else {
		if o.DiskPath == "" {
			return fmt.Errorf("disk path is empty")
		}
		if o.ScratchDiskPath != "" {
			return fmt.Errorf("scratch disk is only supported for Linux HCS guests")
		}
	}
	if len(o.ISOPaths) > 0 {
		if o.Linux {
			return fmt.Errorf("ISO media is not supported for Linux HCS guests")
		}
		for index, path := range o.ISOPaths {
			if strings.TrimSpace(path) == "" {
				return fmt.Errorf("ISO media path %d is empty", index+1)
			}
		}
	}
	if o.BootFromISO {
		if o.Linux {
			return fmt.Errorf("BootFromISO is not supported for Linux HCS guests")
		}
		if len(o.ISOPaths) == 0 {
			return fmt.Errorf("BootFromISO requires at least one ISO media path")
		}
		if o.EnableTPM {
			return fmt.Errorf("BootFromISO is not supported with vTPM")
		}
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
	if o.EnableTPM {
		if o.GuestStatePath == "" || o.RuntimeStatePath == "" {
			return fmt.Errorf("vTPM requires both guest state and runtime state files")
		}
	} else if o.GuestStatePath != "" || o.RuntimeStatePath != "" {
		return fmt.Errorf("guest state files require EnableTPM")
	}
	seen := map[string]bool{}
	for _, share := range o.Shares {
		if share.HostPath == "" {
			return fmt.Errorf("virtual smb share path is empty")
		}
		if share.Tag == "" || share.Tag == "." || share.Tag == ".." {
			return fmt.Errorf("virtual smb share name is empty or invalid")
		}
		if strings.ContainsAny(share.Tag, `\/:`+"\x00") {
			return fmt.Errorf("virtual smb share name %q contains invalid characters", share.Tag)
		}
		lower := strings.ToLower(share.Tag)
		if seen[lower] {
			return fmt.Errorf("duplicate virtual smb share name %q", share.Tag)
		}
		seen[lower] = true
	}
	return nil
}

func primaryScsiAttachments(o Options) map[string]attachment {
	attachments := map[string]attachment{
		"0": {Type: "VirtualDisk", Path: o.DiskPath},
	}
	for index, path := range o.ISOPaths {
		attachments[fmt.Sprintf("%d", index+1)] = attachment{Type: "Iso", Path: path}
	}
	return attachments
}

func buildConfig(o Options) computeSystem {
	o.setDefaults()
	if o.Linux {
		return buildLinuxConfig(o)
	}
	cfg := computeSystem{
		SchemaVersion:                     schemaVersion{Major: 2, Minor: 4},
		Owner:                             o.Owner,
		ShouldTerminateOnLastHandleClosed: true,
		VirtualMachine: &virtualMachine{
			Chipset: &chipset{
				Uefi: &uefi{
					ApplySecureBootTemplate: o.SecureBoot,
					SecureBootTemplateID:    o.SecureBootTemplate,
				},
			},
			ComputeTopology: &computeTopology{
				Memory: &memory{
					SizeInMB: o.MemoryMiB,
				},
				Processor: &processor{Count: o.CPUs},
			},
			Devices: &devices{
				Scsi: map[string]scsi{
					"Primary disk": {
						Attachments: primaryScsiAttachments(o),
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
	if !o.EnableTPM {
		bootNumber := int32(0)
		if o.BootFromISO && len(o.ISOPaths) > 0 {
			bootNumber = 1
		}
		cfg.VirtualMachine.Chipset.Uefi.BootThis = &uefiBootEntry{
			DevicePath: "Primary disk",
			DiskNumber: bootNumber,
			DeviceType: "ScsiDrive",
		}
		cfg.VirtualMachine.ComputeTopology.Memory.Backing = "Virtual"
	} else {
		// On Windows 11 build 26300 an HCS vTPM guest fails to start with
		// 0x8007139F when UEFI BootThis and Memory.Backing are both present.
		// Omit both for the vTPM profile; UEFI auto-discovers the disk.
		cfg.VirtualMachine.GuestState = &guestState{
			GuestStateFilePath:   o.GuestStatePath,
			RuntimeStateFilePath: o.RuntimeStatePath,
		}
		cfg.VirtualMachine.SecuritySettings = &securitySettings{
			EnableTpm: true,
			Isolation: &isolationSettings{IsolationType: "GuestStateOnly"},
		}
	}
	if o.SecureBoot == "Skip" {
		cfg.VirtualMachine.Chipset.Uefi.SecureBootTemplateID = ""
	}
	if o.RestoreStatePath != "" {
		cfg.VirtualMachine.RestoreState = &restoreState{SaveStateFilePath: o.RestoreStatePath}
	}
	if o.EndpointID != "" {
		cfg.VirtualMachine.Devices.NetworkAdapters = map[string]networkAdapter{
			"Default": {EndpointID: o.EndpointID, MACAddress: o.MACAddress},
		}
	}
	if len(o.Shares) > 0 {
		smb := &virtualSmb{Shares: make([]virtualSmbShare, 0, len(o.Shares))}
		for _, share := range o.Shares {
			smb.Shares = append(smb.Shares, virtualSmbShare{
				Name:    share.Tag,
				Path:    share.HostPath,
				Options: &virtualSmbShareOptions{ReadOnly: share.ReadOnly},
			})
		}
		cfg.VirtualMachine.Devices.VirtualSmb = smb
	}
	return cfg
}

func buildLinuxConfig(o Options) computeSystem {
	if o.SecurityDescriptor == "" {
		o.SecurityDescriptor = defaultSecurityDescriptor
	}
	devices := &devices{
		HvSocket: &hvSocketDevice{
			HvSocketConfig: &hvSocketConfig{
				DefaultBindSecurityDescriptor:    o.SecurityDescriptor,
				DefaultConnectSecurityDescriptor: o.SecurityDescriptor,
				ServiceTable:                     map[string]hvSocketService{},
			},
		},
	}
	if o.SerialPipe != "" {
		devices.ComPorts = map[string]comPort{"0": {NamedPipe: o.SerialPipe}}
	}
	if len(o.Shares) > 0 {
		plan9 := &plan9Device{Shares: make([]plan9Share, 0, len(o.Shares))}
		for index, share := range o.Shares {
			plan9.Shares = append(plan9.Shares, plan9Share{
				Name:       share.Tag,
				AccessName: share.Tag,
				Path:       share.HostPath,
				Port:       int32(50001 + index),
				Flags:      4 | 8, // LinuxMetadata | CaseSensitive
			})
		}
		devices.Plan9 = plan9
	}
	if o.EndpointID != "" {
		devices.NetworkAdapters = map[string]networkAdapter{
			"Default": {EndpointID: o.EndpointID, MACAddress: o.MACAddress},
		}
	}
	if o.ScratchDiskPath != "" {
		devices.Scsi = map[string]scsi{
			"Scratch disk": {
				Attachments: map[string]attachment{
					"0": {Type: "VirtualDisk", Path: o.ScratchDiskPath},
				},
			},
		}
	}
	return computeSystem{
		SchemaVersion:                     schemaVersion{Major: 2, Minor: 5},
		Owner:                             o.Owner,
		ShouldTerminateOnLastHandleClosed: true,
		VirtualMachine: &virtualMachine{
			Chipset: &chipset{LinuxKernelDirect: &linuxKernelDirect{
				KernelFilePath: o.KernelPath,
				InitRdPath:     o.InitramfsPath,
				KernelCmdLine:  o.KernelCmdline,
			}},
			ComputeTopology: &computeTopology{
				Memory:    &memory{Backing: "Virtual", SizeInMB: o.MemoryMiB},
				Processor: &processor{Count: o.CPUs},
			},
			Devices:  devices,
			Services: &services{Shutdown: &struct{}{}},
		},
	}
}
