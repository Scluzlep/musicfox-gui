//go:build windows

package win32

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const AppUserModelID = "MusicFox"

var (
	clsidShellLink     = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW     = windows.GUID{Data1: 0x000214f9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPropertyStore  = windows.GUID{Data1: 0x886d8eeb, Data2: 0x8cf2, Data3: 0x4446, Data4: [8]byte{0x8d, 0x02, 0xcd, 0xba, 0x1d, 0xbd, 0xcf, 0x99}}
	iidIPersistFile    = windows.GUID{Data1: 0x0000010b, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	pkeyAppUserModelID = propertyKey{Fmtid: windows.GUID{Data1: 0x9f4c2855, Data2: 0x9f79, Data3: 0x4b39, Data4: [8]byte{0xa8, 0xd0, 0xe1, 0xd4, 0x2d, 0xe1, 0xd5, 0xf3}}, Pid: 5}
)

type iShellLinkW struct {
	vtbl *struct {
		comIUnknownVtbl
		GetPath             uintptr
		GetIDList           uintptr
		SetIDList           uintptr
		GetDescription      uintptr
		SetDescription      uintptr
		GetWorkingDirectory uintptr
		SetWorkingDirectory uintptr
		GetArguments        uintptr
		SetArguments        uintptr
		GetHotkey           uintptr
		SetHotkey           uintptr
		GetShowCmd          uintptr
		SetShowCmd          uintptr
		GetIconLocation     uintptr
		SetIconLocation     uintptr
		SetRelativePath     uintptr
		Resolve             uintptr
		SetPath             uintptr
	}
}

type iPersistFile struct {
	vtbl *struct {
		comIUnknownVtbl
		GetClassID    uintptr
		IsDirty       uintptr
		Load          uintptr
		Save          uintptr
		SaveCompleted uintptr
		GetCurFile    uintptr
	}
}

// CreateShortcutWithAUMID creates a Windows .lnk shortcut with PKEY_AppUserModel_ID stamped.
func CreateShortcutWithAUMID(shortcutPath, targetExe, args, workDir, desc, iconPath string, iconIdx int, aumid string) error {
	absLnk, err := filepath.Abs(strings.TrimSpace(shortcutPath))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absLnk), 0o755); err != nil {
		return err
	}

	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		const coinitApartmentThreaded = 0x2
		hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
		if hr == 0 || hr == 1 {
			defer procCoUninitialize.Call()
		}

		errCh <- createShortcutOnCOMThread(absLnk, targetExe, args, workDir, desc, iconPath, iconIdx, aumid)
	}()

	return <-errCh
}

