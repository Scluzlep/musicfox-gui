//go:build windows

package installer

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

const (
	AppUserModelID = "MusicFox"
	AppDisplayName = "MusicFox"
	appPublisher   = "Scluzlep"

	uninstallRegPath = `Software\Microsoft\Windows\CurrentVersion\Uninstall\MusicFox`
	aumidRegPath     = `Software\Classes\AppUserModelId\` + AppUserModelID
	shortcutFileName = "MusicFox.lnk"
	tokenHeader      = "X-Musicfox-Token"
)

type InstallOptions struct {
	InstallDir          string
	SetupExePath        string
	StartMenuDir        string
	DesktopDir          string
	PayloadZip          []byte
	CreateStartMenu     bool
	CreateDesktop       bool
	RegisterWindows     bool
	RegisterSilentAdmin bool
	SkipStopDaemon      bool
	OnProgress          func(pct int, msg string)
}

type UninstallOptions struct {
	InstallDir      string
	StartMenuDir    string
	DesktopDir      string
	RegisterWindows bool
	SkipStopDaemon  bool
	PurgeData       bool
	DeferSelfDelete bool
	SelfExePath     string
	OnProgress      func(pct int, msg string)
}

func DefaultInstallDir() string {
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		return filepath.Join(local, "Programs", AppDisplayName)
	}
	if cacheDir, err := os.UserCacheDir(); err == nil && strings.TrimSpace(cacheDir) != "" {
		return filepath.Join(cacheDir, "Programs", AppDisplayName)
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, "AppData", "Local", "Programs", AppDisplayName)
	}
	return filepath.Join(".", AppDisplayName)
}

func readRegistryStringValue(root registry.Key, subKey, valueName string) string {
	k, err := registry.OpenKey(root, subKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue(valueName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

func existingInstallDir(raw string) string {
	dir := strings.TrimSpace(strings.Trim(raw, `"`))
	if dir == "" {
		return ""
	}
	dir = filepath.Clean(dir)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return dir
	}
	return ""
}

func extractExePathFromCommand(raw, expectedExeName string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var exe string
	if strings.HasPrefix(s, `"`) {
		if end := strings.Index(s[1:], `"`); end >= 0 {
			exe = s[1 : 1+end]
		}
	} else {
		exe = s
		if idx := strings.LastIndex(exe, ","); idx > 0 && strings.LastIndexAny(exe, `/\`) < idx {
			exe = exe[:idx]
		}
		lower := strings.ToLower(exe)
		searchFrom := 0
		for searchFrom < len(lower) {
			rel := strings.Index(lower[searchFrom:], ".exe")
			if rel < 0 {
				break
			}
			idx := searchFrom + rel
			after := idx + 4
			if after == len(exe) || exe[after] == ' ' || exe[after] == '\t' || exe[after] == ',' {
				exe = exe[:after]
				break
			}
			searchFrom = after
		}
	}
	exe = strings.TrimSpace(strings.Trim(exe, `"`))
	if exe == "" || (expectedExeName != "" && !strings.EqualFold(filepath.Base(exe), expectedExeName)) {
		return ""
	}
	return existingInstallDir(filepath.Dir(exe))
}

func detectPreviousInstallDir(readVal func(subKey, valueName string) string) string {
	if readVal == nil {
		return ""
	}
	if dir := existingInstallDir(readVal(uninstallRegPath, "InstallLocation")); dir != "" {
		return dir
	}
	if dir := extractExePathFromCommand(readVal(uninstallRegPath, "DisplayIcon"), "MusicFox.exe"); dir != "" {
		return dir
	}
	if dir := extractExePathFromCommand(readVal(aumidRegPath, "IconUri"), "MusicFox.exe"); dir != "" {
		return dir
	}
	if dir := extractExePathFromCommand(readVal(uninstallRegPath, "UninstallString"), "Uninstall.exe"); dir != "" {
		return dir
	}
	return ""
}

// DetectPreviousInstallDir returns the existing MusicFox install directory from the Windows registry, if still present.
func DetectPreviousInstallDir() string {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		if dir := detectPreviousInstallDir(func(subKey, valueName string) string {
			return readRegistryStringValue(root, subKey, valueName)
		}); dir != "" {
			return dir
		}
	}
	return ""
}

// PreferredInstallDir returns the previously detected install path or falls back to DefaultInstallDir.
func PreferredInstallDir() string {
	if prev := DetectPreviousInstallDir(); prev != "" {
		return prev
	}
	return DefaultInstallDir()
}

func DefaultStartMenuDir() string {
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs")
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "Microsoft", "Windows", "Start Menu", "Programs")
	}
	return ""
}

func DefaultDesktopDir() string {
	if prof := strings.TrimSpace(os.Getenv("USERPROFILE")); prof != "" {
		return filepath.Join(prof, "Desktop")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, "Desktop")
	}
	return ""
}

func reportProgress(cb func(int, string), pct int, msg string) {
	if cb != nil {
		cb(pct, msg)
	}
}

