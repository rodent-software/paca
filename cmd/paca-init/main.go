//go:build linux

// Command paca-init is the product guest init.
package main

import "rodent.software/paca/internal/guestinit"

func main() {
	guestinit.Main()
}
