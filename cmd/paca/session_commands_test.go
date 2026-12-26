//go:build linux || darwin

package main

import (
	"os"
	"strings"
	"testing"
)

func TestSessionCommandArgumentErrors(t *testing.T) {
	home := t.TempDir()
	for name, call := range map[string]func() error{
		"run empty":           func() error { return runCommand(nil) },
		"run unknown":         func() error { return runCommand([]string{"img", "--bad"}) },
		"exec empty":          func() error { return execCommand(nil) },
		"exec name only":      func() error { return execCommand([]string{"job"}) },
		"exec unknown":        func() error { return execCommand([]string{"job", "--bad"}) },
		"exec missing cwd":    func() error { return execCommand([]string{"job", "--cwd"}) },
		"cp no args":          func() error { return cpCommand(nil) },
		"cp one arg":          func() error { return cpCommand([]string{"one"}) },
		"cp three args":       func() error { return cpCommand([]string{"a", "b", "c"}) },
		"cp unknown":          func() error { return cpCommand([]string{"--bad"}) },
		"stop empty":          func() error { return stopCommand(nil) },
		"stop two names":      func() error { return stopCommand([]string{"a", "b"}) },
		"stop unknown":        func() error { return stopCommand([]string{"--bad"}) },
		"remove empty":        func() error { return removeCommand(nil) },
		"remove two names":    func() error { return removeCommand([]string{"a", "b"}) },
		"remove unknown":      func() error { return removeCommand([]string{"--bad"}) },
		"ps unknown":          func() error { return psCommand(false, []string{"--bad"}) },
		"ps missing format":   func() error { return psCommand(false, []string{"--format"}) },
		"gc unknown":          func() error { return gcCommand([]string{"--bad"}) },
		"ip empty":            func() error { return ipCommand(nil) },
		"ip unknown":          func() error { return ipCommand([]string{"--bad"}) },
		"vmhost no run dir":   func() error { return vmhostCommand(nil) },
		"vmhost unknown":      func() error { return vmhostCommand([]string{"--bad"}) },
		"vmhost boot invalid": func() error { return vmhostCommand([]string{"--run-dir", "/tmp", "--boot-timeout=x"}) },
		"stop missing run":    func() error { return stopCommand([]string{"--home", home, "missing"}) },
		"remove missing run":  func() error { return removeCommand([]string{"--home", home, "missing"}) },
		"ip missing run":      func() error { return ipCommand([]string{"--home", home, "missing"}) },
		"cp missing run":      func() error { return cpCommand([]string{"--home", home, "missing:/x", "host"}) },
		"capabilities bad":    func() error { return capabilitiesCommand([]string{"--bad"}) },
		"capabilities extra":  func() error { return capabilitiesCommand([]string{"extra"}) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s unexpectedly succeeded", name)
		}
	}
}

func TestSessionCommandsOnEmptyHome(t *testing.T) {
	home := t.TempDir()
	if err := psCommand(false, []string{"--home", home}); err != nil {
		t.Fatalf("ps empty = %v", err)
	}
	if err := psCommand(true, []string{"--home=" + home}); err != nil {
		t.Fatalf("list empty = %v", err)
	}
	if err := psCommand(false, []string{"--home", home, "--format=json"}); err != nil {
		t.Fatalf("ps json empty = %v", err)
	}
	if err := psCommand(false, []string{"--home", home, "--format", "json"}); err != nil {
		t.Fatalf("ps format json empty = %v", err)
	}
	if err := gcCommand([]string{"--home", home, "--dry-run"}); err != nil {
		t.Fatalf("gc dry-run empty = %v", err)
	}
	if err := gcCommand([]string{"--home=" + home}); err != nil {
		t.Fatalf("gc empty = %v", err)
	}
	if err := capabilitiesCommand([]string{"--json"}); err != nil {
		t.Fatalf("capabilities json = %v", err)
	}
	if err := capabilitiesCommand(nil); err != nil {
		t.Fatalf("capabilities text = %v", err)
	}
	if err := cpCommand([]string{"--home", home, "a", "b"}); err == nil || !strings.Contains(err.Error(), "copy needs") {
		t.Fatalf("cp two host paths = %v", err)
	}
	_ = os.ErrNotExist
}
