//go:build !windows

package player

import (
	"errors"

	"github.com/gopxl/beep/v2"
)

func decodePlatformFallback(formatKind string, data []byte, closeFn func() error) (beep.StreamSeekCloser, beep.Format, error) {
	return nil, beep.Format{}, errors.New("platform media decoder unavailable")
}
