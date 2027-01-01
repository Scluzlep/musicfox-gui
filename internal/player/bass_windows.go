//go:build windows && amd64

package player

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	loadLibrarySearchDLLLoadDir = 0x00000100
	loadLibrarySearchSystem32   = 0x00000800
)

type winBassDeviceInfo struct {
	name   *byte
	driver *byte
	flags  uint32
}

type winBassChannelInfo struct {
	freq     uint32
	chans    uint32
	flags    uint32
	ctype    uint32
	origres  uint32
	plugin   uint32
	sample   uint32
	filename *byte
}

type winBassFileProcs struct {
	closeFn  uintptr
	lengthFn uintptr
	readFn   uintptr
	seekFn   uintptr
}

type winBassProgState struct {
	mu         sync.Mutex
	cond       *sync.Cond
	file       *os.File
	baseOffset uint64
	pos        uint64
	written    uint64
	totalSize  uint64
	eof        bool
	aborted    bool
	refs       int32
	bassClosed atomic.Bool
	tok        uintptr
}

func (p *winBassProgState) release() {
	if atomic.AddInt32(&p.refs, -1) == 0 {
		winBassProgMu.Lock()
		delete(winBassProgMap, p.tok)
		winBassProgMu.Unlock()
		p.mu.Lock()
		f := p.file
		p.file = nil
		p.aborted = true
		p.cond.Broadcast()
		p.mu.Unlock()
		if f != nil {
			_ = f.Close()
		}
	}
}

func (p *winBassProgState) abort() {
	p.mu.Lock()
	p.aborted = true
	p.cond.Broadcast()
	p.mu.Unlock()
}

type winBassSyncEntry struct {
	onEnd     func()
	onDevFail func()
}

var (
	winBassCBOnce   sync.Once
	winBassProcs    winBassFileProcs
	winBassSyncCB   uintptr
	winBassProgMu   sync.RWMutex
	winBassProgNext atomic.Uintptr
	winBassProgMap  = make(map[uintptr]*winBassProgState)
	winBassSyncMu   sync.RWMutex
	winBassSyncNext atomic.Uintptr
	winBassSyncMap  = make(map[uintptr]winBassSyncEntry)
	winBassEvtCh    = make(chan struct {
		tok  uintptr
		kind uint32
	}, 64)
	winBassPumpOnce sync.Once
)

