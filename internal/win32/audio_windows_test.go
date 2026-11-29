//go:build windows

package win32

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueryAudioEnv(t *testing.T) {
	devices, volPct, _, _ := QueryAudioEnv("default")
	if len(devices) == 0 {
		t.Fatalf("QueryAudioEnv returned empty device list")
	}
	if devices[0].ID != "default" || !devices[0].IsDefault {
		t.Fatalf("expected first device to be default, got %+v", devices[0])
	}
	if !strings.HasPrefix(devices[0].Name, "WASAPI:") {
		t.Fatalf("expected WASAPI prefix in device name, got %q", devices[0].Name)
	}
	if volPct < 0 || volPct > 100 {
		t.Fatalf("sysVolPct out of range [0,100]: %d", volPct)
	}
}

func TestResolveFontFiles(t *testing.T) {
	regPath, regIdx, boldPath, boldIdx, ok := ResolveFontFiles("Microsoft YaHei UI")
	if !ok {
		t.Fatalf("expected Microsoft YaHei UI to resolve on Windows")
	}
	if _, err := os.Stat(regPath); err != nil {
		t.Fatalf("resolved regular font path does not exist (%q): %v", regPath, err)
	}
	if regIdx < 0 {
		t.Fatalf("invalid regular face index: %d", regIdx)
	}
	if boldPath != "" {
		if _, err := os.Stat(boldPath); err != nil {
			t.Fatalf("resolved bold font path does not exist (%q): %v", boldPath, err)
		}
		if boldIdx < 0 {
			t.Fatalf("invalid bold face index: %d", boldIdx)
		}
	}

	// Localized Chinese name alias should also resolve without error.
	zhPath, _, _, _, zhOK := ResolveFontFiles("微软雅黑")
	if !zhOK || zhPath == "" {
		t.Fatalf("expected localized family 微软雅黑 to resolve, got ok=%v path=%q", zhOK, zhPath)
	}

	if _, _, _, _, missing := ResolveFontFiles("NonExistentFontFamily_MusicFox_999"); missing {
		t.Fatalf("expected non-existent font family to return ok=false")
	}
}

func TestCreateShortcutWithAUMID(t *testing.T) {
	if AppUserModelID != "MusicFox" {
		t.Fatalf("AppUserModelID = %q, want %q", AppUserModelID, "MusicFox")
	}
	tmp := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(tmp, "MusicFox.lnk")
	if err := CreateShortcutWithAUMID(lnk, exe, "--test", filepath.Dir(exe), "MusicFox Test", exe, 0, AppUserModelID); err != nil {
		t.Fatalf("CreateShortcutWithAUMID failed: %v", err)
	}
	info, err := os.Stat(lnk)
	if err != nil {
		t.Fatalf("expected .lnk file at %q: %v", lnk, err)
	}
	if info.Size() == 0 {
		t.Fatalf("expected non-empty .lnk file")
	}
}
