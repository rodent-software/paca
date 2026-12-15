//go:build windows

package hcs

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Minimal Host Compute System bindings used by the Windows runtime: create,
// start, inspect, pause, save, terminate and enumerate compute systems.

type hcsSystem syscall.Handle
type hcsCallback syscall.Handle

const (
	hcsNotificationSystemExited          uint32 = 0x00000001
	hcsNotificationSystemCreateCompleted uint32 = 0x00000002
	hcsNotificationSystemStartCompleted  uint32 = 0x00000003
	hcsNotificationSystemPauseCompleted  uint32 = 0x00000004
	hcsNotificationSystemResumeCompleted uint32 = 0x00000005
	hcsNotificationSystemSaveCompleted   uint32 = 0x00000008
	hcsNotificationServiceDisconnect     uint32 = 0x01000000

	hcsErrOperationPending = syscall.Errno(0xC0370103)
	hcsErrAlreadyStopped   = syscall.Errno(0x80370110)
	hcsErrDoesNotExist     = syscall.Errno(0x80370102)
)

var (
	modVMCompute  = windows.NewLazySystemDLL("vmcompute.dll")
	modOle32      = windows.NewLazySystemDLL("ole32.dll")
	procCoTaskMem = modOle32.NewProc("CoTaskMemFree")

	procHcsEnumerate  = modVMCompute.NewProc("HcsEnumerateComputeSystems")
	procHcsCreate     = modVMCompute.NewProc("HcsCreateComputeSystem")
	procHcsOpen       = modVMCompute.NewProc("HcsOpenComputeSystem")
	procHcsClose      = modVMCompute.NewProc("HcsCloseComputeSystem")
	procHcsStart      = modVMCompute.NewProc("HcsStartComputeSystem")
	procHcsPause      = modVMCompute.NewProc("HcsPauseComputeSystem")
	procHcsResume     = modVMCompute.NewProc("HcsResumeComputeSystem")
	procHcsSave       = modVMCompute.NewProc("HcsSaveComputeSystem")
	procHcsTerminate  = modVMCompute.NewProc("HcsTerminateComputeSystem")
	procHcsProperties = modVMCompute.NewProc("HcsGetComputeSystemProperties")
	procHcsRegisterCB = modVMCompute.NewProc("HcsRegisterComputeSystemCallback")
	procHcsUnregister = modVMCompute.NewProc("HcsUnregisterComputeSystemCallback")
	modComputeCore    = windows.NewLazySystemDLL("computecore.dll")

	procHcsCreateVMGS = modComputeCore.NewProc("HcsCreateEmptyGuestStateFile")
	procHcsCreateVMRS = modComputeCore.NewProc("HcsCreateEmptyRuntimeStateFile")
	procHcsGrantVM    = modComputeCore.NewProc("HcsGrantVmAccess")
)

func hcsAvailable() error {
	if err := modVMCompute.Load(); err != nil {
		return fmt.Errorf("load vmcompute.dll: %w", err)
	}
	if err := procHcsEnumerate.Find(); err != nil {
		return fmt.Errorf("find HcsEnumerateComputeSystems: %w", err)
	}
	return nil
}

func hcsCreateEmptyGuestStateFile(path string) error {
	if err := procHcsCreateVMGS.Find(); err != nil {
		return fmt.Errorf("find HcsCreateEmptyGuestStateFile: %w", err)
	}
	p, err := withUTF16(path)
	if err != nil {
		return err
	}
	r0, _, _ := procHcsCreateVMGS.Call(uintptr(unsafe.Pointer(p)))
	return hcsCallError("HcsCreateEmptyGuestStateFile", hresult(r0), "")
}

func hcsCreateEmptyRuntimeStateFile(path string) error {
	if err := procHcsCreateVMRS.Find(); err != nil {
		return fmt.Errorf("find HcsCreateEmptyRuntimeStateFile: %w", err)
	}
	p, err := withUTF16(path)
	if err != nil {
		return err
	}
	r0, _, _ := procHcsCreateVMRS.Call(uintptr(unsafe.Pointer(p)))
	return hcsCallError("HcsCreateEmptyRuntimeStateFile", hresult(r0), "")
}

