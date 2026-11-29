//go:build windows

package smtc

import (
	"runtime"
	"testing"
	"unicode/utf16"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

var (
	modKernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	procRtlMoveMemory             = modKernel32.NewProc("RtlMoveMemory")
	procWindowsGetStringRawBuffer = modCombase.NewProc("WindowsGetStringRawBuffer")
)

func readHStringForTest(h uintptr) string {
	if h == 0 {
		return ""
	}
	var length uint32
	bufPtr, _, _ := procWindowsGetStringRawBuffer.Call(h, uintptr(unsafe.Pointer(&length)))
	if bufPtr == 0 || length == 0 {
		return ""
	}
	u16 := make([]uint16, length)
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&u16[0])), bufPtr, uintptr(length)*2)
	runtime.KeepAlive(&u16)
	return string(utf16.Decode(u16))
}

func TestHStringPreservesSurrogatePairs(t *testing.T) {
	cases := []string{
		"",
		"MusicFox",
		"夜曲 - 周杰伦",
		"🎵 Hello 歌单 𝄞🔥",
		"𐐷𤭢",
	}
	for _, want := range cases {
		hs, err := newHString(want)
		if err != nil {
			t.Fatalf("newHString(%q) failed: %v", want, err)
		}
		got := readHStringForTest(hs)
		deleteHString(hs)
		if got != want {
			t.Fatalf("HSTRING roundtrip mismatch for %q: got %q", want, got)
		}
	}
}

func TestCreateWinRTUriAndStreamRef(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	roInited := false
	if err := ole.RoInitialize(roInitMultithreaded); err == nil {
		roInited = true
	} else if oleErr, ok := err.(*ole.OleError); ok && oleErr.Code() == 1 {
		roInited = true
	} else {
		t.Skipf("RoInitialize failed in environment: %v", err)
	}
	defer func() {
		if roInited {
			_, _, _ = procRoUninitialize.Call()
		}
	}()

	uri, err := createWinRTUri("https://example.com/cover.jpg?param=1")
	if err != nil || uri == nil {
		t.Fatalf("createWinRTUri failed: uri=%v err=%v", uri, err)
	}
	defer uri.Release()

	thumb, err := createRandomAccessStreamRefFromUri(uri)
	if err != nil || thumb == nil {
		t.Fatalf("createRandomAccessStreamRefFromUri failed: thumb=%v err=%v", thumb, err)
	}
	thumb.Release()

	if badURI, err := createWinRTUri("not a valid uri :::"); err == nil {
		if badURI != nil {
			badURI.Release()
		}
		t.Fatalf("expected invalid URI to return error")
	}
}

func TestControllerLifecycle(t *testing.T) {
	ctrl := New(Callbacks{})
	if ctrl == nil {
		t.Fatal("New returned nil")
	}
	defer ctrl.Close()

	ctrl.UpdateTrack(42, "🎵 测试歌曲 𝄞", "测试歌手", "测试专辑", "https://example.com/album.jpg")
	ctrl.UpdatePlayback(true, 1200, 180000)
	ctrl.UpdateTrack(0, "", "", "", "")
}