func Install(opts InstallOptions) error {
	installDir := strings.TrimSpace(opts.InstallDir)
	if installDir == "" {
		return errors.New("install directory cannot be empty")
	}
	absInstallDir, err := filepath.Abs(filepath.Clean(installDir))
	if err != nil {
		return fmt.Errorf("resolve install directory: %w", err)
	}
	if len(opts.PayloadZip) == 0 {
		return errors.New("installer payload is empty")
	}

	if !opts.SkipStopDaemon {
		reportProgress(opts.OnProgress, 5, "正在检查并关闭运行中的 MusicFox...")
		stopRunningDaemon(absInstallDir)
	}

	reportProgress(opts.OnProgress, 15, "正在准备安装目录...")
	if err := os.MkdirAll(absInstallDir, 0o755); err != nil {
		return fmt.Errorf("create install directory: %w", err)
	}

	reportProgress(opts.OnProgress, 25, "正在解压程序文件...")
	if err := extractPayloadZip(opts.PayloadZip, absInstallDir, opts.OnProgress); err != nil {
		return err
	}

	// Standard installed mode must not carry portable.mode and always provisions cache/.
	portableMarker := filepath.Join(absInstallDir, "portable.mode")
	if err := os.Remove(portableMarker); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove portable.mode: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absInstallDir, "cache"), 0o755); err != nil {
		return fmt.Errorf("create cache directory: %w", err)
	}

	reportProgress(opts.OnProgress, 75, "正在生成卸载程序...")
	uninstallExe := filepath.Join(absInstallDir, "Uninstall.exe")
	if err := copySetupAsUninstaller(opts.SetupExePath, uninstallExe); err != nil {
		return err
	}

	targetExe := filepath.Join(absInstallDir, "MusicFox.exe")

	if opts.CreateStartMenu {
		reportProgress(opts.OnProgress, 84, "正在创建开始菜单快捷方式...")
		startMenuDir := strings.TrimSpace(opts.StartMenuDir)
		if startMenuDir == "" {
			startMenuDir = DefaultStartMenuDir()
		}
		if startMenuDir == "" {
			return errors.New("unable to resolve Start Menu directory")
		}
		lnkPath := filepath.Join(startMenuDir, shortcutFileName)
		if err := createShortcutWithAUMID(lnkPath, targetExe, "", absInstallDir, AppDisplayName, targetExe, 0, AppUserModelID); err != nil {
			return fmt.Errorf("create Start Menu shortcut: %w", err)
		}
	}

	if opts.CreateDesktop {
		reportProgress(opts.OnProgress, 90, "正在创建桌面快捷方式...")
		desktopDir := strings.TrimSpace(opts.DesktopDir)
		if desktopDir == "" {
			desktopDir = DefaultDesktopDir()
		}
		if desktopDir == "" {
			return errors.New("unable to resolve Desktop directory")
		}
		lnkPath := filepath.Join(desktopDir, shortcutFileName)
		if err := createShortcutWithAUMID(lnkPath, targetExe, "", absInstallDir, AppDisplayName, targetExe, 0, AppUserModelID); err != nil {
			return fmt.Errorf("create Desktop shortcut: %w", err)
		}
	}

	if opts.RegisterWindows {
		reportProgress(opts.OnProgress, 95, "正在注册 Windows 应用信息...")
		if err := registerWindowsMetadata(absInstallDir, targetExe, uninstallExe); err != nil {
			return fmt.Errorf("register Windows metadata: %w", err)
		}
	}

	if opts.RegisterSilentAdmin {
		reportProgress(opts.OnProgress, 97, "正在配置无感提权服务...")
		coreExe := filepath.Join(absInstallDir, "musicfox-core.exe")
		if _, statErr := os.Stat(coreExe); statErr == nil {
			var wantAutoStart bool
			if dir := appDataConfigDir(); dir != "" {
				var existing config.Config
				if readErr := config.ReadJSON(filepath.Join(dir, "config.json"), &existing); readErr == nil {
					wantAutoStart = existing.AutoStart
				}
			}
			if !win32.IsSilentElevationTaskReady(coreExe, wantAutoStart) {
				var taskErr error
				if win32.IsElevated() {
					taskErr = win32.RegisterSilentElevationTask(coreExe, "", wantAutoStart)
				} else {
					taskErr = win32.RunSetupTaskElevated(coreExe, wantAutoStart)
				}
				if taskErr == nil && wantAutoStart {
					_ = win32.SetRegistryAutoStart(false, "")
				}
			}
		}
	}

	reportProgress(opts.OnProgress, 100, "安装完成！")
	return nil
}

// ResolveUninstallTarget resolves the canonical installation directory, Uninstall.exe path,
// and whether the current executable is running directly from that Uninstall.exe path.
func ResolveUninstallTarget(installDir, selfExePath string) (absInstallDir, uninstallExe string, runningFromUninstaller bool, err error) {
	dir := strings.TrimSpace(installDir)
	selfExe := strings.TrimSpace(selfExePath)
	if selfExe == "" {
		if exe, exeErr := os.Executable(); exeErr == nil {
			selfExe = exe
		}
	}
	if dir == "" {
		if selfExe != "" && strings.EqualFold(filepath.Base(selfExe), "Uninstall.exe") {
			dir = filepath.Dir(selfExe)
		} else {
			dir = PreferredInstallDir()
		}
	}
	absInstallDir, err = filepath.Abs(filepath.Clean(dir))
	if err != nil {
		return "", "", false, fmt.Errorf("resolve install directory: %w", err)
	}
	uninstallExe = filepath.Join(absInstallDir, "Uninstall.exe")
	if selfExe != "" {
		if absSelf, selfErr := filepath.Abs(filepath.Clean(selfExe)); selfErr == nil {
			runningFromUninstaller = strings.EqualFold(absSelf, uninstallExe)
		}
	}
	return absInstallDir, uninstallExe, runningFromUninstaller, nil
}

