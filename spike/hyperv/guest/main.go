//go:build windows

// Command spike-hyperv-guest is the guest half of the M0-B HvSocket spike.
//
// It listens on a stable AF_HYPERV service GUID and answers "ping" with
// "pong". It can run in a console or as a Windows service. It is not
// paca-agent; it only proves the HvSocket transport for the spike.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"github.com/Microsoft/go-winio/pkg/guid"
	"golang.org/x/sys/windows/svc"
)

const defaultServiceGUID = "b7f4b2d1-6a3c-4e8f-9d2a-1c5e7f9a0b3d"
const serviceName = "paca-hvspike-guest"

type guestOptions struct {
	serviceGUID string
	vmid        string
}

func main() {
	var (
		serviceGUID = flag.String("service-guid", defaultServiceGUID, "AF_HYPERV service GUID")
		vmid        = flag.String("vmid", "wildcard", "VMID to bind: wildcard or parent")
	)
	flag.Parse()

	opts := guestOptions{serviceGUID: strings.ToLower(*serviceGUID), vmid: *vmid}
	if isService, err := svc.IsWindowsService(); err == nil && isService {
		if err := svc.Run(serviceName, &serviceHandler{opts: opts}); err != nil {
			fmt.Fprintln(os.Stderr, "spike-hyperv-guest service:", err)
			os.Exit(1)
		}
		return
	}

	listener, err := listen(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "spike-hyperv-guest:", err)
		os.Exit(1)
	}
	defer listener.Close()
	fmt.Printf("listening on %s\n", listener.Addr())
	for {
		conn, err := listener.Accept()
		if err != nil {
			fmt.Fprintln(os.Stderr, "accept:", err)
			return
		}
		go serve(conn)
	}
}

func listen(opts guestOptions) (net.Listener, error) {
	svcGUID, err := guid.FromString(opts.serviceGUID)
	if err != nil {
		return nil, fmt.Errorf("service GUID: %w", err)
	}
	var vmid guid.GUID
	switch strings.ToLower(opts.vmid) {
	case "wildcard":
		vmid = winio.HvsockGUIDWildcard()
	case "parent":
		vmid = winio.HvsockGUIDParent()
	default:
		return nil, fmt.Errorf("vmid must be wildcard or parent, got %q", opts.vmid)
	}
	addr := &winio.HvsockAddr{VMID: vmid, ServiceID: svcGUID}
	return winio.ListenHvsock(addr)
}

func serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		switch strings.TrimSpace(line) {
		case "ping":
			if _, err := conn.Write([]byte("pong\n")); err != nil {
				return
			}
		case "quit":
			return
		default:
			if _, err := conn.Write([]byte("unknown\n")); err != nil {
				return
			}
		}
	}
}

type serviceHandler struct {
	opts guestOptions
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	listener, err := listen(h.opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "spike-hyperv-guest:", err)
		return false, 1
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for req := range requests {
		switch req.Cmd {
		case svc.Interrogate:
			status <- req.CurrentStatus
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			return false, 0
		}
	}
	return false, 0
}