func hcsGrantVmAccess(id, path string) error {
	if err := procHcsGrantVM.Find(); err != nil {
		return fmt.Errorf("find HcsGrantVmAccess: %w", err)
	}
	idp, err := withUTF16(id)
	if err != nil {
		return err
	}
	p, err := withUTF16(path)
	if err != nil {
		return err
	}
	r0, _, _ := procHcsGrantVM.Call(uintptr(unsafe.Pointer(idp)), uintptr(unsafe.Pointer(p)))
	return hcsCallError("HcsGrantVmAccess", hresult(r0), "")
}

func hresult(v uintptr) error {
	if int32(v) < 0 {
		if v&0x1fff0000 == 0x00070000 {
			v &= 0xffff
		}
		return syscall.Errno(v)
	}
	return nil
}

func takeCoTaskString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	procCoTaskMem.Call(uintptr(unsafe.Pointer(p)))
	return s
}

func withUTF16(s string) (*uint16, error) {
	return windows.UTF16PtrFromString(s)
}

func hcsCallError(op string, hr error, result string) error {
	if hr == nil {
		return nil
	}
	if result == "" {
		return fmt.Errorf("%s: %w", op, hr)
	}
	return fmt.Errorf("%s: %w (result: %s)", op, hr, result)
}

// hcsSystemProperties is the subset of HCS compute-system properties the
// spike reads. State, Owner and RuntimeId are enough to find and connect to
// the VM.
type hcsSystemProperties struct {
	ID         string `json:"Id"`
	State      string `json:"State"`
	Owner      string `json:"Owner"`
	SystemType string `json:"SystemType"`
	RuntimeID  string `json:"RuntimeId"`
	Stopped    bool   `json:"Stopped"`
}

func hcsEnumerate(query string) ([]hcsSystemProperties, error) {
	if err := hcsAvailable(); err != nil {
		return nil, err
	}
	q, err := withUTF16(query)
	if err != nil {
		return nil, err
	}
	var systems *uint16
	var result *uint16
	r0, _, _ := procHcsEnumerate.Call(
		uintptr(unsafe.Pointer(q)),
		uintptr(unsafe.Pointer(&systems)),
		uintptr(unsafe.Pointer(&result)),
	)
	systemsJSON := takeCoTaskString(systems)
	resultJSON := takeCoTaskString(result)
	if err := hcsCallError("HcsEnumerateComputeSystems", hresult(r0), resultJSON); err != nil {
		return nil, err
	}
	var list []hcsSystemProperties
	if systemsJSON != "" {
		if err := json.Unmarshal([]byte(systemsJSON), &list); err != nil {
			return nil, fmt.Errorf("decode HCS enumerate result %q: %w", systemsJSON, err)
		}
	}
	return list, nil
}

type hcsSystemHandle struct {
	handle         hcsSystem
	id             string
	callbackNumber uintptr
	callback       hcsCallback
}

// Notification plumbing mirrors the smallest useful part of hcsshim's callback
// registry: HCS can complete create/start asynchronously and report that
// through the registered callback.
type hcsWatchers struct {
	channels map[uint32]chan error
}

var (
	callbackMu   sync.RWMutex
	callbackMap  = map[uintptr]*hcsWatchers{}
	nextCallback uintptr
	callbackFn   = syscall.NewCallback(hcsNotificationCallback)
)

func newWatchers() *hcsWatchers {
	channels := make(map[uint32]chan error, 4)
	for _, n := range []uint32{
		hcsNotificationSystemExited,
		hcsNotificationSystemCreateCompleted,
		hcsNotificationSystemStartCompleted,
		hcsNotificationSystemPauseCompleted,
		hcsNotificationSystemResumeCompleted,
		hcsNotificationSystemSaveCompleted,
		hcsNotificationServiceDisconnect,
	} {
		channels[n] = make(chan error, 1)
	}
	return &hcsWatchers{channels: channels}
}

