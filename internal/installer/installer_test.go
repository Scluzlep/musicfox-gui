//go:build windows

package installer

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func buildTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		if strings.HasSuffix(name, "/") {
			if _, err := zw.Create(name); err != nil {
				t.Fatalf("create dir entry %s: %v", name, err)
			}
			continue
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func buildRawZipEntry(t *testing.T, name, content string, mode os.FileMode) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{
		Name:   name,
		Method: zip.Deflate,
	}
	hdr.SetMode(mode)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatalf("create header %s: %v", name, err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatalf("write entry %s: %v", name, err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func readShortcutTargetAndAUMID(t *testing.T, lnkPath string) (targetPath string, aumid string) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const coinitApartmentThreaded = 0x2
	hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hrInit == 0 || hrInit == 1 {
		defer procCoUninitialize.Call()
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
		t.Fatal(err)
	}
	defer syscall.SyscallN(psl.vtbl.Release, uintptr(unsafe.Pointer(psl)))

	var ppf *iPersistFile
	hr, _, _ = syscall.SyscallN(
		psl.vtbl.QueryInterface,
		uintptr(unsafe.Pointer(psl)),
		uintptr(unsafe.Pointer(&iidIPersistFile)),
		uintptr(unsafe.Pointer(&ppf)),
	)
	if err := checkHR("QueryInterface(IPersistFile)", hr); err != nil {
		t.Fatal(err)
	}
	defer syscall.SyscallN(ppf.vtbl.Release, uintptr(unsafe.Pointer(ppf)))

	lnkPtr, err := windows.UTF16PtrFromString(lnkPath)
	if err != nil {
		t.Fatal(err)
	}
	hr, _, _ = syscall.SyscallN(ppf.vtbl.Load, uintptr(unsafe.Pointer(ppf)), uintptr(unsafe.Pointer(lnkPtr)), 0)
	runtime.KeepAlive(lnkPtr)
	if err := checkHR("IPersistFile::Load", hr); err != nil {
		t.Fatal(err)
	}

	var pathBuf [windows.MAX_PATH]uint16
	hr, _, _ = syscall.SyscallN(
		psl.vtbl.GetPath,
		uintptr(unsafe.Pointer(psl)),
		uintptr(unsafe.Pointer(&pathBuf[0])),
		uintptr(len(pathBuf)),
		0,
		0,
	)
	runtime.KeepAlive(&pathBuf)
	if err := checkHR("IShellLinkW::GetPath", hr); err != nil {
		t.Fatal(err)
	}
	targetPath = windows.UTF16ToString(pathBuf[:])

	var pps *iPropertyStore
	hr, _, _ = syscall.SyscallN(
		psl.vtbl.QueryInterface,
		uintptr(unsafe.Pointer(psl)),
		uintptr(unsafe.Pointer(&iidIPropertyStore)),
		uintptr(unsafe.Pointer(&pps)),
	)
	if err := checkHR("QueryInterface(IPropertyStore)", hr); err != nil {
		t.Fatal(err)
	}
	defer syscall.SyscallN(pps.vtbl.Release, uintptr(unsafe.Pointer(pps)))

	var pv propVariant
	pkey := pkeyAppUserModelID
	hr, _, _ = syscall.SyscallN(
		pps.vtbl.GetValue,
		uintptr(unsafe.Pointer(pps)),
		uintptr(unsafe.Pointer(&pkey)),
		uintptr(unsafe.Pointer(&pv)),
	)
	runtime.KeepAlive(&pkey)
	if err := checkHR("IPropertyStore::GetValue", hr); err != nil {
		t.Fatal(err)
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))

	const vtLPWSTR = 31
	if pv.vt != vtLPWSTR || pv.val == 0 {
		t.Fatalf("unexpected AUMID PROPVARIANT vt=%d val=%#x", pv.vt, pv.val)
	}
	aumid = readUTF16FromAddr(pv.val)
	return targetPath, aumid
}

var (
	modKernel32    = windows.NewLazySystemDLL("kernel32.dll")
	procLstrlenW   = modKernel32.NewProc("lstrlenW")
	procRtlMoveMem = modKernel32.NewProc("RtlMoveMemory")
)

func readUTF16FromAddr(addr uintptr) string {
	if addr == 0 {
		return ""
	}
	n, _, _ := procLstrlenW.Call(addr)
	if n == 0 || n > 4096 {
		return ""
	}
	buf := make([]uint16, n)
	_, _, _ = procRtlMoveMem.Call(uintptr(unsafe.Pointer(&buf[0])), addr, n*2)
	runtime.KeepAlive(&buf)
	return windows.UTF16ToString(buf)
}

func TestDefaultInstallDir(t *testing.T) {
	got := DefaultInstallDir()
	if got == "" {
		t.Fatal("DefaultInstallDir returned empty string")
	}
	if !strings.HasSuffix(got, filepath.Join("Programs", AppDisplayName)) {
		t.Fatalf("unexpected DefaultInstallDir: %q", got)
	}
}

func TestInstallExtractsZipCreatesCacheRemovesPortableAndCreatesShortcuts(t *testing.T) {
	tmp := t.TempDir()
	installDir := filepath.Join(tmp, "AppDir")
	startMenuDir := filepath.Join(tmp, "StartMenu")
	desktopDir := filepath.Join(tmp, "Desktop")

	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate pre-existing portable.mode that must be removed on install.
	if err := os.WriteFile(filepath.Join(installDir, "portable.mode"), []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}

	fakeSetupExe := filepath.Join(tmp, "MusicFox-Setup.exe")
	if err := os.WriteFile(fakeSetupExe, []byte("MZ-setup-stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	payload := buildTestZip(t, map[string]string{
		"MusicFox.exe":      "MZ-main",
		"musicfox-core.exe": "MZ-core",
		"musicfox-ui.exe":   "MZ-ui",
		"musicfox-ctl.exe":  "MZ-ctl",
		"README.md":         "# MusicFox",
		"sub/":              "",
		"sub/extra.txt":     "ok",
	})

	var progressCalls int
	err := Install(InstallOptions{
		InstallDir:      installDir,
		SetupExePath:    fakeSetupExe,
		StartMenuDir:    startMenuDir,
		DesktopDir:      desktopDir,
		PayloadZip:      payload,
		CreateStartMenu: true,
		CreateDesktop:   true,
		RegisterWindows: false,
		SkipStopDaemon:  true,
		OnProgress: func(pct int, msg string) {
			progressCalls++
		},
	})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if progressCalls == 0 {
		t.Fatal("expected progress callbacks during install")
	}

	if _, err := os.Stat(filepath.Join(installDir, "portable.mode")); !os.IsNotExist(err) {
		t.Fatalf("portable.mode should be removed, stat err=%v", err)
	}
	cacheInfo, err := os.Stat(filepath.Join(installDir, "cache"))
	if err != nil || !cacheInfo.IsDir() {
		t.Fatalf("expected cache directory to be created, err=%v", err)
	}
	uninstData, err := os.ReadFile(filepath.Join(installDir, "Uninstall.exe"))
	if err != nil || string(uninstData) != "MZ-setup-stub" {
		t.Fatalf("Uninstall.exe mismatch: err=%v data=%q", err, string(uninstData))
	}
	extraData, err := os.ReadFile(filepath.Join(installDir, "sub", "extra.txt"))
	if err != nil || string(extraData) != "ok" {
		t.Fatalf("nested extracted file mismatch: err=%v data=%q", err, string(extraData))
	}

	expectedTarget := filepath.Join(installDir, "MusicFox.exe")
	for _, lnk := range []string{
		filepath.Join(startMenuDir, shortcutFileName),
		filepath.Join(desktopDir, shortcutFileName),
	} {
		if _, err := os.Stat(lnk); err != nil {
			t.Fatalf("shortcut missing at %s: %v", lnk, err)
		}
		gotTarget, gotAUMID := readShortcutTargetAndAUMID(t, lnk)
		gotInfo, gotErr := os.Stat(gotTarget)
		wantInfo, wantErr := os.Stat(expectedTarget)
		if gotErr != nil || wantErr != nil || !os.SameFile(gotInfo, wantInfo) {
			t.Fatalf("shortcut %s target=%q (err=%v) want=%q (err=%v)", lnk, gotTarget, gotErr, expectedTarget, wantErr)
		}
		if gotAUMID != AppUserModelID {
			t.Fatalf("shortcut %s AUMID=%q want=%q", lnk, gotAUMID, AppUserModelID)
		}
	}

	// Verify Uninstall cleans up files, cache, Uninstall.exe, and shortcuts in temp dirs.
	if err := Uninstall(UninstallOptions{
		InstallDir:      installDir,
		StartMenuDir:    startMenuDir,
		DesktopDir:      desktopDir,
		RegisterWindows: false,
		SkipStopDaemon:  true,
		PurgeData:       false,
		SelfExePath:     fakeSetupExe,
	}); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}

	for _, removed := range []string{
		filepath.Join(installDir, "MusicFox.exe"),
		filepath.Join(installDir, "Uninstall.exe"),
		filepath.Join(installDir, "cache"),
		filepath.Join(startMenuDir, shortcutFileName),
		filepath.Join(desktopDir, shortcutFileName),
	} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed after Uninstall, err=%v", removed, err)
		}
	}
}

