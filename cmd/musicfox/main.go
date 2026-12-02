package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

func exeFileName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func main() {
	win32.EnableDPIAwareness()
	win32.SetAppUserModelID(win32.AppUserModelID)

	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	dir := filepath.Dir(exe)
	corePath := filepath.Join(dir, exeFileName("musicfox-core"))
	uiPath := filepath.Join(dir, exeFileName("musicfox-ui"))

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

	taskInstalled := win32.IsSilentElevationTaskInstalledFor(corePath)

	if coreAlive {
		if !isAdmin && taskInstalled {
			if info, err := config.LoadDaemonInfo(); err == nil {
				c := protocol.NewClient(info.Addr, info.Token)
				ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				_ = c.Control(ctx, protocol.ControlRequest{Action: "quit"})
				cancel()
			}
			if oldPID > 0 {
				win32.WaitPIDExit(oldPID, 4*time.Second)
			}
			if err := win32.TriggerSilentElevationTask(); err == nil && waitCoreReady(oldPID, 8*time.Second) {
				openUI(uiPath)
				return
			}
			// Recover with standard launch if task trigger did not bring core back up.
		} else {
			openUI(uiPath)
			return
		}
	}

	if taskInstalled {
		if err := win32.TriggerSilentElevationTask(); err == nil && waitCoreReady(0, 8*time.Second) {
			openUI(uiPath)
			return
		}
	}

	proc, err := win32.StartDetached(corePath)
	if err != nil {
		os.Exit(1)
	}
	_ = proc.Release()

	_ = waitCoreReady(0, 12*time.Second)
	openUI(uiPath)
}

func openUI(uiPath string) {
	win32.AllowForeground()
	if info, err := config.LoadDaemonInfo(); err == nil {
		c := protocol.NewClient(info.Addr, info.Token)
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		err := c.Control(ctx, protocol.ControlRequest{Action: "open_ui"})
		cancel()
		if err == nil {
			if runtime.GOOS != "windows" {
				return
			}
			deadline := time.Now().Add(2500 * time.Millisecond)
			for time.Now().Before(deadline) {
				time.Sleep(80 * time.Millisecond)
				if win32.HasMusicFoxUIWindow("MusicFox") {
					return
				}
			}
			return
		}
	}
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
	if runtime.GOOS != "windows" {
		return
	}
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(80 * time.Millisecond)
		if win32.FocusWindowByTitle("MusicFox") {
			return
		}
	}
}
