//go:build !linux && !darwin

package cli

import (
	"errors"

	"rodent.software/paca/pacafile"
)

func executeBuild(_ pacafile.Plan, _ string, _ map[string]string, _ string, _, _ bool) error {
	return errors.New("Pacafile build is not implemented on this host yet")
}
