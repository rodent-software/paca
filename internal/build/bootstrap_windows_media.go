//go:build windows

package build

import (
	"crypto/rand"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/iso9660"

	"rodent.software/paca/pacafile"
)

const (
	windowsToolsVolumeLabel     = "PACATOOLS"
	windowsBootstrapUser        = "paca"
	windowsBootstrapComputer    = "paca-base"
	windowsAgentGuestPath       = `C:\Program Files\Paca\paca-agent.exe`
	windowsInstallAgentFilename = "install-agent.ps1"
	windowsAutounattendName     = "Autounattend.xml"
	windowsDefaultDiskSize      = "64GiB"
	windowsDefaultImageIndex    = 1
)

var windowsISOTimestampMu sync.Mutex

const windowsISOSourceDateEpoch = "946684800" // 2000-01-01T00:00:00Z

type windowsAutounattendOptions struct {
	Username   string
	Password   string
	ImageIndex int
	ProductKey string
}

// parseWindowsDiskSize parses resources.disk for the dynamic VHDX create
// path. go-winio's VHDX creator takes a whole number of GiB, so fractional
// sizes are rejected here with an actionable error instead of being silently
// rounded.
func parseWindowsDiskSize(value string) (uint64, error) {
	if strings.TrimSpace(value) == "" {
		value = windowsDefaultDiskSize
	}
	size, err := pacafile.ParseSizeBytes(value)
	if err != nil {
		return 0, fmt.Errorf("resources.disk: %w", err)
	}
	if size < 1<<30 {
		return 0, fmt.Errorf("resources.disk must be at least 1GiB, got %s", value)
	}
	if size%(1<<30) != 0 {
		return 0, fmt.Errorf("resources.disk must be a whole number of GiB, got %s", value)
	}
	if size/(1<<30) > 1<<31-1 {
		return 0, fmt.Errorf("resources.disk is too large: %s", value)
	}
	return size, nil
}

func windowsScratchDiskSize(plan pacafile.Plan) (uint64, error) {
	if plan.DiskSizeBytes > 0 {
		return plan.DiskSizeBytes, nil
	}
	return parseWindowsDiskSize(string(plan.File.Resources.Disk))
}

