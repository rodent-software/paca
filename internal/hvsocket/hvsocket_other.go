//go:build !windows

package hvsocket

import (
	"context"
	"errors"
	"net"
)

const ServiceGUID = "b7f4b2d1-6a3c-4e8f-9d2a-1c5e7f9a0b3d"

func Listen() (net.Listener, error) {
	return nil, errors.New("hvsocket is only available on Windows")
}

func Dial(context.Context, string) (net.Conn, error) {
	return nil, errors.New("hvsocket is only available on Windows")
}

func DialVsock(context.Context, string, uint32) (net.Conn, error) {
	return nil, errors.New("hvsocket is only available on Windows")
}
