//go:build windows

// Package hcn wraps the small part of the Windows Host Compute Network API
// Paca uses for Windows guest NAT networking: one shared NAT network, one
// static endpoint per run, and endpoint/network cleanup.
package hcn

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// NATNetworkName is the shared HCN NAT network used by Paca Windows guests.
	NATNetworkName = "paca-nat"
	// NATNetworkID is the stable GUID of that network so cleanup can find it
	// without name lookups.
	NATNetworkID = "7a6d0b9c-4c2e-4f1b-9a3d-2e8b6c1f5d42"

	natSchemaQuery = `{"SchemaVersion":{"Major":2,"Minor":0}}`
	natLockName    = "paca-hcn.lock"
)

// GUID is the 16-byte Windows GUID layout passed to HCN.
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

func (g GUID) String() string {
	return fmt.Sprintf("%08x-%04x-%04x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		g.Data1, g.Data2, g.Data3,
		g.Data4[0], g.Data4[1], g.Data4[2], g.Data4[3],
		g.Data4[4], g.Data4[5], g.Data4[6], g.Data4[7])
}

// ParseGUID parses the usual hyphenated GUID form (with or without braces).
func ParseGUID(value string) (GUID, error) {
	clean := strings.TrimSpace(value)
	clean = strings.TrimPrefix(clean, "{")
	clean = strings.TrimSuffix(clean, "}")
	clean = strings.ReplaceAll(clean, "-", "")
	if len(clean) != 32 {
		return GUID{}, fmt.Errorf("invalid GUID %q", value)
	}
	raw, err := hex.DecodeString(clean)
	if err != nil {
		return GUID{}, fmt.Errorf("invalid GUID %q: %w", value, err)
	}
	var g GUID
	g.Data1 = uint32(raw[0])<<24 | uint32(raw[1])<<16 | uint32(raw[2])<<8 | uint32(raw[3])
	g.Data2 = uint16(raw[4])<<8 | uint16(raw[5])
	g.Data3 = uint16(raw[6])<<8 | uint16(raw[7])
	copy(g.Data4[:], raw[8:])
	return g, nil
}

// NewGUID returns a random version-4 GUID.
func NewGUID() (GUID, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return GUID{}, err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	var g GUID
	g.Data1 = uint32(raw[0])<<24 | uint32(raw[1])<<16 | uint32(raw[2])<<8 | uint32(raw[3])
	g.Data2 = uint16(raw[4])<<8 | uint16(raw[5])
	g.Data3 = uint16(raw[6])<<8 | uint16(raw[7])
	copy(g.Data4[:], raw[8:])
	return g, nil
}

func mustGUID(value string) GUID {
	g, err := ParseGUID(value)
	if err != nil {
		panic(err)
	}
	return g
}

var natNetworkGUID = mustGUID(NATNetworkID)