func hcsNotificationCallback(notificationType uintptr, callbackNumber uintptr, notificationStatus uintptr, _ *uint16) uintptr {
	var status error
	if int32(notificationStatus) < 0 {
		status = hresult(notificationStatus)
	}
	callbackMu.RLock()
	w := callbackMap[callbackNumber]
	callbackMu.RUnlock()
	if w == nil {
		return 0
	}
	if ch, ok := w.channels[uint32(notificationType)]; ok {
		select {
		case ch <- status:
		default:
		}
	}
	return 0
}

func (s *hcsSystemHandle) registerCallback() error {
	w := newWatchers()
	callbackMu.Lock()
	num := nextCallback
	nextCallback++
	callbackMap[num] = w
	callbackMu.Unlock()

	var cb hcsCallback
	r0, _, _ := procHcsRegisterCB.Call(
		uintptr(s.handle),
		callbackFn,
		num,
		uintptr(unsafe.Pointer(&cb)),
	)
	if err := hresult(r0); err != nil {
		callbackMu.Lock()
		delete(callbackMap, num)
		callbackMu.Unlock()
		return fmt.Errorf("HcsRegisterComputeSystemCallback: %w", err)
	}
	s.callbackNumber = num
	s.callback = cb
	return nil
}

func (s *hcsSystemHandle) unregisterCallback() {
	if s.callback == 0 {
		return
	}
	r0, _, _ := procHcsUnregister.Call(uintptr(s.callback))
	_ = hresult(r0)
	s.callback = 0
	callbackMu.Lock()
	if w := callbackMap[s.callbackNumber]; w != nil {
		for _, ch := range w.channels {
			close(ch)
		}
		delete(callbackMap, s.callbackNumber)
	}
	callbackMu.Unlock()
}

func (s *hcsSystemHandle) waitNotification(expected uint32, timeout time.Duration) error {
	callbackMu.RLock()
	w := callbackMap[s.callbackNumber]
	var exited chan error
	var disconnected chan error
	var expectedCh chan error
	if w != nil {
		expectedCh = w.channels[expected]
		exited = w.channels[hcsNotificationSystemExited]
		disconnected = w.channels[hcsNotificationServiceDisconnect]
	}
	callbackMu.RUnlock()
	if w == nil || expectedCh == nil {
		return errors.New("HCS callback is not registered")
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err, ok := <-expectedCh:
		if !ok {
			return errors.New("HCS callback closed")
		}
		return err
	case err, ok := <-exited:
		if expected == hcsNotificationSystemExited {
			if !ok {
				return errors.New("HCS callback closed")
			}
			return err
		}
		return fmt.Errorf("compute system exited while waiting for notification %#x", expected)
	case <-disconnected:
		return errors.New("HCS service disconnected")
	case <-timer.C:
		return fmt.Errorf("timed out waiting for HCS notification %#x", expected)
	}
}

func hcsCreate(id, configuration string) (*hcsSystemHandle, error) {
	if err := hcsAvailable(); err != nil {
		return nil, err
	}
	idp, err := withUTF16(id)
	if err != nil {
		return nil, err
	}
	cfgp, err := withUTF16(configuration)
	if err != nil {
		return nil, err
	}
	var handle hcsSystem
	var result *uint16
	r0, _, _ := procHcsCreate.Call(
		uintptr(unsafe.Pointer(idp)),
		uintptr(unsafe.Pointer(cfgp)),
		0,
		uintptr(unsafe.Pointer(&handle)),
		uintptr(unsafe.Pointer(&result)),
	)
	resultJSON := takeCoTaskString(result)
	hr := hresult(r0)
	if hr != nil && !errors.Is(hr, hcsErrOperationPending) {
		return nil, hcsCallError("HcsCreateComputeSystem", hr, resultJSON)
	}
	s := &hcsSystemHandle{handle: handle, id: id}
	if err := s.registerCallback(); err != nil {
		_ = s.close()
		return nil, err
	}
	if errors.Is(hr, hcsErrOperationPending) {
		if err := s.waitNotification(hcsNotificationSystemCreateCompleted, 2*time.Minute); err != nil {
			_ = s.terminate(30 * time.Second)
			_ = s.close()
			if resultJSON != "" {
				return nil, fmt.Errorf("wait for create: %w (result: %s)", err, resultJSON)
			}
			return nil, fmt.Errorf("wait for create: %w", err)
		}
	}
	return s, nil
}

