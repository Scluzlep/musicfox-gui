//go:build windows

package win32

import (
	"math"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type AudioDeviceInfo struct {
	ID        string
	Name      string
	IsDefault bool
}

var (
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procPropVariantClear = ole32.NewProc("PropVariantClear")

	clsidMMDeviceEnumerator = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidIMMDeviceEnumerator  = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidIAudioEndpointVolume = windows.GUID{Data1: 0x5cdf2c82, Data2: 0x841e, Data3: 0x4546, Data4: [8]byte{0x97, 0x22, 0x0c, 0xf7, 0x40, 0x78, 0x22, 0x9a}}
	iidISpatialAudioClient  = windows.GUID{Data1: 0xbbf8e066, Data2: 0xaaaa, Data3: 0x49be, Data4: [8]byte{0x9a, 0x4d, 0xfd, 0x2a, 0x85, 0x8e, 0xa2, 0x7f}}
	pkeyDeviceFriendlyName  = propertyKey{Fmtid: windows.GUID{Data1: 0xa45c254e, Data2: 0xdf1c, Data3: 0x4efd, Data4: [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}}, Pid: 14}
)

const (
	clsctxAll         = 0x17
	eRender           = 0
	eConsole          = 0
	deviceStateActive = 1
	stgmRead          = 0
	vtLPWSTR          = 31
)

type propertyKey struct {
	Fmtid windows.GUID
	Pid   uint32
}

type propVariant struct {
	vt         uint16
	wReserved1 uint16
	wReserved2 uint16
	wReserved3 uint16
	val        *uint16
	valHi      uintptr
}

type comIUnknownVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
}

type immDeviceEnumerator struct {
	vtbl *struct {
		comIUnknownVtbl
		EnumAudioEndpoints                     uintptr
		GetDefaultAudioEndpoint                uintptr
		GetDevice                              uintptr
		RegisterEndpointNotificationCallback   uintptr
		UnregisterEndpointNotificationCallback uintptr
	}
}

type immDeviceCollection struct {
	vtbl *struct {
		comIUnknownVtbl
		GetCount uintptr
		Item     uintptr
	}
}

type immDevice struct {
	vtbl *struct {
		comIUnknownVtbl
		Activate          uintptr
		OpenPropertyStore uintptr
		GetId             uintptr
		GetState          uintptr
	}
}

type iPropertyStore struct {
	vtbl *struct {
		comIUnknownVtbl
		GetCount uintptr
		GetAt    uintptr
		GetValue uintptr
		SetValue uintptr
		Commit   uintptr
	}
}

type iAudioEndpointVolume struct {
	vtbl *struct {
		comIUnknownVtbl
		RegisterControlChangeNotify   uintptr
		UnregisterControlChangeNotify uintptr
		GetChannelCount               uintptr
		SetMasterVolumeLevel          uintptr
		SetMasterVolumeLevelScalar    uintptr
		GetMasterVolumeLevel          uintptr
		GetMasterVolumeLevelScalar    uintptr
		SetChannelVolumeLevel         uintptr
		SetChannelVolumeLevelScalar   uintptr
		GetChannelVolumeLevel         uintptr
		GetChannelVolumeLevelScalar   uintptr
		SetMute                       uintptr
		GetMute                       uintptr
	}
}

type iSpatialAudioClient struct {
	vtbl *struct {
		comIUnknownVtbl
		GetStaticObjectPosition       uintptr
		GetNativeStaticObjectTypeMask uintptr
		GetMaxDynamicObjectCount      uintptr
	}
}

// QueryAudioEnv enumerates active WASAPI render endpoints and queries master volume, mute,
// and Windows Spatial Audio status for selectedDeviceID (or the default console endpoint).
func QueryAudioEnv(selectedDeviceID string) (devices []AudioDeviceInfo, sysVolPct int, sysMuted bool, spatialActive bool) {
	type result struct {
		devices       []AudioDeviceInfo
		sysVolPct     int
		sysMuted      bool
		spatialActive bool
	}
	ch := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		const coinitMultithreaded = 0
		hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
		if hr == 0 || hr == 1 {
			defer procCoUninitialize.Call()
		}

		ch <- queryAudioEnvOnCOMThread(selectedDeviceID)
	}()

	res := <-ch
	return res.devices, res.sysVolPct, res.sysMuted, res.spatialActive
}

