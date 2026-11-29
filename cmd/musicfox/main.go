package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

func main() {
	win32.EnableDPIAwareness()
	win32.SetAppUserModelID(win32.AppUserModelID)

	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	dir := filepath.Dir(exe)
	corePath := filepath.Join(dir, "musicfox-core.exe")
	uiPath := filepath.Join(dir, "musicfox-ui.exe")

	coreAlive := false
	isAdmin := false
	oldPID := 0
	if info, err := config.LoadDaemonInfo(); err == nil {
		oldPID = info.PID
		c := protocol.NewClient(info.Addr, info.Token)
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		snap, err := c.State(ctx)
		cancel()
		if err == nil {
			coreAlive = true
			isAdmin = snap.IsAdmin
		}
	}

	if coreAlive && isAdmin {
		focusOrStartUI(uiPath)
		return
	}

	var args []string
	requireNewPID := 0
	if coreAlive && !isAdmin {
		args = []string{"--elevated-relaunch"}
		requireNewPID = oldPID
	}

	proc, err := win32.StartDetached(corePath, args...)
	if err != nil {
		os.Exit(1)
	}
	_ = proc.Release()

	_ = waitCoreReady(requireNewPID, 12*time.Second)
	focusOrStartUI(uiPath)
}

func waitCoreReady(avoidPID int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(120 * time.Millisecond)
		info, err := config.LoadDaemonInfo()
		if err != nil {
			continue
		}
		if avoidPID > 0 && info.PID == avoidPID {
			continue
		}
		c := protocol.NewClient(info.Addr, info.Token)
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		err = c.Ping(ctx)
		cancel()
		if err == nil {
			return true
		}
	}
	return false
}

func focusOrStartUI(uiPath string) {
	if win32.FocusWindowByTitle("MusicFox") {
		return
	}
	win32.AllowForeground()
	proc, err := win32.StartGUIProcess(uiPath)
	if err != nil {
		os.Exit(1)
	}
	_ = proc.Release()
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(80 * time.Millisecond)
		if win32.FocusWindowByTitle("MusicFox") {
			return
		}
	}
}
