//go:build linux

package main

import "testing"

func TestParseLinuxCreateVTpm(t *testing.T) {
	state, err := parseCreateArgs([]string{"win-base", "--vtpm"}, 60, parseLinuxCreateExtra)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Options.VTPM {
		t.Fatal("--vtpm was not parsed")
	}
	state, err = parseCreateArgs([]string{"win-base", "--vtpm=false"}, 60, parseLinuxCreateExtra)
	if err != nil {
		t.Fatal(err)
	}
	if state.Options.VTPM {
		t.Fatal("--vtpm=false was not parsed")
	}
	if _, err := parseCreateArgs([]string{"win-base", "--vtpm=maybe"}, 60, parseLinuxCreateExtra); err == nil {
		t.Fatal("invalid --vtpm boolean accepted")
	}
}
