package player

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const (
	bassVersionExpected = 0x204

	// Error codes from official c/bass.h (BASS 2.4).
	bassErrOK       = 0
	bassErrMem      = 1
	bassErrFileOpen = 2
	bassErrDriver   = 3
	bassErrHandle   = 5
	bassErrFormat   = 6
	bassErrPosition = 7
	bassErrInit     = 8
	bassErrStart    = 9
	bassErrReinit   = 11
	bassErrAlready  = 14
	bassErrNotAudio = 17
	bassErrDevice   = 23
	bassErrNotAvail = 37
	bassErrFileForm = 41
	bassErrCodec    = 44
	bassErrEnded    = 45
	bassErrBusy     = 46

	// Config options from official c/bass.h.
	bassConfigBuffer          = 0
	bassConfigUpdatePeriod    = 1
	bassConfigFloatDSP        = 9
	bassConfigNetBuffer       = 12
	bassConfigNetPrebuf       = 15
	bassConfigUpdateThreads   = 24
	bassConfigDevBuffer       = 27
	bassConfigDevDefault      = 36
	bassConfigAsyncFileBuffer = 45
	bassConfigDevNonStop      = 50
	bassConfigNetPrebufWait   = 60
	bassConfigWASAPIPersist   = 65
	bassConfigAndroidAAudio   = 67

	// Device flags from official c/bass.h.
	bassDeviceEnabled = 1
	bassDeviceDefault = 2
	bassDeviceInit    = 4

	// Filetypes from official c/bass.h (BASS 2.4.18+).
	bassFileName = 0
	bassFileMem  = 1

	// Stream & sample flags from official c/bass.h.
	bassSampleFloat    = 0x100
	bassStreamPrescan  = 0x20000
	bassStreamAutoFree = 0x40000
	bassStreamDecode   = 0x200000
	bassAsyncFile      = 0x40000000
	bassUnicode        = 0x80000000

	// User file modes from official c/bass.h.
	streamFileNoBuffer   = 0
	streamFileBuffer     = 1
	streamFileBufferPush = 2

	// Sync types from official c/bass.h.
	bassSyncEnd     = 2
	bassSyncStall   = 6
	bassSyncDevFail = 14
	bassSyncMixtime = 0x40000000
	bassSyncOneTime = 0x80000000

	// Channel active states from official c/bass.h.
	bassActiveStopped      = 0
	bassActivePlaying      = 1
	bassActiveStalled      = 2
	bassActivePaused       = 3
	bassActivePausedDevice = 4

	// Channel attributes from official c/bass.h.
	bassAttribFreq   = 1
	bassAttribVol    = 2
	bassAttribBuffer = 13
	bassAttribVolDSP = 19

	// Position modes from official c/bass.h.
	bassPosByte  = 0
	bassPosFlush = 0x1000000

	// Native reserve settings.
	bassDefaultFreqHz      = 44100
	bassBufferMS           = 2000
	bassUpdatePeriodMS     = 50
	bassUpdateThreads      = 1
	bassDevBufferMS        = 100
	bassAsyncFileBufBytes  = 256 * 1024
	bassNetBufferMS        = 5000
	bassNetPrebufPercent   = 15
	bassNetPrebufWaitState = 0
)

var (
	errBassUnavailable = errors.New("bass audio library unavailable")
	errBassFLACMissing = errors.New("bassflac plugin unavailable")
)

type bassError struct {
	op   string
	code int
}

func (e *bassError) Error() string {
	return e.op + ": bass error " + itoaSmall(e.code)
}

func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func bassErrorCode(err error) (int, bool) {
	var be *bassError
	if errors.As(err, &be) {
		return be.code, true
	}
	return 0, false
}

type bassDeviceInfo struct {
	Name   string
	Driver string
	Flags  uint32
}

type bassChannelInfo struct {
	Freq    uint32
	Chans   uint32
	Flags   uint32
	CType   uint32
	OrigRes uint32
}

