//go:build windows

package updater

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var readWindowsProxyFunc = readWindowsProxyFromRegistry

func readSystemProxyURL() string {
	return readWindowsProxyFunc()
}

func readWindowsProxyFromRegistry() string {
	key, err := registry.OpenKey(
		registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`,
		registry.QUERY_VALUE,
	)
	if err != nil {
		return ""
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled != 1 {
		return ""
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		return ""
	}
	return parseProxyServer(server)
}

func selectReleaseAsset(assets []githubAsset, isPortable bool) githubAsset {
	if isPortable {
		for _, a := range assets {
			lower := strings.ToLower(a.Name)
			if strings.Contains(lower, "portable") && strings.HasSuffix(lower, ".zip") {
				return a
			}
		}
		for _, a := range assets {
			if strings.HasSuffix(strings.ToLower(a.Name), ".zip") {
				return a
			}
		}
		return githubAsset{}
	}

	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if strings.Contains(lower, "setup") && strings.HasSuffix(lower, ".exe") {
			return a
		}
	}
	for _, a := range assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".exe") {
			return a
		}
	}
	return githubAsset{}
}

func needsElevationForDir(dir string) bool {
	f, err := os.CreateTemp(dir, ".musicfox-write-probe-*")
	if err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) && errno == windows.ERROR_ACCESS_DENIED {
			return true
		}
		return os.IsPermission(err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return false
}

func buildSetupApplyArgs(exeDir string) string {
	return "/S --launch " + syscall.EscapeArg("--dir="+exeDir)
}

func withEnvVars(base []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		return base
	}
	upperKeys := make(map[string]struct{}, len(overrides))
	for k := range overrides {
		upperKeys[strings.ToUpper(k)] = struct{}{}
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok {
			if _, drop := upperKeys[strings.ToUpper(k)]; drop {
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func isElevationRequiredErr(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == windows.ERROR_ELEVATION_REQUIRED
}

func launchSetupReal(absAsset, exeDir string, elevate bool) error {
	if !elevate {
		cmd := exec.Command(absAsset, "/S", "--launch", "--dir="+exeDir)
		cmd.Dir = filepath.Dir(absAsset)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
		}
		err := cmd.Start()
		if err == nil {
			if cmd.Process != nil {
				_ = cmd.Process.Release()
			}
			return nil
		}
		if !isElevationRequiredErr(err) {
			return fmt.Errorf("launch installer: %w", err)
		}
	}

	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(absAsset)
	if err != nil {
		return err
	}
	args, err := windows.UTF16PtrFromString(buildSetupApplyArgs(exeDir))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(absAsset))
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, file, args, dir, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("launch installer: %w", err)
	}
	return nil
}

func launchPortableReal(scriptPath, stagedDir, exeDir string) error {
	cmd := exec.Command("cmd.exe", "/D", "/C", scriptPath)
	cmd.Env = withEnvVars(os.Environ(), map[string]string{
		"MF_STAGE": stagedDir,
		"MF_DEST":  exeDir,
	})
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start portable updater: %w", err)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

// ApplyUpdate launches the downloaded installer or extracts and applies a portable zip
// FIRST, then invokes beforeExit and terminates the process with exit code 0.
func ApplyUpdate(assetPath string, isPortable bool, exeDir string, beforeExit func()) error {
	return applyUpdateWithLauncher(assetPath, isPortable, exeDir, beforeExit, launchSetupReal, launchPortableReal, os.Exit)
}

func applyUpdateWithLauncher(
	assetPath string,
	isPortable bool,
	exeDir string,
	beforeExit func(),
	launchSetup func(absAsset, exeDir string, elevate bool) error,
	launchPortable func(scriptPath, stagedDir, exeDir string) error,
	exitFn func(int),
) error {
	if strings.TrimSpace(exeDir) == "" {
		exePath, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable path: %w", err)
		}
		exeDir = filepath.Dir(exePath)
	}
	exeDir = filepath.Clean(exeDir)
	if absDir, err := filepath.Abs(exeDir); err == nil {
		exeDir = absDir
	}

	if !isPortable {
		absAsset, err := filepath.Abs(filepath.Clean(strings.TrimSpace(assetPath)))
		if err != nil {
			return fmt.Errorf("resolve installer path: %w", err)
		}
		if info, err := os.Stat(absAsset); err != nil || info.IsDir() {
			if err != nil {
				return fmt.Errorf("installer not accessible: %w", err)
			}
			return errors.New("installer path is a directory")
		}

		elevate := needsElevationForDir(exeDir)
		if err := launchSetup(absAsset, exeDir, elevate); err != nil {
			return err
		}
		if beforeExit != nil {
			beforeExit()
		}
		if exitFn != nil {
			exitFn(0)
		}
		return nil
	}

	updateDir := filepath.Join(os.TempDir(), "musicfox-update")
	stagedDir := filepath.Clean(filepath.Join(updateDir, "staged"))
	if absStage, err := filepath.Abs(stagedDir); err == nil {
		stagedDir = absStage
	}
	if err := extractPortableZip(assetPath, stagedDir); err != nil {
		return err
	}

	scriptPath := filepath.Join(updateDir, "apply.cmd")
	scriptContent := buildPortableApplyScript()
	if err := os.WriteFile(scriptPath, []byte(scriptContent), 0o644); err != nil {
		return fmt.Errorf("write apply script: %w", err)
	}

	if err := launchPortable(scriptPath, stagedDir, exeDir); err != nil {
		return err
	}
	if beforeExit != nil {
		beforeExit()
	}
	if exitFn != nil {
		exitFn(0)
	}
	return nil
}

func extractPortableZip(zipPath, stagedDir string) error {
	if err := os.RemoveAll(stagedDir); err != nil {
		return fmt.Errorf("clean staged dir: %w", err)
	}
	if err := os.MkdirAll(stagedDir, 0o755); err != nil {
		return fmt.Errorf("create staged dir: %w", err)
	}

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip archive: %w", err)
	}
	defer r.Close()

	cleanBase := filepath.Clean(stagedDir)
	if len(r.File) > maxArchiveEntries {
		return fmt.Errorf("zip entry count %d exceeds limit %d", len(r.File), maxArchiveEntries)
	}
	var totalBytes int64
	for _, f := range r.File {
		relName := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(relName, "/") || strings.Contains(relName, ":") {
			return fmt.Errorf("unsafe zip entry path: %q", f.Name)
		}
		target := filepath.Join(cleanBase, filepath.FromSlash(relName))
		rel, err := filepath.Rel(cleanBase, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("zip-slip path rejected: %q", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe zip symlink entry rejected: %q", f.Name)
		}
		if isProtectedPortablePath(rel) {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("create zip dir: %w", err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create zip parent dir: %w", err)
		}
		if err := copyZipEntry(f, target, &totalBytes); err != nil {
			return err
		}
	}

	exePath := filepath.Join(cleanBase, "MusicFox.exe")
	info, err := os.Stat(exePath)
	if err != nil || info.IsDir() {
		return errors.New("staged portable package missing MusicFox.exe")
	}
	return nil
}

func copyZipEntry(f *zip.File, target string, totalBytes *int64) error {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open zip entry %q: %w", f.Name, err)
	}
	defer rc.Close()

	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create extracted file %q: %w", target, err)
	}
	n, err := io.Copy(out, io.LimitReader(rc, maxArchiveEntryBytes+1))
	if err != nil {
		_ = out.Close()
		_ = os.Remove(target)
		return fmt.Errorf("extract zip entry %q: %w", f.Name, err)
	}
	if n > maxArchiveEntryBytes {
		_ = out.Close()
		_ = os.Remove(target)
		return fmt.Errorf("zip entry %q exceeds max size %d bytes", f.Name, maxArchiveEntryBytes)
	}
	*totalBytes += n
	if *totalBytes > maxArchiveTotalBytes {
		_ = out.Close()
		_ = os.Remove(target)
		return fmt.Errorf("zip cumulative extracted size exceeds max %d bytes", maxArchiveTotalBytes)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close extracted file %q: %w", target, err)
	}
	return nil
}

func isProtectedPortablePath(rel string) bool {
	if rel == "." || rel == "" {
		return false
	}
	first := strings.SplitN(rel, string(filepath.Separator), 2)[0]
	switch strings.ToLower(first) {
	case "portable.mode", "data", "cache":
		return true
	default:
		return false
	}
}

func buildPortableApplyScript() string {
	var b strings.Builder
	b.WriteString("@echo off\r\n")
	b.WriteString("chcp 65001 > nul\r\n")
	b.WriteString("ping 127.0.0.1 -n 3 > nul\r\n")
	b.WriteString("robocopy \"%MF_STAGE%\\.\" \"%MF_DEST%\\.\" /E /IS /IT /R:5 /W:1 /XF portable.mode /XD data cache > nul\r\n")
	b.WriteString("start \"\" /D \"%MF_DEST%\\.\" \"%MF_DEST%\\MusicFox.exe\"\r\n")
	b.WriteString("rmdir /S /Q \"%MF_STAGE%\\.\" > nul 2>&1\r\n")
	b.WriteString("(goto) 2>nul & del \"%~f0\"\r\n")
	return b.String()
}
