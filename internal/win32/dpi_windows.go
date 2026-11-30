//go:build windows

package win32

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procSetProcessDpiAwarenessContext           = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware                      = user32.NewProc("SetProcessDPIAware")
	procGetDpiForSystem                         = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow                         = user32.NewProc("GetDpiForWindow")
	procGetSystemMetrics                        = user32.NewProc("GetSystemMetrics")
	procMonitorFromPoint                        = user32.NewProc("MonitorFromPoint")
	procMonitorFromWindow                       = user32.NewProc("MonitorFromWindow")
	procMonitorFromRect                         = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW                         = user32.NewProc("GetMonitorInfoW")
	procGetWindowRect                           = user32.NewProc("GetWindowRect")
	procGetWindowPlacement                      = user32.NewProc("GetWindowPlacement")
	procIsZoomed                                = user32.NewProc("IsZoomed")
	procFindWindowW                             = user32.NewProc("FindWindowW")
	procEnumWindows                             = user32.NewProc("EnumWindows")
	procGetWindowTextW                          = user32.NewProc("GetWindowTextW")
	procGetWindowThreadProcessId                = user32.NewProc("GetWindowThreadProcessId")
	procAllowSetForegroundWindow                = user32.NewProc("AllowSetForegroundWindow")
	procBringWindowToTop                        = user32.NewProc("BringWindowToTop")
	procShowWindowAsync                         = user32.NewProc("ShowWindowAsync")
	procIsIconic                                = user32.NewProc("IsIconic")
	procGetForegroundWindow                     = user32.NewProc("GetForegroundWindow")
	procSendMessageW                            = user32.NewProc("SendMessageW")
	procEnumFontFamiliesExW                     = gdi32.NewProc("EnumFontFamiliesExW")
	procRtlMoveMemory                           = kernel32.NewProc("RtlMoveMemory")
	procSetProcessDpiAwareness                  = shcore.NewProc("SetProcessDpiAwareness")
	procGetDpiForMonitor                        = shcore.NewProc("GetDpiForMonitor")
	procSetCurrentProcessExplicitAppUserModelID = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procSHBrowseForFolderW                      = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW                    = shell32.NewProc("SHGetPathFromIDListW")
	procCoInitializeEx                          = ole32.NewProc("CoInitializeEx")
	procCoUninitialize                          = ole32.NewProc("CoUninitialize")
	procCoTaskMemFree                           = ole32.NewProc("CoTaskMemFree")
)

const (
	smCxScreen              = 0
	smCyScreen              = 1
	monitorDefaultToNearest = 2
)

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

func EnableDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	if procSetProcessDpiAwarenessContext.Find() == nil {
		r, _, _ := procSetProcessDpiAwarenessContext.Call(^uintptr(3))
		if r != 0 {
			return
		}
	}
	if procSetProcessDpiAwareness.Find() == nil {
		// PROCESS_PER_MONITOR_DPI_AWARE = 2
		if r, _, _ := procSetProcessDpiAwareness.Call(2); r == 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

func SystemDPI() float32 {
	if procGetDpiForSystem.Find() == nil {
		dpi, _, _ := procGetDpiForSystem.Call()
		if dpi >= 96 {
			return float32(dpi) / 96.0
		}
	}
	return 1.0
}

func WindowDPI(hwnd uintptr) float32 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		dpi, _, _ := procGetDpiForWindow.Call(hwnd)
		if dpi >= 96 {
			return float32(dpi) / 96.0
		}
	}
	return SystemDPI()
}

func ScreenSize() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(smCxScreen)
	h, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if w == 0 {
		w = 1920
	}
	if h == 0 {
		h = 1080
	}
	return int(w), int(h)
}

func MonitorRectAtPoint(px, py int32) (left, top, right, bottom int) {
	if procMonitorFromPoint.Find() == nil && procGetMonitorInfoW.Find() == nil {
		// On 64-bit Windows, POINT (8 bytes) fits in a single uintptr register.
		packedPt := uintptr(uint64(uint32(px)) | (uint64(uint32(py)) << 32))
		hMon, _, _ := procMonitorFromPoint.Call(packedPt, monitorDefaultToNearest)
		if hMon != 0 {
			var mi monitorInfo
			mi.Size = uint32(unsafe.Sizeof(mi))
			r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
			if r != 0 {
				return int(mi.Monitor.Left), int(mi.Monitor.Top), int(mi.Monitor.Right), int(mi.Monitor.Bottom)
			}
		}
	}
	scrW, scrH := ScreenSize()
	return 0, 0, scrW, scrH
}

