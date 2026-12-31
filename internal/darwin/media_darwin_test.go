//go:build darwin && !ios && cgo

package darwin

import (
	"testing"
	"time"
)

func TestMediaProgress(t *testing.T) {
	start := time.Now()
	p := playbackStamp{start, true, 1000, 30000}
	now := start.Add(time.Second)
	if p.needsUpdate(now, true, 2000, 30000) || !p.needsUpdate(now, false, 2000, 30000) || !p.needsUpdate(now, true, 8000, 30000) || !p.needsUpdate(now, true, 2000, 40000) {
		t.Fatal("unexpected playback refresh")
	}
}
