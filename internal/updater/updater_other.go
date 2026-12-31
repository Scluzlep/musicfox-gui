//go:build !windows

package updater

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

var (
	androidEnvMu      sync.RWMutex
	androidABIs       []string
	androidInstallAPK func(path string) error
)

// SetAndroidEnv configures supported ABIs (ordered by preference) and the FileProvider APK installer hook.
func SetAndroidEnv(abis []string, installAPK func(path string) error) {
	androidEnvMu.Lock()
	androidABIs = append([]string(nil), abis...)
	androidInstallAPK = installAPK
	androidEnvMu.Unlock()
}

func readSystemProxyURL() string {
	return ""
}

func selectReleaseAsset(assets []githubAsset, _ bool) githubAsset {
	preferAlt := isSystemLinuxInstall()
	if runtime.GOOS == "darwin" {
		// Inside a writable .app bundle prefer .tar.gz for in-place replacement; otherwise prefer .dmg.
		_, writable := resolveDarwinAppBundle()
		preferAlt = !writable
	}
	return selectPlatformReleaseAsset(assets, runtime.GOOS, runtime.GOARCH, getAndroidABIs(), preferAlt)
}

func resolveDarwinAppBundle() (appPath string, writable bool) {
	if runtime.GOOS != "darwin" {
		return "", false
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil && real != "" {
		exe = real
	}
	// Expected path: .../MusicFox.app/Contents/MacOS/musicfox-ui (or musicfox-core)
	macOSDir := filepath.Dir(exe)
	contentsDir := filepath.Dir(macOSDir)
	appDir := filepath.Dir(contentsDir)
	if filepath.Base(macOSDir) == "MacOS" && filepath.Base(contentsDir) == "Contents" && strings.HasSuffix(strings.ToLower(appDir), ".app") {
		return appDir, isWritableDir(filepath.Dir(appDir))
	}
	return "", false
}

func getAndroidABIs() []string {
	androidEnvMu.RLock()
	out := append([]string(nil), androidABIs...)
	androidEnvMu.RUnlock()
	if len(out) == 0 {
		switch runtime.GOARCH {
		case "arm64":
			return []string{"arm64-v8a"}
		case "arm":
			return []string{"armeabi-v7a"}
		case "386":
			return []string{"x86"}
		case "amd64":
			return []string{"x86_64"}
		}
	}
	return out
}

func isSystemLinuxInstall() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if strings.HasPrefix(exe, "/usr/") {
		return true
	}
	return false
}

func selectPlatformReleaseAsset(assets []githubAsset, goos, goarch string, abis []string, preferDeb bool) githubAsset {
	if goos == "android" {
		for _, abi := range abis {
			needle := "android-" + strings.ToLower(strings.TrimSpace(abi)) + ".apk"
			for _, a := range assets {
				if strings.HasSuffix(strings.ToLower(a.Name), needle) {
					return a
				}
			}
		}
		for _, a := range assets {
			lower := strings.ToLower(a.Name)
			if strings.Contains(lower, "universal") && strings.HasSuffix(lower, ".apk") {
				return a
			}
		}
		return githubAsset{}
	}

	if goos == "darwin" {
		archTag := goarch
		dmgSuffix := "darwin-" + archTag + ".dmg"
		tarSuffix := "darwin-" + archTag + ".tar.gz"
		order := []string{tarSuffix, dmgSuffix}
		if preferDeb {
			order = []string{dmgSuffix, tarSuffix}
		}
		for _, suf := range order {
			for _, a := range assets {
				if strings.HasSuffix(strings.ToLower(a.Name), suf) {
					return a
				}
			}
		}
		return githubAsset{}
	}

	archTag := goarch
	debSuffix := "linux-" + archTag + ".deb"
	tarSuffix := "linux-" + archTag + ".tar.gz"
	order := []string{tarSuffix, debSuffix}
	if preferDeb {
		order = []string{debSuffix, tarSuffix}
	}
	for _, suf := range order {
		for _, a := range assets {
			if strings.HasSuffix(strings.ToLower(a.Name), suf) {
				return a
			}
		}
	}
	return githubAsset{}
}