func MonitorRectForWindow(hwnd uintptr) (left, top, right, bottom int) {
	if hwnd != 0 && procMonitorFromWindow.Find() == nil && procGetMonitorInfoW.Find() == nil {
		hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
		if hMon != 0 {
			var mi monitorInfo
			mi.Size = uint32(unsafe.Sizeof(mi))
			r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
			if r != 0 {
				return int(mi.Monitor.Left), int(mi.Monitor.Top), int(mi.Monitor.Right), int(mi.Monitor.Bottom)
			}
		}
	}
	scrW, scrH := ScreenSize()
	return 0, 0, scrW, scrH
}

// WindowPlacementInfo describes a Win32 top-level window's normal rect and display state.
type WindowPlacementInfo struct {
	NormalX    int
	NormalY    int
	NormalW    int
	NormalH    int
	Maximized  bool
	Minimized  bool
	Fullscreen bool
}

type windowPlacement struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    point
	PtMaxPosition    point
	RcNormalPosition rect
}

func monitorInfoFromRect(rc rect, flags uintptr) (hMon uintptr, mi monitorInfo, ok bool) {
	if procMonitorFromRect.Find() != nil || procGetMonitorInfoW.Find() != nil {
		return 0, mi, false
	}
	hMon, _, _ = procMonitorFromRect.Call(uintptr(unsafe.Pointer(&rc)), flags)
	if hMon == 0 {
		return 0, mi, false
	}
	mi.Size = uint32(unsafe.Sizeof(mi))
	r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	return hMon, mi, r != 0
}

// QueryWindowPlacement reads hwnd's normal outer screen rect and minimized/maximized/fullscreen flags.
func QueryWindowPlacement(hwnd uintptr) (WindowPlacementInfo, bool) {
	if hwnd == 0 || procGetWindowPlacement.Find() != nil {
		return WindowPlacementInfo{}, false
	}
	const (
		wsOverlappedWindow    = 0x00CF0000
		wpfRestoreToMaximized = 0x0002
		monitorDefaultPrimary = 1
	)
	var fullscreen bool
	if procGetWindowLongPtrW.Find() == nil {
		style, _, _ := procGetWindowLongPtrW.Call(hwnd, ^uintptr(15)) // GWL_STYLE = -16
		fullscreen = (style & wsOverlappedWindow) == 0
	}
	minimized := false
	if procIsIconic.Find() == nil {
		if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
			minimized = true
		}
	}
	zoomed := false
	if procIsZoomed.Find() == nil {
		if r, _, _ := procIsZoomed.Call(hwnd); r != 0 {
			zoomed = true
		}
	}
	var wp windowPlacement
	wp.Length = uint32(unsafe.Sizeof(wp))
	if r, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); r == 0 {
		return WindowPlacementInfo{}, false
	}
	maximized := zoomed || (minimized && (wp.Flags&wpfRestoreToMaximized) != 0)

	var nx, ny, nw, nh int
	if !minimized && !maximized && !fullscreen && procGetWindowRect.Find() == nil {
		var wr rect
		if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); r != 0 {
			nx = int(wr.Left)
			ny = int(wr.Top)
			nw = int(wr.Right - wr.Left)
			nh = int(wr.Bottom - wr.Top)
		}
	}
	if nw <= 0 || nh <= 0 {
		norm := wp.RcNormalPosition
		if _, mi, ok := monitorInfoFromRect(norm, monitorDefaultPrimary); ok {
			dx := int(mi.Work.Left - mi.Monitor.Left)
			dy := int(mi.Work.Top - mi.Monitor.Top)
			nx = int(norm.Left) + dx
			ny = int(norm.Top) + dy
			nw = int(norm.Right - norm.Left)
			nh = int(norm.Bottom - norm.Top)
		} else {
			nx = int(norm.Left)
			ny = int(norm.Top)
			nw = int(norm.Right - norm.Left)
			nh = int(norm.Bottom - norm.Top)
		}
	}
	return WindowPlacementInfo{
		NormalX:    nx,
		NormalY:    ny,
		NormalW:    nw,
		NormalH:    nh,
		Maximized:  maximized,
		Minimized:  minimized,
		Fullscreen: fullscreen,
	}, nw > 0 && nh > 0
}

