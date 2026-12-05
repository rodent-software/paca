//go:build windows

package main

import "fmt"

func sessionCommand(command string, _ []string) {
	fail(fmt.Errorf("%s is not implemented on Windows yet (Hyper-V is M3)", command))
}

func imageCommitCommand(_ []string) {
	fail(fmt.Errorf("image commit is not implemented on Windows yet (Hyper-V is M3)"))
}

func imagePrepareCommand(_ []string) {
	fail(fmt.Errorf("image prepare is not implemented on Windows yet (Hyper-V is M3)"))
}