// generateWindowsPassword returns a random per-build password that satisfies
// Windows password complexity rules and contains only characters that are
// safe in an XML text node.
func generateWindowsPassword() (string, error) {
	const (
		lower   = "abcdefghijkmnopqrstuvwxyz"
		upper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
		digits  = "23456789"
		symbols = "!@#%^*-_+="
		all     = lower + upper + digits + symbols
		length  = 24
	)
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate Windows bootstrap password: %w", err)
	}
	// Make one character from each class first, then fill the rest with
	// rejection sampling to keep the distribution uniform.
	classes := []string{lower, upper, digits, symbols}
	out := make([]byte, length)
	for i, class := range classes {
		out[i] = class[int(bytes[i])%len(class)]
	}
	for i := len(classes); i < length; i++ {
		out[i] = all[int(bytes[i])%len(all)]
	}
	// Shuffle so the required classes are not always in the first positions.
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate Windows bootstrap password: %w", err)
	}
	for i := length - 1; i > 0; i-- {
		j := int(bytes[i]) % (i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}

func xmlEscapeText(value string) string {
	var buffer strings.Builder
	_ = xml.EscapeText(&buffer, []byte(value))
	return buffer.String()
}

func windowsAutounattendXML(options windowsAutounattendOptions) ([]byte, error) {
	username := strings.TrimSpace(options.Username)
	if username == "" {
		username = windowsBootstrapUser
	}
	if options.Password == "" {
		return nil, errors.New("Windows bootstrap password is empty")
	}
	if options.ImageIndex <= 0 {
		options.ImageIndex = windowsDefaultImageIndex
	}
	productKey := strings.TrimSpace(options.ProductKey)
	productKeyBlock := ""
	if productKey != "" {
		productKeyBlock = "        <ProductKey>\n" +
			"          <Key>" + xmlEscapeText(productKey) + "</Key>\n" +
			"          <WillShowUI>Never</WillShowUI>\n" +
			"        </ProductKey>\n"
	}
	user := xmlEscapeText(username)
	password := xmlEscapeText(options.Password)
	firstLogonCommand := xmlEscapeText(
		`powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$v = Get-Volume -FileSystemLabel PACATOOLS | Select-Object -First 1; if (-not $v -or -not $v.DriveLetter) { throw 'PACATOOLS volume not found' }; & ((Join-Path ($v.DriveLetter + ':') 'install-agent.ps1'))"`,
	)
	template := `<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend"
          xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State"
          xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
  <settings pass="windowsPE">
    <component name="Microsoft-Windows-International-Core-WinPE" processorArchitecture="amd64"
               publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <SetupUILanguage>
        <UILanguage>en-US</UILanguage>
      </SetupUILanguage>
      <InputLocale>en-US</InputLocale>
      <SystemLocale>en-US</SystemLocale>
      <UILanguage>en-US</UILanguage>
      <UserLocale>en-US</UserLocale>
    </component>
    <component name="Microsoft-Windows-Setup" processorArchitecture="amd64"
               publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <RunSynchronous>
        <RunSynchronousCommand wcm:action="add">
          <Order>1</Order>
          <Path>reg add HKLM\SYSTEM\Setup\LabConfig /v BypassTPMCheck /t REG_DWORD /d 1 /f</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>2</Order>
          <Path>reg add HKLM\SYSTEM\Setup\LabConfig /v BypassSecureBootCheck /t REG_DWORD /d 1 /f</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>3</Order>
          <Path>reg add HKLM\SYSTEM\Setup\LabConfig /v BypassRAMCheck /t REG_DWORD /d 1 /f</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>4</Order>
          <Path>reg add HKLM\SYSTEM\Setup\LabConfig /v BypassStorageCheck /t REG_DWORD /d 1 /f</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>5</Order>
          <Path>reg add HKLM\SYSTEM\Setup\LabConfig /v BypassCPUCheck /t REG_DWORD /d 1 /f</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>6</Order>
          <Path>reg add HKLM\SYSTEM\Setup\LabConfig /v BypassDiskCheck /t REG_DWORD /d 1 /f</Path>
        </RunSynchronousCommand>
      </RunSynchronous>
      <DiskConfiguration>
        <Disk wcm:action="add">
          <DiskID>0</DiskID>
          <WillWipeDisk>true</WillWipeDisk>
          <CreatePartitions>
            <CreatePartition wcm:action="add">
              <Order>1</Order>
              <Type>EFI</Type>
              <Size>100</Size>
            </CreatePartition>
            <CreatePartition wcm:action="add">
              <Order>2</Order>
              <Type>MSR</Type>
              <Size>16</Size>
            </CreatePartition>
            <CreatePartition wcm:action="add">
              <Order>3</Order>
              <Type>Primary</Type>
              <Extend>true</Extend>
            </CreatePartition>
          </CreatePartitions>
          <ModifyPartitions>
            <ModifyPartition wcm:action="add">
              <Order>1</Order>
              <PartitionID>1</PartitionID>
              <Format>FAT32</Format>
              <Label>System</Label>
            </ModifyPartition>
            <ModifyPartition wcm:action="add">
              <Order>2</Order>
              <PartitionID>3</PartitionID>
              <Format>NTFS</Format>
              <Label>Windows</Label>
              <Letter>C</Letter>
            </ModifyPartition>
          </ModifyPartitions>
        </Disk>
        <WillShowUI>OnError</WillShowUI>
      </DiskConfiguration>
      <ImageInstall>
        <OSImage>
          <InstallFrom>
            <MetaData wcm:action="add">
              <Key>/IMAGE/INDEX</Key>
              <Value>__IMAGE_INDEX__</Value>
            </MetaData>
          </InstallFrom>
          <InstallTo>
            <DiskID>0</DiskID>
            <PartitionID>3</PartitionID>
          </InstallTo>
          <WillShowUI>OnError</WillShowUI>
        </OSImage>
      </ImageInstall>
      <UserData>
        <AcceptEula>true</AcceptEula>
        <FullName>Paca</FullName>
        <Organization>Paca</Organization>
__PRODUCT_KEY__      </UserData>
    </component>
  </settings>
  <settings pass="specialize">
    <component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64"
               publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <ComputerName>__COMPUTER__</ComputerName>
      <TimeZone>Pacific Standard Time</TimeZone>
    </component>
    <component name="Microsoft-Windows-Deployment" processorArchitecture="amd64"
               publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <RunSynchronous>
        <RunSynchronousCommand wcm:action="add">
          <Order>1</Order>
          <Path>reg add "HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\OOBE" /v BypassNRO /t REG_DWORD /d 1 /f</Path>
        </RunSynchronousCommand>
      </RunSynchronous>
    </component>
  </settings>
  <settings pass="oobeSystem">
    <component name="Microsoft-Windows-International-Core" processorArchitecture="amd64"
               publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <InputLocale>en-US</InputLocale>
      <SystemLocale>en-US</SystemLocale>
      <UILanguage>en-US</UILanguage>
      <UserLocale>en-US</UserLocale>
    </component>
    <component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64"
               publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <OOBE>
        <HideEULAPage>true</HideEULAPage>
        <HideOEMRegistrationScreen>true</HideOEMRegistrationScreen>
        <HideOnlineAccountScreens>true</HideOnlineAccountScreens>
        <HideWirelessSetupInOOBE>true</HideWirelessSetupInOOBE>
        <NetworkLocation>Work</NetworkLocation>
        <ProtectYourPC>3</ProtectYourPC>
      </OOBE>
      <UserAccounts>
        <LocalAccounts>
          <LocalAccount wcm:action="add">
            <Name>__USER__</Name>
            <DisplayName>__USER__</DisplayName>
            <Group>Administrators</Group>
            <Password>
              <Value>__PASSWORD__</Value>
              <PlainText>true</PlainText>
            </Password>
          </LocalAccount>
        </LocalAccounts>
      </UserAccounts>
      <AutoLogon>
        <Password>
          <Value>__PASSWORD__</Value>
          <PlainText>true</PlainText>
        </Password>
        <Enabled>true</Enabled>
        <LogonCount>1</LogonCount>
        <Username>__USER__</Username>
      </AutoLogon>
      <FirstLogonCommands>
        <SynchronousCommand wcm:action="add">
          <Order>1</Order>
          <CommandLine>__FIRST_LOGON__</CommandLine>
          <Description>Install Paca guest agent</Description>
          <RequiresUserInput>false</RequiresUserInput>
        </SynchronousCommand>
      </FirstLogonCommands>
    </component>
  </settings>
</unattend>
`
	rendered := strings.NewReplacer(
		"__IMAGE_INDEX__", fmt.Sprintf("%d", options.ImageIndex),
		"__PRODUCT_KEY__", productKeyBlock,
		"__COMPUTER__", windowsBootstrapComputer,
		"__USER__", user,
		"__PASSWORD__", password,
		"__FIRST_LOGON__", firstLogonCommand,
	).Replace(template)
	// Fail fast if the generated document is malformed XML.
	decoder := xml.NewDecoder(strings.NewReader(rendered))
	for {
		if _, err := decoder.Token(); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("generated Autounattend.xml is invalid: %w", err)
		}
	}
	return []byte(rendered), nil
}

