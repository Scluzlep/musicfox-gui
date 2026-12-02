//go:build windows

package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func withMockRegistryProxy(t *testing.T, proxy string) {
	t.Helper()
	prev := readWindowsProxyFunc
	readWindowsProxyFunc = func() string { return proxy }
	t.Cleanup(func() {
		readWindowsProxyFunc = prev
	})
}

func deadProxyAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return "http://" + addr
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		v1   string
		v2   string
		want int
	}{
		{"v2.0.2", "2.0.1", 1},
		{"2.0.1", "v2.0.2", -1},
		{"v2.0.2", "2.0.2", 0},
		{"V2.0", "2.0.0", 0},
		{"2.0.2-beta.1", "2.0.2", -1},
		{"v2.0.2", "2.0.2-rc.1", 1},
		{"2.0.2-alpha.2", "2.0.2-alpha.10", -1},
		{"2.0.2-alpha", "2.0.2-beta", -1},
		{"2.0.2-1", "2.0.2-alpha", -1},
		{"2.0.2+build123", "v2.0.2+build456", 0},
		{"2.0.9", "2.0.10", -1},
		{"v2.0.10", "2.0.11", -1},
		{"v2.1.0", "v2.0.99", 1},
	}

	for _, tc := range cases {
		if got := CompareVersions(tc.v1, tc.v2); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.v1, tc.v2, got, tc.want)
		}
	}
}

func TestParseProxyServerAndDetectProxyURL(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"127.0.0.1:7890", "http://127.0.0.1:7890"},
		{"http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:1080", "http://127.0.0.1:7891"},
		{"http=127.0.0.1:7890", "http://127.0.0.1:7890"},
		{"socks=127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		{"https://proxy.example.com:8443", "https://proxy.example.com:8443"},
		{"socks5://127.0.0.1:10808", "socks5://127.0.0.1:10808"},
		{"socks4://127.0.0.1:1080", ""},
		{"socks4=127.0.0.1:1080", ""},
		{"   ", ""},
		{"http=", ""},
	}
	for _, tc := range cases {
		if got := parseProxyServer(tc.raw); got != tc.want {
			t.Errorf("parseProxyServer(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	withMockRegistryProxy(t, "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "127.0.0.1:9090")

	if got := DetectProxyURL("127.0.0.1:7890"); got != "http://127.0.0.1:7890" {
		t.Errorf("DetectProxyURL(extra) = %q, want http://127.0.0.1:7890", got)
	}
	if got := DetectProxyURL(""); got != "http://127.0.0.1:9090" {
		t.Errorf("DetectProxyURL(ALL_PROXY) = %q, want http://127.0.0.1:9090", got)
	}

	withMockRegistryProxy(t, "http://127.0.0.1:8888")
	if got := DetectProxyURL("127.0.0.1:7890"); got != "http://127.0.0.1:8888" {
		t.Errorf("DetectProxyURL(registry priority) = %q, want http://127.0.0.1:8888", got)
	}
}

func TestCheckLatestProxyFirstAndDeadProxyFallback(t *testing.T) {
	withMockRegistryProxy(t, "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")

	relPayload := githubRelease{
		TagName: "v2.1.0",
		Name:    "Release 2.1.0",
		Body:    "Bug fixes",
		HTMLURL: "https://github.com/Scluzlep/musicfox-gui/releases/tag/v2.1.0",
		Assets: []githubAsset{
			{Name: "MusicFox-Setup-2.1.0.exe", BrowserDownloadURL: "https://example.invalid/setup.exe", Size: 1024},
			{Name: "MusicFox-Portable-2.1.0.zip", BrowserDownloadURL: "https://example.invalid/portable.zip", Size: 2048},
		},
	}

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(relPayload)
	}))
	defer apiSrv.Close()

	// 1. Live HTTP proxy is used first.
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		resp, err := http.Get(r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer proxySrv.Close()

	info, hasUpdate, err := checkLatestFromURL(context.Background(), apiSrv.URL, "v2.0.0", false, proxySrv.URL)
	if err != nil {
		t.Fatalf("checkLatestFromURL via proxy error: %v", err)
	}
	if !hasUpdate {
		t.Fatalf("expected hasUpdate=true")
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected proxyHits=1, got %d", proxyHits.Load())
	}
	if !strings.HasPrefix(info.ViaProxy, "代理 (") {
		t.Fatalf("ViaProxy = %q, want prefix '代理 ('", info.ViaProxy)
	}
	if info.AssetName != "MusicFox-Setup-2.1.0.exe" {
		t.Fatalf("AssetName = %q, want Setup exe", info.AssetName)
	}

	// 2. Dead proxy falls back automatically to direct connection.
	dead := deadProxyAddr(t)
	info, hasUpdate, err = checkLatestFromURL(context.Background(), apiSrv.URL, "v2.0.0", true, dead)
	if err != nil {
		t.Fatalf("checkLatestFromURL fallback error: %v", err)
	}
	if !hasUpdate {
		t.Fatalf("expected hasUpdate=true on direct fallback")
	}
	if info.ViaProxy != "直连" {
		t.Fatalf("ViaProxy = %q, want 直连", info.ViaProxy)
	}
	if info.AssetName != "MusicFox-Portable-2.1.0.zip" {
		t.Fatalf("AssetName = %q, want Portable zip", info.AssetName)
	}
}

