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
		if got := metalUsesTransaction(tc.name, tc.override); got != tc.transaction {
			t.Errorf("device %q override %q: transaction=%v, want %v", tc.name, tc.override, got, tc.transaction)
		}
	}
}
