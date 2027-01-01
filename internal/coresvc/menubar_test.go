package coresvc

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func TestMenuBarWidthControl(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()
	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()
	initial := svc.cfg.Lyric
	if initial.MenuBarFixed || initial.MenuBarWidth != config.DefaultMenuBarWidth {
		t.Fatalf("unexpected defaults %+v", initial)
	}
	fixed, auto := true, false
	for _, tc := range []struct {
		mode      *bool
		width     int
		wantFixed bool
		wantWidth int
	}{
		{&fixed, 173, true, 173},
		{nil, 0, true, 173},
		{&auto, 0, false, 173},
		{&fixed, 0, true, 173},
		{nil, 1, true, config.MinMenuBarWidth},
		{nil, 9999, true, config.MaxMenuBarWidth},
	} {
		if err := client.Control(ctx, protocol.ControlRequest{Action: "set_lyric_style", MenuBarFixed: tc.mode, MenuBarWidth: tc.width}); err != nil {
			t.Fatal(err)
		}
		snap, err := client.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		saved := config.LoadConfig().Lyric
		if snap.MenuBarFixed != tc.wantFixed || snap.MenuBarWidth != tc.wantWidth || saved.MenuBarFixed != tc.wantFixed || saved.MenuBarWidth != tc.wantWidth || saved.Width != initial.Width || saved.MenuBarEnabled != initial.MenuBarEnabled {
			t.Fatalf("request %+v, snapshot fixed=%t width=%d, saved %+v", tc, snap.MenuBarFixed, snap.MenuBarWidth, saved)
		}
	}
}

func TestMenuBarRepeatedLineTiming(t *testing.T) {
	svc := newTestCoreService(t)
	svc.cfg.Lyric.OffsetMs = 100
	svc.lyrics = []protocol.LyricLine{{StartMs: 1000, EndMs: 6000, Text: "重复"}, {StartMs: 4000, EndMs: 8000, Text: "重复"}}
	first, _, _ := svc.computeOverlayStateLocked(1900, true)
	next, _, _ := svc.computeOverlayStateLocked(3900, true)
	if first.LineElapsedMs != 1000 || first.LineDurationMs != 3000 || next.LineStartMs != 4000 || next.LineElapsedMs != 0 || next.LineDurationMs != 4000 || first.Line1 != next.Line1 {
		t.Fatalf("first %+v next %+v", first, next)
	}
}