func queryAudioEnvOnCOMThread(selectedDeviceID string) (res struct {
	devices       []AudioDeviceInfo
	sysVolPct     int
	sysMuted      bool
	spatialActive bool
}) {
	var enumPtr unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&enumPtr)),
	)
	if uint32(hr) != 0 || enumPtr == nil {
		res.devices = []AudioDeviceInfo{{
			ID:        "default",
			Name:      "WASAPI: 系统默认输出设备",
			IsDefault: true,
		}}
		return res
	}
	enum := (*immDeviceEnumerator)(enumPtr)
	defer comRelease(enum.vtbl.Release, unsafe.Pointer(enum))

	var defID, defName string
	var defDev *immDevice
	r, _, _ := syscall.SyscallN(
		enum.vtbl.GetDefaultAudioEndpoint,
		uintptr(unsafe.Pointer(enum)),
		eRender,
		eConsole,
		uintptr(unsafe.Pointer(&defDev)),
	)
	if uint32(r) == 0 && defDev != nil {
		defID = mmDeviceID(defDev)
		defName = mmDeviceFriendlyName(defDev)
		comRelease(defDev.vtbl.Release, unsafe.Pointer(defDev))
	}

	defaultLabel := "WASAPI: 系统默认输出设备"
	if defName != "" {
		defaultLabel += " (" + defName + ")"
	}
	res.devices = append(res.devices, AudioDeviceInfo{
		ID:        "default",
		Name:      defaultLabel,
		IsDefault: true,
	})

	var coll *immDeviceCollection
	r, _, _ = syscall.SyscallN(
		enum.vtbl.EnumAudioEndpoints,
		uintptr(unsafe.Pointer(enum)),
		eRender,
		deviceStateActive,
		uintptr(unsafe.Pointer(&coll)),
	)
	if uint32(r) == 0 && coll != nil {
		var count uint32
		rCnt, _, _ := syscall.SyscallN(coll.vtbl.GetCount, uintptr(unsafe.Pointer(coll)), uintptr(unsafe.Pointer(&count)))
		if uint32(rCnt) == 0 {
			for i := uint32(0); i < count; i++ {
				var dev *immDevice
				rItem, _, _ := syscall.SyscallN(coll.vtbl.Item, uintptr(unsafe.Pointer(coll)), uintptr(i), uintptr(unsafe.Pointer(&dev)))
				if uint32(rItem) != 0 || dev == nil {
					continue
				}
				id := mmDeviceID(dev)
				name := mmDeviceFriendlyName(dev)
				comRelease(dev.vtbl.Release, unsafe.Pointer(dev))
				if id == "" {
					continue
				}
				if name == "" {
					name = id
				}
				res.devices = append(res.devices, AudioDeviceInfo{
					ID:        id,
					Name:      "WASAPI: " + name,
					IsDefault: defID != "" && strings.EqualFold(id, defID),
				})
			}
		}
		comRelease(coll.vtbl.Release, unsafe.Pointer(coll))
	}

	var targetDev *immDevice
	sel := strings.TrimSpace(selectedDeviceID)
	if sel != "" && sel != "default" {
		idPtr := utf16Ptr(sel)
		rDev, _, _ := syscall.SyscallN(enum.vtbl.GetDevice, uintptr(unsafe.Pointer(enum)), uintptr(unsafe.Pointer(idPtr)), uintptr(unsafe.Pointer(&targetDev)))
		runtime.KeepAlive(idPtr)
		if uint32(rDev) != 0 {
			targetDev = nil
		}
	}
	if targetDev == nil {
		rDef, _, _ := syscall.SyscallN(enum.vtbl.GetDefaultAudioEndpoint, uintptr(unsafe.Pointer(enum)), eRender, eConsole, uintptr(unsafe.Pointer(&targetDev)))
		if uint32(rDef) != 0 {
			targetDev = nil
		}
	}
	if targetDev != nil {
		defer comRelease(targetDev.vtbl.Release, unsafe.Pointer(targetDev))
		res.sysVolPct, res.sysMuted = queryEndpointVolume(targetDev)
		res.spatialActive = queryEndpointSpatial(targetDev)
	}

	return res
}

func mmDeviceID(dev *immDevice) string {
	var idPtr *uint16
	r, _, _ := syscall.SyscallN(dev.vtbl.GetId, uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(&idPtr)))
	if uint32(r) != 0 || idPtr == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(idPtr)))
	return windows.UTF16PtrToString(idPtr)
}

