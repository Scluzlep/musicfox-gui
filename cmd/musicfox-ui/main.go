package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/ui"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

func main() {
	debug.SetGCPercent(600)
	debug.SetMemoryLimit(384 << 20) // 384 MiB safety ceiling without GC mark-assist thrashing

	win32.EnableDPIAwareness()
	win32.SetAppUserModelID(win32.AppUserModelID)

	cfg := config.LoadConfig()
	if cfg.DisableHWAccel {
		_ = os.Setenv("MUSICFOX_RENDERER", "software")
		if runtime.GOOS == "linux" {
			_ = os.Setenv("LIBGL_ALWAYS_SOFTWARE", "1")
		}
	}
	if runtime.GOOS == "darwin" && !cfg.DisableHWAccel {
		// Restarting the UI inherits the previous process's software override.
		_ = os.Unsetenv("MUSICFOX_RENDERER")
	}
	if cfg.ProxyMode != "system" {
		_ = os.Setenv("MUSICFOX_PROXY_MODE", "direct")
	} else {
		_ = os.Setenv("MUSICFOX_PROXY_MODE", "system")
	}

	client := ensureCoreRunning()
	if client == nil {
		os.Exit(1)
	}
	ui.Run(client)
}

func ensureCoreRunning() *protocol.Client {
	if c, err := protocol.NewClientFromDaemonFile(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		err := c.Ping(ctx)
		cancel()
		if err == nil {
			return c
		}
	}

	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	coreName := "musicfox-core"
	if runtime.GOOS == "windows" {
		coreName += ".exe"
	}
	corePath := filepath.Join(filepath.Dir(exe), coreName)
	proc, err := win32.StartDetached(corePath)
	if err != nil {
		return nil
	}
	_ = proc.Release()

	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(120 * time.Millisecond)
		c, err := protocol.NewClientFromDaemonFile()
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		err = c.Ping(ctx)
		cancel()
		if err == nil {
			return c
		}
	}
	return nil
}
