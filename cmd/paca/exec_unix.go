//go:build linux || darwin

package main

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/runtime"
)

func runExec(dir, name string, options runtime.ExecOptions) (int32, error) {
	var signalMu sync.Mutex
	var sendSignal func(int32) error
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			signalMu.Lock()
			send := sendSignal
			signalMu.Unlock()
			if send == nil {
				continue
			}
			if value, ok := sig.(syscall.Signal); ok {
				_ = send(int32(value))
			}
		}
	}()
	options.OnSignal = func(send func(int32) error) {
		signalMu.Lock()
		sendSignal = send
		signalMu.Unlock()
	}
	return runtime.Exec(dir, name, options)
}

func cleanupPlatformGC(string, bool) error { return nil }

func runVMHost(runDir string, boot time.Duration, _ int32) error {
	return runtime.Daemon(runDir, boot)
}
