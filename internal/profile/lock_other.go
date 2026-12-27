//go:build !unix && !windows

package profile

import (
	"errors"
	"os"
)

func lockFile(_ *os.File) error {
	return errors.New("profile locking is not supported on this platform")
}
func unlockFile(_ *os.File) error { return nil }
