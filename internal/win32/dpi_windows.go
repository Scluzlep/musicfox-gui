//go:build windows

package win32

import (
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
	procGetMonitorInfoW                         = user32.NewProc("GetMonitorInfoW")
	procFindWindowW                             = user32.NewProc("FindWindowW")
	procIsIconic                                = user32.NewProc("IsIconic")
	procGetForegroundWindow                     = user32.NewProc("GetForegroundWindow")
	procSendMessageW                            = user32.NewProc("SendMessageW")
	procEnumFontFamiliesExW                     = gdi32.NewProc("EnumFontFamiliesExW")
	procRtlMoveMemory                           = kernel32.NewProc("RtlMoveMemory")
	procSetProcessDpiAwareness                  = shcore.NewProc("SetProcessDpiAwareness")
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

func RestartAsAdmin() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	verbPtr, _ := windows.UTF16PtrFromString("runas")
	filePtr, _ := windows.UTF16PtrFromString(exe)
	argPtr, _ := windows.UTF16PtrFromString("--elevated-relaunch")
	dirPtr, _ := windows.UTF16PtrFromString(filepath.Dir(exe))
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

func FocusWindowByTitle(title string) bool {
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(utf16Ptr(title))))
	if hwnd == 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, 9) // SW_RESTORE
	} else {
		_, _, _ = procShowWindow.Call(hwnd, 5) // SW_SHOW
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	return true
}

func SetAppUserModelID(appID string) {
	if appID == "" || procSetCurrentProcessExplicitAppUserModelID.Find() != nil {
		return
	}
	_, _, _ = procSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(utf16Ptr(appID))))
}

func CloseWindowByTitle(title string) bool {
	if title == "" {
		return false
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(utf16Ptr(title))))
	if hwnd == 0 {
		return false
	}
	r, _, _ := procPostMessageW.Call(hwnd, wmClose, 0, 0)
	return r != 0
}

func KillPID(pid int) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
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

	const coinitApartmentThreaded = 0x2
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
	bi := browseInfoW{
		hwndOwner:      owner,
		pszDisplayName: &displayBuf[0],
		lpszTitle:      titlePtr,
		ulFlags:        bifReturnOnlyFSDirs | bifEditBox | bifNewDialogStyle,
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