func initWinBassCallbacks() {
	winBassCBOnce.Do(func() {
		winBassProcs = winBassFileProcs{
			closeFn: syscall.NewCallback(func(user uintptr) uintptr {
				winBassProgMu.RLock()
				p := winBassProgMap[user]
				winBassProgMu.RUnlock()
				if p != nil && p.bassClosed.CompareAndSwap(false, true) {
					p.abort()
					p.release()
				}
				return 0
			}),
			lengthFn: syscall.NewCallback(func(user uintptr) uintptr {
				winBassProgMu.RLock()
				p := winBassProgMap[user]
				winBassProgMu.RUnlock()
				if p == nil {
					return 0
				}
				p.mu.Lock()
				total := p.totalSize
				if total == 0 && p.eof {
					total = p.written
				}
				base := p.baseOffset
				p.mu.Unlock()
				if total == 0 || base >= total {
					return 0
				}
				return uintptr(total - base)
			}),
			readFn: syscall.NewCallback(func(buf *byte, length uint32, user uintptr) uintptr {
				if buf == nil || length == 0 {
					return 0
				}
				winBassProgMu.RLock()
				p := winBassProgMap[user]
				winBassProgMu.RUnlock()
				if p == nil {
					return 0
				}
				p.mu.Lock()
				absPos := p.baseOffset + p.pos
				for !p.aborted && !p.eof && absPos >= p.written {
					p.cond.Wait()
					absPos = p.baseOffset + p.pos
				}
				if p.aborted || p.file == nil || absPos >= p.written {
					p.mu.Unlock()
					return 0
				}
				avail := p.written - absPos
				toRead := int64(length)
				if int64(avail) < toRead {
					toRead = int64(avail)
				}
				f := p.file
				p.mu.Unlock()

				dst := unsafe.Slice(buf, int(toRead))
				n, _ := f.ReadAt(dst, int64(absPos))
				if n > 0 {
					p.mu.Lock()
					p.pos += uint64(n)
					p.mu.Unlock()
					return uintptr(n)
				}
				return 0
			}),
			seekFn: syscall.NewCallback(func(offset uint64, user uintptr) uintptr {
				winBassProgMu.RLock()
				p := winBassProgMap[user]
				winBassProgMu.RUnlock()
				if p == nil {
					return 0
				}
				p.mu.Lock()
				if p.aborted {
					p.mu.Unlock()
					return 0
				}
				total := p.totalSize
				if total == 0 && p.eof {
					total = p.written
				}
				if total > 0 && (p.baseOffset > total || offset > total-p.baseOffset) {
					p.mu.Unlock()
					return 0
				}
				p.pos = offset
				p.mu.Unlock()
				return 1
			}),
		}

		winBassSyncCB = syscall.NewCallback(func(_ uint32, _ uint32, _ uint32, user uintptr) uintptr {
			// Async non-mixtime sync: non-blocking send to dedicated Go dispatcher.
			kind := uint32(1)
			tok := user
			if user&(1<<63) != 0 {
				kind = 2
				tok = user &^ (1 << 63)
			}
			select {
			case winBassEvtCh <- struct {
				tok  uintptr
				kind uint32
			}{tok: tok, kind: kind}:
			default:
			}
			return 0
		})
	})

	winBassPumpOnce.Do(func() {
		go func() {
			for ev := range winBassEvtCh {
				winBassSyncMu.RLock()
				entry, ok := winBassSyncMap[ev.tok]
				winBassSyncMu.RUnlock()
				if !ok {
					continue
				}
				if ev.kind == 1 && entry.onEnd != nil {
					go entry.onEnd()
				} else if ev.kind == 2 && entry.onDevFail != nil {
					go entry.onDevFail()
				}
			}
		}()
	})
}

func ansiPtrToString(p *byte) string {
	if p == nil {
		return ""
	}
	var out []byte
	for i := 0; i < 1024; i++ {
		b := *(*byte)(unsafe.Add(unsafe.Pointer(p), i))
		if b == 0 {
			break
		}
		out = append(out, b)
	}
	return string(out)
}

type windowsBassAPI struct {
	mu      sync.RWMutex
	dll     windows.Handle
	flac    uint32
	loaded  bool
	loadErr error

	pGetVersion       uintptr
	pErrorGetCode     uintptr
	pSetConfig        uintptr
	pGetDeviceInfo    uintptr
	pInit             uintptr
	pFree             uintptr
	pSetDevice        uintptr
	pGetDevice        uintptr
	pPluginLoad       uintptr
	pPluginFree       uintptr
	pStreamCreateFile uintptr
	pStreamCreateUser uintptr
	pStreamFree       uintptr
	pChannelPlay      uintptr
	pChannelPause     uintptr
	pChannelStop      uintptr
	pChannelIsActive  uintptr
	pChannelGetInfo   uintptr
	pChannelGetLen    uintptr
	pChannelGetPos    uintptr
	pChannelSetPos    uintptr
	pChannelB2S       uintptr
	pChannelS2B       uintptr
	pChannelSetAttr   uintptr
	pChannelGetAttr   uintptr
	pChannelSetDev    uintptr
	pChannelGetData   uintptr
	pChannelSetSync   uintptr
	pChannelRemSync   uintptr
}

func newNativeBassAPI() bassAPI {
	return &windowsBassAPI{}
}

func procAddr(h windows.Handle, name string) (uintptr, error) {
	return windows.GetProcAddress(h, name)
}

