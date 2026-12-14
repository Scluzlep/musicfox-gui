//go:build windows

package player

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/gopxl/beep/v2"
	"golang.org/x/sys/windows"
)

var (
	modMFPlat      = windows.NewLazySystemDLL("mfplat.dll")
	modMFReadWrite = windows.NewLazySystemDLL("mfreadwrite.dll")

	procCoInitializeEx               = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize               = modOle32.NewProc("CoUninitialize")
	procCreateStreamOnHGlobal        = modOle32.NewProc("CreateStreamOnHGlobal")
	procPropVariantClear             = modOle32.NewProc("PropVariantClear")
	procMFStartup                    = modMFPlat.NewProc("MFStartup")
	procMFShutdown                   = modMFPlat.NewProc("MFShutdown")
	procMFCreateMFByteStreamOnStream = modMFPlat.NewProc("MFCreateMFByteStreamOnStream")
	procMFCreateMediaType            = modMFPlat.NewProc("MFCreateMediaType")
	procMFCreateSourceReaderByStream = modMFReadWrite.NewProc("MFCreateSourceReaderFromByteStream")
)

const (
	mfVersion uint32 = 0x00020070

	mfSourceReaderAllStreams       uint32 = 0xFFFFFFFE
	mfSourceReaderFirstAudioStream uint32 = 0xFFFFFFFD
	mfSourceReaderMediaSource      uint32 = 0xFFFFFFFF

	mfSourceReaderfEndOfStream          uint32 = 0x00000002
	mfSourceReaderfCurrentMediaTypeChg uint32 = 0x00000020

	mfVtI8  uint16 = 20
	mfVtUI8 uint16 = 21

	mfSFalse uintptr = 1

	// IUnknown / IStream vtable slots
	mfVtIdxQueryInterface = 0
	mfVtIdxRelease        = 2
	mfStreamVtIdxWrite    = 4
	mfStreamVtIdxSeek     = 5

	// IMFAttributes / IMFMediaType vtable slots
	mfAttrVtIdxGetUINT32 = 7
	mfAttrVtIdxSetUINT32 = 21
	mfAttrVtIdxSetGUID   = 24
	mfAttrVtIdxSetString = 25

	// IMFSourceReader vtable slots
	mfReaderVtIdxSetStreamSelection        = 4
	mfReaderVtIdxGetCurrentMediaType       = 6
	mfReaderVtIdxSetCurrentMediaType       = 7
	mfReaderVtIdxSetCurrentPosition        = 8
	mfReaderVtIdxReadSample                = 9
	mfReaderVtIdxFlush                     = 10
	mfReaderVtIdxGetPresentationAttribute  = 12

	// IMFSample vtable slots (inherits IMFAttributes: 33 methods)
	mfSampleVtIdxConvertToContiguousBuffer = 41

	// IMFMediaBuffer vtable slots
	mfBufferVtIdxLock   = 3
	mfBufferVtIdxUnlock = 4
)