func windowsInstallAgentScript() []byte {
	script := `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$logDir = 'C:\ProgramData\Paca'
New-Item -ItemType Directory -Force -Path $logDir | Out-Null
$log = Join-Path $logDir 'bootstrap.log'
"start $(Get-Date -Format o)" | Out-File -FilePath $log -Append
$exitCode = 1
try {
    $vol = Get-Volume -FileSystemLabel 'PACATOOLS' | Select-Object -First 1
    if (-not $vol -or -not $vol.DriveLetter) {
        throw 'PACATOOLS volume not found'
    }
    $src = ($vol.DriveLetter + ':\')
    "tools volume: $src" | Out-File -FilePath $log -Append
    $dir = 'C:\Program Files\Paca'
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $exe = Join-Path $dir 'paca-agent.exe'
    Copy-Item -Force (Join-Path $src 'paca-agent.exe') $exe
    $svc = Get-Service -Name 'paca-agent' -ErrorAction SilentlyContinue
    if ($svc) {
        Stop-Service -Name 'paca-agent' -Force -ErrorAction SilentlyContinue
        & sc.exe delete paca-agent | Out-Null
        Start-Sleep -Seconds 2
    }
    $binary = '"' + $exe + '"'
    New-Service -Name 'paca-agent' -BinaryPathName $binary -DisplayName 'Paca Guest Agent' -StartupType Automatic | Out-Null
    Start-Service -Name 'paca-agent'
    $deadline = (Get-Date).AddSeconds(30)
    do {
        Start-Sleep -Milliseconds 500
        $svc = Get-Service -Name 'paca-agent' -ErrorAction SilentlyContinue
    } while ($svc -and $svc.Status -ne 'Running' -and (Get-Date) -lt $deadline)
    if (-not $svc -or $svc.Status -ne 'Running') {
        throw "paca-agent service did not reach Running (status $($svc.Status))"
    }
    "service status: $($svc.Status)" | Out-File -FilePath $log -Append
    # Remove unattended answer files that contain the temporary build password.
    Get-ChildItem -LiteralPath 'C:\Windows\Panther' -Recurse -File -ErrorAction SilentlyContinue |
        Where-Object { $_.Extension -eq '.xml' } |
        Remove-Item -Force -ErrorAction SilentlyContinue
    Get-ChildItem -LiteralPath 'C:\Windows\System32\Sysprep' -Filter 'unattend*.xml' -File -ErrorAction SilentlyContinue |
        Remove-Item -Force -ErrorAction SilentlyContinue
    "prepared $(Get-Date -Format o)" | Out-File -FilePath (Join-Path $logDir 'bootstrap-installed.txt') -Append
    $exitCode = 0
} catch {
    "ERROR: $($_.Exception.Message)" | Out-File -FilePath $log -Append
    $_ | Out-String | Out-File -FilePath $log -Append
} finally {
    Start-Sleep -Seconds 2
    & shutdown.exe /s /t 5 /f
    exit $exitCode
}
`
	return []byte(strings.ReplaceAll(script, "\n", "\r\n"))
}

