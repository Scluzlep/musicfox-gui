// This isolated smoke test uses the packaged Gio backend without starting the
// player, reading MusicFox preferences or changing the current playback queue.
// Run once normally and once with MUSICFOX_RENDERER=software.
package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

func main() {
	go run()
	app.Main()
}

func run() {
	var w app.Window
	w.Option(app.Title("MusicFox · Fullscreen test"), app.Decorated(false), app.Size(900, 600))
	var ops op.Ops
	var started time.Time
	var initial, last image.Point
	var full, restored bool
	var mode app.WindowMode
	time.AfterFunc(16*time.Second, func() { os.Exit(2) })
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			if e.Err != nil || !full || !restored || last != initial {
				fmt.Println("fullscreen roundtrip failed", e.Err, initial, last, full, restored)
				os.Exit(1)
			}
			os.Exit(0)
		case app.ConfigEvent:
			mode = e.Config.Mode
		case app.FrameEvent:
			if started.IsZero() {
				started = e.Now
				initial = e.Size
				time.AfterFunc(time.Second, func() { w.Option(app.Fullscreen.Option()) })
				time.AfterFunc(7*time.Second, func() { w.Option(app.Windowed.Option()) })
				time.AfterFunc(9*time.Second, func() { w.Perform(system.ActionClose) })
			}
			if last != e.Size {
				fmt.Println(mode, e.Size, "safe area", e.Insets)
				last = e.Size
			}
			full = full || mode == app.Fullscreen
			restored = restored || full && mode == app.Windowed
			ops.Reset()
			paint.Fill(&ops, color.NRGBA{R: 29, G: 71, B: 95, A: 255})
			x := int(e.Now.Sub(started).Milliseconds()%4000) * e.Size.X / 4000
			paint.FillShape(&ops, color.NRGBA{R: 96, G: 219, B: 196, A: 255}, clip.Rect(image.Rect(x, 0, x+24, e.Size.Y)).Op())
			e.Frame(&ops)
			w.Invalidate()
		}
	}
}