func (b *windowsBassAPI) Load() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return b.loadErr
	}
	b.loaded = true

	bassPath, flacPath := findAppLocalBassLibs("", "bass.dll", "bassflac.dll")
	if bassPath == "" {
		b.loadErr = errBassUnavailable
		return b.loadErr
	}
	dll, err := windows.LoadLibraryEx(bassPath, 0, loadLibrarySearchDLLLoadDir|loadLibrarySearchSystem32)
	if err != nil {
		b.loadErr = fmt.Errorf("load bass.dll (%s): %w", bassPath, err)
		return b.loadErr
	}

	req := []struct {
		name string
		dst  *uintptr
	}{
		{"BASS_GetVersion", &b.pGetVersion},
		{"BASS_ErrorGetCode", &b.pErrorGetCode},
		{"BASS_SetConfig", &b.pSetConfig},
		{"BASS_GetDeviceInfo", &b.pGetDeviceInfo},
		{"BASS_Init", &b.pInit},
		{"BASS_Free", &b.pFree},
		{"BASS_SetDevice", &b.pSetDevice},
		{"BASS_GetDevice", &b.pGetDevice},
		{"BASS_PluginLoad", &b.pPluginLoad},
		{"BASS_PluginFree", &b.pPluginFree},
		{"BASS_StreamCreateFile", &b.pStreamCreateFile},
		{"BASS_StreamCreateFileUser", &b.pStreamCreateUser},
		{"BASS_StreamFree", &b.pStreamFree},
		{"BASS_ChannelPlay", &b.pChannelPlay},
		{"BASS_ChannelPause", &b.pChannelPause},
		{"BASS_ChannelStop", &b.pChannelStop},
		{"BASS_ChannelIsActive", &b.pChannelIsActive},
		{"BASS_ChannelGetInfo", &b.pChannelGetInfo},
		{"BASS_ChannelGetLength", &b.pChannelGetLen},
		{"BASS_ChannelGetPosition", &b.pChannelGetPos},
		{"BASS_ChannelSetPosition", &b.pChannelSetPos},
		{"BASS_ChannelBytes2Seconds", &b.pChannelB2S},
		{"BASS_ChannelSeconds2Bytes", &b.pChannelS2B},
		{"BASS_ChannelSetAttribute", &b.pChannelSetAttr},
		{"BASS_ChannelGetAttribute", &b.pChannelGetAttr},
		{"BASS_ChannelSetDevice", &b.pChannelSetDev},
		{"BASS_ChannelGetData", &b.pChannelGetData},
		{"BASS_ChannelSetSync", &b.pChannelSetSync},
		{"BASS_ChannelRemoveSync", &b.pChannelRemSync},
	}
	for _, r := range req {
		addr, perr := procAddr(dll, r.name)
		if perr != nil || addr == 0 {
			_ = windows.FreeLibrary(dll)
			b.loadErr = fmt.Errorf("missing BASS export %s", r.name)
			return b.loadErr
		}
		*r.dst = addr
	}

	ver, _, _ := syscall.SyscallN(b.pGetVersion)
	if (ver >> 16) != bassVersionExpected {
		_ = windows.FreeLibrary(dll)
		b.loadErr = fmt.Errorf("unexpected BASS version 0x%x", ver)
		return b.loadErr
	}
	b.dll = dll

	initWinBassCallbacks()

	syscall.SyscallN(b.pSetConfig, bassConfigDevDefault, 1)
	syscall.SyscallN(b.pSetConfig, bassConfigFloatDSP, 1)
	syscall.SyscallN(b.pSetConfig, bassConfigBuffer, bassBufferMS)
	syscall.SyscallN(b.pSetConfig, bassConfigUpdatePeriod, bassUpdatePeriodMS)
	syscall.SyscallN(b.pSetConfig, bassConfigUpdateThreads, bassUpdateThreads)
	syscall.SyscallN(b.pSetConfig, bassConfigDevBuffer, bassDevBufferMS)
	syscall.SyscallN(b.pSetConfig, bassConfigAsyncFileBuffer, bassAsyncFileBufBytes)
	syscall.SyscallN(b.pSetConfig, bassConfigNetBuffer, bassNetBufferMS)
	syscall.SyscallN(b.pSetConfig, bassConfigNetPrebuf, bassNetPrebufPercent)
	syscall.SyscallN(b.pSetConfig, bassConfigNetPrebufWait, bassNetPrebufWaitState)
	syscall.SyscallN(b.pSetConfig, bassConfigWASAPIPersist, 1)

	if flacPath != "" {
		if flacU16, ferr := windows.UTF16PtrFromString(flacPath); ferr == nil {
			hPlug, _, _ := syscall.SyscallN(b.pPluginLoad, uintptr(unsafe.Pointer(flacU16)), bassUnicode)
			runtime.KeepAlive(flacU16)
			if hPlug != 0 {
				b.flac = uint32(hPlug)
			} else {
				code, _, _ := syscall.SyscallN(b.pErrorGetCode)
				if int(int32(code)) == bassErrAlready {
					b.flac = 1
				}
			}
		}
	}
	return nil
}