func hcsOpen(id string) (*hcsSystemHandle, error) {
	if err := hcsAvailable(); err != nil {
		return nil, err
	}
	idp, err := withUTF16(id)
	if err != nil {
		return nil, err
	}
	var handle hcsSystem
	var result *uint16
	r0, _, _ := procHcsOpen.Call(
		uintptr(unsafe.Pointer(idp)),
		uintptr(unsafe.Pointer(&handle)),
		uintptr(unsafe.Pointer(&result)),
	)
	resultJSON := takeCoTaskString(result)
	if err := hcsCallError("HcsOpenComputeSystem", hresult(r0), resultJSON); err != nil {
		return nil, err
	}
	s := &hcsSystemHandle{handle: handle, id: id}
	if err := s.registerCallback(); err != nil {
		_ = s.close()
		return nil, err
	}
	return s, nil
}

func (s *hcsSystemHandle) start(timeout time.Duration) error {
	opt, err := withUTF16("")
	if err != nil {
		return err
	}
	var result *uint16
	r0, _, _ := procHcsStart.Call(
		uintptr(s.handle),
		uintptr(unsafe.Pointer(opt)),
		uintptr(unsafe.Pointer(&result)),
	)
	resultJSON := takeCoTaskString(result)
	hr := hresult(r0)
	if hr != nil && !errors.Is(hr, hcsErrOperationPending) {
		return hcsCallError("HcsStartComputeSystem", hr, resultJSON)
	}
	if errors.Is(hr, hcsErrOperationPending) {
		if err := s.waitNotification(hcsNotificationSystemStartCompleted, timeout); err != nil {
			return fmt.Errorf("wait for start: %w", err)
		}
	}
	return nil
}

func (s *hcsSystemHandle) operationCall(proc *windows.LazyProc, name, options string, expected uint32, timeout time.Duration) error {
	opt, err := withUTF16(options)
	if err != nil {
		return err
	}
	var result *uint16
	r0, _, _ := proc.Call(
		uintptr(s.handle),
		uintptr(unsafe.Pointer(opt)),
		uintptr(unsafe.Pointer(&result)),
	)
	resultJSON := takeCoTaskString(result)
	hr := hresult(r0)
	if hr != nil && !errors.Is(hr, hcsErrOperationPending) {
		return hcsCallError(name, hr, resultJSON)
	}
	if errors.Is(hr, hcsErrOperationPending) {
		if err := s.waitNotification(expected, timeout); err != nil {
			return fmt.Errorf("wait for %s: %w", name, err)
		}
	}
	return nil
}

func (s *hcsSystemHandle) pause(timeout time.Duration) error {
	return s.operationCall(procHcsPause, "HcsPauseComputeSystem", "", hcsNotificationSystemPauseCompleted, timeout)
}

func (s *hcsSystemHandle) resume(timeout time.Duration) error {
	return s.operationCall(procHcsResume, "HcsResumeComputeSystem", "", hcsNotificationSystemResumeCompleted, timeout)
}

func (s *hcsSystemHandle) save(statePath string, timeout time.Duration) error {
	options, err := json.Marshal(struct {
		SaveType          string `json:"SaveType"`
		SaveStateFilePath string `json:"SaveStateFilePath"`
	}{SaveType: "ToFile", SaveStateFilePath: statePath})
	if err != nil {
		return err
	}
	return s.operationCall(procHcsSave, "HcsSaveComputeSystem", string(options), hcsNotificationSystemSaveCompleted, timeout)
}