func TestInstallRejectsZipSlip(t *testing.T) {
	badEntries := []struct {
		name string
		zip  func(t *testing.T) []byte
	}{
		{
			name: "parent_traversal",
			zip: func(t *testing.T) []byte {
				return buildRawZipEntry(t, "../evil.txt", "pwn", 0o644)
			},
		},
		{
			name: "nested_parent_traversal",
			zip: func(t *testing.T) []byte {
				return buildRawZipEntry(t, "a/../../evil.txt", "pwn", 0o644)
			},
		},
		{
			name: "backslash_traversal",
			zip: func(t *testing.T) []byte {
				return buildRawZipEntry(t, `sub\..\..\evil.txt`, "pwn", 0o644)
			},
		},
		{
			name: "absolute_unix_path",
			zip: func(t *testing.T) []byte {
				return buildRawZipEntry(t, "/abs.txt", "pwn", 0o644)
			},
		},
		{
			name: "drive_letter_path",
			zip: func(t *testing.T) []byte {
				return buildRawZipEntry(t, `C:\evil.txt`, "pwn", 0o644)
			},
		},
		{
			name: "symlink_entry",
			zip: func(t *testing.T) []byte {
				return buildRawZipEntry(t, "sym", "target", os.ModeSymlink|0o777)
			},
		},
	}

	for _, tc := range badEntries {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			installDir := filepath.Join(tmp, "Install")
			err := Install(InstallOptions{
				InstallDir:      installDir,
				PayloadZip:      tc.zip(t),
				RegisterWindows: false,
				SkipStopDaemon:  true,
			})
			if err == nil {
				t.Fatalf("expected error for zip entry %s", tc.name)
			}
			if _, statErr := os.Stat(filepath.Join(tmp, "evil.txt")); !os.IsNotExist(statErr) {
				t.Fatalf("zip-slip wrote escaped file evil.txt")
			}
		})
	}
}