func Uninstall(opts UninstallOptions) error {
	absInstallDir, uninstallExe, runningFromUninstaller, err := ResolveUninstallTarget(opts.InstallDir, opts.SelfExePath)
	if err != nil {
		return err
	}

	if !opts.SkipStopDaemon {
		reportProgress(opts.OnProgress, 10, "正在停止运行中的 MusicFox...")
		stopRunningDaemon(absInstallDir)
	}

	if opts.RegisterWindows {
		reportProgress(opts.OnProgress, 22, "正在清理自启动与系统任务...")
		_ = win32.SetRegistryAutoStart(false, "")
		if st, qErr := win32.QuerySilentElevationTask(); qErr == nil && st.Exists && (opts.PurgeData || isPathInsideDir(st.Command, absInstallDir)) {
			if win32.IsElevated() {
				_ = win32.UnregisterSilentElevationTask()
			} else {
				coreExe := filepath.Join(absInstallDir, "musicfox-core.exe")
				if _, statErr := os.Stat(coreExe); statErr == nil {
					_ = win32.RunRemoveTaskElevated(coreExe)
				}
			}
		}
	}

	// Remove core application binaries before deleting shortcuts and Windows registry metadata
	// so a locked file never leaves a broken half-uninstalled installation.
	reportProgress(opts.OnProgress, 30, "正在删除程序文件...")
	appFiles := []string{
		"MusicFox.exe",
		"musicfox-core.exe",
		"musicfox-ui.exe",
		"musicfox-ctl.exe",
		"README.md",
		"THIRD_PARTY_NOTICES.txt",
		"portable.mode",
		filepath.Join("lib", "bass.dll"),
		filepath.Join("lib", "bassflac.dll"),
	}
	for _, name := range appFiles {
		p := filepath.Join(absInstallDir, name)
		if err := removeFileWithRetry(p, removeMaxAttempts, removeRetryDelay); err != nil {
			return fmt.Errorf("remove %s: %w", name, err)
		}
	}
	_ = os.Remove(filepath.Join(absInstallDir, "lib"))
	if err := removeAllWithRetry(filepath.Join(absInstallDir, "cache"), removeMaxAttempts, removeRetryDelay); err != nil {
		return fmt.Errorf("remove cache directory: %w", err)
	}

	reportProgress(opts.OnProgress, 55, "正在移除快捷方式...")
	startMenuDir := strings.TrimSpace(opts.StartMenuDir)
	if startMenuDir == "" {
		startMenuDir = DefaultStartMenuDir()
	}
	if startMenuDir != "" {
		if err := os.Remove(filepath.Join(startMenuDir, shortcutFileName)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove Start Menu shortcut: %w", err)
		}
	}

	desktopDir := strings.TrimSpace(opts.DesktopDir)
	if desktopDir == "" {
		desktopDir = DefaultDesktopDir()
	}
	if desktopDir != "" {
		if err := os.Remove(filepath.Join(desktopDir, shortcutFileName)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove Desktop shortcut: %w", err)
		}
	}

	if opts.RegisterWindows {
		reportProgress(opts.OnProgress, 70, "正在清理注册表项...")
		if err := unregisterWindowsMetadata(); err != nil {
			return fmt.Errorf("unregister Windows metadata: %w", err)
		}
	}

	if opts.PurgeData {
		reportProgress(opts.OnProgress, 85, "正在清理用户数据...")
		if dir := appDataConfigDir(); dir != "" {
			if err := removeAllWithRetry(dir, removeMaxAttempts, removeRetryDelay); err != nil {
				return fmt.Errorf("remove user data directory: %w", err)
			}
		}
	}

	reportProgress(opts.OnProgress, 95, "正在完成清理...")
	if runningFromUninstaller {
		if !opts.DeferSelfDelete {
			if err := ScheduleSelfDelete(uninstallExe, absInstallDir); err != nil {
				return fmt.Errorf("schedule self-delete: %w", err)
			}
		}
	} else {
		if err := removeFileWithRetry(uninstallExe, removeMaxAttempts, removeRetryDelay); err != nil {
			return fmt.Errorf("remove Uninstall.exe: %w", err)
		}
		// Only removes installDir if empty, preserving unrelated user files if any.
		_ = os.Remove(absInstallDir)
	}

	reportProgress(opts.OnProgress, 100, "卸载完成！")
	return nil
}

func appDataConfigDir() string {
	if base := strings.TrimSpace(os.Getenv("APPDATA")); base != "" {
		return filepath.Join(base, "musicfox-gui")
	}
	if cfg, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfg) != "" {
		return filepath.Join(cfg, "musicfox-gui")
	}
	return ""
}

type daemonInfo struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

