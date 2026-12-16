//go:build windows

package agent

import (
	"errors"
	"fmt"
	"net"
	"sync"

	"rodent.software/paca/internal/hvsocket"
)

// Listen creates the guest-side agent listeners. An HCS Windows guest uses
// AF_HYPERV (HvSocket); a Windows guest under Virtualization.framework uses
// virtio-vsock through the virtio-win viosock driver. The same agent binary
// serves both: it listens on whichever transport the guest provides and accepts
// connections from either.
func Listen(port uint32) (net.Listener, error) {
	hv, hvErr := hvsocket.Listen()
	vs, vsErr := listenVsock(port)
	switch {
	case hvErr == nil && vsErr == nil:
		return newMultiListener(hv, vs), nil
	case hvErr == nil:
		return hv, nil
	case vsErr == nil:
		return vs, nil
	default:
		return nil, fmt.Errorf("no Windows agent transport: hvsocket: %v; vsock port %d: %w", hvErr, port, vsErr)
	}
}

type listenerResult struct {
	conn net.Conn
	err  error
}

type multiListener struct {
	listeners []net.Listener
	results   chan listenerResult
	done      chan struct{}
	closeOnce sync.Once
}

func newMultiListener(listeners ...net.Listener) *multiListener {
	l := &multiListener{
		listeners: listeners,
		results:   make(chan listenerResult, len(listeners)),
		done:      make(chan struct{}),
	}
	for _, listener := range listeners {
		go func(listener net.Listener) {
			for {
				conn, err := listener.Accept()
				if err != nil {
					select {
					case l.results <- listenerResult{err: err}:
					case <-l.done:
					}
					return
				}
				select {
				case l.results <- listenerResult{conn: conn}:
				case <-l.done:
					_ = conn.Close()
					return
				}
			}
		}(listener)
	}
	return l
}

func (l *multiListener) Accept() (net.Conn, error) {
	active := len(l.listeners)
	var lastErr error
	for {
		select {
		case <-l.done:
			return nil, net.ErrClosed
		case result := <-l.results:
			if result.err != nil {
				lastErr = result.err
				active--
				if active == 0 {
					if lastErr == nil {
						lastErr = errors.New("all listeners closed")
					}
					return nil, lastErr
				}
				continue
			}
			return result.conn, nil
		}
	}
}

func (l *multiListener) Close() error {
	l.closeOnce.Do(func() { close(l.done) })
	var firstErr error
	for _, listener := range l.listeners {
		if err := listener.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (l *multiListener) Addr() net.Addr { return l.listeners[0].Addr() }