func TestInstallAcceptsMinimalEmptyZip(t *testing.T) {
	emptyZip := []byte{
		0x50, 0x4B, 0x05, 0x06,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00,
	}
	installDir := filepath.Join(t.TempDir(), "MusicFox")
	if err := Install(InstallOptions{
		InstallDir:      installDir,
		PayloadZip:      emptyZip,
		RegisterWindows: false,
		SkipStopDaemon:  true,
	}); err != nil {
		t.Fatalf("Install with minimal empty zip failed: %v", err)
	}
	if info, err := os.Stat(filepath.Join(installDir, "cache")); err != nil || !info.IsDir() {
		t.Fatalf("expected cache dir, err=%v", err)
	}
}

func TestDetectPreviousInstallDir(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "MusicFox-Custom")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	dirB := filepath.Join(t.TempDir(), "MusicFox-Icon")
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	dirC := filepath.Join(t.TempDir(), "MusicFox-Uninst")
	if err := os.MkdirAll(dirC, 0o755); err != nil {
		t.Fatal(err)
	}

	makeReader := func(m map[string]string) func(subKey, val string) string {
		return func(subKey, val string) string {
			return m[subKey+"|"+val]
		}
	}

	if got := detectPreviousInstallDir(makeReader(map[string]string{
		uninstallRegPath + "|InstallLocation": dirA,
	})); got != filepath.Clean(dirA) {
		t.Fatalf("InstallLocation got %q, want %q", got, dirA)
	}

	if got := detectPreviousInstallDir(makeReader(map[string]string{
		uninstallRegPath + "|InstallLocation": filepath.Join(t.TempDir(), "missing-dir"),
		uninstallRegPath + "|DisplayIcon":     filepath.Join(dirB, "MusicFox.exe") + ",0",
	})); got != filepath.Clean(dirB) {
		t.Fatalf("DisplayIcon got %q, want %q", got, dirB)
	}

	if got := detectPreviousInstallDir(makeReader(map[string]string{
		uninstallRegPath + "|UninstallString": `"` + filepath.Join(dirC, "Uninstall.exe") + `" --uninstall`,
	})); got != filepath.Clean(dirC) {
		t.Fatalf("UninstallString got %q, want %q", got, dirC)
	}

	dirDotExe := filepath.Join(t.TempDir(), "app.exe.dir")
	if err := os.MkdirAll(dirDotExe, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := extractExePathFromCommand(filepath.Join(dirDotExe, "MusicFox.exe")+" --minimized", "MusicFox.exe"); got != filepath.Clean(dirDotExe) {
		t.Fatalf("unquoted .exe dir boundary got %q, want %q", got, dirDotExe)
	}
}

