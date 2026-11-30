//go:build windows

package win32

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestParseWindowsProxyServer(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace", raw: "   ", want: ""},
		{name: "host_port", raw: "127.0.0.1:7890", want: "http://127.0.0.1:7890"},
		{name: "http_scheme", raw: "http://127.0.0.1:7890", want: "http://127.0.0.1:7890"},
		{name: "https_scheme", raw: "https://127.0.0.1:7890", want: "https://127.0.0.1:7890"},
		{name: "socks5_scheme", raw: "socks5://127.0.0.1:1080", want: "socks5://127.0.0.1:1080"},
		{name: "socks4_scheme", raw: "socks4://127.0.0.1:1080", want: "socks4://127.0.0.1:1080"},
		{
			name: "multi_proto_prefers_https",
			raw:  "https=127.0.0.1:7890;http=127.0.0.1:7891;socks=127.0.0.1:1080",
			want: "http://127.0.0.1:7890",
		},
		{
			name: "multi_proto_falls_back_to_http",
			raw:  "http=127.0.0.1:7891;socks=127.0.0.1:1080",
			want: "http://127.0.0.1:7891",
		},
		{
			name: "multi_proto_falls_back_to_socks",
			raw:  "socks=127.0.0.1:1080",
			want: "socks5://127.0.0.1:1080",
		},
		{
			name: "unknown_proto_only",
			raw:  "ftp=127.0.0.1:2121",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseWindowsProxyServer(tc.raw); got != tc.want {
				t.Fatalf("ParseWindowsProxyServer(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestOpenURLValidation(t *testing.T) {
	for _, bad := range []string{"", "   ", "file:///C:/Windows/win.ini", "javascript:alert(1)", "ftp://example.com"} {
		if err := OpenURL(bad); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("OpenURL(%q) err = %v, want os.ErrInvalid", bad, err)
		}
	}
}

func TestBuildElevatedRelaunchArgs(t *testing.T) {
	got := buildElevatedRelaunchArgs(4321, `C:\Users\Test User\AppData\Roaming\musicfox-gui`, true)
	want := `--elevated-relaunch --wait-pid=4321 "--data-dir=C:\Users\Test User\AppData\Roaming\musicfox-gui" --reopen-ui`
	if got != want {
		t.Fatalf("buildElevatedRelaunchArgs = %q, want %q", got, want)
	}

	gotNoUI := buildElevatedRelaunchArgs(99, "", false)
	wantNoUI := `--elevated-relaunch --wait-pid=99`
	if gotNoUI != wantNoUI {
		t.Fatalf("buildElevatedRelaunchArgs (no dataDir/UI) = %q, want %q", gotNoUI, wantNoUI)
	}
}

func TestHasMusicFoxUIWindowAndKillPIDGuards(t *testing.T) {
	if HasMusicFoxUIWindow("MusicFox_NonExistent_Window_999") {
		t.Fatal("expected HasMusicFoxUIWindow to return false for non-existent title")
	}

	KillPID(0)
	KillPID(-1)
	KillPID(os.Getpid())

	// Verify KillPID refuses to terminate a process whose image is not musicfox-ui.exe.
	cmd := exec.Command("cmd.exe", "/D", "/C", "ping 127.0.0.1 -n 4 >nul")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start cmd.exe: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		_ = cmd.Process.Kill()
		<-done
	}()
	KillPID(cmd.Process.Pid)
	select {
	case err := <-done:
		t.Fatalf("KillPID unexpectedly terminated non-musicfox-ui process: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestClampRectToWorkArea(t *testing.T) {
	// Active monitor: preserves exact position including negative multi-monitor coordinates.
	cx, cy, cw, ch := clampRectToWorkArea(-1500, 120, 1200, 800, 860, 580, -1920, 0, 0, 1040, false)
	if cx != -1500 || cy != 120 || cw != 1200 || ch != 800 {
		t.Fatalf("active monitor exact placement mismatch: got (%d,%d,%d,%d)", cx, cy, cw, ch)
	}

	// Active monitor with unreachable titlebar: clamps top and minimum visible horizontal grip.
	cx, cy, cw, ch = clampRectToWorkArea(1880, -30, 1120, 740, 860, 580, 0, 0, 1920, 1040, false)
	if cx != 1800 || cy != 0 || cw != 1120 || ch != 740 {
		t.Fatalf("unreachable titlebar clamp mismatch: got (%d,%d,%d,%d)", cx, cy, cw, ch)
	}

	// Unplugged monitor: clamps completely back inside nearest active work area and enforces size cap.
	cx, cy, cw, ch = clampRectToWorkArea(2400, 200, 1120, 740, 860, 580, 0, 0, 1920, 1040, true)
	if cx != 800 || cy != 200 || cw != 1120 || ch != 740 {
		t.Fatalf("off-monitor clamp mismatch: got (%d,%d,%d,%d)", cx, cy, cw, ch)
	}

	// Undersized dimensions clamp up to minW/minH.
	_, _, cw, ch = clampRectToWorkArea(100, 100, 400, 300, 860, 580, 0, 0, 1920, 1040, false)
	if cw != 860 || ch != 580 {
		t.Fatalf("min size clamp mismatch: got (%d,%d), want (860,580)", cw, ch)
	}
}