// DPIAtRect returns the effective DPI scale factor for the monitor nearest to the given screen rect.
func DPIAtRect(x, y, w, h int) float32 {
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	rc := rect{Left: int32(x), Top: int32(y), Right: int32(x + w), Bottom: int32(y + h)}
	if procMonitorFromRect.Find() == nil && procGetDpiForMonitor.Find() == nil {
		hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&rc)), monitorDefaultToNearest)
		if hMon != 0 {
			var dpiX, dpiY uintptr
			r, _, _ := procGetDpiForMonitor.Call(hMon, 0, uintptr(unsafe.Pointer(&dpiX)), uintptr(unsafe.Pointer(&dpiY)))
			if r == 0 && dpiX >= 96 {
				return float32(dpiX) / 96.0
			}
		}
	}
	return SystemDPI()
}

// ClampWindowRectToMonitors keeps saved window coordinates reachable on active monitors.
func ClampWindowRectToMonitors(x, y, w, h, minW, minH int) (int, int, int, int) {
	if w < minW {
		w = minW
	}
	if h < minH {
		h = minH
	}
	rc := rect{Left: int32(x), Top: int32(y), Right: int32(x + w), Bottom: int32(y + h)}
	var offMonitor bool
	if procMonitorFromRect.Find() == nil {
		hExact, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&rc)), 0) // MONITOR_DEFAULTTONULL = 0
		offMonitor = hExact == 0
	}
	var workL, workT, workR, workB int
	if _, mi, ok := monitorInfoFromRect(rc, monitorDefaultToNearest); ok {
		workL, workT, workR, workB = int(mi.Work.Left), int(mi.Work.Top), int(mi.Work.Right), int(mi.Work.Bottom)
	} else {
		scrW, scrH := ScreenSize()
		workL, workT, workR, workB = 0, 0, scrW, scrH
	}
	return clampRectToWorkArea(x, y, w, h, minW, minH, workL, workT, workR, workB, offMonitor)
}

func clampRectToWorkArea(x, y, w, h, minW, minH, workLeft, workTop, workRight, workBottom int, offMonitor bool) (int, int, int, int) {
	cw, ch := w, h
	if cw < minW {
		cw = minW
	}
	if ch < minH {
		ch = minH
	}
	workW := workRight - workLeft
	workH := workBottom - workTop
	if workW > 0 && cw > workW {
		cw = workW
	}
	if workH > 0 && ch > workH {
		ch = workH
	}
	cx, cy := x, y
	if offMonitor {
		if cx+cw > workRight {
			cx = workRight - cw
		}
		if cx < workLeft {
			cx = workLeft
		}
		if cy+ch > workBottom {
			cy = workBottom - ch
		}
		if cy < workTop {
			cy = workTop
		}
		return cx, cy, cw, ch
	}
	if workH > 0 {
		if cy < workTop {
			cy = workTop
		}
		if cy > workBottom-48 {
			cy = workBottom - 48
			if cy < workTop {
				cy = workTop
			}
		}
	}
	if workW > 0 {
		if cx+cw < workLeft+120 {
			cx = workLeft + 120 - cw
		}
		if cx > workRight-120 {
			cx = workRight - 120
		}
	}
	return cx, cy, cw, ch
}

func WaitPIDExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	ms := uint32(timeout.Milliseconds())
	_, _ = windows.WaitForSingleObject(h, ms)
}

func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func buildElevatedRelaunchArgs(pid int, dataDir string, reopenUI bool) string {
	args := []string{
		"--elevated-relaunch",
		fmt.Sprintf("--wait-pid=%d", pid),
	}
	if trimmed := strings.TrimSpace(dataDir); trimmed != "" {
		args = append(args, "--data-dir="+trimmed)
	}
	if reopenUI {
		args = append(args, "--reopen-ui")
	}
	escaped := make([]string, len(args))
	for i, a := range args {
		escaped[i] = syscall.EscapeArg(a)
	}
	return strings.Join(escaped, " ")
}