func TestOpenFileForWriteWithRetryHandlesTransientSharingLock(t *testing.T) {
	target := filepath.Join(t.TempDir(), "musicfox-core.exe")
	targetPtr, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}

	// Hold an exclusive Windows handle (shareMode=0) so os.OpenFile fails with ERROR_SHARING_VIOLATION.
	h, err := windows.CreateFile(
		targetPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.CREATE_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile exclusive: %v", err)
	}
	var closed atomic.Bool
	defer func() {
		if closed.CompareAndSwap(false, true) {
			_ = windows.CloseHandle(h)
		}
	}()

	// With too few attempts while still locked, it must return the transient sharing error.
	if f, err := openFileForWriteWithRetry(target, 0o755, 2, 10*time.Millisecond); err == nil {
		_ = f.Close()
		t.Fatal("expected sharing violation while exclusive handle is held")
	} else if !isTransientWriteOpenError(err) {
		t.Fatalf("expected transient write open error, got %v", err)
	}

	// Release the exclusive handle asynchronously and verify bounded retry succeeds.
	doneRelease := make(chan struct{})
	go func() {
		defer close(doneRelease)
		time.Sleep(180 * time.Millisecond)
		if closed.CompareAndSwap(false, true) {
			_ = windows.CloseHandle(h)
		}
	}()

	f, err := openFileForWriteWithRetry(target, 0o755, 25, 30*time.Millisecond)
	<-doneRelease
	if err != nil {
		t.Fatalf("openFileForWriteWithRetry failed after lock release: %v", err)
	}
	if _, err := f.WriteString("updated-exe"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "updated-exe" {
		t.Fatalf("expected updated-exe, got %q (err=%v)", string(got), err)
	}
}