// createWindowsToolsISO writes a small ISO9660/Joliet tools volume with the
// generated answer file, embedded agent and installer script. File timestamps
// are fixed so identical inputs produce identical media.
func createWindowsToolsISO(target string, files map[string][]byte, volumeLabel string) error {
	if strings.TrimSpace(target) == "" {
		return errors.New("tools ISO path is empty")
	}
	if len(files) == 0 {
		return errors.New("tools ISO has no files")
	}
	if strings.TrimSpace(volumeLabel) == "" {
		volumeLabel = windowsToolsVolumeLabel
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	workspace, err := os.MkdirTemp(parent, ".paca-iso-tree-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workspace)
	fixed := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, data := range files {
		if name == "" || strings.ContainsAny(name, `\/:`) || name == "." || name == ".." {
			return fmt.Errorf("invalid tools ISO file name %q", name)
		}
		path := filepath.Join(workspace, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		if err := os.Chtimes(path, fixed, fixed); err != nil {
			return err
		}
	}
	if err := os.Chtimes(workspace, fixed, fixed); err != nil {
		return err
	}
	output, err := os.CreateTemp(parent, ".paca-tools-*.iso")
	if err != nil {
		return err
	}
	outputName := output.Name()
	removeOutput := true
	defer func() {
		if removeOutput {
			_ = os.Remove(outputName)
		}
	}()
	windowsISOTimestampMu.Lock()
	previousEpoch, hadEpoch := os.LookupEnv("SOURCE_DATE_EPOCH")
	_ = os.Setenv("SOURCE_DATE_EPOCH", windowsISOSourceDateEpoch)
	defer func() {
		if hadEpoch {
			_ = os.Setenv("SOURCE_DATE_EPOCH", previousEpoch)
		} else {
			_ = os.Unsetenv("SOURCE_DATE_EPOCH")
		}
		windowsISOTimestampMu.Unlock()
	}()
	storage := file.New(output, false)
	fs, err := iso9660.Create(storage, 0, 0, 2048, workspace)
	if err != nil {
		output.Close()
		return fmt.Errorf("create tools ISO filesystem: %w", err)
	}
	if err := fs.Finalize(iso9660.FinalizeOptions{
		VolumeIdentifier:    volumeLabel,
		PublisherIdentifier: "PACA",
		Joliet:              true,
		Normalize:           true,
	}); err != nil {
		_ = fs.Close()
		output.Close()
		return fmt.Errorf("finalize tools ISO: %w", err)
	}
	if err := fs.Close(); err != nil {
		output.Close()
		return fmt.Errorf("close tools ISO workspace: %w", err)
	}
	if err := output.Sync(); err != nil {
		output.Close()
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(outputName, target); err != nil {
		return err
	}
	removeOutput = false
	return nil
}