func (b *windowsBassAPI) Available() bool {
	b.mu.RLock()
	ok := b.dll != 0
	b.mu.RUnlock()
	return ok
}

func (b *windowsBassAPI) HasFLACPlugin() bool {
	b.mu.RLock()
	ok := b.dll != 0 && b.flac != 0
	b.mu.RUnlock()
	return ok
}

func (b *windowsBassAPI) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Keep DLL loaded for process lifetime to avoid unloading under async callbacks/threads.
	if b.dll != 0 && b.flac != 0 && b.pPluginFree != 0 {
		syscall.SyscallN(b.pPluginFree, uintptr(b.flac))
		b.flac = 0
	}
}

func (b *windowsBassAPI) lastErrOnLockedThread(op string) error {
	code, _, _ := syscall.SyscallN(b.pErrorGetCode)
	return &bassError{op: op, code: int(int32(code))}
}

func (b *windowsBassAPI) resolveDefaultIndexLockedThread() int {
	for i := uint32(1); i < 128; i++ {
		var info winBassDeviceInfo
		r, _, _ := syscall.SyscallN(b.pGetDeviceInfo, uintptr(i), uintptr(unsafe.Pointer(&info)))
		if r == 0 {
			break
		}
		if info.flags&bassDeviceEnabled != 0 && info.flags&bassDeviceDefault != 0 {
			return int(i)
		}
	}
	return 1
}

func (b *windowsBassAPI) InitDevice(device int, freq uint32) (int, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.dll == 0 {
		return 0, errBassUnavailable
	}
	if freq == 0 {
		freq = bassDefaultFreqHz
	}
	reqDev := device
	r, _, _ := syscall.SyscallN(b.pInit, uintptr(int32(reqDev)), uintptr(freq), 0, 0, 0)
	if r == 0 {
		code, _, _ := syscall.SyscallN(b.pErrorGetCode)
		if int(int32(code)) != bassErrAlready {
			return 0, &bassError{op: "BASS_Init", code: int(int32(code))}
		}
		if reqDev >= 0 {
			return reqDev, nil
		}
		return b.resolveDefaultIndexLockedThread(), nil
	}
	if reqDev >= 0 {
		return reqDev, nil
	}
	cur, _, _ := syscall.SyscallN(b.pGetDevice)
	if int32(cur) >= 0 {
		return int(int32(cur)), nil
	}
	return b.resolveDefaultIndexLockedThread(), nil
}

func (b *windowsBassAPI) FreeDevice(device int) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.dll == 0 {
		return
	}
	if device >= 0 {
		syscall.SyscallN(b.pSetDevice, uintptr(uint32(device)))
	}
	syscall.SyscallN(b.pFree)
}

