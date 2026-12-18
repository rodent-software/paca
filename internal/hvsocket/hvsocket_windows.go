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
	"time"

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

// DialVsockRetry dials a guest AF_VSOCK port with overlapping attempts. Early
// attempts before the guest listener binds can stall in connectex until their
// context deadline; overlapping attempts let the first ready connection win.
func DialVsockRetry(ctx context.Context, runtimeID string, port uint32) (net.Conn, error) {
	vm, err := guid.FromString(runtimeID)
	if err != nil {
		return nil, fmt.Errorf("runtime id: %w", err)
	}
	addr := &winio.HvsockAddr{VMID: vm, ServiceID: winio.VsockServiceID(port)}
	dialCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	type result struct {
		conn *winio.HvsockConn
		err  error
	}
	results := make(chan result)
	pending := 0
	launch := func() {
		pending++
		go func() {
			conn, dialErr := winio.Dial(dialCtx, addr)
			if dialErr == nil {
				select {
				case results <- result{conn: conn}:
				case <-done:
					_ = conn.Close()
				}
				return
			}
			select {
			case results <- result{err: dialErr}:
			case <-done:
			}
		}()
	}
	launch()
	ticker := time.NewTicker(dialInterval)
	defer ticker.Stop()
	var lastErr error
	for {
		select {
		case r := <-results:
			pending--
			if r.conn != nil {
				return r.conn, nil
			}
			lastErr = r.err
		case <-ticker.C:
			if pending < 8 {
				launch()
			}
		case <-ctx.Done():
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			return nil, fmt.Errorf("dial vsock %s:%d: %w", runtimeID, port, lastErr)
		}
	}
}

const (
	dialInterval   = 250 * time.Millisecond
	dialMaxPending = 64
)

// Dial connects the host to the guest agent for an HCS compute-system
// RuntimeId. The caller owns closing the returned connection.
//
// A Windows guest's agent service starts only after Windows has booted, and a
// winio HvSocket connect attempted before the guest listener binds does not
// complete when the listener appears later: it stalls for the ~30 s Windows
// HvSocket connect timeout. The guest is booted within a few seconds, so dial
// attempts overlap and the first successful attempt wins; attempts started
// before the listener exists are abandoned until their connect returns. This
// avoids paying the connect timeout on every cold boot while still handling
// slow-booting images and immediate connects after snapshot restore.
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
	dialCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	type result struct {
		conn *winio.HvsockConn
		err  error
	}
	results := make(chan result)
	pending := 0
	launch := func() {
		pending++
		go func() {
			conn, dialErr := winio.Dial(dialCtx, addr)
			if dialErr == nil {
				select {
				case results <- result{conn: conn}:
				case <-done:
					_ = conn.Close()
				}
				return
			}
			select {
			case results <- result{err: dialErr}:
			case <-done:
			}
		}()
	}
	launch()
	ticker := time.NewTicker(dialInterval)
	defer ticker.Stop()
	var lastErr error
	for {
		select {
		case r := <-results:
			pending--
			if r.conn != nil {
				return r.conn, nil
			}
			lastErr = r.err
		case <-ticker.C:
			if pending < dialMaxPending {
				launch()
			}
		case <-ctx.Done():
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			return nil, fmt.Errorf("dial hvsocket %s: %w", runtimeID, lastErr)
		}
	}
}