func createShortcutOnCOMThread(absLnk, targetExe, args, workDir, desc, iconPath string, iconIdx int, aumid string) error {
	var linkPtr unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&linkPtr)),
	)
	if uint32(hr) != 0 || linkPtr == nil {
		return fmt.Errorf("CoCreateInstance(ShellLink) failed: 0x%x", uint32(hr))
	}
	link := (*iShellLinkW)(linkPtr)
	defer comRelease(link.vtbl.Release, unsafe.Pointer(link))

	targetPtr := utf16Ptr(targetExe)
	r, _, _ := syscall.SyscallN(link.vtbl.SetPath, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(targetPtr)))
	runtime.KeepAlive(targetPtr)
	if uint32(r) != 0 {
		return fmt.Errorf("IShellLinkW::SetPath failed: 0x%x", uint32(r))
	}

	if args != "" {
		argsPtr := utf16Ptr(args)
		_, _, _ = syscall.SyscallN(link.vtbl.SetArguments, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(argsPtr)))
		runtime.KeepAlive(argsPtr)
	}
	if workDir != "" {
		wdPtr := utf16Ptr(workDir)
		_, _, _ = syscall.SyscallN(link.vtbl.SetWorkingDirectory, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(wdPtr)))
		runtime.KeepAlive(wdPtr)
	}
	if desc != "" {
		descPtr := utf16Ptr(desc)
		_, _, _ = syscall.SyscallN(link.vtbl.SetDescription, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(descPtr)))
		runtime.KeepAlive(descPtr)
	}
	if iconPath == "" {
		iconPath = targetExe
	}
	if iconPath != "" {
		icoPtr := utf16Ptr(iconPath)
		_, _, _ = syscall.SyscallN(link.vtbl.SetIconLocation, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(icoPtr)), uintptr(int32(iconIdx)))
		runtime.KeepAlive(icoPtr)
	}

	if aumid != "" {
		var psPtr unsafe.Pointer
		rQI, _, _ := syscall.SyscallN(
			link.vtbl.QueryInterface,
			uintptr(unsafe.Pointer(link)),
			uintptr(unsafe.Pointer(&iidIPropertyStore)),
			uintptr(unsafe.Pointer(&psPtr)),
		)
		if uint32(rQI) != 0 || psPtr == nil {
			return fmt.Errorf("QueryInterface(IPropertyStore) failed: 0x%x", uint32(rQI))
		}
		ps := (*iPropertyStore)(psPtr)
		defer comRelease(ps.vtbl.Release, unsafe.Pointer(ps))

		aumidPtr := utf16Ptr(aumid)
		pv := propVariant{
			vt:  vtLPWSTR,
			val: aumidPtr,
		}
		rSet, _, _ := syscall.SyscallN(
			ps.vtbl.SetValue,
			uintptr(unsafe.Pointer(ps)),
			uintptr(unsafe.Pointer(&pkeyAppUserModelID)),
			uintptr(unsafe.Pointer(&pv)),
		)
		runtime.KeepAlive(aumidPtr)
		if uint32(rSet) != 0 {
			return fmt.Errorf("IPropertyStore::SetValue failed: 0x%x", uint32(rSet))
		}
		rCom, _, _ := syscall.SyscallN(ps.vtbl.Commit, uintptr(unsafe.Pointer(ps)))
		if uint32(rCom) != 0 {
			return fmt.Errorf("IPropertyStore::Commit failed: 0x%x", uint32(rCom))
		}
	}

	var pfPtr unsafe.Pointer
	rPF, _, _ := syscall.SyscallN(
		link.vtbl.QueryInterface,
		uintptr(unsafe.Pointer(link)),
		uintptr(unsafe.Pointer(&iidIPersistFile)),
		uintptr(unsafe.Pointer(&pfPtr)),
	)
	if uint32(rPF) != 0 || pfPtr == nil {
		return fmt.Errorf("QueryInterface(IPersistFile) failed: 0x%x", uint32(rPF))
	}
	pf := (*iPersistFile)(pfPtr)
	defer comRelease(pf.vtbl.Release, unsafe.Pointer(pf))

	lnkPtr := utf16Ptr(absLnk)
	rSave, _, _ := syscall.SyscallN(pf.vtbl.Save, uintptr(unsafe.Pointer(pf)), uintptr(unsafe.Pointer(lnkPtr)), 1)
	runtime.KeepAlive(lnkPtr)
	if uint32(rSave) != 0 {
		return fmt.Errorf("IPersistFile::Save failed: 0x%x", uint32(rSave))
	}
	return nil
}

// EnsureAppIdentity registers HKCU AppUserModelId metadata and ensures a Start Menu
// shortcut exists so Windows SMTC displays the application name and icon instead of "未知应用".
func EnsureAppIdentity(aumid, displayName, targetExe, iconPath string) {
	if os.Getenv("MUSICFOX_SKIP_SHELL_IDENTITY") == "1" || config.IsPortableMode() {
		return
	}
	if aumid == "" {
		aumid = AppUserModelID
	}
	if displayName == "" {
		displayName = "MusicFox"
	}
	if iconPath == "" {
		iconPath = targetExe
	}

	keyPath := `Software\Classes\AppUserModelId\` + aumid
	if k, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue("DisplayName", displayName)
		if iconPath != "" {
			_ = k.SetStringValue("IconUri", iconPath)
		}
		_ = k.Close()
	}

	appData := strings.TrimSpace(os.Getenv("APPDATA"))
	if appData == "" || targetExe == "" {
		return
	}
	lnkPath := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "MusicFox.lnk")
	if _, err := os.Stat(lnkPath); os.IsNotExist(err) {
		_ = CreateShortcutWithAUMID(lnkPath, targetExe, "", filepath.Dir(targetExe), displayName, iconPath, 0, aumid)
	}
}
