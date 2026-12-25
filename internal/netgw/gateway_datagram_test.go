//go:build linux || darwin

package netgw

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestGatewayAcceptsBareEthernetDatagrams(t *testing.T) {
	policy := writeGatewayPolicy(t, gatewayTestPolicy)
	g, _ := newTestGateway(t, policy, &testResolver{})

	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	hostFile := os.NewFile(uintptr(fds[0]), "host-net")
	hostConn, err := net.FileConn(hostFile)
	_ = hostFile.Close()
	if err != nil {
		_ = unix.Close(fds[1])
		t.Fatal(err)
	}
	guestFile := os.NewFile(uintptr(fds[1]), "guest-net")
	guestConn, err := net.FileConn(guestFile)
	_ = guestFile.Close()
	if err != nil {
		_ = hostConn.Close()
		t.Fatal(err)
	}
	defer guestConn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- g.AcceptDatagram(ctx, hostConn) }()
	defer func() {
		cancel()
		_ = hostConn.Close()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) &&
				!strings.Contains(err.Error(), "use of closed network connection") {
				t.Errorf("AcceptDatagram: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("AcceptDatagram did not stop")
		}
	}()

	guestMAC := []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	guestIP := net.ParseIP("192.168.127.2").To4()
	gatewayIP := net.ParseIP("192.168.127.1").To4()
	frame := make([]byte, 42)
	copy(frame[0:6], []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	copy(frame[6:12], guestMAC)
	binary.BigEndian.PutUint16(frame[12:14], 0x0806) // ARP
	binary.BigEndian.PutUint16(frame[14:16], 1)      // Ethernet
	binary.BigEndian.PutUint16(frame[16:18], 0x0800) // IPv4
	frame[18], frame[19] = 6, 4
	binary.BigEndian.PutUint16(frame[20:22], 1) // request
	copy(frame[22:28], guestMAC)
	copy(frame[28:32], guestIP)
	copy(frame[38:42], gatewayIP)
	if _, err := guestConn.Write(frame); err != nil {
		t.Fatal(err)
	}
	_ = guestConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	reply := make([]byte, 2048)
	n, err := guestConn.Read(reply)
	if err != nil {
		t.Fatalf("read ARP reply: %v", err)
	}
	if n < 42 || binary.BigEndian.Uint16(reply[12:14]) != 0x0806 {
		t.Fatalf("reply is not an ARP frame: %x", reply[:n])
	}
	if binary.BigEndian.Uint16(reply[20:22]) != 2 {
		t.Fatalf("ARP op = %d, want reply", binary.BigEndian.Uint16(reply[20:22]))
	}
	if !net.IP(reply[28:32]).Equal(gatewayIP) {
		t.Fatalf("ARP sender IP = %s, want %s", net.IP(reply[28:32]), gatewayIP)
	}
	if !net.IP(reply[38:42]).Equal(guestIP) {
		t.Fatalf("ARP target IP = %s, want %s", net.IP(reply[38:42]), guestIP)
	}
}
