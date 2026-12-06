// Package proxy splices two stream connections.
package proxy

import (
	"io"
	"net"
)

// Splice copies bytes in both directions until both directions finish. A
// half-close is propagated when the destination supports it, so protocols that
// signal request completion with a write shutdown still receive the response.
func Splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(a, b)
		closeWrite(a)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(b, a)
		closeWrite(b)
		done <- struct{}{}
	}()
	<-done
	<-done
}

func closeWrite(conn net.Conn) {
	if closer, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = closer.CloseWrite()
	}
}