func TestRemoveFileWithRetryAndUninstallOrder(t *testing.T) {
	tmp := t.TempDir()
	installDir := filepath.Join(tmp, "AppDir")
	startMenuDir := filepath.Join(tmp, "StartMenu")
	desktopDir := filepath.Join(tmp, "Desktop")

	payload := buildTestZip(t, map[string]string{
		"MusicFox.exe":      "MZ-main",
		"musicfox-core.exe": "MZ-core",
	})
	if err := Install(InstallOptions{
		InstallDir:      installDir,
		StartMenuDir:    startMenuDir,
		DesktopDir:      desktopDir,
		PayloadZip:      payload,
		CreateStartMenu: true,
		CreateDesktop:   true,
		RegisterWindows: false,
		SkipStopDaemon:  true,
	}); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	// Hold an exclusive handle on MusicFox.exe so Uninstall fails to delete it;
	// shortcuts must remain untouched when app file deletion fails.
	lockedExe := filepath.Join(installDir, "MusicFox.exe")
	lockedPtr, err := windows.UTF16PtrFromString(lockedExe)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(
		lockedPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile exclusive: %v", err)
	}
	var closed atomic.Bool
	defer func() {
		if closed.CompareAndSwap(false, true) {
			_ = windows.CloseHandle(h)
		}
	}()

	err = Uninstall(UninstallOptions{
		InstallDir:      installDir,
		StartMenuDir:    startMenuDir,
		DesktopDir:      desktopDir,
		RegisterWindows: false,
		SkipStopDaemon:  true,
	})
	if err == nil {
		t.Fatal("expected Uninstall to fail while MusicFox.exe is exclusively locked")
	}
	for _, lnk := range []string{
		filepath.Join(startMenuDir, shortcutFileName),
		filepath.Join(desktopDir, shortcutFileName),
	} {
		if _, statErr := os.Stat(lnk); statErr != nil {
			t.Fatalf("shortcut %s should remain when Uninstall fails on locked app file: %v", lnk, statErr)
		}
	}

	// Verify removeFileWithRetry succeeds once the lock is released asynchronously.
	doneRelease := make(chan struct{})
	go func() {
		defer close(doneRelease)
		time.Sleep(150 * time.Millisecond)
		if closed.CompareAndSwap(false, true) {
			_ = windows.CloseHandle(h)
		}
	}()
	if err := removeFileWithRetry(lockedExe, 20, 30*time.Millisecond); err != nil {
		t.Fatalf("removeFileWithRetry failed after lock release: %v", err)
	}
	<-doneRelease
	if _, err := os.Stat(lockedExe); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be deleted, stat err=%v", lockedExe, err)
	}
}

func TestStopRunningDaemonChecksInstallDirDataAndWaitPIDExit(t *testing.T) {
	var gotToken string
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/control" && r.Method == http.MethodPost {
			gotToken = r.Header.Get(tokenHeader)
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	t.Setenv("APPDATA", filepath.Join(tmp, "EmptyAppData"))
	installDir := filepath.Join(tmp, "PortableInstall")
	dataDir := filepath.Join(installDir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(
		filepath.Join(dataDir, "daemon.json"),
		[]byte(`{"addr":"`+addr+`","token":"tok123","pid":0}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	// Non-loopback address in APPDATA daemon.json must never be contacted with token.
	fakeAppData := filepath.Join(tmp, "AppDataMusicFox", "musicfox-gui")
	if err := os.MkdirAll(fakeAppData, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPDATA", filepath.Join(tmp, "AppDataMusicFox"))
	if err := os.WriteFile(
		filepath.Join(fakeAppData, "daemon.json"),
		[]byte(`{"addr":"example.invalid:80","token":"secret-tok","pid":0}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	stopRunningDaemon(installDir)
	if gotToken != "tok123" || !strings.Contains(gotBody, `"quit"`) {
		t.Fatalf("expected quit control call to portable daemon, got token=%q body=%q", gotToken, gotBody)
	}

	// Verify waitPIDExit returns cleanly after a short child process exits.
	cmd := exec.Command("cmd.exe", "/D", "/C", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	waitPIDExit(pid, 2*time.Second)
}