// NewMACAddress returns a locally administered unicast MAC in Hyper-V's
// 00-15-5D style with the 02 locally-administered bit.
func NewMACAddress() (string, error) {
	var tail [3]byte
	if _, err := rand.Read(tail[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("02-15-5D-%02X-%02X-%02X", tail[0], tail[1], tail[2]), nil
}

// EndpointInfo describes one static NAT endpoint created for a run.
type EndpointInfo struct {
	ID           string
	Name         string
	NetworkID    string
	IP           string
	PrefixLength int
	Gateway      string
	MACAddress   string
}

type schemaVersion struct {
	Major int `json:"Major"`
	Minor int `json:"Minor"`
}

type routeSettings struct {
	NextHop           string `json:"NextHop"`
	DestinationPrefix string `json:"DestinationPrefix"`
}

type subnetSettings struct {
	IpAddressPrefix string          `json:"IpAddressPrefix"`
	Routes          []routeSettings `json:"Routes,omitempty"`
}

type ipamSettings struct {
	Type    string           `json:"Type"`
	Subnets []subnetSettings `json:"Subnets"`
}

type networkSettings struct {
	SchemaVersion schemaVersion  `json:"SchemaVersion"`
	Name          string         `json:"Name"`
	Type          string         `json:"Type"`
	Ipams         []ipamSettings `json:"Ipams,omitempty"`
}

type ipConfiguration struct {
	IpAddress    string `json:"IpAddress"`
	PrefixLength int    `json:"PrefixLength"`
}

// EndpointPolicy is one HCN endpoint policy entry.
type EndpointPolicy struct {
	Type     string          `json:"Type"`
	Settings json.RawMessage `json:"Settings,omitempty"`
}

// ACLRule is the HCN endpoint ACL setting schema.
type ACLRule struct {
	Protocols       string `json:"Protocols,omitempty"`
	Action          string `json:"Action"`
	Direction       string `json:"Direction"`
	LocalAddresses  string `json:"LocalAddresses,omitempty"`
	RemoteAddresses string `json:"RemoteAddresses,omitempty"`
	LocalPorts      string `json:"LocalPorts,omitempty"`
	RemotePorts     string `json:"RemotePorts,omitempty"`
	RuleType        string `json:"RuleType,omitempty"`
	Priority        uint16 `json:"Priority,omitempty"`
}

type endpointSettings struct {
	SchemaVersion      schemaVersion     `json:"SchemaVersion"`
	Name               string            `json:"Name,omitempty"`
	HostComputeNetwork string            `json:"HostComputeNetwork"`
	IpConfigurations   []ipConfiguration `json:"IpConfigurations,omitempty"`
	MacAddress         string            `json:"MacAddress,omitempty"`
	Policies           []EndpointPolicy  `json:"Policies,omitempty"`
}

type networkProperties struct {
	ID    string         `json:"ID"`
	Name  string         `json:"Name"`
	Type  string         `json:"Type"`
	Ipams []ipamSettings `json:"Ipams"`
}

type endpointProperties struct {
	ID                 string            `json:"ID"`
	Name               string            `json:"Name"`
	HostComputeNetwork string            `json:"HostComputeNetwork"`
	IpConfigurations   []ipConfiguration `json:"IpConfigurations"`
	MacAddress         string            `json:"MacAddress"`
}

type networkInfo struct {
	ID           string
	Name         string
	Subnet       netip.Prefix
	PrefixLength int
	Gateway      string
}

// Error is an HCN HRESULT with the service's error record when available.
type Error struct {
	Op     string
	Code   uint32
	Detail string
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s: 0x%08X: %s", e.Op, e.Code, e.Detail)
	}
	return fmt.Sprintf("%s: 0x%08X", e.Op, e.Code)
}

func hresultError(op string, r1 uintptr, record string) error {
	code := uint32(r1)
	if int32(code) >= 0 {
		return nil
	}
	return &Error{Op: op, Code: code, Detail: record}
}

var (
	modComputeNetwork = windows.NewLazySystemDLL("computenetwork.dll")
	procCreateNetwork = modComputeNetwork.NewProc("HcnCreateNetwork")
	procDeleteNetwork = modComputeNetwork.NewProc("HcnDeleteNetwork")
	procOpenNetwork   = modComputeNetwork.NewProc("HcnOpenNetwork")
	procCloseNetwork  = modComputeNetwork.NewProc("HcnCloseNetwork")
	procQueryNetwork  = modComputeNetwork.NewProc("HcnQueryNetworkProperties")
	procEnumNetworks  = modComputeNetwork.NewProc("HcnEnumerateNetworks")

	procCreateEndpoint = modComputeNetwork.NewProc("HcnCreateEndpoint")
	procDeleteEndpoint = modComputeNetwork.NewProc("HcnDeleteEndpoint")
	procOpenEndpoint   = modComputeNetwork.NewProc("HcnOpenEndpoint")
	procCloseEndpoint  = modComputeNetwork.NewProc("HcnCloseEndpoint")
	procQueryEndpoint  = modComputeNetwork.NewProc("HcnQueryEndpointProperties")
	procEnumEndpoints  = modComputeNetwork.NewProc("HcnEnumerateEndpoints")
)

func ensureHCN() error {
	if err := modComputeNetwork.Load(); err != nil {
		return fmt.Errorf("load computenetwork.dll: %w", err)
	}
	for _, proc := range []*windows.LazyProc{
		procCreateNetwork, procDeleteNetwork, procOpenNetwork, procCloseNetwork,
		procQueryNetwork, procEnumNetworks, procCreateEndpoint, procDeleteEndpoint,
		procOpenEndpoint, procCloseEndpoint, procQueryEndpoint, procEnumEndpoints,
	} {
		if err := proc.Find(); err != nil {
			return fmt.Errorf("find %s: %w", proc.Name, err)
		}
	}
	return nil
}

func utf16Ptr(s string) (*uint16, error) {
	return windows.UTF16PtrFromString(s)
}

func takeCoTaskString(p *uint16) string {
	if p == nil {
		return ""
	}
	value := windows.UTF16PtrToString(p)
	windows.CoTaskMemFree(unsafe.Pointer(p))
	return value
}

func takeErrorRecord(p *uint16) string {
	if p == nil {
		return ""
	}
	value := windows.UTF16PtrToString(p)
	_, _ = windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(p))))
	return value
}