func stopRunningDaemon(absInstallDir string) {
	var candidates []string
	seen := make(map[string]struct{})
	addCandidate := func(p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		candidates = append(candidates, clean)
	}
	if dir := appDataConfigDir(); dir != "" {
		addCandidate(filepath.Join(dir, "daemon.json"))
	}
	if absInstallDir != "" {
		addCandidate(filepath.Join(absInstallDir, "data", "daemon.json"))
	}

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
		},
	}
	defer client.CloseIdleConnections()

	stoppedAny := false
	for _, daemonPath := range candidates {
		raw, err := os.ReadFile(daemonPath)
		if err != nil {
			continue
		}
		var info daemonInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			continue
		}
		addr := strings.TrimSpace(info.Addr)
		token := strings.TrimSpace(info.Token)
		if addr == "" || token == "" || !config.IsLoopbackAddr(addr) {
			continue
		}
		req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/api/control", bytes.NewReader([]byte(`{"action":"quit"}`)))
		if err != nil {
			continue
		}
		req.Header.Set(tokenHeader, token)
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			stoppedAny = true
			if info.PID > 0 && info.PID != os.Getpid() {
				waitPIDExit(info.PID, 3*time.Second)
			} else {
				time.Sleep(300 * time.Millisecond)
			}
		}
	}

	if absInstallDir != "" {
		if waitDirProcessesExit(absInstallDir, 3*time.Second, "musicfox-ui.exe", "musicfox-core.exe") {
			stoppedAny = true
		}
	}
	if stoppedAny {
		time.Sleep(150 * time.Millisecond)
	}
}