type bassAPI interface {
	Load() error
	Available() bool
	HasFLACPlugin() bool
	Close()

	InitDevice(device int, freq uint32) (int, error)
	FreeDevice(device int)
	SetDevice(device int) error
	GetDeviceInfo(device uint32) (bassDeviceInfo, bool)

	CreateFileStream(device int, path string, offset, length uint64, flags uint32) (uint32, error)
	CreateProgressiveStream(device int, pf *progressiveFile, baseOffset uint64, flags uint32) (handle uint32, abortIO func(), cleanup func(), err error)
	StreamFree(handle uint32)

	ChannelPlay(handle uint32, restart bool) error
	ChannelPause(handle uint32) error
	ChannelStop(handle uint32) error
	ChannelIsActive(handle uint32) uint32
	ChannelGetInfo(handle uint32) (bassChannelInfo, error)
	ChannelGetLength(handle uint32) (uint64, error)
	ChannelGetPosition(handle uint32) (uint64, error)
	ChannelSetPosition(handle uint32, pos uint64, mode uint32) error
	ChannelBytes2Seconds(handle uint32, pos uint64) float64
	ChannelSeconds2Bytes(handle uint32, sec float64) uint64
	ChannelSetAttribute(handle uint32, attrib uint32, val float32) error
	ChannelGetAttribute(handle uint32, attrib uint32) (float32, error)
	ChannelSetDevice(handle uint32, device uint32) error
	ChannelGetData(handle uint32, dst []byte) (int, error)

	AttachLoudness(handle uint32, enabled bool, linearGain float64) (update func(enabled bool, linearGain float64), detach func())
	SetSyncCallbacks(handle uint32, onEnd func(), onDevFail func()) (detach func())
}

var isWindowsPlatform = func() bool {
	return runtime.GOOS == "windows"
}

var (
	bassLibOverrideMu      sync.RWMutex
	bassTestLibDirOverride string
)

// setBassTestLibDirOverride redirects private app-local BASS lookup for tests only.
func setBassTestLibDirOverride(dir string) {
	bassLibOverrideMu.Lock()
	bassTestLibDirOverride = strings.TrimSpace(dir)
	bassLibOverrideMu.Unlock()
}

func getBassTestLibDirOverride() string {
	bassLibOverrideMu.RLock()
	d := bassTestLibDirOverride
	bassLibOverrideMu.RUnlock()
	return d
}

func isRegularFile(p string) bool {
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode().IsRegular()
}

// findAppLocalBassLibs resolves private app-local BASS and optional BASSFLAC library paths.
// It never searches PATH, LD_LIBRARY_PATH, DYLD_LIBRARY_PATH, CWD, or global /usr/lib.
func findAppLocalBassLibs(exePath, libName, flacName string) (bassPath, flacPath string) {
	var dirs []string
	if override := getBassTestLibDirOverride(); override != "" {
		dirs = []string{override}
	} else {
		if strings.TrimSpace(exePath) == "" {
			if exe, err := os.Executable(); err == nil {
				if real, rerr := filepath.EvalSymlinks(exe); rerr == nil && real != "" {
					exe = real
				}
				exePath = exe
			}
		}
		if exePath == "" {
			return "", ""
		}
		exeDir := filepath.Clean(filepath.Dir(exePath))
		switch runtime.GOOS {
		case "darwin":
			dirs = []string{
				filepath.Clean(filepath.Join(exeDir, "..", "Frameworks")),
				filepath.Join(exeDir, "lib"),
				exeDir,
			}
		case "linux":
			dirs = []string{
				filepath.Join(exeDir, "lib"),
				exeDir,
			}
			if exeDir == "/usr/bin" {
				dirs = append(dirs, "/usr/lib/musicfox")
			}
		case "windows":
			dirs = []string{
				filepath.Join(exeDir, "lib"),
				exeDir,
			}
		default:
			return "", ""
		}
	}

	for _, dir := range dirs {
		cand := filepath.Join(dir, libName)
		if isRegularFile(cand) {
			if abs, err := filepath.Abs(cand); err == nil {
				bassPath = abs
			} else {
				bassPath = cand
			}
			flacCand := filepath.Join(dir, flacName)
			if isRegularFile(flacCand) {
				if absF, err := filepath.Abs(flacCand); err == nil {
					flacPath = absF
				} else {
					flacPath = flacCand
				}
			}
			return bassPath, flacPath
		}
	}
	return "", ""
}

func bassSupportedFormat(formatKind string) bool {
	switch formatKind {
	case "flac", "mp3", "ogg", "wav":
		return true
	case "m4a", "aac":
		// OS codecs handle AAC/M4A on macOS (CoreAudio) and Windows (Media Foundation).
		return runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	default:
		return false
	}
}

func bassVolumeToLinear(v float64) float32 {
	if v <= 0.001 {
		return 0
	}
	if v > 1 {
		v = 1
	}
	// Matches legacy volumeToGain (Base=2, log2(v)*1.5 -> linear v^1.5).
	g := math.Pow(v, 1.5)
	if g < 0 {
		return 0
	}
	if g > 1 {
		return 1
	}
	return float32(g)
}
