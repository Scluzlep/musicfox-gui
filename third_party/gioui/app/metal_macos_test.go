//go:build darwin && !ios && !nometal

package app

import "testing"

func TestMetalFullscreenPresentation(t *testing.T) {
	for _, tc := range []struct {
		name, override string
		transaction    bool
	}{
		{"Apple M4", "", true},
		{"AMD Radeon Pro 5500M", "", true},
		{"Intel Iris Plus Graphics", "", true},
		{"", "", true},
		{"Qualcomm Adreno 740", "", false},
		{"UniXNU", "", false},
		{"NativeMetal V2", "", false},
		{"ADRENO 740", "auto", false},
		{"Adreno 740", "0", true},
		{"Apple M4", "1", false},
	} {
		c := mtlContext{window: new(window), transaction: metalUsesTransaction(tc.name, tc.override)}
		if c.transaction != tc.transaction {
			t.Errorf("device %q override %q: transaction=%v, want %v", tc.name, tc.override, c.transaction, tc.transaction)
		}
		// Repeated fullscreen frames include showing and hiding the menu bar.
		for _, fullscreen := range []bool{false, true, true, false, true, false} {
			c.window.metalFullscreen.Store(fullscreen)
			var want metalFramePolicy
			if fullscreen && !tc.transaction {
				want = metalFramePolicy{composite: true, waitForCompletion: true}
			}
			if got := c.framePolicy(); got != want {
				t.Errorf("device %q override %q fullscreen=%v: policy=%+v, want %+v", tc.name, tc.override, fullscreen, got, want)
			}
		}
	}
}
