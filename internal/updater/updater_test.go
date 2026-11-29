//go:build windows

package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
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

	// 4. Verify generated cmd script preserves user data and launches MusicFox.exe.
	script := buildPortableApplyScript(`C:\Temp\staged`, `D:\Apps\MusicFox`)
	for _, mustContain := range []string{
		"ping 127.0.0.1 -n 3",
		"/XF portable.mode /XD data cache",
		fmt.Sprintf(`"%s"`, `D:\Apps\MusicFox\MusicFox.exe`),
		fmt.Sprintf(`rmdir /S /Q "%s"`, `C:\Temp\staged`),
	} {
		if !strings.Contains(script, mustContain) {
			t.Errorf("apply script missing %q:\n%s", mustContain, script)
		}
	}
}