func TestDownloadAssetFallbackAndVerification(t *testing.T) {
	withMockRegistryProxy(t, "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")

	exePayload := append([]byte("MZ\x90\x00"), bytes.Repeat([]byte("A"), 256)...)
	zipPayload := append([]byte("PK\x03\x04"), bytes.Repeat([]byte("B"), 256)...)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/setup.exe":
			_, _ = w.Write(exePayload)
		case "/portable.zip":
			_, _ = w.Write(zipPayload)
		case "/bad.exe":
			_, _ = w.Write([]byte("NOPE_NOT_MZ"))
		case "/bad.zip":
			_, _ = w.Write([]byte("NOPE_NOT_PK"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Dead proxy falls back to direct and succeeds with exact size & magic bytes.
	dead := deadProxyAddr(t)
	var lastProg DownloadProgress
	var progCount int
	path, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName: "Test-Setup-2.1.0.exe",
		AssetURL:  srv.URL + "/setup.exe",
		AssetSize: int64(len(exePayload)),
	}, dead, func(p DownloadProgress) {
		progCount++
		lastProg = p
	})
	if err != nil {
		t.Fatalf("DownloadAsset direct fallback error: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })

	if progCount == 0 || lastProg.Percent != 100 || lastProg.ViaProxy != "直连" {
		t.Fatalf("unexpected final progress: count=%d prog=%+v", progCount, lastProg)
	}
	gotBytes, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(gotBytes, exePayload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// Partial download size mismatch must be rejected and .part removed.
	_, err = DownloadAsset(context.Background(), ReleaseInfo{
		AssetName: "Partial-Setup-2.1.0.exe",
		AssetURL:  srv.URL + "/setup.exe",
		AssetSize: int64(len(exePayload) + 100),
	}, "", nil)
	if err == nil {
		t.Fatalf("expected size mismatch error")
	}
	partPath := filepath.Join(os.TempDir(), "musicfox-update", "Partial-Setup-2.1.0.exe.part")
	if _, statErr := os.Stat(partPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected .part file %s to be removed on error", partPath)
	}

	// Invalid magic header for .exe and .zip must be rejected.
	if _, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName: "Bad-Setup.exe",
		AssetURL:  srv.URL + "/bad.exe",
	}, "", nil); err == nil {
		t.Fatalf("expected invalid .exe magic error")
	}
	if _, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName: "Bad-Portable.zip",
		AssetURL:  srv.URL + "/bad.zip",
	}, "", nil); err == nil {
		t.Fatalf("expected invalid .zip magic error")
	}
}

func makeTestZip(t *testing.T, entries map[string][]byte) string {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), "test-portable.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create entry %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}
	return zipPath
}