func (b *windowsBassAPI) SetDevice(device int) error {
	if device < 0 {
		return &bassError{op: "BASS_SetDevice", code: bassErrDevice}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.dll == 0 {
		return errBassUnavailable
	}
	r, _, _ := syscall.SyscallN(b.pSetDevice, uintptr(uint32(device)))
	if r == 0 {
		return b.lastErrOnLockedThread("BASS_SetDevice")
	}
	return nil
}

func (b *windowsBassAPI) GetDeviceInfo(device uint32) (bassDeviceInfo, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.dll == 0 {
		return bassDeviceInfo{}, false
	}
	var info winBassDeviceInfo
	r, _, _ := syscall.SyscallN(b.pGetDeviceInfo, uintptr(device), uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return bassDeviceInfo{}, false
	}
	return bassDeviceInfo{
		Name:   ansiPtrToString(info.name),
		Driver: ansiPtrToString(info.driver),
		Flags:  info.flags,
	}, true
}

func (b *windowsBassAPI) CreateFileStream(device int, path string, offset, length uint64, flags uint32) (uint32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.dll == 0 {
		return 0, errBassUnavailable
	}
	if device >= 0 {
		if r, _, _ := syscall.SyscallN(b.pSetDevice, uintptr(uint32(device))); r == 0 {
			return 0, b.lastErrOnLockedThread("BASS_SetDevice")
		}
	}
	u16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	h, _, _ := syscall.SyscallN(b.pStreamCreateFile, bassFileName, uintptr(unsafe.Pointer(u16)), uintptr(offset), uintptr(length), uintptr(flags|bassUnicode))
	runtime.KeepAlive(u16)
	if h == 0 {
		return 0, b.lastErrOnLockedThread("BASS_StreamCreateFile")
	}
	return uint32(h), nil
}

func (b *windowsBassAPI) CreateProgressiveStream(device int, pf *progressiveFile, baseOffset uint64, flags uint32) (uint32, func(), func(), error) {
	b.mu.RLock()
	dll := b.dll
	pSetDev := b.pSetDevice
	pCreateUser := b.pStreamCreateUser
	pErr := b.pErrorGetCode
	b.mu.RUnlock()
	if dll == 0 {
		return 0, nil, nil, errBassUnavailable
	}
	if pf == nil || pf.path == "" {
		return 0, nil, nil, errBassUnavailable
	}
	f, err := os.Open(pf.path)
	if err != nil {
		return 0, nil, nil, err
	}
	total, written, eof, _, closed := pf.progress()
	if closed {
		_ = f.Close()
		return 0, nil, nil, errBassUnavailable
	}
	if total < 0 {
		total = 0
	}
	if written < 0 {
		written = 0
	}
	tok := winBassProgNext.Add(1)
	st := &winBassProgState{
		file:       f,
		baseOffset: baseOffset,
		written:    uint64(written),
		totalSize:  uint64(total),
		eof:        eof,
		refs:       2,
		tok:        tok,
	}
	st.cond = sync.NewCond(&st.mu)

	winBassProgMu.Lock()
	winBassProgMap[tok] = st
	winBassProgMu.Unlock()

	pf.setProgressHooks(
		func(w, tot int64, isEOF bool) {
			st.mu.Lock()
			if w > 0 && uint64(w) > st.written {
				st.written = uint64(w)
			}
			if tot > 0 {
				st.totalSize = uint64(tot)
			}
			if isEOF {
				st.eof = true
			}
			st.cond.Broadcast()
			st.mu.Unlock()
		},
		func() {
			st.abort()
		},
	)

	total2, written2, eof2, _, closed2 := pf.progress()
	st.mu.Lock()
	if closed2 {
		st.aborted = true
	} else {
		if written2 > 0 && uint64(written2) > st.written {
			st.written = uint64(written2)
		}
		if total2 > 0 {
			st.totalSize = uint64(total2)
		}
		if eof2 {
			st.eof = true
		}
	}
	st.cond.Broadcast()
	st.mu.Unlock()
	if closed2 {
		pf.setProgressHooks(nil, nil)
		st.abort()
		if st.bassClosed.CompareAndSwap(false, true) {
			st.release()
		}
		st.release()
		return 0, nil, nil, errBassUnavailable
	}

	runtime.LockOSThread()
	if device >= 0 {
		if r, _, _ := syscall.SyscallN(pSetDev, uintptr(uint32(device))); r == 0 {
			code, _, _ := syscall.SyscallN(pErr)
			runtime.UnlockOSThread()
			pf.setProgressHooks(nil, nil)
			st.abort()
			if st.bassClosed.CompareAndSwap(false, true) {
				st.release()
			}
			st.release()
			return 0, nil, nil, &bassError{op: "BASS_SetDevice", code: int(int32(code))}
		}
	}
	h, _, _ := syscall.SyscallN(pCreateUser, streamFileBuffer, uintptr(flags), uintptr(unsafe.Pointer(&winBassProcs)), tok)
	var errCode int
	if h == 0 {
		c, _, _ := syscall.SyscallN(pErr)
		errCode = int(int32(c))
	}
	runtime.UnlockOSThread()

	if h == 0 {
		pf.setProgressHooks(nil, nil)
		st.abort()
		if st.bassClosed.CompareAndSwap(false, true) {
			st.release()
		}
		st.release()
		return 0, nil, nil, &bassError{op: "BASS_StreamCreateFileUser", code: errCode}
	}

	var abortOnce sync.Once
	abortIO := func() {
		abortOnce.Do(func() { st.abort() })
	}
	var cleanOnce sync.Once
	cleanup := func() {
		cleanOnce.Do(func() {
			pf.setProgressHooks(nil, nil)
			st.abort()
			st.release()
		})
	}
	return uint32(h), abortIO, cleanup, nil
}

func (b *windowsBassAPI) StreamFree(handle uint32) {
	if handle == 0 {
		return
	}
	b.mu.RLock()
	fn := b.pStreamFree
	b.mu.RUnlock()
	if fn != 0 {
		syscall.SyscallN(fn, uintptr(handle))
	}
}

func (b *windowsBassAPI) ChannelPlay(handle uint32, restart bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	var rs uintptr
	if restart {
		rs = 1
	}
	r, _, _ := syscall.SyscallN(b.pChannelPlay, uintptr(handle), rs)
	if r == 0 {
		return b.lastErrOnLockedThread("BASS_ChannelPlay")
	}
	return nil
}

func (b *windowsBassAPI) ChannelPause(handle uint32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelPause, uintptr(handle))
	if r == 0 {
		return b.lastErrOnLockedThread("BASS_ChannelPause")
	}
	return nil
}

