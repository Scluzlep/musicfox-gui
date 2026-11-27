package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/ui"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

func main() {
	win32.EnableDPIAwareness()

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

	deadline := time.Now().Add(5 * time.Second)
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