func TestExtractPortableZipSafety(t *testing.T) {
	// 1. Valid archive extracts MusicFox.exe and skips protected portable user paths.
	validZip := makeTestZip(t, map[string][]byte{
		"MusicFox.exe":    []byte("MZvalid"),
		"assets/icon.png": []byte("png"),
		"portable.mode":   []byte("should-skip"),
		"data/config.db":  []byte("should-skip"),
		"cache/song.mp3":  []byte("should-skip"),
	})
	staged := filepath.Join(t.TempDir(), "staged")
	if err := extractPortableZip(validZip, staged); err != nil {
		t.Fatalf("extractPortableZip valid error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(staged, "MusicFox.exe")); err != nil {
		t.Fatalf("MusicFox.exe not extracted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(staged, "assets", "icon.png")); err != nil {
		t.Fatalf("assets/icon.png not extracted: %v", err)
	}
	for _, protected := range []string{"portable.mode", filepath.Join("data", "config.db"), filepath.Join("cache", "song.mp3")} {
		if _, err := os.Stat(filepath.Join(staged, protected)); !os.IsNotExist(err) {
			t.Fatalf("protected path %s should not be extracted", protected)
		}
	}

	// 2. Zip-slip traversal must be rejected.
	for _, badName := range []string{"../../evil.txt", `..\evil.txt`, "/abs/evil.txt", "C:evil.txt"} {
		badZip := makeTestZip(t, map[string][]byte{
			"MusicFox.exe": []byte("MZvalid"),
			badName:        []byte("pwn"),
		})
		if err := extractPortableZip(badZip, filepath.Join(t.TempDir(), "staged")); err == nil {
			t.Fatalf("expected zip-slip rejection for %q", badName)
		}
	}

	// 3. Missing MusicFox.exe must be rejected.
	noExeZip := makeTestZip(t, map[string][]byte{
		"readme.txt": []byte("hello"),
	})
	if err := extractPortableZip(noExeZip, filepath.Join(t.TempDir(), "staged")); err == nil {
		t.Fatalf("expected error when MusicFox.exe is missing")
	}

	// 4. Verify generated cmd script preserves user data and launches MusicFox.exe via env vars.
	script := buildPortableApplyScript()
	for _, mustContain := range []string{
		"ping 127.0.0.1 -n 3",
		`robocopy "%MF_STAGE%\." "%MF_DEST%\." /E /IS /IT /R:5 /W:1 /XF portable.mode /XD data cache`,
		`start "" /D "%MF_DEST%\." "%MF_DEST%\MusicFox.exe"`,
		`rmdir /S /Q "%MF_STAGE%\."`,
	} {
		if !strings.Contains(script, mustContain) {
			t.Errorf("apply script missing %q:\n%s", mustContain, script)
		}
	}

	// 5. Symlink entry in portable zip must be rejected.
	symZipPath := filepath.Join(t.TempDir(), "sym.zip")
	if sf, err := os.Create(symZipPath); err != nil {
		t.Fatal(err)
	} else {
		zw := zip.NewWriter(sf)
		hdr := &zip.FileHeader{Name: "link.exe", Method: zip.Deflate}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, _ := zw.CreateHeader(hdr)
		_, _ = w.Write([]byte(`C:\Windows\System32\calc.exe`))
		_ = zw.Close()
		_ = sf.Close()
	}
	if err := extractPortableZip(symZipPath, filepath.Join(t.TempDir(), "staged")); err == nil {
		t.Fatal("expected symlink entry in portable zip to be rejected")
	}

	// 6. Oversize zip entry must fail instead of truncating.
	prevEntryMax := maxArchiveEntryBytes
	maxArchiveEntryBytes = 4
	t.Cleanup(func() { maxArchiveEntryBytes = prevEntryMax })
	oversizeZip := makeTestZip(t, map[string][]byte{
		"MusicFox.exe": []byte("MZoversize-entry"),
	})
	if err := extractPortableZip(oversizeZip, filepath.Join(t.TempDir(), "staged")); err == nil {
		t.Fatal("expected oversize zip entry to fail")
	}
}

func TestProxyTimeoutsStallFallbackAndParentCancel(t *testing.T) {
	withMockRegistryProxy(t, "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")

	prevMeta := proxyMetadataTimeout
	prevHdr := proxyHeaderTimeout
	prevStall := downloadStallTimeout
	proxyMetadataTimeout = 120 * time.Millisecond
	proxyHeaderTimeout = 120 * time.Millisecond
	downloadStallTimeout = 150 * time.Millisecond
	t.Cleanup(func() {
		proxyMetadataTimeout = prevMeta
		proxyHeaderTimeout = prevHdr
		downloadStallTimeout = prevStall
	})

	relPayload := githubRelease{
		TagName: "v2.2.0",
		Name:    "Release 2.2.0",
		Assets: []githubAsset{
			{Name: "MusicFox-Setup-2.2.0.exe", BrowserDownloadURL: "https://example.invalid/setup.exe", Size: 64},
		},
	}
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(relPayload)
	}))
	defer apiSrv.Close()

	// 1. Metadata proxy hang triggers proxy child timeout and falls back to direct.
	hangProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer hangProxy.Close()

	info, hasUpdate, err := checkLatestFromURL(context.Background(), apiSrv.URL, "v2.0.3", false, hangProxy.URL)
	if err != nil || !hasUpdate || info.ViaProxy != "直连" {
		t.Fatalf("expected direct fallback after proxy metadata timeout, info=%+v hasUpdate=%v err=%v", info, hasUpdate, err)
	}

	// 2. Streaming download: proxy stalls mid-body -> idle reader aborts -> falls back to direct.
	exePayload := append([]byte("MZ\x90\x00"), bytes.Repeat([]byte("Z"), 60)...)
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/trickle.exe" {
			// Trickle data every 40ms (< 150ms stall timeout) for >200ms total; must succeed.
			fl, _ := w.(http.Flusher)
			chunk := len(exePayload) / 4
			for off := 0; off < len(exePayload); off += chunk {
				end := min(off+chunk, len(exePayload))
				_, _ = w.Write(exePayload[off:end])
				if fl != nil {
					fl.Flush()
				}
				time.Sleep(45 * time.Millisecond)
			}
			return
		}
		_, _ = w.Write(exePayload)
	}))
	defer directSrv.Close()

	stallProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl, _ := w.(http.Flusher)
		_, _ = w.Write(exePayload[:8])
		if fl != nil {
			fl.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer stallProxy.Close()

	dlPath, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName: "Stall-Fallback-2.2.0.exe",
		AssetURL:  directSrv.URL + "/setup.exe",
		AssetSize: int64(len(exePayload)),
	}, stallProxy.URL, nil)
	if err != nil {
		t.Fatalf("DownloadAsset stall fallback failed: %v", err)
	}
	_ = os.Remove(dlPath)

	// 3. Active slow trickle stream must NOT trigger stall timeout.
	tricklePath, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName: "Trickle-2.2.0.exe",
		AssetURL:  directSrv.URL + "/trickle.exe",
		AssetSize: int64(len(exePayload)),
	}, "", nil)
	if err != nil {
		t.Fatalf("DownloadAsset active trickle stream should succeed, got: %v", err)
	}
	_ = os.Remove(tricklePath)

	// 4. Parent context cancellation must skip direct fallback.
	parentCtx, cancel := context.WithCancel(context.Background())
	var directHit atomic.Int32
	directCountSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHit.Add(1)
		_, _ = w.Write(exePayload)
	}))
	defer directCountSrv.Close()

	cancelProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer cancelProxy.Close()

	if _, err := DownloadAsset(parentCtx, ReleaseInfo{
		AssetName: "Parent-Cancel-2.2.0.exe",
		AssetURL:  directCountSrv.URL + "/setup.exe",
	}, cancelProxy.URL, nil); err == nil {
		t.Fatal("expected error when parent ctx is canceled")
	}
	if directHit.Load() != 0 {
		t.Fatalf("expected direct fallback to be skipped on parent cancel, directHit=%d", directHit.Load())
	}
}

