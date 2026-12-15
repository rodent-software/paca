//go:build windows

package agentcmd

import (
	"context"
	"errors"
	"io"
	"log"
	"net"

	"golang.org/x/sys/windows/svc"
)

const serviceName = "paca-agent"

func maybeRunService(port uint32, once bool) (bool, error) {
	isService, err := svc.IsWindowsService()
	if err != nil || !isService {
		return false, nil
	}
	return true, svc.Run(serviceName, &serviceHandler{port: port, once: once})
}

type serviceHandler struct {
	port uint32
	once bool
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}

	listener, err := listenForService(h.port)
	if err != nil {
		return false, 1
	}
	defer listener.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errs := make(chan error, 1)
	go func() {
		errs <- serveListener(ctx, listener, h.once, log.New(io.Discard, "", 0))
	}()

	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				if err := <-errs; err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
					return false, 1
				}
				return false, 0
			}
		case err := <-errs:
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
				return false, 1
			}
			return false, 0
		}
	}
}
