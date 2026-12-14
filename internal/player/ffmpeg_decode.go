package player

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/wav"
)

type tempCleanupStreamer struct {
	beep.StreamSeekCloser
	wavFile   *os.File
	wavPath   string
	closeFn   func() error
	closeOnce sync.Once
	closeErr  error
}

func (t *tempCleanupStreamer) Close() error {
	t.closeOnce.Do(func() {
		var firstErr error
		if t.StreamSeekCloser != nil {
			if err := t.StreamSeekCloser.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if t.wavFile != nil {
			if err := t.wavFile.Close(); err != nil && !errors.Is(err, os.ErrClosed) && firstErr == nil {
				firstErr = err
			}
		}
		if t.wavPath != "" {
			_ = os.Remove(t.wavPath)
		}
		if t.closeFn != nil {
			if err := t.closeFn(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		t.closeErr = firstErr
	})
	return t.closeErr
}

func sanitizeExtHint(formatKind string) string {
	ext := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(formatKind, ".")))
	switch ext {
	case "wma", "asf", "opus", "ape", "ogg", "mp3", "flac", "wav", "m4a", "aac":
		return ext
	default:
		return "bin"
	}
}

func decodeFFmpegFallback(formatKind string, data []byte, closeFn func() error) (beep.StreamSeekCloser, beep.Format, error) {
	if len(data) == 0 {
		return nil, beep.Format{}, errors.New("empty audio payload")
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("ffmpeg unavailable: %w", err)
	}

	inFile, err := os.CreateTemp("", "mf_in_*."+sanitizeExtHint(formatKind))
	if err != nil {
		return nil, beep.Format{}, err
	}
	inPath := inFile.Name()
	defer os.Remove(inPath)

	if _, werr := inFile.Write(data); werr != nil {
		_ = inFile.Close()
		return nil, beep.Format{}, werr
	}
	if cerr := inFile.Close(); cerr != nil {
		return nil, beep.Format{}, cerr
	}

	outPath := inPath + ".wav"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(
		ctx,
		ffmpegPath,
		"-hide_banner",
		"-loglevel", "error",
		"-y",
		"-i", inPath,
		"-vn",
		"-acodec", "pcm_s16le",
		"-f", "wav",
		outPath,
	)
	cmd.Stderr = &stderr
	configureFFmpegCmd(cmd)
	if runErr := cmd.Run(); runErr != nil {
		_ = os.Remove(outPath)
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, beep.Format{}, fmt.Errorf("ffmpeg decode failed: %w: %s", runErr, msg)
		}
		return nil, beep.Format{}, fmt.Errorf("ffmpeg decode failed: %w", runErr)
	}

	outFile, err := os.Open(outPath)
	if err != nil {
		_ = os.Remove(outPath)
		return nil, beep.Format{}, err
	}
	decoded, fmtInfo, decErr := wav.Decode(outFile)
	if decErr != nil {
		_ = outFile.Close()
		_ = os.Remove(outPath)
		return nil, beep.Format{}, decErr
	}

	return &tempCleanupStreamer{
		StreamSeekCloser: decoded,
		wavFile:          outFile,
		wavPath:          outPath,
		closeFn:          closeFn,
	}, fmtInfo, nil
}
