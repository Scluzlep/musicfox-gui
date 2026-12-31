//go:build darwin && !ios

package ui

import (
	"image"
	"testing"

	"gioui.org/app"
)

func TestDarwinPlacementCacheNonBlocking(t *testing.T) {
	darwinPlaceMu.Lock()
	saved := darwinPlaceCached
	darwinPlaceCached.ok = false
	darwinPlaceCached.x, darwinPlaceCached.y, darwinPlaceCached.w, darwinPlaceCached.h = 0, 0, 0, 0
	darwinPlaceCached.maximized, darwinPlaceCached.minimized, darwinPlaceCached.full = false, false, false
	darwinPlaceMu.Unlock()
	t.Cleanup(func() {
		darwinPlaceMu.Lock()
		darwinPlaceCached = saved
		darwinPlaceMu.Unlock()
	})

	if _, _, _, _, _, _, _, ok := platformQueryPlacement(0); ok {
		t.Fatal("expected empty cache to report ok=false")
	}

	a := &App{lastPxPerDp: 2}
	updateDarwinPlacementFromConfig(a, app.ConfigEvent{
		Config: app.Config{Size: image.Pt(2240, 1480), Mode: app.Windowed},
	})
	_, _, w, h, max, mini, full, ok := platformQueryPlacement(0)
	if !ok || w != 1120 || h != 740 || max || mini || full {
		t.Fatalf("ConfigEvent fallback = (%d,%d max=%v mini=%v full=%v ok=%v), want (1120,740 false false false true)", w, h, max, mini, full, ok)
	}

	updateDarwinPlacementCache(120, 80, 1280, 820, true, false, false)
	x, y, w, h, max, mini, full, ok := platformQueryPlacement(0xdeadbeef)
	if !ok || x != 120 || y != 80 || w != 1280 || h != 820 || !max || mini || full {
		t.Fatalf("cached placement = (%d,%d %dx%d max=%v mini=%v full=%v ok=%v)", x, y, w, h, max, mini, full, ok)
	}
}