func (b *windowsBassAPI) ChannelStop(handle uint32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelStop, uintptr(handle))
	if r == 0 {
		return b.lastErrOnLockedThread("BASS_ChannelStop")
	}
	return nil
}

func (b *windowsBassAPI) ChannelIsActive(handle uint32) uint32 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelIsActive, uintptr(handle))
	return uint32(r)
}

func (b *windowsBassAPI) ChannelGetInfo(handle uint32) (bassChannelInfo, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	var ci winBassChannelInfo
	r, _, _ := syscall.SyscallN(b.pChannelGetInfo, uintptr(handle), uintptr(unsafe.Pointer(&ci)))
	if r == 0 {
		return bassChannelInfo{}, b.lastErrOnLockedThread("BASS_ChannelGetInfo")
	}
	return bassChannelInfo{
		Freq:    ci.freq,
		Chans:   ci.chans,
		Flags:   ci.flags,
		CType:   ci.ctype,
		OrigRes: ci.origres,
	}, nil
}

func (b *windowsBassAPI) ChannelGetLength(handle uint32) (uint64, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelGetLen, uintptr(handle), bassPosByte)
	if uint64(r) == ^uint64(0) {
		return 0, b.lastErrOnLockedThread("BASS_ChannelGetLength")
	}
	return uint64(r), nil
}

func (b *windowsBassAPI) ChannelGetPosition(handle uint32) (uint64, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelGetPos, uintptr(handle), bassPosByte)
	if uint64(r) == ^uint64(0) {
		return 0, b.lastErrOnLockedThread("BASS_ChannelGetPosition")
	}
	return uint64(r), nil
}

func (b *windowsBassAPI) ChannelSetPosition(handle uint32, pos uint64, mode uint32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelSetPos, uintptr(handle), uintptr(pos), uintptr(mode))
	if r == 0 {
		return b.lastErrOnLockedThread("BASS_ChannelSetPosition")
	}
	return nil
}

// Per Go's src/internal/runtime/syscall/windows/asm_windows_amd64.s, syscall.SyscallN
// loads args 1..4 into both integer and XMM registers (X0..X3) and returns XMM0 in r2.
func (b *windowsBassAPI) ChannelBytes2Seconds(handle uint32, pos uint64) float64 {
	b.mu.RLock()
	fn := b.pChannelB2S
	b.mu.RUnlock()
	if fn == 0 {
		return -1
	}
	_, r2, _ := syscall.SyscallN(fn, uintptr(handle), uintptr(pos))
	return math.Float64frombits(uint64(r2))
}