func RestartAsAdmin() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	dataDir, _ := config.DataDir()
	argStr := buildElevatedRelaunchArgs(os.Getpid(), dataDir, HasMusicFoxUIWindow("MusicFox"))

	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	argPtr, err := windows.UTF16PtrFromString(argStr)
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verbPtr, filePtr, argPtr, dirPtr, windows.SW_SHOWNORMAL)
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func unusedPtrGuard() {
	_ = unsafe.Sizeof(0)
}

func StartDetached(exePath string, args ...string) (*os.Process, error) {
	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

// StartGUIProcess launches a GUI child process without HideWindow or DETACHED_PROCESS
// so its initial ShowWindow(SW_SHOWNORMAL) renders visibly.
func StartGUIProcess(exePath string, args ...string) (*os.Process, error) {
	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

// EnsureWindowVisibleAndForeground asynchronously restores or shows hwnd and brings it to the foreground.
func EnsureWindowVisibleAndForeground(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindowAsync.Call(hwnd, 9) // SW_RESTORE
	} else {
		_, _, _ = procShowWindowAsync.Call(hwnd, 5) // SW_SHOW
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

// AllowForeground grants child processes permission to activate foreground windows.
func AllowForeground() {
	if procAllowSetForegroundWindow.Find() == nil {
		_, _, _ = procAllowSetForegroundWindow.Call(^uintptr(0)) // ASFW_ANY
	}
}

type enumWindowSearch struct {
	title     string
	foundHWND uintptr
	foundPID  uint32
}

var (
	enumWindowMu    sync.Mutex
	enumWindowState *enumWindowSearch
	enumWindowCB    = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		st := enumWindowState
		if st == nil || hwnd == 0 {
			return 1
		}
		var pid uint32
		_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == 0 || pid == uint32(os.Getpid()) {
			return 1
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			return 1
		}
		var exeBuf [1024]uint16
		sz := uint32(len(exeBuf))
		qErr := windows.QueryFullProcessImageName(h, 0, &exeBuf[0], &sz)
		_ = windows.CloseHandle(h)
		if qErr != nil || sz == 0 {
			return 1
		}
		exeName := filepath.Base(windows.UTF16ToString(exeBuf[:sz]))
		if !strings.EqualFold(exeName, "musicfox-ui.exe") {
			return 1
		}
		var buf [256]uint16
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 || windows.UTF16ToString(buf[:n]) != st.title {
			return 1
		}
		st.foundHWND = hwnd
		st.foundPID = pid
		return 0
	})
)

func findMusicFoxUIWindow(title string) (uintptr, uint32) {
	if title == "" || procEnumWindows.Find() != nil {
		return 0, 0
	}
	enumWindowMu.Lock()
	defer enumWindowMu.Unlock()
	st := &enumWindowSearch{title: title}
	enumWindowState = st
	_, _, _ = procEnumWindows.Call(enumWindowCB, 0)
	enumWindowState = nil
	return st.foundHWND, st.foundPID
}

// HasMusicFoxUIWindow reports whether a musicfox-ui.exe top-level window with title exists.
func HasMusicFoxUIWindow(title string) bool {
	hwnd, _ := findMusicFoxUIWindow(title)
	return hwnd != 0
}

func FocusWindowByTitle(title string) bool {
	hwnd, pid := findMusicFoxUIWindow(title)
	if hwnd == 0 {
		return false
	}
	if pid != 0 && procAllowSetForegroundWindow.Find() == nil {
		_, _, _ = procAllowSetForegroundWindow.Call(uintptr(pid))
	}
	EnsureWindowVisibleAndForeground(hwnd)
	return true
}

func SetAppUserModelID(appID string) {
	if appID == "" || procSetCurrentProcessExplicitAppUserModelID.Find() != nil {
		return
	}
	p := utf16Ptr(appID)
	_, _, _ = procSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}

func CloseWindowByTitle(title string) bool {
	if title == "" {
		return false
	}
	hwnd, _ := findMusicFoxUIWindow(title)
	if hwnd == 0 {
		return false
	}
	r, _, _ := procPostMessageW.Call(hwnd, wmClose, 0, 0)
	return r != 0
}

func KillPID(pid int) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)

	var exeBuf [1024]uint16
	sz := uint32(len(exeBuf))
	if err := windows.QueryFullProcessImageName(h, 0, &exeBuf[0], &sz); err != nil || sz == 0 {
		return
	}
	exeName := filepath.Base(windows.UTF16ToString(exeBuf[:sz]))
	if !strings.EqualFold(exeName, "musicfox-ui.exe") {
		return
	}
	_ = windows.TerminateProcess(h, 0)
}

