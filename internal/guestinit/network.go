//go:build linux

package guestinit

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// configureHCSNetwork configures the synthetic Hyper-V NIC attached to an HCS
// Linux guest. HCN assigns a static IP/gateway/MAC per endpoint; the guest
// only needs to bring the interface up and add the address and default route.
func configureHCSNetwork(address, gateway string) error {
	if _, _, err := net.ParseCIDR(withDefaultPrefix(address)); err != nil {
		return fmt.Errorf("guest address %q: %w", address, err)
	}
	if net.ParseIP(gateway) == nil {
		return fmt.Errorf("invalid gateway %q", gateway)
	}
	deadline := time.Now().Add(15 * time.Second)
	var last error
	for {
		last = configureHCSNetworkOnce(address, gateway)
		if last == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return last
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func withDefaultPrefix(address string) string {
	for _, r := range address {
		if r == '/' {
			return address
		}
	}
	return address + "/24"
}

func configureHCSNetworkOnce(address, gateway string) error {
	ip, network, err := net.ParseCIDR(withDefaultPrefix(address))
	if err != nil {
		return fmt.Errorf("guest address: %w", err)
	}
	links, err := netlink.LinkList()
	if err != nil {
		return fmt.Errorf("list network interfaces: %w", err)
	}
	var link netlink.Link
	for _, candidate := range links {
		if candidate.Attrs().Name == "lo" {
			continue
		}
		link = candidate
		break
	}
	if link == nil {
		return errors.New("no network interface appeared")
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return fmt.Errorf("bring up %s: %w", link.Attrs().Name, err)
	}
	addr := &netlink.Addr{IPNet: &net.IPNet{IP: ip, Mask: network.Mask}}
	if err := netlink.AddrAdd(link, addr); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("add address to %s: %w", link.Attrs().Name, err)
	}
	gw := net.ParseIP(gateway)
	if err := netlink.RouteAdd(&netlink.Route{LinkIndex: link.Attrs().Index, Gw: gw}); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("default route via %s: %w", gateway, err)
	}
	return nil
}
