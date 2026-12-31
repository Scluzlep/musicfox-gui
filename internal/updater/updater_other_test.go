//go:build !windows

package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestSelectPlatformReleaseAsset(t *testing.T) {
	assets := []githubAsset{
		{Name: "MusicFox-v3.0.0-windows-amd64-Setup.exe"},
		{Name: "MusicFox-v3.0.0-linux-amd64.tar.gz"},
		{Name: "MusicFox-v3.0.0-linux-amd64.deb"},
		{Name: "MusicFox-v3.0.0-linux-arm64.deb"},
		{Name: "MusicFox-v3.1.0-darwin-arm64.dmg"},
		{Name: "MusicFox-v3.1.0-darwin-arm64.tar.gz"},
		{Name: "MusicFox-v3.1.0-darwin-amd64.dmg"},
		{Name: "MusicFox-v3.1.0-darwin-amd64.tar.gz"},
		{Name: "MusicFox-v3.0.0-android-arm64-v8a.apk"},
		{Name: "MusicFox-v3.0.0-android-armeabi-v7a.apk"},
		{Name: "MusicFox-v3.0.0-android-universal.apk"},
	}

	gotDarwinArmTar := selectPlatformReleaseAsset(assets, "darwin", "arm64", nil, false)
	if gotDarwinArmTar.Name != "MusicFox-v3.1.0-darwin-arm64.tar.gz" {
		t.Fatalf("darwin arm64 tar = %q", gotDarwinArmTar.Name)
	}
	gotDarwinArmDmg := selectPlatformReleaseAsset(assets, "darwin", "arm64", nil, true)
	if gotDarwinArmDmg.Name != "MusicFox-v3.1.0-darwin-arm64.dmg" {
		t.Fatalf("darwin arm64 dmg = %q", gotDarwinArmDmg.Name)
	}
	gotDarwinAmdDmg := selectPlatformReleaseAsset(assets, "darwin", "amd64", nil, true)
	if gotDarwinAmdDmg.Name != "MusicFox-v3.1.0-darwin-amd64.dmg" {
		t.Fatalf("darwin amd64 dmg = %q", gotDarwinAmdDmg.Name)
	}
	gotDarwinAmdTar := selectPlatformReleaseAsset(assets, "darwin", "amd64", nil, false)
	if gotDarwinAmdTar.Name != "MusicFox-v3.1.0-darwin-amd64.tar.gz" {
		t.Fatalf("darwin amd64 tar = %q", gotDarwinAmdTar.Name)
	}

	gotLinuxTar := selectPlatformReleaseAsset(assets, "linux", "amd64", nil, false)
	if gotLinuxTar.Name != "MusicFox-v3.0.0-linux-amd64.tar.gz" {
		t.Fatalf("linux tar = %q", gotLinuxTar.Name)
	}
	gotLinuxDeb := selectPlatformReleaseAsset(assets, "linux", "amd64", nil, true)
	if gotLinuxDeb.Name != "MusicFox-v3.0.0-linux-amd64.deb" {
		t.Fatalf("linux deb = %q", gotLinuxDeb.Name)
	}
	gotArm64Deb := selectPlatformReleaseAsset(assets, "linux", "arm64", nil, true)
	if gotArm64Deb.Name != "MusicFox-v3.0.0-linux-arm64.deb" {
		t.Fatalf("linux arm64 deb = %q", gotArm64Deb.Name)
	}

	gotAndroid := selectPlatformReleaseAsset(assets, "android", "arm64", []string{"arm64-v8a", "armeabi-v7a"}, false)
	if gotAndroid.Name != "MusicFox-v3.0.0-android-arm64-v8a.apk" {
		t.Fatalf("android arm64-v8a = %q", gotAndroid.Name)
	}
	gotFallbackUni := selectPlatformReleaseAsset(assets, "android", "386", []string{"riscv64"}, false)
	if gotFallbackUni.Name != "MusicFox-v3.0.0-android-universal.apk" {
		t.Fatalf("android fallback universal = %q", gotFallbackUni.Name)
	}

	assetsNoUni := assets[:len(assets)-1]
	gotMissing := selectPlatformReleaseAsset(assetsNoUni, "android", "386", []string{"riscv64"}, false)
	if gotMissing.Name != "" {
		t.Fatalf("expected unknown ABI without universal APK to fail closed, got %q", gotMissing.Name)
	}
}

func TestExtractTarGzSafeRejectsTraversalAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	buildTarGz := func(name string, hdr tar.Header, body []byte) string {
		var buf bytes.Buffer
		gw := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gw)
		hdr.Size = int64(len(body))
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatal(err)
		}
		if len(body) > 0 {
			if _, err := tw.Write(body); err != nil {
				t.Fatal(err)
			}
		}
		_ = tw.Close()
		_ = gw.Close()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	badSlip := buildTarGz("slip.tar.gz", tar.Header{Name: "../evil", Mode: 0o644, Typeflag: tar.TypeReg}, []byte("x"))
	if err := extractTarGzSafe(badSlip, filepath.Join(dir, "s1")); err == nil {
		t.Fatal("expected tar-slip to be rejected")
	}

	badSymlink := buildTarGz("sym.tar.gz", tar.Header{Name: "link", Linkname: "/etc/passwd", Mode: 0o777, Typeflag: tar.TypeSymlink}, nil)
	if err := extractTarGzSafe(badSymlink, filepath.Join(dir, "s2")); err == nil {
		t.Fatal("expected symlink tar entry to be rejected")
	}

	good := buildTarGz("good.tar.gz", tar.Header{Name: "bin/musicfox", Mode: 0o755, Typeflag: tar.TypeReg}, []byte("ok"))
	stage := filepath.Join(dir, "s3")
	if err := extractTarGzSafe(good, stage); err != nil {
		t.Fatalf("valid tar.gz failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(stage, "bin", "musicfox"))
	if err != nil || string(got) != "ok" {
		t.Fatalf("extracted content = %q err=%v", string(got), err)
	}

	prevEntryMax := maxArchiveEntryBytes
	maxArchiveEntryBytes = 4
	t.Cleanup(func() { maxArchiveEntryBytes = prevEntryMax })
	oversize := buildTarGz("oversize.tar.gz", tar.Header{Name: "bin/musicfox", Mode: 0o755, Typeflag: tar.TypeReg}, []byte("too-long"))
	if err := extractTarGzSafe(oversize, filepath.Join(dir, "s4")); err == nil {
		t.Fatal("expected oversize tar entry to fail instead of truncating")
	}
}
