package profile

import (
	"fmt"
	"os"
)

// WithLock serializes cooperating LDR writers of the same profile across processes.
func WithLock(path string, operation func() error) error {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("open profile lock: %w", err)
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return fmt.Errorf("lock profile: %w", err)
	}
	defer unlockFile(f)
	return operation()
}