type logFontW struct {
	Height         int32
	Width          int32
	Escapement     int32
	Orientation    int32
	Weight         int32
	Italic         byte
	Underline      byte
	StrikeOut      byte
	CharSet        byte
	OutPrecision   byte
	ClipPrecision  byte
	Quality        byte
	PitchAndFamily byte
	FaceName       [32]uint16
}

var (
	fontEnumMu     sync.Mutex
	fontEnumTarget map[string]struct{}
	fontEnumCB     = syscall.NewCallback(func(lpelfe, lpntme, fontType, lParam uintptr) uintptr {
		if lpelfe == 0 || fontEnumTarget == nil {
			return 1
		}
		var lf logFontW
		_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&lf)), lpelfe, unsafe.Sizeof(lf))
		name := syscall.UTF16ToString(lf.FaceName[:])
		if name != "" && !strings.HasPrefix(name, "@") {
			fontEnumTarget[name] = struct{}{}
		}
		return 1
	})
)

func ListSystemFonts() []string {
	fontEnumMu.Lock()
	defer fontEnumMu.Unlock()

	fontEnumTarget = make(map[string]struct{})
	defer func() { fontEnumTarget = nil }()

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC != 0 {
		var lf logFontW
		lf.CharSet = 1 // DEFAULT_CHARSET
		_, _, _ = procEnumFontFamiliesExW.Call(screenDC, uintptr(unsafe.Pointer(&lf)), fontEnumCB, 0, 0)
		_, _, _ = procReleaseDC.Call(0, screenDC)
	}

	preferredOrder := []string{
		"Microsoft YaHei UI",
		"Microsoft YaHei",
		"Microsoft YaHei Light",
		"DengXian",
		"SimHei",
		"KaiTi",
		"FangSong",
		"SimSun",
		"NSimSun",
		"YouYuan",
		"STXihei",
		"STKaiti",
		"STSong",
		"STFangsong",
		"LXGW WenKai",
		"PingFang SC",
		"Noto Sans SC",
		"Source Han Sans SC",
		"Segoe UI",
		"Arial",
	}

	var out []string
	used := make(map[string]bool)
	for _, name := range preferredOrder {
		if _, ok := fontEnumTarget[name]; ok && !used[name] {
			out = append(out, name)
			used[name] = true
		}
	}

	var rest []string
	for name := range fontEnumTarget {
		if !used[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	out = append(out, rest...)
	if len(out) == 0 {
		out = append(out, "Microsoft YaHei UI", "Microsoft YaHei", "SimHei", "KaiTi", "SimSun")
	}
	return out
}

// OpenURL opens an http:// or https:// URL in the default browser.
func OpenURL(rawURL string) error {
	u := strings.TrimSpace(rawURL)
	lower := strings.ToLower(u)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return os.ErrInvalid
	}
	openPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	urlPtr, err := windows.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, openPtr, urlPtr, nil, nil, windows.SW_SHOWNORMAL)
}

// ReadSystemProxy reads the Windows Internet Settings user proxy when ProxyEnable == 1.
func ReadSystemProxy() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()

	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled != 1 {
		return ""
	}
	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil {
		return ""
	}
	return ParseWindowsProxyServer(server)
}

func hasProxyScheme(s string) bool {
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "socks5://") ||
		strings.HasPrefix(lower, "socks4://")
}

// ParseWindowsProxyServer normalizes Windows ProxyServer registry values into a proxy URL.
func ParseWindowsProxyServer(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "=") && !strings.Contains(s, ";") {
		if hasProxyScheme(s) {
			return s
		}
		return "http://" + s
	}

	byProto := make(map[string]string)
	for _, entry := range strings.Split(s, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			if hasProxyScheme(entry) {
				return entry
			}
			return "http://" + entry
		}
		proto := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if val != "" {
			byProto[proto] = val
		}
	}

	for _, key := range []string{"https", "http", "socks", "socks5", "socks4"} {
		v := byProto[key]
		if v == "" {
			continue
		}
		if hasProxyScheme(v) {
			return v
		}
		switch key {
		case "socks", "socks5":
			return "socks5://" + v
		case "socks4":
			return "socks4://" + v
		default:
			return "http://" + v
		}
	}
	return ""
}

