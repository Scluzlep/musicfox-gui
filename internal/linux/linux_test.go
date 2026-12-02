//go:build linux && !android

package linux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

func TestStartManagerHeadless(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")

	cfg := config.DefaultConfig()
	mgr, err := StartManager(cfg, ActionCallbacks{})
	if err != nil {
		t.Fatalf("StartManager headless error: %v", err)
	}
	mgr.UpdateLyric(OverlayState{Line1: "Test Line 1", Line2: "Test Line 2", DoubleLine: true, Playing: true})
	mgr.UpdateShell(ShellState{TrackID: 42, TrackName: "Song", Artist: "Artist", Playing: true, Volume: 0.7, PlayMode: "shuffle"})
	mgr.UpdateTrackMedia(42, "Song", "Artist", "Album", "")
	mgr.UpdatePlaybackMedia(true, 1000, 120000)
	mgr.ApplyConfig(cfg)
	mgr.SetHotkeysSuspended(true)
	mgr.SetHotkeysSuspended(false)
	mgr.Close()
	mgr.Close()
}

func TestMPRISHelpers(t *testing.T) {
	if got := playbackStatusString(0, false); got != "Stopped" {
		t.Fatalf("expected Stopped for trackID=0, got %q", got)
	}
	if got := playbackStatusString(12, true); got != "Playing" {
		t.Fatalf("expected Playing, got %q", got)
	}
	if got := playbackStatusString(12, false); got != "Paused" {
		t.Fatalf("expected Paused, got %q", got)
	}

	cases := []struct {
		mode    string
		loop    string
		shuffle bool
	}{
		{"single", "Track", false},
		{"list", "None", false},
		{"shuffle", "Playlist", true},
		{"loop", "Playlist", false},
	}
	for _, tc := range cases {
		loop, shuf := playModeToMPRIS(tc.mode)
		if loop != tc.loop || shuf != tc.shuffle {
			t.Fatalf("playModeToMPRIS(%q) = (%q, %v), want (%q, %v)", tc.mode, loop, shuf, tc.loop, tc.shuffle)
		}
	}

	meta := buildMPRISMetadata(99, "Hello", "Alice", "Wonder", "https://example.com/a.jpg", 185000)
	if len(meta) == 0 {
		t.Fatal("expected non-empty MPRIS metadata")
	}
	if _, ok := meta["mpris:trackid"]; !ok {
		t.Fatal("missing mpris:trackid")
	}
	if _, ok := meta["xesam:title"]; !ok {
		t.Fatal("missing xesam:title")
	}
	if empty := buildMPRISMetadata(0, "", "", "", "", 0); len(empty) != 0 {
		t.Fatalf("expected empty metadata for trackID=0, got %d keys", len(empty))
	}
}

func TestTrayPixmapAndMenuTree(t *testing.T) {
	pix := buildTrayPixmaps()
	if len(pix) != 1 {
		t.Fatalf("expected 1 tray pixmap, got %d", len(pix))
	}
	if pix[0].Width != 64 || pix[0].Height != 64 || len(pix[0].Data) != 64*64*4 {
		t.Fatalf("unexpected tray pixmap dims %dx%d len=%d", pix[0].Width, pix[0].Height, len(pix[0].Data))
	}
	nonZeroAlpha := false
	for i := 0; i < len(pix[0].Data); i += 4 {
		if pix[0].Data[i] > 0 {
			nonZeroAlpha = true
			break
		}
	}
	if !nonZeroAlpha {
		t.Fatal("expected non-zero ARGB32 alpha in tray pixmap")
	}

	tr := &TrayController{
		cfg: config.DefaultConfig(),
		shell: ShellState{
			TrackID:   1,
			TrackName: "Demo Track",
			Artist:    "Demo Artist",
			Playing:   true,
			PlayMode:  "shuffle",
			MiniMode:  true,
		},
	}
	root := tr.buildMenuTreeLocked()
	if len(root.Children) < 10 {
		t.Fatalf("expected populated tray menu children, got %d", len(root.Children))
	}
	if item, ok := findMenuItem(root, menuTogglePlay); !ok {
		t.Fatal("missing toggle play menu item")
	} else if lbl, _ := item.Properties["label"].Value().(string); !strings.Contains(lbl, "暂停") {
		t.Fatalf("expected pause label while playing, got %q", lbl)
	}
	if item, ok := findMenuItem(root, menuQuit); !ok {
		t.Fatal("missing quit menu item")
	} else if lbl, _ := item.Properties["label"].Value().(string); !strings.Contains(lbl, "退出") {
		t.Fatalf("unexpected quit label %q", lbl)
	}
}

func TestHotkeyMappingsAndPactlParser(t *testing.T) {
	mods := configModsToX11(config.ModControl | config.ModAlt | config.ModShift | config.ModWin)
	if mods == 0 {
		t.Fatal("expected non-zero X11 modifier mask")
	}
	if sym := vkToX11KeySym('P'); sym == 0 {
		t.Fatal("expected non-zero KeySym for 'P'")
	}
	if sym := vkToX11KeySym(0x20); sym == 0 {
		t.Fatal("expected non-zero KeySym for Space")
	}
	if trig := hotkeyToXDGTrigger(config.HotkeyBinding{Modifiers: config.ModControl | config.ModAlt, VK: 'P'}); trig != "CTRL+ALT+p" {
		t.Fatalf("unexpected XDG trigger %q", trig)
	}
	if trig := hotkeyToXDGTrigger(config.HotkeyBinding{Modifiers: config.ModShift | config.ModWin, VK: 0x71}); trig != "SHIFT+LOGO+F2" {
		t.Fatalf("unexpected F2 XDG trigger %q", trig)
	}

	if pct, ok := parsePactlVolumePercent("Volume: front-left: 49152 /  75% / -7.50 dB,   front-right: 49152 /  75% / -7.50 dB"); !ok || pct != 75 {
		t.Fatalf("unexpected pactl volume parse (%d, %v)", pct, ok)
	}
	if _, ok := parsePactlVolumePercent("no percentage here"); ok {
		t.Fatal("expected parse failure for invalid string")
	}
}

func TestXDGAutostartDesktopFile(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	coreExe := "/usr/bin/musicfox-core"
	if IsAutoStartEnabledFor(coreExe) {
		t.Fatal("expected autostart disabled initially")
	}
	if err := SetAutoStart(true, coreExe); err != nil {
		t.Fatalf("SetAutoStart(true) error: %v", err)
	}
	desktopPath := filepath.Join(tmp, "autostart", "musicfox.desktop")
	raw, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatalf("read desktop file: %v", err)
	}
	if !strings.Contains(string(raw), `Exec="/usr/bin/musicfox-core" --autostart`) {
		t.Fatalf("unexpected desktop content:\n%s", string(raw))
	}
	if !IsAutoStartEnabledFor(coreExe) {
		t.Fatal("expected IsAutoStartEnabledFor=true after enabling")
	}
	if err := SetAutoStart(false, coreExe); err != nil {
		t.Fatalf("SetAutoStart(false) error: %v", err)
	}
	if IsAutoStartEnabledFor(coreExe) {
		t.Fatal("expected IsAutoStartEnabledFor=false after disabling")
	}
}
