package main

import (
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

func TestParseCLIArgsLaunch(t *testing.T) {
	if cfg := parseCLIArgs(nil, ""); cfg.launch {
		t.Fatal("expected launch=false by default")
	}
	if cfg := parseCLIArgs([]string{"--silent", "--launch"}, ""); !cfg.silent || !cfg.launch {
		t.Fatalf("expected silent=true, launch=true, got %+v", cfg)
	}
	if cfg := parseCLIArgs([]string{"/S", "-launch", "--dir=C:\\MusicFox"}, ""); !cfg.silent || !cfg.launch || cfg.installDir != `C:\MusicFox` {
		t.Fatalf("unexpected cfg for -launch: %+v", cfg)
	}
	if cfg := parseCLIArgs([]string{`/S`, `/D="C:\Program Files\MusicFox"`, `--start-menu-dir="C:\SM"`, `--desktop-dir="C:\DT"`}, ""); cfg.installDir != `C:\Program Files\MusicFox` || cfg.startMenuDir != `C:\SM` || cfg.desktopDir != `C:\DT` {
		t.Fatalf("expected quotes stripped from CLI dir args, got %+v", cfg)
	}
	if cfg := parseCLIArgs([]string{"--dir", `"D:\Apps\MusicFox"`}, ""); cfg.installDir != `D:\Apps\MusicFox` {
		t.Fatalf("expected quotes stripped for --dir arg pair, got %+v", cfg)
	}
	if cfg := parseCLIArgs(nil, ""); cfg.noSilentAdmin {
		t.Fatalf("expected noSilentAdmin=false (register silent admin by default)")
	}
	if cfg := parseCLIArgs([]string{"--no-silent-admin"}, ""); !cfg.noSilentAdmin {
		t.Fatalf("expected --no-silent-admin to set noSilentAdmin=true, got %+v", cfg)
	}
	if config.AppVersion == "" {
		t.Fatal("expected non-empty config.AppVersion")
	}
}
