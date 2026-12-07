//go:build linux

// Command paca-net is the guest-side half of Paca's user-mode network.
package main

import "rodent.software/paca/internal/guestnet"

func main() {
	guestnet.Main()
}