func (s *hcsSystemHandle) properties() (*hcsSystemProperties, error) {
	q, err := withUTF16("{}")
	if err != nil {
		return nil, err
	}
	var props *uint16
	var result *uint16
	r0, _, _ := procHcsProperties.Call(
		uintptr(s.handle),
		uintptr(unsafe.Pointer(q)),
		uintptr(unsafe.Pointer(&props)),
		uintptr(unsafe.Pointer(&result)),
	)
	propsJSON := takeCoTaskString(props)
	resultJSON := takeCoTaskString(result)
	if err := hcsCallError("HcsGetComputeSystemProperties", hresult(r0), resultJSON); err != nil {
		return nil, err
	}
	var out hcsSystemProperties
	if err := json.Unmarshal([]byte(propsJSON), &out); err != nil {
		return nil, fmt.Errorf("decode HCS properties %q: %w", propsJSON, err)
	}
	return &out, nil
}

func (s *hcsSystemHandle) terminate(timeout time.Duration) error {
	if s.handle == 0 {
		return nil
	}
	opt, err := withUTF16("")
	if err != nil {
		return err
	}
	var result *uint16
	r0, _, _ := procHcsTerminate.Call(
		uintptr(s.handle),
		uintptr(unsafe.Pointer(opt)),
		uintptr(unsafe.Pointer(&result)),
	)
	resultJSON := takeCoTaskString(result)
	hr := hresult(r0)
	if hr != nil && !errors.Is(hr, hcsErrOperationPending) && !errors.Is(hr, hcsErrAlreadyStopped) && !errors.Is(hr, hcsErrDoesNotExist) {
		return hcsCallError("HcsTerminateComputeSystem", hr, resultJSON)
	}
	if errors.Is(hr, hcsErrOperationPending) {
		// Best effort: the enumeration loop in reconcile is the authoritative
		// check that the system is gone.
		_ = s.waitNotification(hcsNotificationSystemExited, timeout)
	}
	return nil
}

func (s *hcsSystemHandle) close() error {
	if s.handle == 0 {
		return nil
	}
	s.unregisterCallback()
	r0, _, _ := procHcsClose.Call(uintptr(s.handle))
	hr := hresult(r0)
	s.handle = 0
	if hr != nil {
		return fmt.Errorf("HcsCloseComputeSystem: %w", hr)
	}
	return nil
}

// System describes one HCS compute system returned by enumeration.
type System struct {
	ID         string `json:"Id"`
	State      string `json:"State"`
	Owner      string `json:"Owner"`
	SystemType string `json:"SystemType"`
	RuntimeID  string `json:"RuntimeId"`
	Stopped    bool   `json:"Stopped"`
}

// Enumerate lists HCS compute systems.
func Enumerate() ([]System, error) {
	raw, err := hcsEnumerate("{}")
	if err != nil {
		return nil, err
	}
	out := make([]System, 0, len(raw))
	for _, item := range raw {
		out = append(out, System{
			ID: item.ID, State: item.State, Owner: item.Owner,
			SystemType: item.SystemType, RuntimeID: item.RuntimeID, Stopped: item.Stopped,
		})
	}
	return out, nil
}

// Reconcile terminates every compute system owned by owner that is still
// present and returns the IDs it released. It is the killed-runner cleanup
// path; normal runs release their own system through the handle.
func Reconcile(owner string, timeout time.Duration) ([]string, error) {
	deadline := time.Now().Add(timeout)
	released := []string{}
	seen := map[string]time.Time{}
	for {
		systems, err := Enumerate()
		if err != nil {
			return released, err
		}
		remaining := []System{}
		for _, item := range systems {
			if item.Owner != owner {
				continue
			}
			remaining = append(remaining, item)
			if _, tried := seen[item.ID]; tried {
				continue
			}
			seen[item.ID] = time.Now()
			sys, err := hcsOpen(item.ID)
			if err == nil {
				_ = sys.terminate(30 * time.Second)
				_ = sys.close()
				released = append(released, item.ID)
			}
		}
		if len(remaining) == 0 {
			return released, nil
		}
		if time.Now().After(deadline) {
			ids := make([]string, 0, len(remaining))
			for _, item := range remaining {
				ids = append(ids, item.ID)
			}
			return released, fmt.Errorf("compute systems still owned by %s after %s: %v", owner, timeout, ids)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