func (b *windowsBassAPI) ChannelSeconds2Bytes(handle uint32, sec float64) uint64 {
	b.mu.RLock()
	fn := b.pChannelS2B
	b.mu.RUnlock()
	if fn == 0 {
		return ^uint64(0)
	}
	r1, _, _ := syscall.SyscallN(fn, uintptr(handle), uintptr(math.Float64bits(sec)))
	return uint64(r1)
}

func (b *windowsBassAPI) ChannelSetAttribute(handle uint32, attrib uint32, val float32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.dll == 0 {
		return errBassUnavailable
	}
	r, _, _ := syscall.SyscallN(b.pChannelSetAttr, uintptr(handle), uintptr(attrib), uintptr(math.Float32bits(val)))
	if uint32(r) == 0 {
		return b.lastErrOnLockedThread("BASS_ChannelSetAttribute")
	}
	return nil
}

func (b *windowsBassAPI) ChannelGetAttribute(handle uint32, attrib uint32) (float32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.dll == 0 {
		return 0, errBassUnavailable
	}
	var val float32
	r, _, _ := syscall.SyscallN(b.pChannelGetAttr, uintptr(handle), uintptr(attrib), uintptr(unsafe.Pointer(&val)))
	if uint32(r) == 0 {
		return 0, b.lastErrOnLockedThread("BASS_ChannelGetAttribute")
	}
	return val, nil
}

func (b *windowsBassAPI) ChannelSetDevice(handle uint32, device uint32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelSetDev, uintptr(handle), uintptr(device))
	if r == 0 {
		return b.lastErrOnLockedThread("BASS_ChannelSetDevice")
	}
	return nil
}

func (b *windowsBassAPI) ChannelGetData(handle uint32, dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, _, _ := syscall.SyscallN(b.pChannelGetData, uintptr(handle), uintptr(unsafe.Pointer(&dst[0])), uintptr(uint32(len(dst))))
	if uint32(r) == ^uint32(0) {
		return 0, b.lastErrOnLockedThread("BASS_ChannelGetData")
	}
	return int(uint32(r)), nil
}

func (b *windowsBassAPI) AttachLoudness(handle uint32, enabled bool, linearGain float64) (func(bool, float64), func()) {
	// Real-time safe on Windows CGO=0: use native C-side BASS_ATTRIB_VOLDSP (no Go DSPPROC callback).
	apply := func(e bool, g float64) {
		val := float32(1.0)
		if e && g > 0 && !math.IsNaN(g) && !math.IsInf(g, 0) {
			val = float32(g)
		}
		_ = b.ChannelSetAttribute(handle, bassAttribVolDSP, val)
	}
	apply(enabled, linearGain)
	return apply, func() {}
}

func (b *windowsBassAPI) SetSyncCallbacks(handle uint32, onEnd func(), onDevFail func()) func() {
	b.mu.RLock()
	pSetSync := b.pChannelSetSync
	pRemSync := b.pChannelRemSync
	b.mu.RUnlock()
	if pSetSync == 0 || handle == 0 {
		return func() {}
	}
	tok := winBassSyncNext.Add(1) &^ (1 << 63)
	winBassSyncMu.Lock()
	winBassSyncMap[tok] = winBassSyncEntry{onEnd: onEnd, onDevFail: onDevFail}
	winBassSyncMu.Unlock()

	var endSync, failSync uintptr
	if onEnd != nil {
		endSync, _, _ = syscall.SyscallN(pSetSync, uintptr(handle), bassSyncEnd|bassSyncOneTime, 0, winBassSyncCB, tok)
	}
	if onDevFail != nil {
		failSync, _, _ = syscall.SyscallN(pSetSync, uintptr(handle), bassSyncDevFail, 0, winBassSyncCB, tok|(1<<63))
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if endSync != 0 && pRemSync != 0 {
				syscall.SyscallN(pRemSync, uintptr(handle), endSync)
			}
			if failSync != 0 && pRemSync != 0 {
				syscall.SyscallN(pRemSync, uintptr(handle), failSync)
			}
			winBassSyncMu.Lock()
			delete(winBassSyncMap, tok)
			winBassSyncMu.Unlock()
		})
	}
}
