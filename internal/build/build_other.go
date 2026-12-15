//go:build !linux && !darwin && !windows

package build

import (
	"errors"

	"rodent.software/paca/pacafile"
)

func Execute(_ pacafile.Plan, _ string, _ map[string]string, _ string, _, _ bool, _ Options) error {
	return errors.New("Pacafile build is not implemented on this host yet")
}