func withPoolLock(name string, fn func() error) error {
	path := filepath.Join(os.TempDir(), name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &overlapped); err != nil {
		return err
	}
	defer windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlapped)
	return fn()
}

func homeEndpointPrefix(homeDir string) string {
	clean := strings.ToLower(filepath.Clean(homeDir))
	sum := sha256.Sum256([]byte(clean))
	return "paca-" + hex.EncodeToString(sum[:4]) + "-"
}

func homeTag(homeDir string) string {
	prefix := homeEndpointPrefix(homeDir)
	return prefix[len("paca-") : len(prefix)-1]
}

func endpointName(homeDir, runName string) string {
	name := homeEndpointPrefix(homeDir) + runName
	if len(name) > 120 {
		name = name[:120]
	}
	return name
}

func ipPrefixForSubnet(cidr string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return netip.Prefix{}, err
	}
	if !prefix.Addr().Is4() || prefix.Bits() != 24 {
		return netip.Prefix{}, fmt.Errorf("unsupported NAT subnet %q (only IPv4 /24 is supported)", cidr)
	}
	return prefix.Masked(), nil
}

func hostIPv4Prefixes() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var prefixes []netip.Prefix
	for _, address := range addrs {
		ipNet, ok := address.(*net.IPNet)
		if !ok {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4[0] == 127 || (ip4[0] == 169 && ip4[1] == 254) {
			continue
		}
		ones, _ := ipNet.Mask.Size()
		prefix, err := netip.ParsePrefix(fmt.Sprintf("%s/%d", ip4.String(), ones))
		if err != nil {
			continue
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes
}

func chooseNATSubnet(hostPrefixes []netip.Prefix) string {
	candidates := []string{"192.168.42.0/24", "192.168.142.0/24", "192.168.242.0/24", "172.31.253.0/24"}
	for _, candidate := range candidates {
		prefix, err := ipPrefixForSubnet(candidate)
		if err != nil {
			continue
		}
		overlap := false
		for _, host := range hostPrefixes {
			if prefix.Overlaps(host) {
				overlap = true
				break
			}
		}
		if !overlap {
			return candidate
		}
	}
	return candidates[0]
}

func gatewayForPrefix(prefix netip.Prefix) string {
	raw := prefix.Masked().Addr().As4()
	raw[3] = 1
	return netip.AddrFrom4(raw).String()
}

func parseNetworkInfo(props networkProperties) (networkInfo, error) {
	if props.Type != "" && !strings.EqualFold(props.Type, "NAT") {
		return networkInfo{}, fmt.Errorf("network %s is type %q, not NAT", props.Name, props.Type)
	}
	for _, ipam := range props.Ipams {
		for _, subnet := range ipam.Subnets {
			prefix, err := ipPrefixForSubnet(subnet.IpAddressPrefix)
			if err != nil {
				return networkInfo{}, err
			}
			gateway := gatewayForPrefix(prefix)
			for _, route := range subnet.Routes {
				if route.DestinationPrefix == "0.0.0.0/0" && route.NextHop != "" {
					gateway = route.NextHop
				}
			}
			return networkInfo{
				ID: props.ID, Name: props.Name, Subnet: prefix,
				PrefixLength: prefix.Bits(), Gateway: gateway,
			}, nil
		}
	}
	return networkInfo{}, fmt.Errorf("network %s has no IPv4 subnet", props.Name)
}

func openNetworkHandle(id GUID) (uintptr, error) {
	var handle uintptr
	var er *uint16
	r1, _, _ := procOpenNetwork.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&handle)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	if err := hresultError("HcnOpenNetwork", r1, record); err != nil {
		return 0, err
	}
	return handle, nil
}

func queryNetworkProperties(id GUID) (networkProperties, error) {
	handle, err := openNetworkHandle(id)
	if err != nil {
		return networkProperties{}, err
	}
	defer procCloseNetwork.Call(handle)
	query, err := utf16Ptr(natSchemaQuery)
	if err != nil {
		return networkProperties{}, err
	}
	var props *uint16
	var er *uint16
	r1, _, _ := procQueryNetwork.Call(handle, uintptr(unsafe.Pointer(query)), uintptr(unsafe.Pointer(&props)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	text := takeCoTaskString(props)
	if err := hresultError("HcnQueryNetworkProperties", r1, record); err != nil {
		return networkProperties{}, err
	}
	var parsed networkProperties
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return networkProperties{}, fmt.Errorf("decode network properties: %w", err)
	}
	return parsed, nil
}

func enumerateIDs(proc *windows.LazyProc, op string) ([]string, error) {
	query, err := utf16Ptr(natSchemaQuery)
	if err != nil {
		return nil, err
	}
	var ids *uint16
	var er *uint16
	r1, _, _ := proc.Call(uintptr(unsafe.Pointer(query)), uintptr(unsafe.Pointer(&ids)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	text := takeCoTaskString(ids)
	if err := hresultError(op, r1, record); err != nil {
		return nil, err
	}
	if text == "" {
		return nil, nil
	}
	var list []string
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		return nil, fmt.Errorf("decode %s: %w", op, err)
	}
	return list, nil
}

func networkExistsLocked(id GUID) (bool, error) {
	ids, err := enumerateIDs(procEnumNetworks, "HcnEnumerateNetworks")
	if err != nil {
		return false, err
	}
	want := strings.ToLower(id.String())
	for _, candidate := range ids {
		if strings.ToLower(candidate) == want {
			return true, nil
		}
	}
	return false, nil
}

func ensureNATNetworkLocked() (networkInfo, error) {
	exists, err := networkExistsLocked(natNetworkGUID)
	if err != nil {
		return networkInfo{}, err
	}
	if exists {
		props, err := queryNetworkProperties(natNetworkGUID)
		if err != nil {
			return networkInfo{}, fmt.Errorf("inspect %s: %w", NATNetworkName, err)
		}
		return parseNetworkInfo(props)
	}
	cidr := chooseNATSubnet(hostIPv4Prefixes())
	prefix, err := ipPrefixForSubnet(cidr)
	if err != nil {
		return networkInfo{}, err
	}
	gateway := gatewayForPrefix(prefix)
	settings := networkSettings{
		SchemaVersion: schemaVersion{Major: 2, Minor: 0},
		Name:          NATNetworkName,
		Type:          "NAT",
		Ipams: []ipamSettings{{
			Type: "Static",
			Subnets: []subnetSettings{{
				IpAddressPrefix: cidr,
				Routes: []routeSettings{{
					NextHop:           gateway,
					DestinationPrefix: "0.0.0.0/0",
				}},
			}},
		}},
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return networkInfo{}, err
	}
	settingsPtr, err := utf16Ptr(string(data))
	if err != nil {
		return networkInfo{}, err
	}
	var handle uintptr
	var er *uint16
	r1, _, _ := procCreateNetwork.Call(uintptr(unsafe.Pointer(&natNetworkGUID)), uintptr(unsafe.Pointer(settingsPtr)), uintptr(unsafe.Pointer(&handle)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	if handle != 0 {
		procCloseNetwork.Call(handle)
	}
	if err := hresultError("HcnCreateNetwork", r1, record); err != nil {
		return networkInfo{}, err
	}
	return networkInfo{
		ID: natNetworkGUID.String(), Name: NATNetworkName, Subnet: prefix,
		PrefixLength: prefix.Bits(), Gateway: gateway,
	}, nil
}

func endpointExistsLocked(id string) (bool, error) {
	ids, err := enumerateIDs(procEnumEndpoints, "HcnEnumerateEndpoints")
	if err != nil {
		return false, err
	}
	want := strings.ToLower(id)
	for _, candidate := range ids {
		if strings.ToLower(candidate) == want {
			return true, nil
		}
	}
	return false, nil
}

func queryEndpointProperties(id GUID) (endpointProperties, error) {
	var handle uintptr
	var er *uint16
	r1, _, _ := procOpenEndpoint.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&handle)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	if err := hresultError("HcnOpenEndpoint", r1, record); err != nil {
		return endpointProperties{}, err
	}
	if handle != 0 {
		defer procCloseEndpoint.Call(handle)
	}
	query, err := utf16Ptr(natSchemaQuery)
	if err != nil {
		return endpointProperties{}, err
	}
	var props *uint16
	er = nil
	r1, _, _ = procQueryEndpoint.Call(handle, uintptr(unsafe.Pointer(query)), uintptr(unsafe.Pointer(&props)), uintptr(unsafe.Pointer(&er)))
	record = takeErrorRecord(er)
	text := takeCoTaskString(props)
	if err := hresultError("HcnQueryEndpointProperties", r1, record); err != nil {
		return endpointProperties{}, err
	}
	var parsed endpointProperties
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return endpointProperties{}, fmt.Errorf("decode endpoint properties: %w", err)
	}
	return parsed, nil
}

func listEndpointsOnNetworkLocked(networkID string) ([]EndpointInfo, error) {
	ids, err := enumerateIDs(procEnumEndpoints, "HcnEnumerateEndpoints")
	if err != nil {
		return nil, err
	}
	out := make([]EndpointInfo, 0, len(ids))
	for _, rawID := range ids {
		id, err := ParseGUID(rawID)
		if err != nil {
			continue
		}
		props, err := queryEndpointProperties(id)
		if err != nil {
			// An endpoint can disappear between enumerate and open; skip it.
			continue
		}
		if !strings.EqualFold(props.HostComputeNetwork, networkID) {
			continue
		}
		info := EndpointInfo{
			ID: props.ID, Name: props.Name, NetworkID: props.HostComputeNetwork,
			MACAddress: props.MacAddress,
		}
		for _, cfg := range props.IpConfigurations {
			if address, err := netip.ParseAddr(cfg.IpAddress); err == nil && address.Is4() {
				info.IP = address.String()
				info.PrefixLength = cfg.PrefixLength
				break
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func nextFreeIP(network networkInfo, used map[string]bool) (string, error) {
	base := network.Subnet.Masked().Addr().As4()
	gateway := network.Gateway
	for host := 2; host <= 254; host++ {
		raw := base
		raw[3] = byte(host)
		candidate := netip.AddrFrom4(raw).String()
		if candidate == gateway || used[candidate] {
			continue
		}
		return candidate, nil
	}
	return "", fmt.Errorf("NAT subnet %s has no free addresses", network.Subnet)
}

func createEndpointLocked(network networkInfo, endpointGUID GUID, name, ip string, prefixLength int, mac string, policies []EndpointPolicy) error {
	networkID, err := ParseGUID(network.ID)
	if err != nil {
		return err
	}
	handle, err := openNetworkHandle(networkID)
	if err != nil {
		return err
	}
	defer procCloseNetwork.Call(handle)
	settings := endpointSettings{
		SchemaVersion:      schemaVersion{Major: 2, Minor: 0},
		Name:               name,
		HostComputeNetwork: network.ID,
		IpConfigurations: []ipConfiguration{{
			IpAddress:    ip,
			PrefixLength: prefixLength,
		}},
		MacAddress: mac,
		Policies:   policies,
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	settingsPtr, err := utf16Ptr(string(data))
	if err != nil {
		return err
	}
	var endpointHandle uintptr
	var er *uint16
	r1, _, _ := procCreateEndpoint.Call(handle, uintptr(unsafe.Pointer(&endpointGUID)), uintptr(unsafe.Pointer(settingsPtr)), uintptr(unsafe.Pointer(&endpointHandle)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	if endpointHandle != 0 {
		procCloseEndpoint.Call(endpointHandle)
	}
	return hresultError("HcnCreateEndpoint", r1, record)
}

// CreateNATEndpoint ensures the shared NAT network exists and creates a static
// endpoint for one run. The caller must pass the returned ID to
// DeleteNATEndpoint when the VM has stopped.
func CreateNATEndpoint(homeDir, runName, mac string) (EndpointInfo, error) {
	if err := ensureHCN(); err != nil {
		return EndpointInfo{}, err
	}
	if mac == "" {
		var err error
		mac, err = NewMACAddress()
		if err != nil {
			return EndpointInfo{}, err
		}
	}
	var result EndpointInfo
	err := withPoolLock(natLockName, func() error {
		network, err := ensureNATNetworkLocked()
		if err != nil {
			return err
		}
		endpoints, err := listEndpointsOnNetworkLocked(network.ID)
		if err != nil {
			return err
		}
		used := map[string]bool{}
		for _, endpoint := range endpoints {
			if endpoint.IP != "" {
				used[endpoint.IP] = true
			}
		}
		name := endpointName(homeDir, runName)
		var lastErr error
		for attempt := 0; attempt < 10; attempt++ {
			ip, err := nextFreeIP(network, used)
			if err != nil {
				if lastErr != nil {
					return lastErr
				}
				return err
			}
			used[ip] = true
			id, err := NewGUID()
			if err != nil {
				return err
			}
			if err := createEndpointLocked(network, id, name, ip, network.PrefixLength, mac, nil); err != nil {
				lastErr = err
				continue
			}
			result = EndpointInfo{
				ID: id.String(), Name: name, NetworkID: network.ID, IP: ip,
				PrefixLength: network.PrefixLength, Gateway: network.Gateway, MACAddress: mac,
			}
			return nil
		}
		return lastErr
	})
	return result, err
}

func deleteEndpointLocked(id GUID) error {
	var er *uint16
	r1, _, _ := procDeleteEndpoint.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&er)))
	record := takeErrorRecord(er)
	if err := hresultError("HcnDeleteEndpoint", r1, record); err != nil {
		exists, existsErr := endpointExistsLocked(id.String())
		if existsErr == nil && !exists {
			return nil
		}
		return err
	}
	return nil
}

func deleteNetworkLocked(id GUID) error {
	exists, err := networkExistsLocked(id)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		var er *uint16
		r1, _, _ := procDeleteNetwork.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&er)))
		record := takeErrorRecord(er)
		if err := hresultError("HcnDeleteNetwork", r1, record); err == nil {
			return nil
		} else {
			lastErr = err
		}
		exists, existsErr := networkExistsLocked(id)
		if existsErr == nil && !exists {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return lastErr
}

func deleteNATNetworkLocked() error {
	return deleteNetworkLocked(natNetworkGUID)
}

func cleanupNATNetworkLocked() error {
	exists, err := networkExistsLocked(natNetworkGUID)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	endpoints, err := listEndpointsOnNetworkLocked(natNetworkGUID.String())
	if err != nil {
		return err
	}
	if len(endpoints) != 0 {
		return nil
	}
	return deleteNATNetworkLocked()
}

// DeleteNATEndpoint deletes a run's endpoint and removes the shared NAT network
// once no Paca endpoint remains on it. Deleting an already missing endpoint is
// not an error.
func DeleteNATEndpoint(id string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	guid, err := ParseGUID(id)
	if err != nil {
		return err
	}
	if err := ensureHCN(); err != nil {
		return err
	}
	return withPoolLock(natLockName, func() error {
		if err := deleteEndpointLocked(guid); err != nil {
			return err
		}
		return cleanupNATNetworkLocked()
	})
}

// CleanupOrphanNATEndpoints removes endpoints created by this Paca home that
// are not referenced by an active run and then removes an empty NAT network.
func CleanupOrphanNATEndpoints(homeDir string, activeIDs map[string]bool) error {
	if err := ensureHCN(); err != nil {
		return err
	}
	return withPoolLock(natLockName, func() error {
		exists, err := networkExistsLocked(natNetworkGUID)
		if err != nil || !exists {
			return err
		}
		endpoints, err := listEndpointsOnNetworkLocked(natNetworkGUID.String())
		if err != nil {
			return err
		}
		prefix := homeEndpointPrefix(homeDir)
		active := map[string]bool{}
		for id := range activeIDs {
			active[strings.ToLower(id)] = true
		}
		for _, endpoint := range endpoints {
			if active[strings.ToLower(endpoint.ID)] {
				continue
			}
			if !strings.HasPrefix(endpoint.Name, prefix) {
				continue
			}
			guid, err := ParseGUID(endpoint.ID)
			if err != nil {
				continue
			}
			if err := deleteEndpointLocked(guid); err != nil {
				return err
			}
		}
		return cleanupNATNetworkLocked()
	})
}
