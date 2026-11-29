package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/ui"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

func main() {
	debug.SetMemoryLimit(160 << 20)
	debug.SetGCPercent(85)

	win32.EnableDPIAwareness()
	win32.SetAppUserModelID(win32.AppUserModelID)

	cfg := config.LoadConfig()
	if cfg.DisableHWAccel {
		_ = os.Setenv("MUSICFOX_RENDERER", "software")
	}
	if cfg.ProxyMode != "system" {
		_ = os.Setenv("MUSICFOX_PROXY_MODE", "direct")
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			_ = os.Unsetenv(k)
		}
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.Proxy = nil
		}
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
	corePath := filepath.Join(filepath.Dir(exe), "musicfox-core.exe")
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