var (
	mfGuidNull                 = windows.GUID{}
	mfIidIMFAttributes         = windows.GUID{Data1: 0x2cd2d921, Data2: 0xc447, Data3: 0x44a7, Data4: [8]byte{0xa1, 0x3c, 0x4a, 0xda, 0xbf, 0xc2, 0x47, 0xe3}}
	mfBytestreamOriginName     = windows.GUID{Data1: 0xfc358288, Data2: 0x3cb6, Data3: 0x460c, Data4: [8]byte{0xa4, 0x24, 0xb6, 0x68, 0x12, 0x60, 0x37, 0x5a}}
	mfMTMajorType              = windows.GUID{Data1: 0x48eba18e, Data2: 0xf8c9, Data3: 0x4687, Data4: [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMTSubtype                = windows.GUID{Data1: 0xf7e34c9a, Data2: 0x42e8, Data3: 0x4714, Data4: [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMediaTypeAudio           = windows.GUID{Data1: 0x73647561, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfAudioFormatPCM           = windows.GUID{Data1: 0x00000001, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMTAudioNumChannels       = windows.GUID{Data1: 0x37e48bf5, Data2: 0x645e, Data3: 0x4c5b, Data4: [8]byte{0x89, 0xde, 0xad, 0xa9, 0xe2, 0x9b, 0x69, 0x6a}}
	mfMTAudioSamplesPerSecond  = windows.GUID{Data1: 0x5faeeae7, Data2: 0x0290, Data3: 0x4c31, Data4: [8]byte{0x9e, 0x8a, 0xc5, 0x34, 0xf6, 0x8d, 0x9d, 0xba}}
	mfMTAudioBitsPerSample     = windows.GUID{Data1: 0xf2deb57f, Data2: 0x40fa, Data3: 0x4764, Data4: [8]byte{0xaa, 0x33, 0xed, 0x4f, 0x2d, 0x1f, 0xf6, 0x69}}
	mfPDDuration               = windows.GUID{Data1: 0x6c990d33, Data2: 0xbb8e, Data3: 0x477a, Data4: [8]byte{0x85, 0x98, 0x0d, 0x5d, 0x96, 0xfc, 0xd8, 0x8a}}
)

type mfPropVariant struct {
	vt  uint16
	r1  uint16
	r2  uint16
	r3  uint16
	val uint64
	pad uint64
}

func mfMethodAddr(obj unsafe.Pointer, slot int) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vtbl, uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}

func mfRelease(obj unsafe.Pointer) {
	if obj == nil {
		return
	}
	_, _, _ = syscall.SyscallN(mfMethodAddr(obj, mfVtIdxRelease), uintptr(obj))
}

func mfCheckProcs() error {
	for _, p := range []*windows.LazyProc{
		procCoInitializeEx,
		procCoUninitialize,
		procCreateStreamOnHGlobal,
		procPropVariantClear,
		procMFStartup,
		procMFShutdown,
		procMFCreateMFByteStreamOnStream,
		procMFCreateMediaType,
		procMFCreateSourceReaderByStream,
	} {
		if err := p.Find(); err != nil {
			return fmt.Errorf("windows media foundation proc unavailable: %w", err)
		}
	}
	return nil
}

type mfCmdKind int

const (
	mfCmdRead mfCmdKind = iota
	mfCmdSeek
	mfCmdClose
)

type mfReadResult struct {
	data []byte
	sr   int
	ch   int
	bps  int
	eof  bool
	err  error
}

type mfCmd struct {
	kind   mfCmdKind
	seekNS int64
	readCh chan mfReadResult
	errCh  chan error
}

type mfInitResult struct {
	sr           int
	ch           int
	bps          int
	totalSamples int
	err          error
}

type mfStreamer struct {
	cmdCh        chan mfCmd
	done         chan struct{}
	closeFn      func() error
	sr           int
	ch           int
	bps          int
	totalSamples int
	pos          int
	buf          []byte
	bufOff       int
	eof          bool
	err          error
	closeOnce    sync.Once
	closeErr     error
}

func decodePlatformFallback(formatKind string, data []byte, closeFn func() error) (beep.StreamSeekCloser, beep.Format, error) {
	if len(data) == 0 {
		return nil, beep.Format{}, errors.New("empty media payload")
	}
	if int64(len(data)) > math.MaxUint32 {
		return nil, beep.Format{}, fmt.Errorf("media payload too large for SHCreateMemStream: %d", len(data))
	}
	if err := mfCheckProcs(); err != nil {
		return nil, beep.Format{}, err
	}

	initCh := make(chan mfInitResult, 1)
	cmdCh := make(chan mfCmd)
	done := make(chan struct{})

	go mfWorker(formatKind, data, initCh, cmdCh, done)

	initRes := <-initCh
	if initRes.err != nil {
		<-done
		return nil, beep.Format{}, initRes.err
	}

	s := &mfStreamer{
		cmdCh:        cmdCh,
		done:         done,
		closeFn:      closeFn,
		sr:           initRes.sr,
		ch:           initRes.ch,
		bps:          initRes.bps,
		totalSamples: initRes.totalSamples,
	}
	format := beep.Format{
		SampleRate:  beep.SampleRate(initRes.sr),
		NumChannels: 2,
		Precision:   2,
	}
	return s, format, nil
}

func mfWorker(formatKind string, data []byte, initCh chan<- mfInitResult, cmdCh <-chan mfCmd, done chan<- struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(done)

	hr, _, _ := procCoInitializeEx.Call(0, 0)
	coInitOK := uint32(hr) == uint32(windows.S_OK) || uint32(hr) == uint32(mfSFalse)
	if coInitOK {
		defer procCoUninitialize.Call()
	}

	hr, _, _ = procMFStartup.Call(uintptr(mfVersion), 0)
	if uint32(hr) != uint32(windows.S_OK) {
		initCh <- mfInitResult{err: hresultError{op: "MFStartup", code: uint32(hr)}}
		return
	}
	defer procMFShutdown.Call()

	istream, bytestream, reader, err := mfOpenSourceReader(data, formatKind)
	if err != nil {
		initCh <- mfInitResult{err: err}
		return
	}
	defer mfRelease(istream)
	defer mfRelease(bytestream)
	defer mfRelease(reader)

	_, _, _ = syscall.SyscallN(mfMethodAddr(reader, mfReaderVtIdxSetStreamSelection), uintptr(reader), uintptr(mfSourceReaderAllStreams), 0)
	hr, _, _ = syscall.SyscallN(mfMethodAddr(reader, mfReaderVtIdxSetStreamSelection), uintptr(reader), uintptr(mfSourceReaderFirstAudioStream), 1)
	if uint32(hr) != uint32(windows.S_OK) {
		initCh <- mfInitResult{err: hresultError{op: "IMFSourceReader::SetStreamSelection", code: uint32(hr)}}
		return
	}

	if err := mfConfigurePCMOutput(reader, true); err != nil {
		if err2 := mfConfigurePCMOutput(reader, false); err2 != nil {
			initCh <- mfInitResult{err: err2}
			return
		}
	}

	sr, ch, bps, err := mfQueryPCMFormat(reader)
	if err != nil {
		initCh <- mfInitResult{err: err}
		return
	}

	var totalSamples int
	var pv mfPropVariant
	hrDur, _, _ := syscall.SyscallN(
		mfMethodAddr(reader, mfReaderVtIdxGetPresentationAttribute),
		uintptr(reader),
		uintptr(mfSourceReaderMediaSource),
		uintptr(unsafe.Pointer(&mfPDDuration)),
		uintptr(unsafe.Pointer(&pv)),
	)
	if uint32(hrDur) == uint32(windows.S_OK) {
		if pv.vt == mfVtUI8 || pv.vt == mfVtI8 {
			totalSamples = int(math.Round(float64(pv.val) / 1e7 * float64(sr)))
		}
		_, _, _ = procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
	}

	initCh <- mfInitResult{
		sr:           sr,
		ch:           ch,
		bps:          bps,
		totalSamples: totalSamples,
	}

	for cmd := range cmdCh {
		switch cmd.kind {
		case mfCmdRead:
			res := mfReadNextPCM(reader, sr, ch, bps)
			if res.sr > 0 && res.ch > 0 && res.bps > 0 {
				sr, ch, bps = res.sr, res.ch, res.bps
			}
			cmd.readCh <- res
		case mfCmdSeek:
			_, _, _ = syscall.SyscallN(
				mfMethodAddr(reader, mfReaderVtIdxFlush),
				uintptr(reader),
				uintptr(mfSourceReaderFirstAudioStream),
			)
			pvSeek := mfPropVariant{
				vt:  mfVtI8,
				val: uint64(cmd.seekNS),
			}
			hrSeek, _, _ := syscall.SyscallN(
				mfMethodAddr(reader, mfReaderVtIdxSetCurrentPosition),
				uintptr(reader),
				uintptr(unsafe.Pointer(&mfGuidNull)),
				uintptr(unsafe.Pointer(&pvSeek)),
			)
			runtime.KeepAlive(pvSeek)
			if uint32(hrSeek) != uint32(windows.S_OK) {
				cmd.errCh <- hresultError{op: "IMFSourceReader::SetCurrentPosition", code: uint32(hrSeek)}
			} else {
				cmd.errCh <- nil
			}
		case mfCmdClose:
			return
		}
	}
}

func mfCreateMemoryIStream(data []byte) (unsafe.Pointer, error) {
	var istream unsafe.Pointer
	hr, _, _ := procCreateStreamOnHGlobal.Call(0, 1, uintptr(unsafe.Pointer(&istream)))
	if uint32(hr) != uint32(windows.S_OK) || istream == nil {
		return nil, hresultError{op: "CreateStreamOnHGlobal", code: uint32(hr)}
	}
	for off := 0; off < len(data); {
		var written uint32
		chunk := len(data) - off
		hrW, _, _ := syscall.SyscallN(
			mfMethodAddr(istream, mfStreamVtIdxWrite),
			uintptr(istream),
			uintptr(unsafe.Pointer(&data[off])),
			uintptr(uint32(chunk)),
			uintptr(unsafe.Pointer(&written)),
		)
		runtime.KeepAlive(data)
		if uint32(hrW) != uint32(windows.S_OK) || written == 0 {
			mfRelease(istream)
			return nil, hresultError{op: "IStream::Write", code: uint32(hrW)}
		}
		off += int(written)
	}
	var hrSeek uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		hrSeek, _, _ = syscall.SyscallN(mfMethodAddr(istream, mfStreamVtIdxSeek), uintptr(istream), 0, 0, 0)
	} else {
		hrSeek, _, _ = syscall.SyscallN(mfMethodAddr(istream, mfStreamVtIdxSeek), uintptr(istream), 0, 0, 0, 0)
	}
	if uint32(hrSeek) != uint32(windows.S_OK) {
		mfRelease(istream)
		return nil, hresultError{op: "IStream::Seek", code: uint32(hrSeek)}
	}
	return istream, nil
}

func mfOpenSourceReaderWithHint(data []byte, formatKind string) (unsafe.Pointer, unsafe.Pointer, unsafe.Pointer, error) {
	istream, err := mfCreateMemoryIStream(data)
	if err != nil {
		return nil, nil, nil, err
	}

	var bytestream unsafe.Pointer
	hr, _, _ := procMFCreateMFByteStreamOnStream.Call(uintptr(istream), uintptr(unsafe.Pointer(&bytestream)))
	if uint32(hr) != uint32(windows.S_OK) || bytestream == nil {
		mfRelease(istream)
		return nil, nil, nil, hresultError{op: "MFCreateMFByteStreamOnStream", code: uint32(hr)}
	}

	if formatKind != "" {
		var attrs unsafe.Pointer
		hrQI, _, _ := syscall.SyscallN(
			mfMethodAddr(bytestream, mfVtIdxQueryInterface),
			uintptr(bytestream),
			uintptr(unsafe.Pointer(&mfIidIMFAttributes)),
			uintptr(unsafe.Pointer(&attrs)),
		)
		if uint32(hrQI) == uint32(windows.S_OK) && attrs != nil {
			if nameUTF16, convErr := windows.UTF16PtrFromString("track." + formatKind); convErr == nil {
				_, _, _ = syscall.SyscallN(
					mfMethodAddr(attrs, mfAttrVtIdxSetString),
					uintptr(attrs),
					uintptr(unsafe.Pointer(&mfBytestreamOriginName)),
					uintptr(unsafe.Pointer(nameUTF16)),
				)
				runtime.KeepAlive(nameUTF16)
			}
			mfRelease(attrs)
		}
	}

	var reader unsafe.Pointer
	hr, _, _ = procMFCreateSourceReaderByStream.Call(uintptr(bytestream), 0, uintptr(unsafe.Pointer(&reader)))
	if uint32(hr) != uint32(windows.S_OK) || reader == nil {
		mfRelease(bytestream)
		mfRelease(istream)
		return nil, nil, nil, hresultError{op: "MFCreateSourceReaderFromByteStream", code: uint32(hr)}
	}
	return istream, bytestream, reader, nil
}

func mfOpenSourceReader(data []byte, formatKind string) (unsafe.Pointer, unsafe.Pointer, unsafe.Pointer, error) {
	is, bs, rd, err := mfOpenSourceReaderWithHint(data, formatKind)
	if err == nil {
		return is, bs, rd, nil
	}
	if formatKind == "" {
		return nil, nil, nil, err
	}
	is2, bs2, rd2, err2 := mfOpenSourceReaderWithHint(data, "")
	if err2 == nil {
		return is2, bs2, rd2, nil
	}
	return nil, nil, nil, err
}

func mfConfigurePCMOutput(reader unsafe.Pointer, withBPS16 bool) error {
	var mt unsafe.Pointer
	hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt)))
	if uint32(hr) != uint32(windows.S_OK) || mt == nil {
		return hresultError{op: "MFCreateMediaType", code: uint32(hr)}
	}
	defer mfRelease(mt)

	hr, _, _ = syscall.SyscallN(
		mfMethodAddr(mt, mfAttrVtIdxSetGUID),
		uintptr(mt),
		uintptr(unsafe.Pointer(&mfMTMajorType)),
		uintptr(unsafe.Pointer(&mfMediaTypeAudio)),
	)
	if uint32(hr) != uint32(windows.S_OK) {
		return hresultError{op: "IMFMediaType::SetGUID(MajorType)", code: uint32(hr)}
	}
	hr, _, _ = syscall.SyscallN(
		mfMethodAddr(mt, mfAttrVtIdxSetGUID),
		uintptr(mt),
		uintptr(unsafe.Pointer(&mfMTSubtype)),
		uintptr(unsafe.Pointer(&mfAudioFormatPCM)),
	)
	if uint32(hr) != uint32(windows.S_OK) {
		return hresultError{op: "IMFMediaType::SetGUID(Subtype)", code: uint32(hr)}
	}
	if withBPS16 {
		hr, _, _ = syscall.SyscallN(
			mfMethodAddr(mt, mfAttrVtIdxSetUINT32),
			uintptr(mt),
			uintptr(unsafe.Pointer(&mfMTAudioBitsPerSample)),
			16,
		)
		if uint32(hr) != uint32(windows.S_OK) {
			return hresultError{op: "IMFMediaType::SetUINT32(BitsPerSample)", code: uint32(hr)}
		}
	}

	hr, _, _ = syscall.SyscallN(
		mfMethodAddr(reader, mfReaderVtIdxSetCurrentMediaType),
		uintptr(reader),
		uintptr(mfSourceReaderFirstAudioStream),
		0,
		uintptr(mt),
	)
	if uint32(hr) != uint32(windows.S_OK) {
		return hresultError{op: "IMFSourceReader::SetCurrentMediaType", code: uint32(hr)}
	}
	return nil
}

func mfQueryPCMFormat(reader unsafe.Pointer) (sr, ch, bps int, err error) {
	var curMT unsafe.Pointer
	hr, _, _ := syscall.SyscallN(
		mfMethodAddr(reader, mfReaderVtIdxGetCurrentMediaType),
		uintptr(reader),
		uintptr(mfSourceReaderFirstAudioStream),
		uintptr(unsafe.Pointer(&curMT)),
	)
	if uint32(hr) != uint32(windows.S_OK) || curMT == nil {
		return 0, 0, 0, hresultError{op: "IMFSourceReader::GetCurrentMediaType", code: uint32(hr)}
	}
	defer mfRelease(curMT)

	var srU32, chU32, bpsU32 uint32
	hr, _, _ = syscall.SyscallN(
		mfMethodAddr(curMT, mfAttrVtIdxGetUINT32),
		uintptr(curMT),
		uintptr(unsafe.Pointer(&mfMTAudioSamplesPerSecond)),
		uintptr(unsafe.Pointer(&srU32)),
	)
	if uint32(hr) != uint32(windows.S_OK) {
		return 0, 0, 0, hresultError{op: "IMFMediaType::GetUINT32(SampleRate)", code: uint32(hr)}
	}
	hr, _, _ = syscall.SyscallN(
		mfMethodAddr(curMT, mfAttrVtIdxGetUINT32),
		uintptr(curMT),
		uintptr(unsafe.Pointer(&mfMTAudioNumChannels)),
		uintptr(unsafe.Pointer(&chU32)),
	)
	if uint32(hr) != uint32(windows.S_OK) {
		return 0, 0, 0, hresultError{op: "IMFMediaType::GetUINT32(Channels)", code: uint32(hr)}
	}
	hr, _, _ = syscall.SyscallN(
		mfMethodAddr(curMT, mfAttrVtIdxGetUINT32),
		uintptr(curMT),
		uintptr(unsafe.Pointer(&mfMTAudioBitsPerSample)),
		uintptr(unsafe.Pointer(&bpsU32)),
	)
	if uint32(hr) != uint32(windows.S_OK) {
		return 0, 0, 0, hresultError{op: "IMFMediaType::GetUINT32(BitsPerSample)", code: uint32(hr)}
	}

	sr, ch, bps = int(srU32), int(chU32), int(bpsU32)
	if sr <= 0 || ch <= 0 || (bps != 16 && bps != 24 && bps != 32) {
		return 0, 0, 0, fmt.Errorf("unsupported PCM output format: sr=%d ch=%d bps=%d", sr, ch, bps)
	}
	return sr, ch, bps, nil
}

func mfReadNextPCM(reader unsafe.Pointer, sr, ch, bps int) mfReadResult {
	for {
		var (
			streamIdx uint32
			flags     uint32
			ts        int64
			sample    unsafe.Pointer
		)
		hr, _, _ := syscall.SyscallN(
			mfMethodAddr(reader, mfReaderVtIdxReadSample),
			uintptr(reader),
			uintptr(mfSourceReaderFirstAudioStream),
			0,
			uintptr(unsafe.Pointer(&streamIdx)),
			uintptr(unsafe.Pointer(&flags)),
			uintptr(unsafe.Pointer(&ts)),
			uintptr(unsafe.Pointer(&sample)),
		)
		if uint32(hr) != uint32(windows.S_OK) {
			if sample != nil {
				mfRelease(sample)
			}
			return mfReadResult{err: hresultError{op: "IMFSourceReader::ReadSample", code: uint32(hr)}}
		}
		if flags&mfSourceReaderfCurrentMediaTypeChg != 0 {
			if nsr, nch, nbps, qerr := mfQueryPCMFormat(reader); qerr == nil {
				sr, ch, bps = nsr, nch, nbps
			}
		}
		if sample == nil {
			if flags&mfSourceReaderfEndOfStream != 0 {
				return mfReadResult{sr: sr, ch: ch, bps: bps, eof: true}
			}
			continue
		}

		var buf unsafe.Pointer
		hrBuf, _, _ := syscall.SyscallN(
			mfMethodAddr(sample, mfSampleVtIdxConvertToContiguousBuffer),
			uintptr(sample),
			uintptr(unsafe.Pointer(&buf)),
		)
		mfRelease(sample)
		if uint32(hrBuf) != uint32(windows.S_OK) || buf == nil {
			return mfReadResult{err: hresultError{op: "IMFSample::ConvertToContiguousBuffer", code: uint32(hrBuf)}}
		}

		var (
			dataPtr unsafe.Pointer
			maxLen  uint32
			curLen  uint32
		)
		hrLock, _, _ := syscall.SyscallN(
			mfMethodAddr(buf, mfBufferVtIdxLock),
			uintptr(buf),
			uintptr(unsafe.Pointer(&dataPtr)),
			uintptr(unsafe.Pointer(&maxLen)),
			uintptr(unsafe.Pointer(&curLen)),
		)
		if uint32(hrLock) != uint32(windows.S_OK) {
			mfRelease(buf)
			return mfReadResult{err: hresultError{op: "IMFMediaBuffer::Lock", code: uint32(hrLock)}}
		}

		var out []byte
		if curLen > 0 && dataPtr != nil {
			out = make([]byte, int(curLen))
			copy(out, unsafe.Slice((*byte)(dataPtr), int(curLen)))
		}
		_, _, _ = syscall.SyscallN(mfMethodAddr(buf, mfBufferVtIdxUnlock), uintptr(buf))
		mfRelease(buf)

		eof := (flags & mfSourceReaderfEndOfStream) != 0
		if len(out) > 0 || eof {
			return mfReadResult{
				data: out,
				sr:   sr,
				ch:   ch,
				bps:  bps,
				eof:  eof,
			}
		}
	}
}

func (m *mfStreamer) fetchPacket() bool {
	if m.eof || m.err != nil {
		return false
	}
	replyCh := make(chan mfReadResult, 1)
	select {
	case m.cmdCh <- mfCmd{kind: mfCmdRead, readCh: replyCh}:
	case <-m.done:
		m.eof = true
		return false
	}

	var res mfReadResult
	select {
	case res = <-replyCh:
	case <-m.done:
		m.eof = true
		return false
	}
	if res.err != nil {
		m.err = res.err
		return false
	}
	if res.sr > 0 && res.ch > 0 && res.bps > 0 {
		m.sr, m.ch, m.bps = res.sr, res.ch, res.bps
	}
	if len(res.data) > 0 {
		rem := len(m.buf) - m.bufOff
		if rem > 0 {
			copy(m.buf[:rem], m.buf[m.bufOff:])
			m.buf = append(m.buf[:rem], res.data...)
		} else {
			m.buf = res.data
		}
		m.bufOff = 0
	}
	if res.eof {
		m.eof = true
	}
	return len(m.buf)-m.bufOff > 0
}

func (m *mfStreamer) Stream(samples [][2]float64) (int, bool) {
	if len(samples) == 0 {
		return 0, !m.eof && m.err == nil
	}
	n := 0
	for n < len(samples) {
		bytesPerSample := m.bps / 8
		frameBytes := m.ch * bytesPerSample
		if frameBytes <= 0 {
			m.err = errors.New("invalid PCM frame geometry")
			break
		}
		for len(m.buf)-m.bufOff < frameBytes {
			if !m.fetchPacket() {
				break
			}
		}
		availFrames := (len(m.buf) - m.bufOff) / frameBytes
		if availFrames == 0 {
			break
		}
		need := len(samples) - n
		if availFrames > need {
			availFrames = need
		}
		for i := 0; i < availFrames; i++ {
			off := m.bufOff + i*frameBytes
			var left, right float64
			left = decodePCMSample(m.buf[off:], m.bps)
			if m.ch >= 2 {
				right = decodePCMSample(m.buf[off+bytesPerSample:], m.bps)
			} else {
				right = left
			}
			samples[n+i][0] = left
			samples[n+i][1] = right
		}
		m.bufOff += availFrames * frameBytes
		if m.bufOff == len(m.buf) {
			m.buf = m.buf[:0]
			m.bufOff = 0
		}
		n += availFrames
	}
	m.pos += n
	if m.pos > m.totalSamples {
		m.totalSamples = m.pos
	}
	if n == 0 {
		return 0, false
	}
	return n, true
}

func decodePCMSample(b []byte, bps int) float64 {
	switch bps {
	case 16:
		v := int16(uint16(b[0]) | (uint16(b[1]) << 8))
		return float64(v) / 32768.0
	case 24:
		u := uint32(b[0]) | (uint32(b[1]) << 8) | (uint32(b[2]) << 16)
		if u&0x800000 != 0 {
			u |= 0xFF000000
		}
		return float64(int32(u)) / 8388608.0
	case 32:
		v := int32(uint32(b[0]) | (uint32(b[1]) << 8) | (uint32(b[2]) << 16) | (uint32(b[3]) << 24))
		return float64(v) / 2147483648.0
	default:
		return 0
	}
}

func (m *mfStreamer) Seek(p int) error {
	if p < 0 {
		return fmt.Errorf("negative seek sample position: %d", p)
	}
	if m.totalSamples > 0 && p > m.totalSamples {
		return fmt.Errorf("seek sample position %d out of range [0,%d]", p, m.totalSamples)
	}
	seekNS := int64(0)
	if m.sr > 0 {
		seekNS = int64(math.Round(float64(p) / float64(m.sr) * 1e7))
	}
	errCh := make(chan error, 1)
	select {
	case m.cmdCh <- mfCmd{kind: mfCmdSeek, seekNS: seekNS, errCh: errCh}:
	case <-m.done:
		return errors.New("media foundation decoder closed")
	}
	select {
	case err := <-errCh:
		if err != nil {
			return err
		}
	case <-m.done:
		return errors.New("media foundation decoder closed")
	}
	m.buf = m.buf[:0]
	m.bufOff = 0
	m.eof = false
	m.err = nil
	m.pos = p
	return nil
}

func (m *mfStreamer) Len() int {
	return m.totalSamples
}

func (m *mfStreamer) Position() int {
	return m.pos
}

func (m *mfStreamer) Err() error {
	return m.err
}

func (m *mfStreamer) Close() error {
	m.closeOnce.Do(func() {
		select {
		case m.cmdCh <- mfCmd{kind: mfCmdClose}:
		case <-m.done:
		}
		<-m.done
		if m.closeFn != nil {
			m.closeErr = m.closeFn()
		}
	})
	return m.closeErr
}
