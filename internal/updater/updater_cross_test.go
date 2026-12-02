package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyAssetMagicMultiPlatform(t *testing.T) {
	dir := t.TempDir()

	writeMagic := func(name string, header []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, header, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	if err := verifyAssetMagic(writeMagic("app.apk", []byte{'P', 'K', 0x03, 0x04, 0, 0, 0, 0}), "app.apk"); err != nil {
		t.Fatalf("valid apk magic rejected: %v", err)
	}
	if err := verifyAssetMagic(writeMagic("bad.apk", []byte{'N', 'O', 'P', 'E', 0, 0, 0, 0}), "bad.apk"); err == nil {
		t.Fatal("expected bad apk magic to fail")
	}
	if err := verifyAssetMagic(writeMagic("pkg.tar.gz", []byte{0x1f, 0x8b, 0x08, 0, 0, 0, 0, 0}), "pkg.tar.gz"); err != nil {
		t.Fatalf("valid tar.gz magic rejected: %v", err)
	}
	if err := verifyAssetMagic(writeMagic("bad.tar.gz", []byte("notgzip!")), "bad.tar.gz"); err == nil {
		t.Fatal("expected bad tar.gz magic to fail")
	}
	if err := verifyAssetMagic(writeMagic("pkg.deb", []byte("!<arch>\n")), "pkg.deb"); err != nil {
		t.Fatalf("valid deb magic rejected: %v", err)
	}
	if err := verifyAssetMagic(writeMagic("bad.deb", []byte("<!DOCTYPE")), "bad.deb"); err == nil {
		t.Fatal("expected bad deb magic to fail")
	}
}

func TestDownloadAssetSHA256AndURLSecurity(t *testing.T) {
	SetDownloadDir(filepath.Join(t.TempDir(), "dl"))
	t.Cleanup(func() { SetDownloadDir("") })

	payload := append([]byte{'P', 'K', 0x03, 0x04}, []byte("valid-apk-payload")...)
	sum := sha256.Sum256(payload)
	goodHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app.apk":
			_, _ = w.Write(payload)
		case "/tampered.apk":
			tampered := append([]byte(nil), payload...)
			tampered[len(tampered)-1] ^= 0xFF
			_, _ = w.Write(tampered)
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(goodHex + "  MusicFox-v3.0.0-android-arm64-v8a.apk\n"))
		case "/SHA256SUMS-missing.txt":
			_, _ = w.Write([]byte(goodHex + "  other-file.apk\n"))
		case "/redirect-evil":
			http.Redirect(w, r, "https://evil.example.com/app.apk", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Valid SHA256SUMS.txt verification succeeds.
	gotPath, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName:    "MusicFox-v3.0.0-android-arm64-v8a.apk",
		AssetURL:     srv.URL + "/app.apk",
		AssetSize:    int64(len(payload)),
		ChecksumsURL: srv.URL + "/SHA256SUMS.txt",
	}, "", nil)
	if err != nil {
		t.Fatalf("SHA256SUMS valid download failed: %v", err)
	}
	if _, statErr := os.Stat(gotPath); statErr != nil {
		t.Fatalf("downloaded file missing: %v", statErr)
	}

	// 2. Tampered payload fails closed and deletes .part.
	if _, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName:    "MusicFox-v3.0.0-android-arm64-v8a.apk",
		AssetURL:     srv.URL + "/tampered.apk",
		AssetSize:    int64(len(payload)),
		ChecksumsURL: srv.URL + "/SHA256SUMS.txt",
	}, "", nil); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}

	// 3. SHA256SUMS missing target entry fails closed.
	if _, err := DownloadAsset(context.Background(), ReleaseInfo{
		AssetName:    "MusicFox-v3.0.0-android-arm64-v8a.apk",
		AssetURL:     srv.URL + "/app.apk",
		ChecksumsURL: srv.URL + "/SHA256SUMS-missing.txt",
	}, "", nil); err == nil {
		t.Fatal("expected error when asset missing from SHA256SUMS.txt")
	}

	// 4. Reject non-HTTPS, untrusted hosts, unverified remote URLs, and downgrade/untrusted redirects.
	for _, badURL := range []string{
		"http://github.com/Scluzlep/musicfox-gui/releases/download/v3.0.0/app.apk",
		"https://evil.example.com/app.apk",
		"https://github.com/Scluzlep/musicfox-gui/releases/download/v3.0.0/app.apk", // no checksum on remote URL
		srv.URL + "/redirect-evil",
	} {
		if _, err := DownloadAsset(context.Background(), ReleaseInfo{
			AssetName: "MusicFox-v3.0.0-android-arm64-v8a.apk",
			AssetURL:  badURL,
		}, "", nil); err == nil {
			t.Fatalf("expected rejection for %q", badURL)
		}
	}

	// Verify HTTPS->HTTP downgrade is explicitly blocked by redirect checker.
	checker := newRedirectChecker("https://github.com/Scluzlep/musicfox-gui/releases/download/v3.0.0/app.apk")
	httpsReq, _ := http.NewRequest(http.MethodGet, "https://github.com/a", nil)
	httpTarget, _ := http.NewRequest(http.MethodGet, "http://github.com/b", nil)
	if err := checker(httpTarget, []*http.Request{httpsReq}); err == nil {
		t.Fatal("expected https->http downgrade redirect to fail")
	}
}