func TestBuildSetupApplyArgsAndWriteProbe(t *testing.T) {
	got := buildSetupApplyArgs(`C:\Program Files\MusicFox`)
	want := `/S --launch "--dir=C:\Program Files\MusicFox"`
	if got != want {
		t.Fatalf("buildSetupApplyArgs = %q, want %q", got, want)
	}
	if needsElevationForDir(t.TempDir()) {
		t.Fatal("expected writable TempDir not to require elevation")
	}
}

func TestApplyUpdateLaunchesBeforeExitAndAbortsOnLaunchError(t *testing.T) {
	exeDir := t.TempDir()
	setupPath := filepath.Join(t.TempDir(), "MusicFox-Setup.exe")
	if err := os.WriteFile(setupPath, []byte("MZ\x90\x00"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Non-portable Setup path: must launch installer BEFORE calling beforeExit and os.Exit(0).
	var events []string
	exitCode := -1
	err := applyUpdateWithLauncher(
		setupPath,
		false,
		exeDir,
		func() { events = append(events, "beforeExit") },
		func(absAsset, gotDir string, elevate bool) error {
			events = append(events, "launchSetup")
			if absAsset != setupPath || gotDir != exeDir || elevate {
				t.Fatalf("unexpected launchSetup args: asset=%q dir=%q elevate=%v", absAsset, gotDir, elevate)
			}
			return nil
		},
		nil,
		func(code int) {
			exitCode = code
			events = append(events, "exit")
		},
	)
	if err != nil {
		t.Fatalf("applyUpdateWithLauncher(setup) error: %v", err)
	}
	wantEvents := []string{"launchSetup", "beforeExit", "exit"}
	if !reflect.DeepEqual(events, wantEvents) || exitCode != 0 {
		t.Fatalf("setup events=%v exitCode=%d, want %v code=0", events, exitCode, wantEvents)
	}

	// 2. Launch error (e.g. UAC declined) must NOT invoke beforeExit or exitFn.
	events = nil
	exitCode = -1
	uacErr := errors.New("canceled by user")
	err = applyUpdateWithLauncher(
		setupPath,
		false,
		exeDir,
		func() { events = append(events, "beforeExit") },
		func(_, _ string, _ bool) error {
			events = append(events, "launchSetup")
			return uacErr
		},
		nil,
		func(code int) {
			exitCode = code
			events = append(events, "exit")
		},
	)
	if !errors.Is(err, uacErr) {
		t.Fatalf("expected uacErr, got %v", err)
	}
	if !reflect.DeepEqual(events, []string{"launchSetup"}) || exitCode != -1 {
		t.Fatalf("aborted setup must skip beforeExit/exit: events=%v exitCode=%d", events, exitCode)
	}

	// 3. Portable zip path: extracts staged archive and launches cmd script BEFORE beforeExit and exit.
	portableZip := makeTestZip(t, map[string][]byte{
		"MusicFox.exe": []byte("MZ\x90\x00"),
	})
	events = nil
	exitCode = -1
	err = applyUpdateWithLauncher(
		portableZip,
		true,
		exeDir,
		func() { events = append(events, "beforeExit") },
		nil,
		func(scriptPath, stagedDir, gotDir string) error {
			events = append(events, "launchPortable")
			if filepath.Base(scriptPath) != "apply.cmd" || gotDir != exeDir {
				t.Fatalf("unexpected portable args: script=%q dest=%q", scriptPath, gotDir)
			}
			if _, statErr := os.Stat(filepath.Join(stagedDir, "MusicFox.exe")); statErr != nil {
				t.Fatalf("staged MusicFox.exe missing: %v", statErr)
			}
			return nil
		},
		func(code int) {
			exitCode = code
			events = append(events, "exit")
		},
	)
	if err != nil {
		t.Fatalf("applyUpdateWithLauncher(portable) error: %v", err)
	}
	wantPortable := []string{"launchPortable", "beforeExit", "exit"}
	if !reflect.DeepEqual(events, wantPortable) || exitCode != 0 {
		t.Fatalf("portable events=%v exitCode=%d, want %v code=0", events, exitCode, wantPortable)
	}
}