func waitPIDExit(pid int, timeout time.Duration) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	if h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)); err == nil {
		defer windows.CloseHandle(h)
		_, _ = windows.WaitForSingleObject(h, uint32(timeout.Milliseconds()))
		return
	}

	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)

	const stillActive = 259 // STILL_ACTIVE
	deadline := time.Now().Add(timeout)
	for {
		var exitCode uint32
		if err := windows.GetExitCodeProcess(h, &exitCode); err != nil || exitCode != stillActive {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func isPathInsideDir(filePath, dirPath string) bool {
	if filePath == "" || dirPath == "" {
		return false
	}
	cleanFile := filepath.Clean(filePath)
	cleanDir := filepath.Clean(dirPath)
	if absF, err := filepath.Abs(cleanFile); err == nil {
		cleanFile = absF
	}
	if absD, err := filepath.Abs(cleanDir); err == nil {
		cleanDir = absD
	}
	rel, err := filepath.Rel(strings.ToLower(cleanDir), strings.ToLower(cleanFile))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func findProcessesInDir(absInstallDir string, exeNames ...string) []int {
	if absInstallDir == "" || len(exeNames) == 0 {
		return nil
	}
	want := make(map[string]struct{}, len(exeNames))
	for _, name := range exeNames {
		want[strings.ToLower(name)] = struct{}{}
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil
	}

	selfPID := uint32(os.Getpid())
	var pids []int
	for {
		if pe.ProcessID != 0 && pe.ProcessID != selfPID {
			exeBase := strings.ToLower(windows.UTF16ToString(pe.ExeFile[:]))
			if _, ok := want[exeBase]; ok {
				if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pe.ProcessID); err == nil {
					var buf [1024]uint16
					sz := uint32(len(buf))
					qErr := windows.QueryFullProcessImageName(h, 0, &buf[0], &sz)
					_ = windows.CloseHandle(h)
					if qErr == nil && sz > 0 {
						imgPath := windows.UTF16ToString(buf[:sz])
						if isPathInsideDir(imgPath, absInstallDir) {
							pids = append(pids, int(pe.ProcessID))
						}
					}
				}
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return pids
}

func waitDirProcessesExit(absInstallDir string, timeout time.Duration, exeNames ...string) bool {
	pids := findProcessesInDir(absInstallDir, exeNames...)
	if len(pids) == 0 {
		return false
	}
	deadline := time.Now().Add(timeout)
	for _, pid := range pids {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		waitPIDExit(pid, rem)
	}
	return true
}

func extractPayloadZip(payload []byte, absInstallDir string, onProgress func(int, string)) error {
	zr, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return fmt.Errorf("invalid payload archive: %w", err)
	}

	total := len(zr.File)
	for i, f := range zr.File {
		targetPath, isRootDot, err := safeZipTargetPath(absInstallDir, f.Name)
		if err != nil {
			return err
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe symlink entry in archive: %s", f.Name)
		}
		if isRootDot {
			continue
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return fmt.Errorf("create directory %s: %w", f.Name, err)
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return fmt.Errorf("create parent directory for %s: %w", f.Name, err)
		}

		if err := extractZipFileEntry(f, targetPath); err != nil {
			return err
		}

		if total > 0 && onProgress != nil {
			pct := 25 + ((i + 1) * 45 / total)
			onProgress(pct, fmt.Sprintf("正在解压: %s", filepath.Base(targetPath)))
		}
	}
	return nil
}

func safeZipTargetPath(absInstallDir, entryName string) (string, bool, error) {
	if entryName == "" || strings.ContainsRune(entryName, 0) {
		return "", false, fmt.Errorf("unsafe archive entry name: %q", entryName)
	}
	if filepath.VolumeName(entryName) != "" {
		return "", false, fmt.Errorf("unsafe drive path in archive: %s", entryName)
	}

	slash := strings.ReplaceAll(entryName, `\`, "/")
	if strings.HasPrefix(slash, "/") {
		return "", false, fmt.Errorf("unsafe absolute path in archive: %s", entryName)
	}
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return "", false, fmt.Errorf("zip-slip path rejected: %s", entryName)
		}
		if strings.ContainsRune(seg, ':') {
			return "", false, fmt.Errorf("unsafe colon in archive path: %s", entryName)
		}
	}

	rel := filepath.Clean(filepath.FromSlash(slash))
	if rel == "." {
		return absInstallDir, true, nil
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false, fmt.Errorf("zip-slip path rejected: %s", entryName)
	}

	joined := filepath.Join(absInstallDir, rel)
	absTarget, err := filepath.Abs(joined)
	if err != nil {
		return "", false, fmt.Errorf("resolve entry path %s: %w", entryName, err)
	}
	checkedRel, err := filepath.Rel(absInstallDir, absTarget)
	if err != nil || checkedRel == ".." || strings.HasPrefix(checkedRel, ".."+string(filepath.Separator)) || filepath.IsAbs(checkedRel) {
		return "", false, fmt.Errorf("zip-slip path rejected: %s", entryName)
	}
	return absTarget, false, nil
}

func extractZipFileEntry(f *zip.File, targetPath string) error {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open archive entry %s: %w", f.Name, err)
	}
	defer rc.Close()

	mode := f.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	if strings.EqualFold(filepath.Ext(targetPath), ".exe") {
		mode |= 0o755
	}

	out, err := openFileForWriteWithRetry(targetPath, mode, writeOpenMaxAttempts, writeOpenRetryDelay)
	if err != nil {
		return fmt.Errorf("write %s: %w", targetPath, err)
	}
	_, copyErr := io.Copy(out, rc)
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("extract %s: %w", f.Name, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close %s: %w", targetPath, closeErr)
	}
	return nil
}

func copySetupAsUninstaller(setupExePath, uninstallExe string) error {
	srcPath := strings.TrimSpace(setupExePath)
	if srcPath == "" {
		return nil
	}
	absSrc, err := filepath.Abs(filepath.Clean(srcPath))
	if err != nil {
		return fmt.Errorf("resolve setup executable path: %w", err)
	}
	srcInfo, err := os.Stat(absSrc)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat setup executable: %w", err)
	}
	if !srcInfo.Mode().IsRegular() {
		return nil
	}

	if strings.EqualFold(absSrc, uninstallExe) {
		return nil
	}
	if dstInfo, err := os.Stat(uninstallExe); err == nil && os.SameFile(srcInfo, dstInfo) {
		return nil
	}

	src, err := os.Open(absSrc)
	if err != nil {
		return fmt.Errorf("open setup executable: %w", err)
	}
	defer src.Close()

	dst, err := openFileForWriteWithRetry(uninstallExe, 0o755, writeOpenMaxAttempts, writeOpenRetryDelay)
	if err != nil {
		return fmt.Errorf("create Uninstall.exe: %w", err)
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return fmt.Errorf("copy Uninstall.exe: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close Uninstall.exe: %w", closeErr)
	}
	return nil
}

const (
	writeOpenMaxAttempts = 25
	writeOpenRetryDelay  = 150 * time.Millisecond
	removeMaxAttempts    = 20
	removeRetryDelay     = 120 * time.Millisecond
)

func isTransientWriteOpenError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == windows.ERROR_SHARING_VIOLATION ||
		errno == windows.ERROR_LOCK_VIOLATION ||
		errno == windows.ERROR_ACCESS_DENIED
}

func removeFileWithRetry(path string, maxAttempts int, delay time.Duration) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err := os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		lastErr = err
		if !isTransientWriteOpenError(err) || attempt == maxAttempts-1 {
			break
		}
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	return lastErr
}

func removeAllWithRetry(path string, maxAttempts int, delay time.Duration) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err := os.RemoveAll(path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		lastErr = err
		if !isTransientWriteOpenError(err) || attempt == maxAttempts-1 {
			break
		}
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	return lastErr
}

func openFileForWriteWithRetry(path string, perm os.FileMode, maxAttempts int, delay time.Duration) (*os.File, error) {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err == nil {
			return f, nil
		}
		lastErr = err
		if !isTransientWriteOpenError(err) || attempt == maxAttempts-1 {
			break
		}
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	return nil, lastErr
}

func registerWindowsMetadata(installDir, targetExe, uninstallExe string) error {
	kAumid, _, err := registry.CreateKey(registry.CURRENT_USER, aumidRegPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer kAumid.Close()
	if err := kAumid.SetStringValue("DisplayName", AppDisplayName); err != nil {
		return err
	}
	if err := kAumid.SetStringValue("IconUri", targetExe); err != nil {
		return err
	}

	kUninst, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallRegPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer kUninst.Close()
	if err := kUninst.SetStringValue("DisplayName", AppDisplayName); err != nil {
		return err
	}
	if err := kUninst.SetStringValue("DisplayVersion", config.AppVersion); err != nil {
		return err
	}
	if err := kUninst.SetStringValue("Publisher", appPublisher); err != nil {
		return err
	}
	if err := kUninst.SetStringValue("DisplayIcon", targetExe+",0"); err != nil {
		return err
	}
	if err := kUninst.SetStringValue("InstallLocation", installDir); err != nil {
		return err
	}
	if err := kUninst.SetStringValue("UninstallString", fmt.Sprintf(`"%s" --uninstall`, uninstallExe)); err != nil {
		return err
	}
	if err := kUninst.SetDWordValue("NoModify", 1); err != nil {
		return err
	}
	if err := kUninst.SetDWordValue("NoRepair", 1); err != nil {
		return err
	}
	return nil
}

func unregisterWindowsMetadata() error {
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallRegPath); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, aumidRegPath); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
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

// ScheduleSelfDelete spawns a detached cmd.exe loop that deletes Uninstall.exe and removes
// absInstallDir once the current uninstaller process exits and releases its file lock.
func ScheduleSelfDelete(uninstallExe, absInstallDir string) error {
	cleanExe := filepath.Clean(strings.TrimSpace(uninstallExe))
	cleanDir := filepath.Clean(strings.TrimSpace(absInstallDir))
	if abs, err := filepath.Abs(cleanExe); err == nil {
		cleanExe = abs
	}
	if abs, err := filepath.Abs(cleanDir); err == nil {
		cleanDir = abs
	}

	const cmdLine = `cmd.exe /D /C "for /L %i in (1,1,25) do @(del /f /q "%MF_UNINST%" >nul 2>&1 & if not exist "%MF_UNINST%" (rmdir "%MF_DIR%" >nul 2>&1 & exit /b 0) else (ping 127.0.0.1 -n 2 >nul))"`
	cmd := exec.Command("cmd.exe")
	cmd.Dir = os.TempDir()
	cmd.Env = withEnvVars(os.Environ(), map[string]string{
		"MF_UNINST": cleanExe,
		"MF_DIR":    cleanDir,
	})
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       cmdLine,
		HideWindow:    true,
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

var (
	modOle32   = windows.NewLazySystemDLL("ole32.dll")
	modShell32 = windows.NewLazySystemDLL("shell32.dll")
	modUser32  = windows.NewLazySystemDLL("user32.dll")
	modShcore  = windows.NewLazySystemDLL("shcore.dll")

	procCoInitializeEx    = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize    = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance  = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree     = modOle32.NewProc("CoTaskMemFree")
	procPropVariantClear  = modOle32.NewProc("PropVariantClear")
	procSHBrowseForFolder = modShell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromID   = modShell32.NewProc("SHGetPathFromIDListW")
	procSetAppUserModelID = modShell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procGetForegroundWnd  = modUser32.NewProc("GetForegroundWindow")
	procSendMessageW      = modUser32.NewProc("SendMessageW")
	procMessageBoxW       = modUser32.NewProc("MessageBoxW")
	procSetDpiAwareCtx    = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetDpiAware       = modUser32.NewProc("SetProcessDPIAware")
	procSetDpiAwareness   = modShcore.NewProc("SetProcessDpiAwareness")
)

var (
	clsidShellLink = windows.GUID{
		Data1: 0x00021401,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidIShellLinkW = windows.GUID{
		Data1: 0x000214F9,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidIPersistFile = windows.GUID{
		Data1: 0x0000010B,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidIPropertyStore = windows.GUID{
		Data1: 0x886D8EEB,
		Data2: 0x8CF2,
		Data3: 0x4446,
		Data4: [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99},
	}
	pkeyAppUserModelID = propertyKey{
		fmtid: windows.GUID{
			Data1: 0x9F4C2855,
			Data2: 0x9F79,
			Data3: 0x4B39,
			Data4: [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3},
		},
		pid: 5,
	}
)

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

type propVariant struct {
	vt         uint16
	wReserved1 uint16
	wReserved2 uint16
	wReserved3 uint16
	val        uintptr
	pad        uintptr
}

type iShellLinkWVtbl struct {
	QueryInterface      uintptr // 0
	AddRef              uintptr // 1
	Release             uintptr // 2
	GetPath             uintptr // 3
	GetIDList           uintptr // 4
	SetIDList           uintptr // 5
	GetDescription      uintptr // 6
	SetDescription      uintptr // 7
	GetWorkingDirectory uintptr // 8
	SetWorkingDirectory uintptr // 9
	GetArguments        uintptr // 10
	SetArguments        uintptr // 11
	GetHotkey           uintptr // 12
	SetHotkey           uintptr // 13
	GetShowCmd          uintptr // 14
	SetShowCmd          uintptr // 15
	GetIconLocation     uintptr // 16
	SetIconLocation     uintptr // 17
	SetRelativePath     uintptr // 18
	Resolve             uintptr // 19
	SetPath             uintptr // 20
}

type iShellLinkW struct {
	vtbl *iShellLinkWVtbl
}

type iPropertyStoreVtbl struct {
	QueryInterface uintptr // 0
	AddRef         uintptr // 1
	Release        uintptr // 2
	GetCount       uintptr // 3
	GetAt          uintptr // 4
	GetValue       uintptr // 5
	SetValue       uintptr // 6
	Commit         uintptr // 7
}

type iPropertyStore struct {
	vtbl *iPropertyStoreVtbl
}

type iPersistFileVtbl struct {
	QueryInterface uintptr // 0
	AddRef         uintptr // 1
	Release        uintptr // 2
	GetClassID     uintptr // 3
	IsDirty        uintptr // 4
	Load           uintptr // 5
	Save           uintptr // 6
	SaveCompleted  uintptr // 7
	GetCurFile     uintptr // 8
}

type iPersistFile struct {
	vtbl *iPersistFileVtbl
}

func checkHR(op string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s failed: HRESULT 0x%08X", op, uint32(hr))
	}
	return nil
}

func createShortcutWithAUMID(shortcutPath, targetExe, args, workDir, desc, iconPath string, iconIdx int, aumid string) error {
	if err := os.MkdirAll(filepath.Dir(shortcutPath), 0o755); err != nil {
		return err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const coinitApartmentThreaded = 0x2
	hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hrInit == 0 || hrInit == 1 {
		defer procCoUninitialize.Call()
	} else if int32(hrInit) < 0 && uint32(hrInit) != 0x80010106 {
		return checkHR("CoInitializeEx", hrInit)
	}

	const clsctxInprocServer = 1
	var psl *iShellLinkW
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&psl)),
	)
	if err := checkHR("CoCreateInstance(ShellLink)", hr); err != nil {
		return err
	}
	if psl == nil {
		return errors.New("CoCreateInstance returned nil IShellLinkW")
	}
	defer syscall.SyscallN(psl.vtbl.Release, uintptr(unsafe.Pointer(psl)))

	targetPtr, err := windows.UTF16PtrFromString(targetExe)
	if err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(psl.vtbl.SetPath, uintptr(unsafe.Pointer(psl)), uintptr(unsafe.Pointer(targetPtr)))
	runtime.KeepAlive(targetPtr)
	if err := checkHR("IShellLinkW::SetPath", hr); err != nil {
		return err
	}

	if workDir != "" {
		dirPtr, err := windows.UTF16PtrFromString(workDir)
		if err != nil {
			return err
		}
		hr, _, _ = syscall.SyscallN(psl.vtbl.SetWorkingDirectory, uintptr(unsafe.Pointer(psl)), uintptr(unsafe.Pointer(dirPtr)))
		runtime.KeepAlive(dirPtr)
		if err := checkHR("IShellLinkW::SetWorkingDirectory", hr); err != nil {
			return err
		}
	}

	if args != "" {
		argsPtr, err := windows.UTF16PtrFromString(args)
		if err != nil {
			return err
		}
		hr, _, _ = syscall.SyscallN(psl.vtbl.SetArguments, uintptr(unsafe.Pointer(psl)), uintptr(unsafe.Pointer(argsPtr)))
		runtime.KeepAlive(argsPtr)
		if err := checkHR("IShellLinkW::SetArguments", hr); err != nil {
			return err
		}
	}

	if desc != "" {
		descPtr, err := windows.UTF16PtrFromString(desc)
		if err != nil {
			return err
		}
		hr, _, _ = syscall.SyscallN(psl.vtbl.SetDescription, uintptr(unsafe.Pointer(psl)), uintptr(unsafe.Pointer(descPtr)))
		runtime.KeepAlive(descPtr)
		if err := checkHR("IShellLinkW::SetDescription", hr); err != nil {
			return err
		}
	}

	if iconPath != "" {
		iconPtr, err := windows.UTF16PtrFromString(iconPath)
		if err != nil {
			return err
		}
		hr, _, _ = syscall.SyscallN(psl.vtbl.SetIconLocation, uintptr(unsafe.Pointer(psl)), uintptr(unsafe.Pointer(iconPtr)), uintptr(int32(iconIdx)))
		runtime.KeepAlive(iconPtr)
		if err := checkHR("IShellLinkW::SetIconLocation", hr); err != nil {
			return err
		}
	}

	if aumid != "" {
		var pps *iPropertyStore
		hr, _, _ = syscall.SyscallN(
			psl.vtbl.QueryInterface,
			uintptr(unsafe.Pointer(psl)),
			uintptr(unsafe.Pointer(&iidIPropertyStore)),
			uintptr(unsafe.Pointer(&pps)),
		)
		if err := checkHR("QueryInterface(IPropertyStore)", hr); err != nil {
			return err
		}
		if pps == nil {
			return errors.New("QueryInterface returned nil IPropertyStore")
		}
		defer syscall.SyscallN(pps.vtbl.Release, uintptr(unsafe.Pointer(pps)))

		aumidPtr, err := windows.UTF16PtrFromString(aumid)
		if err != nil {
			return err
		}
		const vtLPWSTR = 31
		pv := propVariant{
			vt:  vtLPWSTR,
			val: uintptr(unsafe.Pointer(aumidPtr)),
		}
		pkey := pkeyAppUserModelID
		hr, _, _ = syscall.SyscallN(
			pps.vtbl.SetValue,
			uintptr(unsafe.Pointer(pps)),
			uintptr(unsafe.Pointer(&pkey)),
			uintptr(unsafe.Pointer(&pv)),
		)
		runtime.KeepAlive(aumidPtr)
		runtime.KeepAlive(&pv)
		runtime.KeepAlive(&pkey)
		if err := checkHR("IPropertyStore::SetValue", hr); err != nil {
			return err
		}
		hr, _, _ = syscall.SyscallN(pps.vtbl.Commit, uintptr(unsafe.Pointer(pps)))
		if err := checkHR("IPropertyStore::Commit", hr); err != nil {
			return err
		}
	}

	var ppf *iPersistFile
	hr, _, _ = syscall.SyscallN(
		psl.vtbl.QueryInterface,
		uintptr(unsafe.Pointer(psl)),
		uintptr(unsafe.Pointer(&iidIPersistFile)),
		uintptr(unsafe.Pointer(&ppf)),
	)
	if err := checkHR("QueryInterface(IPersistFile)", hr); err != nil {
		return err
	}
	if ppf == nil {
		return errors.New("QueryInterface returned nil IPersistFile")
	}
	defer syscall.SyscallN(ppf.vtbl.Release, uintptr(unsafe.Pointer(ppf)))

	lnkPtr, err := windows.UTF16PtrFromString(shortcutPath)
	if err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(ppf.vtbl.Save, uintptr(unsafe.Pointer(ppf)), uintptr(unsafe.Pointer(lnkPtr)), 1)
	runtime.KeepAlive(lnkPtr)
	return checkHR("IPersistFile::Save", hr)
}

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

var (
	browseMu       sync.Mutex
	browseFolderCB = syscall.NewCallback(func(hwnd, uMsg, lParam, lpData uintptr) uintptr {
		const (
			bffmInitialized  = 1
			bffmSetSelection = 0x0467 // WM_USER + 103
		)
		if uMsg == bffmInitialized && lpData != 0 {
			_, _, _ = procSendMessageW.Call(hwnd, bffmSetSelection, 1, lpData)
		}
		return 0
	})
)

func BrowseInstallDir(title, initialDir string) (string, bool) {
	browseMu.Lock()
	defer browseMu.Unlock()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const (
		coinitApartmentThreaded = 0x2
		rpcEChangedMode         = 0x80010106
	)
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hr == 0 || hr == 1 {
		defer procCoUninitialize.Call()
	}

	var displayBuf [windows.MAX_PATH]uint16
	titlePtr, _ := windows.UTF16PtrFromString(title)

	var initPtr *uint16
	for cur := filepath.Clean(strings.TrimSpace(initialDir)); cur != "" && cur != "."; {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			initPtr, _ = windows.UTF16PtrFromString(cur)
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}

	owner, _, _ := procGetForegroundWnd.Call()
	const (
		bifReturnOnlyFSDirs = 0x0001
		bifEditBox          = 0x0010
		bifNewDialogStyle   = 0x0040
	)
	flags := uint32(bifReturnOnlyFSDirs | bifEditBox | bifNewDialogStyle)
	if uint32(hr) == rpcEChangedMode {
		flags &^= bifNewDialogStyle
	}
	bi := browseInfoW{
		hwndOwner:      owner,
		pszDisplayName: &displayBuf[0],
		lpszTitle:      titlePtr,
		ulFlags:        flags,
		lpfn:           browseFolderCB,
		lParam:         uintptr(unsafe.Pointer(initPtr)),
	}
	pidl, _, _ := procSHBrowseForFolder.Call(uintptr(unsafe.Pointer(&bi)))
	runtime.KeepAlive(initPtr)
	runtime.KeepAlive(titlePtr)
	runtime.KeepAlive(&displayBuf)
	if pidl == 0 {
		return "", false
	}
	defer procCoTaskMemFree.Call(pidl)

	var pathBuf [windows.MAX_PATH]uint16
	r, _, _ := procSHGetPathFromID.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if r == 0 {
		return "", false
	}
	chosen := strings.TrimSpace(windows.UTF16ToString(pathBuf[:]))
	if chosen == "" {
		return "", false
	}
	return filepath.Clean(chosen), true
}

func EnableDPIAwareness() {
	if procSetDpiAwareCtx.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
		if r, _, _ := procSetDpiAwareCtx.Call(^uintptr(3)); r != 0 {
			return
		}
	}
	if procSetDpiAwareness.Find() == nil {
		if r, _, _ := procSetDpiAwareness.Call(2); r == 0 {
			return
		}
	}
	if procSetDpiAware.Find() == nil {
		_, _, _ = procSetDpiAware.Call()
	}
}

func SetAppUserModelID(appID string) {
	if appID == "" || procSetAppUserModelID.Find() != nil {
		return
	}
	p, err := windows.UTF16PtrFromString(appID)
	if err != nil {
		return
	}
	_, _, _ = procSetAppUserModelID.Call(uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}

func LaunchApp(exePath string) error {
	clean := filepath.Clean(strings.TrimSpace(exePath))
	if clean == "" || clean == "." {
		return os.ErrInvalid
	}
	absExe, err := filepath.Abs(clean)
	if err != nil {
		return err
	}
	cmd := exec.Command(absExe)
	cmd.Dir = filepath.Dir(absExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err == nil {
		if cmd.Process != nil {
			_ = cmd.Process.Release()
		}
		return nil
	}
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	exePtr, err := windows.UTF16PtrFromString(absExe)
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(absExe))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verbPtr, exePtr, nil, dirPtr, windows.SW_SHOWNORMAL)
}

func ConfirmMessageBox(title, text string) bool {
	const (
		mbYesNo        = 0x00000004
		mbIconQuestion = 0x00000020
		idYes          = 6
	)
	return showMessageBox(title, text, mbYesNo|mbIconQuestion) == idYes
}

func InfoMessageBox(title, text string, isError bool) {
	const (
		mbOK        = 0x00000000
		mbIconError = 0x00000010
		mbIconInfo  = 0x00000040
	)
	flags := uintptr(mbOK | mbIconInfo)
	if isError {
		flags = mbOK | mbIconError
	}
	_ = showMessageBox(title, text, flags)
}

func showMessageBox(title, text string, flags uintptr) uintptr {
	titlePtr, _ := windows.UTF16PtrFromString(title)
	textPtr, _ := windows.UTF16PtrFromString(text)
	res, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(textPtr)), uintptr(unsafe.Pointer(titlePtr)), flags)
	runtime.KeepAlive(titlePtr)
	runtime.KeepAlive(textPtr)
	return res
}
