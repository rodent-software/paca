package runtime

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/proxy"
)

// agentForwards owns host loopback listeners that tunnel to guest loopback
// TCP ports through the agent. Linux guests and Windows HCS use it for
// `paca run` and the run daemon, so every accepted host connection gets its own
// agent connection. On Windows this publishes services without a guest network
// adapter.
type agentForwards struct {
	ctx     context.Context
	cancel  context.CancelFunc
	machine hypervisor.Machine
	port    uint32
	logf    func(string)

	mu        sync.Mutex
	listeners []net.Listener
	conns     map[net.Conn]struct{}
	closed    bool
	wg        sync.WaitGroup
}

func parsePublish(mapping string) (int, uint16, error) {
	parts := strings.Split(mapping, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid publish mapping %q; use <host-port>:<guest-port>", mapping)
	}
	host, err := strconv.Atoi(parts[0])
	if err != nil || host < 1 || host > 65535 {
		return 0, 0, fmt.Errorf("invalid publish host port %q", parts[0])
	}
	guestPort, err := strconv.Atoi(parts[1])
	if err != nil || guestPort < 1 || guestPort > 65535 {
		return 0, 0, fmt.Errorf("invalid publish guest port %q", parts[1])
	}
	return host, uint16(guestPort), nil
}

func validatePublish(mappings []string) error {
	for _, mapping := range mappings {
		if _, _, err := parsePublish(mapping); err != nil {
			return err
		}
	}
	return nil
}

func startAgentForwards(ctx context.Context, machine hypervisor.Machine, agentPort uint32, mappings []string, logf func(string)) (*agentForwards, error) {
	ctx, cancel := context.WithCancel(ctx)
	f := &agentForwards{
		ctx:     ctx,
		cancel:  cancel,
		machine: machine,
		port:    agentPort,
		logf:    logf,
		conns:   make(map[net.Conn]struct{}),
	}
	if len(mappings) == 0 {
		return f, nil
	}
	for _, mapping := range mappings {
		hostPort, guestPort, err := parsePublish(mapping)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(hostPort)))
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("publish %s: %w", mapping, err)
		}
		tcpAddr, ok := listener.Addr().(*net.TCPAddr)
		if !ok {
			_ = listener.Close()
			_ = f.Close()
			return nil, fmt.Errorf("publish %s: listener address is %T, want *net.TCPAddr", mapping, listener.Addr())
		}
		f.listeners = append(f.listeners, listener)
		if f.logf != nil {
			f.logf(fmt.Sprintf("forward 127.0.0.1:%d -> guest 127.0.0.1:%d", tcpAddr.Port, guestPort))
		}
		f.wg.Add(1)
		go func(listener net.Listener, guestPort uint16) {
			defer f.wg.Done()
			f.accept(listener, guestPort)
		}(listener, guestPort)
	}
	return f, nil
}

func (f *agentForwards) accept(listener net.Listener, guestPort uint16) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			f.handle(conn, guestPort)
		}()
	}
}

func (f *agentForwards) handle(conn net.Conn, guestPort uint16) {
	defer conn.Close()
	agentConn, err := f.machine.AgentConn(f.ctx, f.port, 30*time.Second)
	if err != nil {
		return
	}
	client, err := guest.Connect(agentConn, 10*time.Second)
	if err != nil {
		return
	}
	remote, err := client.Dial(guestPort)
	if err != nil {
		return
	}
	defer remote.Close()
	if !f.track(conn, remote) {
		return
	}
	defer f.untrack(conn, remote)
	proxy.Splice(conn, remote)
}

func (f *agentForwards) track(conns ...net.Conn) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return false
	}
	for _, conn := range conns {
		f.conns[conn] = struct{}{}
	}
	return true
}

func (f *agentForwards) untrack(conns ...net.Conn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, conn := range conns {
		delete(f.conns, conn)
	}
}

// Close stops listeners and active forwarded connections and waits for the
// handlers to return.
func (f *agentForwards) Close() error {
	if f == nil {
		return nil
	}
	f.cancel()
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	listeners := f.listeners
	f.listeners = nil
	conns := make([]net.Conn, 0, len(f.conns))
	for conn := range f.conns {
		conns = append(conns, conn)
	}
	f.mu.Unlock()
	for _, listener := range listeners {
		_ = listener.Close()
	}
	for _, conn := range conns {
		_ = conn.Close()
	}
	f.wg.Wait()
	return nil
}