// OpenFolder ensures dir exists and opens it in Windows Explorer.
func OpenFolder(dir string) error {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(clean, 0o755); err != nil {
		return err
	}
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(clean)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verbPtr, dirPtr, nil, dirPtr, windows.SW_SHOWNORMAL)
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

// BrowseFolder displays a native Windows folder selection dialog.
func BrowseFolder(title, initialDir string) (string, bool) {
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
	titlePtr := utf16Ptr(title)
	var initPtr *uint16
	if clean := filepath.Clean(strings.TrimSpace(initialDir)); clean != "" && clean != "." {
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			initPtr = utf16Ptr(clean)
		}
	}
	owner, _, _ := procGetForegroundWindow.Call()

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
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	runtime.KeepAlive(initPtr)
	runtime.KeepAlive(titlePtr)
	runtime.KeepAlive(&displayBuf)
	if pidl == 0 {
		return "", false
	}
	defer procCoTaskMemFree.Call(pidl)

	var pathBuf [windows.MAX_PATH]uint16
	r, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if r == 0 {
		return "", false
	}
	chosen := strings.TrimSpace(windows.UTF16ToString(pathBuf[:]))
	if chosen == "" {
		return "", false
	}
	return filepath.Clean(chosen), true
}

// IsSystemDarkMode reports whether Windows app theme preference is set to dark mode.
func IsSystemDarkMode() bool {
	subkey, err := windows.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`)
	if err != nil {
		return false
	}
	var key windows.Handle
	if err := windows.RegOpenKeyEx(windows.HKEY_CURRENT_USER, subkey, 0, windows.KEY_READ, &key); err != nil {
		return false
	}
	defer windows.RegCloseKey(key)

	valName, err := windows.UTF16PtrFromString("AppsUseLightTheme")
	if err != nil {
		return false
	}
	var typ uint32
	var val uint32
	size := uint32(unsafe.Sizeof(val))
	if err := windows.RegQueryValueEx(key, valName, nil, &typ, (*byte)(unsafe.Pointer(&val)), &size); err != nil {
		return false
	}
	return typ == windows.REG_DWORD && size == 4 && val == 0
}

// SystemAccentColor reads the user's Windows DWM accent color (R, G, B).
func SystemAccentColor() (r, g, b uint8, ok bool) {
	subkey, err := windows.UTF16PtrFromString(`Software\Microsoft\Windows\DWM`)
	if err != nil {
		return 0, 0, 0, false
	}
	var key windows.Handle
	if err := windows.RegOpenKeyEx(windows.HKEY_CURRENT_USER, subkey, 0, windows.KEY_READ, &key); err != nil {
		return 0, 0, 0, false
	}
	defer windows.RegCloseKey(key)

	queryDWORD := func(name string) (uint32, bool) {
		valName, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return 0, false
		}
		var typ, val uint32
		sz := uint32(unsafe.Sizeof(val))
		if err := windows.RegQueryValueEx(key, valName, nil, &typ, (*byte)(unsafe.Pointer(&val)), &sz); err != nil {
			return 0, false
		}
		if typ != windows.REG_DWORD || sz != 4 {
			return 0, false
		}
		return val, true
	}

	// DWM\AccentColor is stored as ABGR (0xAABBGGRR).
	if v, ok := queryDWORD("AccentColor"); ok && (v&0x00FFFFFF) != 0 {
		return uint8(v & 0xFF), uint8((v >> 8) & 0xFF), uint8((v >> 16) & 0xFF), true
	}
	// Fallback: DWM\ColorizationColor is stored as ARGB (0xAARRGGBB).
	if v, ok := queryDWORD("ColorizationColor"); ok && (v&0x00FFFFFF) != 0 {
		return uint8((v >> 16) & 0xFF), uint8((v >> 8) & 0xFF), uint8(v & 0xFF), true
	}
	return 0, 0, 0, false
}
