//go:build windows

// Package hvsocket is Paca's AF_HYPERV transport between a Windows host and
// its HCS guest. Both ends use the same stable service GUID; the host dials the
// guest's compute-system RuntimeId, and the guest listens with the wildcard
// VMID.
package hvsocket

import (
	"context"
	"fmt"
	"net"

	winio "github.com/Microsoft/go-winio"
	"github.com/Microsoft/go-winio/pkg/guid"
)

// ServiceGUID is the stable AF_HYPERV service GUID used by paca-agent and the
// Windows HCS runtime. Keep it lowercase in HCS documents.
const ServiceGUID = "b7f4b2d1-6a3c-4e8f-9d2a-1c5e7f9a0b3d"

// Listen creates the guest-side HvSocket listener. The guest binds the
// wildcard VMID so the host can connect using this VM's RuntimeId.
func Listen() (net.Listener, error) {
	service, err := guid.FromString(ServiceGUID)
	if err != nil {
		return nil, fmt.Errorf("hvsocket service GUID: %w", err)
	}
	addr := &winio.HvsockAddr{
		VMID:      winio.HvsockGUIDWildcard(),
		ServiceID: service,
	}
	listener, err := winio.ListenHvsock(addr)
	if err != nil {
		return nil, fmt.Errorf("listen hvsocket %s: %w", ServiceGUID, err)
	}
	return listener, nil
}

// DialVsock connects the host to a Linux HCS guest's AF_VSOCK port. Linux
// guests use numeric AF_VSOCK ports rather than the Windows service GUID.
func DialVsock(ctx context.Context, runtimeID string, port uint32) (net.Conn, error) {
	vm, err := guid.FromString(runtimeID)
	if err != nil {
		return nil, fmt.Errorf("runtime id: %w", err)
	}
	addr := &winio.HvsockAddr{VMID: vm, ServiceID: winio.VsockServiceID(port)}
	conn, err := winio.Dial(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("dial vsock %s:%d: %w", runtimeID, port, err)
	}
	return conn, nil
}

// Dial connects the host to the guest agent for an HCS compute-system
// RuntimeId. The caller owns closing the returned connection.
func Dial(ctx context.Context, runtimeID string) (net.Conn, error) {
	vm, err := guid.FromString(runtimeID)
	if err != nil {
		return nil, fmt.Errorf("runtime id: %w", err)
	}
	service, err := guid.FromString(ServiceGUID)
	if err != nil {
		return nil, fmt.Errorf("hvsocket service GUID: %w", err)
	}
	addr := &winio.HvsockAddr{VMID: vm, ServiceID: service}
	conn, err := winio.Dial(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("dial hvsocket %s: %w", runtimeID, err)
	}
	return conn, nil
}
