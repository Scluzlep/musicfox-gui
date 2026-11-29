package main

import "testing"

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
}