// ApplyUpdate applies a downloaded Android APK via FileProvider callback or Linux package/archive.
func ApplyUpdate(assetPath string, _ bool, exeDir string, beforeExit func()) error {
	absAsset, err := filepath.Abs(filepath.Clean(strings.TrimSpace(assetPath)))
	if err != nil {
		return fmt.Errorf("resolve asset path: %w", err)
	}
	info, err := os.Stat(absAsset)
	if err != nil || info.IsDir() {
		return fmt.Errorf("update asset not accessible: %s", absAsset)
	}

	if runtime.GOOS == "android" {
		androidEnvMu.RLock()
		fn := androidInstallAPK
		androidEnvMu.RUnlock()
		if fn == nil {
			return errors.New("android APK installer callback not registered")
		}
		return fn(absAsset)
	}

	lower := strings.ToLower(absAsset)
	if runtime.GOOS == "darwin" && strings.HasSuffix(lower, ".dmg") {
		if err := win32.OpenURL(absAsset); err != nil {
			return win32.OpenFolder(filepath.Dir(absAsset))
		}
		return nil
	}
	if strings.HasSuffix(lower, ".deb") {
		if err := win32.OpenURL(absAsset); err != nil {
			return win32.OpenFolder(filepath.Dir(absAsset))
		}
		return nil
	}

	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		if runtime.GOOS == "darwin" {
			appPath, writable := resolveDarwinAppBundle()
			if appPath == "" || !writable {
				return win32.OpenFolder(filepath.Dir(absAsset))
			}
			stagedDir := filepath.Join(resolveUpdateDir(), "staged-darwin")
			if err := extractTarGzSafe(absAsset, stagedDir); err != nil {
				return err
			}
			if err := launchDarwinAppReplacement(stagedDir, appPath); err != nil {
				return err
			}
			if beforeExit != nil {
				beforeExit()
			}
			os.Exit(0)
		}
		if strings.TrimSpace(exeDir) == "" {
			if exe, err := os.Executable(); err == nil {
				exeDir = filepath.Dir(exe)
			}
		}
		if exeDir == "" || !isWritableDir(exeDir) {
			return win32.OpenFolder(filepath.Dir(absAsset))
		}
		stagedDir := filepath.Join(resolveUpdateDir(), "staged-linux")
		if err := extractTarGzSafe(absAsset, stagedDir); err != nil {
			return err
		}
		if err := launchLinuxTarReplacement(stagedDir, exeDir); err != nil {
			return err
		}
		if beforeExit != nil {
			beforeExit()
		}
		os.Exit(0)
	}
	return win32.OpenFolder(filepath.Dir(absAsset))
}

func isWritableDir(dir string) bool {
	f, err := os.CreateTemp(dir, ".musicfox-write-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func extractTarGzSafe(tgzPath, stagedDir string) error {
	if err := os.RemoveAll(stagedDir); err != nil {
		return fmt.Errorf("clean staged dir: %w", err)
	}
	if err := os.MkdirAll(stagedDir, 0o755); err != nil {
		return fmt.Errorf("create staged dir: %w", err)
	}

	f, err := os.Open(tgzPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()

	cleanBase := filepath.Clean(stagedDir)
	tr := tar.NewReader(gz)
	var entries int
	var totalBytes int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		entries++
		if entries > maxArchiveEntries {
			return fmt.Errorf("tar entry count %d exceeds limit %d", entries, maxArchiveEntries)
		}
		relName := strings.ReplaceAll(hdr.Name, "\\", "/")
		relName = strings.TrimPrefix(relName, "./")
		if relName == "" || relName == "." {
			continue
		}
		if strings.HasPrefix(relName, "/") || strings.Contains(relName, ":") {
			return fmt.Errorf("unsafe tar path rejected: %q", hdr.Name)
		}
		target := filepath.Join(cleanBase, filepath.FromSlash(relName))
		rel, err := filepath.Rel(cleanBase, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("tar-slip path rejected: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode & 0o755)
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			n, err := io.Copy(out, io.LimitReader(tr, maxArchiveEntryBytes+1))
			if err != nil {
				_ = out.Close()
				_ = os.Remove(target)
				return err
			}
			if n > maxArchiveEntryBytes {
				_ = out.Close()
				_ = os.Remove(target)
				return fmt.Errorf("tar entry %q exceeds max size %d bytes", hdr.Name, maxArchiveEntryBytes)
			}
			totalBytes += n
			if totalBytes > maxArchiveTotalBytes {
				_ = out.Close()
				_ = os.Remove(target)
				return fmt.Errorf("tar cumulative extracted size exceeds max %d bytes", maxArchiveTotalBytes)
			}
			if err := out.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("symlink/hardlink tar entry rejected: %q", hdr.Name)
		}
	}
	return nil
}

func launchLinuxTarReplacement(stagedDir, exeDir string) error {
	srcDir := stagedDir
	// Support archives containing a single top-level directory (e.g. MusicFox-v3.0.0-linux-amd64/)
	if entries, err := os.ReadDir(stagedDir); err == nil && len(entries) == 1 && entries[0].IsDir() {
		srcDir = filepath.Join(stagedDir, entries[0].Name())
	}
	script := `sleep 1
cp -af --remove-destination "$1"/. "$2"/
rm -rf "$3"
exec "$2/musicfox" >/dev/null 2>&1 &`
	cmd := exec.Command("/bin/sh", "-c", script, "sh", srcDir, exeDir, stagedDir)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch updater helper: %w", err)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

func launchDarwinAppReplacement(stagedDir, appPath string) error {
	srcApp := filepath.Join(stagedDir, "MusicFox.app")
	if info, err := os.Stat(srcApp); err != nil || !info.IsDir() {
		return fmt.Errorf("staged MusicFox.app not found in %s", stagedDir)
	}
	script := `set -e
SRC="$1"
DST="$2"
STAGE="$3"
BAK="${DST}.bak"
sleep 1
rm -rf "$BAK"
if [ -e "$DST" ]; then
  mv "$DST" "$BAK"
fi
if mv "$SRC" "$DST"; then
  rm -rf "$BAK" "$STAGE"
  xattr -r -d com.apple.quarantine "$DST" >/dev/null 2>&1 || true
  open -n "$DST" >/dev/null 2>&1 &
else
  if [ -e "$BAK" ]; then
    mv "$BAK" "$DST"
  fi
  rm -rf "$STAGE"
  exit 1
fi`
	cmd := exec.Command("/bin/sh", "-c", script, "sh", srcApp, appPath, stagedDir)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch darwin updater helper: %w", err)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}
