//go:build darwin && !ios && !nometal

package app

import "testing"

func TestMetalFullscreenPolicy(t *testing.T) {
	for _, tc := range []struct {
		affected bool
		override string
		enabled  bool
	}{
		{true, "", true}, {false, "", false}, {true, "0", false}, {false, "1", true},
	} {
		w := new(window)
		policy := fullscreenWaitPolicy(w, tc.affected, tc.override)
		for _, full := range []bool{false, true, false} {
			w.metalFullscreen.Store(full)
			if direct := policy != nil; direct != tc.enabled {
				t.Fatalf("policy %+v fullscreen=%v direct=%v", tc, full, direct)
			}
			if got := policy != nil && policy(); got != (full && tc.enabled) {
				t.Fatalf("policy %+v fullscreen=%v wait=%v", tc, full, got)
			}
		}
	}
}
