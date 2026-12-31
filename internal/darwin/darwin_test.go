//go:build darwin && !ios

package darwin

import (
	"os"
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

func TestHotkeyMapping(t *testing.T) {
	cases := []struct {
		vk uint32
		ok bool
	}{
		{'P', true},
		{'L', true},
		{'D', true},
		{0x25, true}, // Left
		{0x27, true}, // Right
		{0x20, true}, // Space
		{0x70, true}, // F1
		{0x00, false},
		{0xFF, false},
	}
	for _, tc := range cases {
		_, gotOK := vkToMacKeyCode(tc.vk)
		if gotOK != tc.ok {
			t.Fatalf("vkToMacKeyCode(0x%X) ok=%v, want %v", tc.vk, gotOK, tc.ok)
		}
	}

	gotMods := configModsToCarbon(config.ModControl | config.ModAlt | config.ModShift | config.ModWin)
	wantMods := carbonControlKey | carbonOptionKey | carbonShiftKey | carbonCmdKey
	if gotMods != wantMods {
		t.Fatalf("configModsToCarbon = 0x%X, want 0x%X", gotMods, wantMods)
	}
}

func TestXMLEscape(t *testing.T) {
	in := `/Applications/My & "Test" <App>.app`
	got := xmlEscape(in)
	want := `/Applications/My &amp; &#34;Test&#34; &lt;App&gt;.app`
	if got != want {
		t.Fatalf("xmlEscape = %q, want %q", got, want)
	}
}

func TestCoreTextFontsAndSystemQueries(t *testing.T) {
	fonts := ListSystemFonts()
	if len(fonts) == 0 {
		t.Fatal("ListSystemFonts returned empty list")
	}

	resolved := false
	for _, fam := range []string{"PingFang SC", "Hiragino Sans GB", "STHeiti", "Helvetica"} {
		rp, _, _, _, ok := ResolveFontFilesForWeight(fam, 400)
		if ok && rp != "" {
			if _, err := os.Stat(rp); err == nil {
				resolved = true
				t.Logf("resolved %q -> %s", fam, rp)
				break
			}
		}
	}
	if !resolved {
		t.Fatal("failed to resolve any standard macOS font file via CoreText")
	}

	if _, _, _, _, ok := ResolveFontFilesForWeight("MusicFoxDefinitelyNonExistentFontXYZ123", 400); ok {
		t.Fatal("expected nonexistent font family resolution to fail")
	}

	devs, volPct, _, _ := QueryAudioEnv("default")
	if len(devs) == 0 || devs[0].ID != "default" {
		t.Fatalf("unexpected audio devices: %+v", devs)
	}
	if volPct < 0 || volPct > 100 {
		t.Fatalf("volume percent out of range: %d", volPct)
	}

	_ = IsDarkMode()
	_, _, _, _ = SystemAccentColor()

	var called bool
	SetWindowFrameCallback(func(x, y, w, h int, zoomed, mini, fullscreen bool) {
		called = x == 10 && y == 20 && w == 800 && h == 600 && zoomed && !mini && !fullscreen
	})
	t.Cleanup(func() { SetWindowFrameCallback(nil) })
	goDarwinOnWindowFrameChanged(10, 20, 800, 600, 1, 0, 0)
	if !called {
		t.Fatal("SetWindowFrameCallback was not invoked with expected frame values")
	}

	// Zero-pointer and detach calls must be non-blocking and safe.
	RefreshViewFrameAsync(0)
	DetachViewWindow()
}

func TestOverlayAndTrayLyricSkipAndDedup(t *testing.T) {
	ovl := &OverlayController{enabled: false}
	st1 := OverlayState{Line1: "Line 1", Line2: "Sub 1", Playing: true}
	if ovl.shouldPushOverlayLocked(st1, 10) {
		t.Fatal("expected disabled overlay to skip lyric update")
	}
	if !ovl.pendingValid || ovl.pendingOv.Line1 != "Line 1" {
		t.Fatal("expected disabled overlay to retain latest pending lyric")
	}
	ovl.enabled = true
	if !ovl.shouldPushOverlayLocked(st1, 10) {
		t.Fatal("expected enabled overlay to accept first lyric update")
	}
	if ovl.shouldPushOverlayLocked(st1, 10) {
		t.Fatal("expected enabled overlay to deduplicate identical lyric update")
	}
	if !ovl.shouldPushOverlayLocked(st1, 11) {
		t.Fatal("expected enabled overlay to accept changed sweep key")
	}

	tr := &TrayController{}
	if tr.shouldPushLyricLocked("Line 1", false) {
		t.Fatal("expected disabled menu-bar lyric to skip update")
	}
	if tr.lastLyr != "Line 1" {
		t.Fatalf("expected lastLyr saved while disabled, got %q", tr.lastLyr)
	}
	if !tr.shouldPushLyricLocked("Line 1", true) {
		t.Fatal("expected enabling menu-bar lyric to push update")
	}
	if tr.shouldPushLyricLocked("Line 1", true) {
		t.Fatal("expected identical menu-bar lyric update to be deduplicated")
	}
	if !tr.shouldPushLyricLocked("Line 2", false) {
		t.Fatal("expected disabling menu-bar lyric to push clear transition once")
	}
	if tr.shouldPushLyricLocked("Line 3", false) {
		t.Fatal("expected subsequent updates while disabled to be skipped")
	}
}
