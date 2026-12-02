package updater

import (
	"os"
	"path/filepath"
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
