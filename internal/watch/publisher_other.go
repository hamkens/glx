//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package watch

import (
	"errors"
	"os"
)

func lockSnapshot(_, _ string) (*os.File, error) {
	return nil, errors.New("Herdr snapshot publishing is unavailable on this platform")
}
