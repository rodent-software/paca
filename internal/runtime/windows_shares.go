//go:build windows

package runtime

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// validateWindowsShares checks the host paths and guest mount paths before a
// VM is created. HCS exposes each share to the guest by its tag only.
func validateWindowsShares(shares []run.Share) ([]run.Share, error) {
	if len(shares) == 0 {
		return nil, nil
	}
	normalized := make([]run.Share, 0, len(shares))
	seenTags := map[string]bool{}
	seenMounts := map[string]bool{}
	for index, share := range shares {
		if share.HostPath == "" {
			return nil, fmt.Errorf("share %d: host path is required", index+1)
		}
		if !isWindowsDriveAbsolute(share.HostPath) {
			return nil, fmt.Errorf("share host path must be an absolute Windows drive path such as C:\\dir: %s", share.HostPath)
		}
		host, err := filepath.Abs(share.HostPath)
		if err != nil {
			return nil, fmt.Errorf("share %s: %w", share.HostPath, err)
		}
		host = filepath.Clean(host)
		info, err := os.Stat(host)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("share path is not a directory: %s", share.HostPath)
		}
		if !isWindowsDriveAbsolute(host) {
			return nil, fmt.Errorf("share host path must be on a local drive: %s", share.HostPath)
		}
		share.HostPath = host
		share.Tag = strings.TrimSpace(share.Tag)
		if share.Tag == "" {
			share.Tag = sanitizeWindowsShareTag(filepath.Base(host))
		}
		if !validWindowsShareTag(share.Tag) {
			return nil, fmt.Errorf("share tag %q must contain only letters, digits, '.', '_' or '-'", share.Tag)
		}
		key := strings.ToLower(share.Tag)
		if seenTags[key] {
			return nil, fmt.Errorf("duplicate share tag %q", share.Tag)
		}
		seenTags[key] = true
		if share.MountPoint == "" {
			if len(normalized) == 0 {
				share.MountPoint = `C:\workspace`
			} else {
				share.MountPoint = `C:\paca\` + share.Tag
			}
		}
		share.MountPoint, err = normalizeWindowsMountPoint(share.MountPoint)
		if err != nil {
			return nil, fmt.Errorf("share %s: %w", share.Tag, err)
		}
		mountKey := strings.ToLower(share.MountPoint)
		if seenMounts[mountKey] {
			return nil, fmt.Errorf("duplicate guest mount path %s", share.MountPoint)
		}
		seenMounts[mountKey] = true
		normalized = append(normalized, share)
	}
	return normalized, nil
}

func isWindowsDriveAbsolute(path string) bool {
	return len(path) >= 3 && ((path[0] >= 'a' && path[0] <= 'z') || (path[0] >= 'A' && path[0] <= 'Z')) &&
		path[1] == ':' && (path[2] == '\\' || path[2] == '/')
}

func normalizeWindowsMountPoint(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !isWindowsDriveAbsolute(value) {
		return "", fmt.Errorf("guest mount path must be an absolute drive path such as C:\\workspace: %s", value)
	}
	cleaned := filepath.Clean(value)
	if len(cleaned) <= 3 {
		return "", fmt.Errorf("guest mount path must not be a drive root: %s", value)
	}
	// Keep the drive letter's case and use backslashes.
	return strings.ToUpper(cleaned[:1]) + cleaned[1:], nil
}

func sanitizeWindowsShareTag(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "share"
	}
	return out
}

func validWindowsShareTag(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > 64 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func windowsHypervisorShares(shares []run.Share) []hypervisor.Share {
	out := make([]hypervisor.Share, 0, len(shares))
	for _, share := range shares {
		out = append(out, hypervisor.Share{HostPath: share.HostPath, Tag: share.Tag, ReadOnly: share.ReadOnly})
	}
	return out
}

func configureWindowsGuestShares(machine hypervisor.Machine, agentPort uint32, shares []run.Share, timeout time.Duration) error {
	if len(shares) == 0 {
		return nil
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	script, err := windowsGuestSharesScript(shares)
	if err != nil {
		return err
	}
	guestPath := fmt.Sprintf("C:\\Windows\\Temp\\paca-shares-%d.ps1", time.Now().UnixNano())
	if err := windowsWriteGuestScript(machine, agentPort, guestPath, script, timeout); err != nil {
		return fmt.Errorf("write guest share script: %w", err)
	}
	defer windowsDeleteGuestFile(machine, agentPort, guestPath)
	var stdout, stderr strings.Builder
	status, err := windowsGuestExec(machine, agentPort, protocol.ExecRequest{Command: []string{
		"powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-File", guestPath,
	}}, guest.ExecOptions{
		Timeout:  timeout,
		OnStdout: func(data []byte) { stdout.Write(data) },
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	if err != nil {
		return fmt.Errorf("mount guest shares: %w", err)
	}
	if status != 0 {
		message := strings.TrimSpace(stdout.String() + " " + stderr.String())
		if message == "" {
			message = "no output"
		}
		return fmt.Errorf("mount guest shares failed with status %d: %s", status, message)
	}
	return nil
}

func windowsGuestExec(machine hypervisor.Machine, agentPort uint32, request protocol.ExecRequest, options guest.ExecOptions) (int32, error) {
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	conn, err := machine.AgentConn(ctx, agentPort, timeout)
	if err != nil {
		return 0, err
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		_ = conn.Close()
		return 0, err
	}
	defer client.Close()
	return client.Exec(request, options)
}

func windowsDeleteGuestFile(machine hypervisor.Machine, agentPort uint32, guestPath string) {
	_, _ = windowsGuestExec(machine, agentPort, protocol.ExecRequest{Command: []string{
		"powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", "Remove-Item -LiteralPath '" + windowsPSQuote(guestPath) + "' -Force -ErrorAction SilentlyContinue",
	}}, guest.ExecOptions{Timeout: 10 * time.Second})
}

func windowsWriteGuestScript(machine hypervisor.Machine, agentPort uint32, guestPath, script string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	conn, err := machine.AgentConn(ctx, agentPort, timeout)
	if err != nil {
		return err
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()
	request := protocol.ExecRequest{
		Command: []string{
			"powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
			"-Command", "$p = '" + windowsPSQuote(guestPath) + "'; $t = [Console]::In.ReadToEnd(); [IO.File]::WriteAllText($p, $t, (New-Object Text.UTF8Encoding($false)))",
		},
		Stdin: true,
	}
	stdinDone := make(chan error, 1)
	stdinStarted := false
	var stdout, stderr strings.Builder
	status, err := client.Exec(request, guest.ExecOptions{
		StdinOpen: true,
		Timeout:   timeout,
		OnExecSent: func() {
			stdinStarted = true
			go func() {
				stdinDone <- client.CopyStdin(strings.NewReader(script))
			}()
		},
		OnStdout: func(data []byte) { stdout.Write(data) },
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	var stdinErr error
	if stdinStarted {
		select {
		case stdinErr = <-stdinDone:
		case <-time.After(5 * time.Second):
		}
	}
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("status %d: %s %s", status, strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()))
	}
	if stdinErr != nil && !strings.Contains(stdinErr.Error(), "closed") {
		return stdinErr
	}
	return nil
}

type windowsGuestShareSpec struct {
	Tag       string `json:"tag"`
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly"`
}

func windowsGuestSharesScript(shares []run.Share) (string, error) {
	specs := make([]windowsGuestShareSpec, 0, len(shares))
	for _, share := range shares {
		specs = append(specs, windowsGuestShareSpec{
			Tag:       share.Tag,
			MountPath: share.MountPoint,
			ReadOnly:  share.ReadOnly,
		})
	}
	encoded, err := json.Marshal(specs)
	if err != nil {
		return "", err
	}
	sharesBase64 := base64.StdEncoding.EncodeToString(encoded)
	mountPaths := make([]string, 0, len(shares))
	for _, share := range shares {
		mountPaths = append(mountPaths, share.MountPoint)
	}
	keepaliveEncoded := windowsPowershellEncoded(windowsShareKeepaliveScript(mountPaths))
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$shares = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('%s')) | ConvertFrom-Json
if (-not $shares) { exit 0 }
$svc = Get-Service -Name LanmanWorkstation -ErrorAction Stop
if ($svc.Status -ne 'Running') {
  Start-Service -Name LanmanWorkstation -ErrorAction Stop
  $svc.WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
}
Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;

public static class PacaVsmb {
  const uint SYNCHRONIZE = 0x00100000;
  const uint FILE_LIST_DIRECTORY = 1;
  const uint FILE_TRAVERSE = 0x20;
  const uint FILE_READ_ATTRIBUTES = 0x80;
  const uint FILE_SHARE_ALL = 7;
  const uint OPEN_EXISTING = 3;
  const uint FILE_FLAG_BACKUP_SEMANTICS = 0x02000000;
  static readonly IntPtr InvalidHandle = new IntPtr(-1);
  const string Guid = "{dcc079ae-60ba-4d07-847c-3493609c0870}";

  [StructLayout(LayoutKind.Sequential)]
  struct IO_STATUS_BLOCK { public IntPtr Status; public IntPtr Information; }
  [StructLayout(LayoutKind.Sequential)]
  struct LUID { public uint LowPart; public int HighPart; }
  [StructLayout(LayoutKind.Sequential)]
  struct LUID_AND_ATTRIBUTES { public LUID Luid; public uint Attributes; }
  [StructLayout(LayoutKind.Sequential)]
  struct TOKEN_PRIVILEGES { public uint PrivilegeCount; public LUID_AND_ATTRIBUTES Privileges; }

  [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
  static extern IntPtr CreateFileW(string name, uint access, uint share, IntPtr sa, uint creation, uint flags, IntPtr template);
  [DllImport("kernel32.dll", SetLastError=true)]
  static extern bool CloseHandle(IntPtr handle);
  [DllImport("kernel32.dll", SetLastError=true)]
  static extern IntPtr CreateEventW(IntPtr sa, bool manual, bool initial, string name);
  [DllImport("kernel32.dll", SetLastError=true)]
  static extern uint WaitForSingleObject(IntPtr handle, uint ms);
  [DllImport("kernel32.dll")]
  static extern IntPtr GetCurrentProcess();
  [DllImport("advapi32.dll", SetLastError=true)]
  static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);
  [DllImport("advapi32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
  static extern bool LookupPrivilegeValueW(string system, string name, out LUID luid);
  [DllImport("advapi32.dll", SetLastError=true)]
  static extern bool AdjustTokenPrivileges(IntPtr token, bool disableAll, ref TOKEN_PRIVILEGES state, uint length, IntPtr previous, IntPtr returned);
  [DllImport("ntdll.dll")]
  static extern uint NtFsControlFile(IntPtr handle, IntPtr evt, IntPtr apc, IntPtr apcCtx, out IO_STATUS_BLOCK iosb, uint code, byte[] input, uint inputLen, IntPtr output, uint outputLen);
  [DllImport("bindfltapi.dll", CharSet=CharSet.Unicode)]
  static extern int BfSetupFilter(IntPtr job, uint flags, string path, string target, IntPtr partition, IntPtr relative);
  [DllImport("bindfltapi.dll", CharSet=CharSet.Unicode)]
  static extern int BfRemoveMapping(IntPtr job, string path);

  static void Check(bool ok, string what) {
    if (!ok) throw new Win32Exception(Marshal.GetLastWin32Error(), what);
  }
  static IntPtr Open(string path, uint access, uint flags) {
    IntPtr h = CreateFileW(path, access, FILE_SHARE_ALL, IntPtr.Zero, OPEN_EXISTING, flags, IntPtr.Zero);
    if (h == InvalidHandle) throw new Win32Exception(Marshal.GetLastWin32Error(), path);
    return h;
  }
  static void PutU16(byte[] b, int offset, ushort value) { b[offset] = (byte)value; b[offset+1] = (byte)(value >> 8); }
  static void PutU32(byte[] b, int offset, uint value) { b[offset] = (byte)value; b[offset+1] = (byte)(value >> 8); b[offset+2] = (byte)(value >> 16); b[offset+3] = (byte)(value >> 24); }
  static void Fsctl(IntPtr handle, uint code, byte[] input) {
    IntPtr evt = CreateEventW(IntPtr.Zero, true, false, null);
    if (evt == IntPtr.Zero) throw new Win32Exception(Marshal.GetLastWin32Error(), "CreateEvent");
    try {
      IO_STATUS_BLOCK iosb;
      uint status = NtFsControlFile(handle, evt, IntPtr.Zero, IntPtr.Zero, out iosb, code, input, (uint)input.Length, IntPtr.Zero, 0);
      if (status == 0x103) {
        uint wait = WaitForSingleObject(evt, 0xffffffff);
        if (wait != 0) throw new Exception("FSCTL wait failed: " + wait);
        status = (uint)iosb.Status.ToInt64();
      }
      if (status != 0 && status != 0xc0000035) throw new Exception("FSCTL 0x" + code.ToString("X8") + " NTSTATUS 0x" + status.ToString("X8"));
    } finally { CloseHandle(evt); }
  }
  static void EnablePrivilege() {
    IntPtr token;
    Check(OpenProcessToken(GetCurrentProcess(), 0x28, out token), "OpenProcessToken");
    try {
      LUID luid;
      Check(LookupPrivilegeValueW(null, "SeLoadDriverPrivilege", out luid), "LookupPrivilegeValue");
      TOKEN_PRIVILEGES tp = new TOKEN_PRIVILEGES();
      tp.PrivilegeCount = 1;
      tp.Privileges.Luid = luid;
      tp.Privileges.Attributes = 2;
      Check(AdjustTokenPrivileges(token, false, ref tp, 0, IntPtr.Zero, IntPtr.Zero), "AdjustTokenPrivileges");
    } finally { CloseHandle(token); }
  }
  public static IntPtr Init() {
    EnablePrivilege();
    byte[] name1 = Encoding.Unicode.GetBytes("\\Device\\vmsmb");
    byte[] b1 = new byte[120 + name1.Length];
    PutU32(b1, 0, 120); PutU32(b1, 4, 30); PutU32(b1, 8, 3); PutU16(b1, 12, 0x1e);
    b1[80] = 0x1f; PutU32(b1, 84, 55); PutU32(b1, 88, 10); PutU32(b1, 92, 30); PutU32(b1, 96, 30);
    b1[116] = 1; PutU16(b1, 118, (ushort)name1.Length);
    Buffer.BlockCopy(name1, 0, b1, 120, name1.Length);
    IntPtr rdr = Open("\\\\?\\GLOBALROOT\\Device\\LanmanRedirector", SYNCHRONIZE | FILE_LIST_DIRECTORY | FILE_TRAVERSE, 0);
    try { Fsctl(rdr, 0x001403a0, b1); } finally { CloseHandle(rdr); }
    byte[] name2 = Encoding.Unicode.GetBytes("\\Device\\VMBus\\{4d12e519-17a0-4ae4-8eaa-5270fc6abdb7}-{dcc079ae-60ba-4d07-847c-3493609c0870}-0000");
    byte[] b2 = new byte[12 + name2.Length];
    PutU16(b2, 0, 16); PutU32(b2, 4, 2); PutU32(b2, 8, (uint)name2.Length);
    Buffer.BlockCopy(name2, 0, b2, 12, name2.Length);
    IntPtr dev = Open("\\\\?\\GLOBALROOT\\Device\\vmsmb", SYNCHRONIZE | FILE_LIST_DIRECTORY | FILE_TRAVERSE, 0);
    try { Fsctl(dev, 0x001401b0, b2); }
    catch { CloseHandle(dev); throw; }
    return dev;
  }
  public static void CheckShare(string name) {
    IntPtr h = Open("\\\\?\\GLOBALROOT\\Device\\vmsmb\\VSMB-" + Guid + "\\" + name, FILE_READ_ATTRIBUTES, FILE_FLAG_BACKUP_SEMANTICS);
    CloseHandle(h);
  }
  public static void Bind(string path, string name) {
    IntPtr hr = new IntPtr(BfSetupFilter(IntPtr.Zero, 0x20, path, "\\\\?\\GLOBALROOT\\Device\\vmsmb\\VSMB-" + Guid + "\\" + name, IntPtr.Zero, IntPtr.Zero));
    if (hr.ToInt32() < 0) throw new Exception("BfSetupFilter HRESULT 0x" + hr.ToInt32().ToString("X8"));
  }
  public static void Unbind(string path) {
    int hr = BfRemoveMapping(IntPtr.Zero, path);
    if (hr < 0) throw new Exception("BfRemoveMapping HRESULT 0x" + hr.ToString("X8"));
  }
  public static void Close(IntPtr handle) { if (handle != IntPtr.Zero && handle != InvalidHandle) CloseHandle(handle); }
}
'@
$device = [PacaVsmb]::Init()
$mounted = New-Object System.Collections.ArrayList
$created = New-Object System.Collections.ArrayList
try {
  foreach ($share in $shares) {
    $path = $share.mountPath
    $tag = $share.tag
    [PacaVsmb]::CheckShare($tag)
    $exists = [IO.Directory]::Exists($path)
    if ($exists) {
      $entries = [IO.Directory]::GetFileSystemEntries($path)
      if ($entries.Length -ne 0) { throw "guest mount path $path must be empty" }
    } else {
      [IO.Directory]::CreateDirectory($path) | Out-Null
      [void]$created.Add($path)
    }
    [PacaVsmb]::Bind($path, $tag)
    [void]$mounted.Add($path)
    $mode = ''
    if ($share.readOnly) { $mode = ' (read-only)' }
    Write-Output ("mounted share " + $tag + $mode + " at " + $path)
  }
  Start-Process -FilePath 'powershell.exe' -WindowStyle Hidden -ArgumentList '-NoProfile','-NonInteractive','-EncodedCommand','%s' | Out-Null
  Write-Output ("ready with " + $mounted.Count + " share(s)")
} catch {
  for ($i = $mounted.Count - 1; $i -ge 0; $i--) {
    try { [PacaVsmb]::Unbind($mounted[$i]) } catch {}
  }
  for ($i = $created.Count - 1; $i -ge 0; $i--) {
    try { [IO.Directory]::Delete($created[$i], $false) } catch {}
  }
  throw
} finally {
  [PacaVsmb]::Close($device)
}
`, sharesBase64, keepaliveEncoded), nil
}

// windowsShareKeepaliveScript keeps VSMB shares active. A Windows 11 HCS guest
// with a mounted VSMB share stops answering HvSocket and scheduled tasks after
// roughly ten idle seconds; opening each mounted directory periodically avoids
// that idle transition without writing to the share.
func windowsShareKeepaliveScript(paths []string) string {
	quoted := make([]string, 0, len(paths))
	for _, path := range paths {
		quoted = append(quoted, "'"+windowsPSQuote(path)+"'")
	}
	return "$paths = @(" + strings.Join(quoted, ",") + ")\r\n" +
		"while ($true) { foreach ($p in $paths) { try { [void][IO.Directory]::GetFileSystemEntries($p) } catch {} }; Start-Sleep -Milliseconds 4000 }\r\n"
}

func windowsPowershellEncoded(script string) string {
	runes := utf16.Encode([]rune(script))
	buffer := make([]byte, len(runes)*2)
	for i, value := range runes {
		binary.LittleEndian.PutUint16(buffer[i*2:], value)
	}
	return base64.StdEncoding.EncodeToString(buffer)
}