func mmDeviceFriendlyName(dev *immDevice) string {
	var ps *iPropertyStore
	r, _, _ := syscall.SyscallN(dev.vtbl.OpenPropertyStore, uintptr(unsafe.Pointer(dev)), stgmRead, uintptr(unsafe.Pointer(&ps)))
	if uint32(r) != 0 || ps == nil {
		return ""
	}
	defer comRelease(ps.vtbl.Release, unsafe.Pointer(ps))

	var pv propVariant
	rVal, _, _ := syscall.SyscallN(ps.vtbl.GetValue, uintptr(unsafe.Pointer(ps)), uintptr(unsafe.Pointer(&pkeyDeviceFriendlyName)), uintptr(unsafe.Pointer(&pv)))
	if uint32(rVal) != 0 {
		return ""
	}
	defer func() {
		_, _, _ = procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
		pv.val = nil
	}()
	if pv.vt != vtLPWSTR || pv.val == nil {
		return ""
	}
	return strings.TrimSpace(windows.UTF16PtrToString(pv.val))
}

func queryEndpointVolume(dev *immDevice) (volPct int, muted bool) {
	var volPtr unsafe.Pointer
	r, _, _ := syscall.SyscallN(
		dev.vtbl.Activate,
		uintptr(unsafe.Pointer(dev)),
		uintptr(unsafe.Pointer(&iidIAudioEndpointVolume)),
		clsctxAll,
		0,
		uintptr(unsafe.Pointer(&volPtr)),
	)
	if uint32(r) != 0 || volPtr == nil {
		return 0, false
	}
	vol := (*iAudioEndpointVolume)(volPtr)
	defer comRelease(vol.vtbl.Release, unsafe.Pointer(vol))

	var scalar float32
	rVol, _, _ := syscall.SyscallN(vol.vtbl.GetMasterVolumeLevelScalar, uintptr(unsafe.Pointer(vol)), uintptr(unsafe.Pointer(&scalar)))
	if uint32(rVol) == 0 {
		volPct = int(math.Round(float64(scalar) * 100))
		if volPct < 0 {
			volPct = 0
		}
		if volPct > 100 {
			volPct = 100
		}
	}

	var muteInt int32
	rMute, _, _ := syscall.SyscallN(vol.vtbl.GetMute, uintptr(unsafe.Pointer(vol)), uintptr(unsafe.Pointer(&muteInt)))
	if uint32(rMute) == 0 {
		muted = muteInt != 0
	}
	return volPct, muted
}

func queryEndpointSpatial(dev *immDevice) bool {
	var spPtr unsafe.Pointer
	r, _, _ := syscall.SyscallN(
		dev.vtbl.Activate,
		uintptr(unsafe.Pointer(dev)),
		uintptr(unsafe.Pointer(&iidISpatialAudioClient)),
		clsctxAll,
		0,
		uintptr(unsafe.Pointer(&spPtr)),
	)
	if uint32(r) != 0 || spPtr == nil {
		return false
	}
	sp := (*iSpatialAudioClient)(spPtr)
	defer comRelease(sp.vtbl.Release, unsafe.Pointer(sp))

	var maxDyn uint32
	rDyn, _, _ := syscall.SyscallN(sp.vtbl.GetMaxDynamicObjectCount, uintptr(unsafe.Pointer(sp)), uintptr(unsafe.Pointer(&maxDyn)))
	return uint32(rDyn) == 0 && maxDyn > 0
}

func comRelease(releaseFn uintptr, obj unsafe.Pointer) {
	if obj != nil && releaseFn != 0 {
		_, _, _ = syscall.SyscallN(releaseFn, uintptr(obj))
	}
}

// OpenSoundSettings opens Windows sound settings (falling back to mmsys.cpl).
func OpenSoundSettings(target string) error {
	openPtr, _ := windows.UTF16PtrFromString("open")
	uri := "ms-settings:sound"
	if strings.EqualFold(strings.TrimSpace(target), "apps") || strings.EqualFold(strings.TrimSpace(target), "mixer") {
		uri = "ms-settings:apps-volume"
	}
	uriPtr, err := windows.UTF16PtrFromString(uri)
	if err == nil {
		if err := windows.ShellExecute(0, openPtr, uriPtr, nil, nil, windows.SW_SHOWNORMAL); err == nil {
			return nil
		}
	}
	ctlPtr, _ := windows.UTF16PtrFromString("control.exe")
	argPtr, _ := windows.UTF16PtrFromString("mmsys.cpl,,0")
	return windows.ShellExecute(0, openPtr, ctlPtr, argPtr, nil, windows.SW_SHOWNORMAL)
}
