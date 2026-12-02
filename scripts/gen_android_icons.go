//go:build ignore

package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"

	"github.com/Scluzlep/musicfox-gui/assets"
	xdraw "golang.org/x/image/draw"
)

func main() {
	src, err := assets.DecodeIconRGBA(256)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decode icon: %v\n", err)
		os.Exit(1)
	}

	resRoot := filepath.Join("android", "app", "src", "main", "res")
	densities := []struct {
		dir    string
		legacy int
		adapt  int
	}{
		{"mdpi", 48, 108},
		{"hdpi", 72, 162},
		{"xhdpi", 96, 216},
		{"xxhdpi", 144, 324},
		{"xxxhdpi", 192, 432},
	}

	for _, d := range densities {
		dir := filepath.Join(resRoot, "mipmap-"+d.dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			panic(err)
		}

		// Standard square launcher
		sq := scaleRGBA(src, d.legacy, d.legacy)
		writePNG(filepath.Join(dir, "ic_launcher.png"), sq)

		// Round launcher
		rnd := makeRound(sq)
		writePNG(filepath.Join(dir, "ic_launcher_round.png"), rnd)

		// Adaptive foreground (centered 66% safe zone)
		fg := image.NewNRGBA(image.Rect(0, 0, d.adapt, d.adapt))
		inner := int(math.Round(float64(d.adapt) * 0.64))
		scaled := scaleRGBA(src, inner, inner)
		off := (d.adapt - inner) / 2
		xdraw.Draw(fg, image.Rect(off, off, off+inner, off+inner), scaled, image.Point{}, xdraw.Over)
		writePNG(filepath.Join(dir, "ic_launcher_foreground.png"), fg)
	}

	notifDir := filepath.Join(resRoot, "drawable-xxhdpi")
	if err := os.MkdirAll(notifDir, 0o755); err != nil {
		panic(err)
	}
	notif := makeWhiteSilhouette(scaleRGBA(src, 72, 72))
	writePNG(filepath.Join(notifDir, "ic_notification.png"), notif)
	fmt.Println("Generated Android launcher, adaptive, round, and notification icons successfully.")
}

func scaleRGBA(src image.Image, w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

func makeRound(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	cx := float64(w) / 2.0
	cy := float64(h) / 2.0
	r := cx - 0.5
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := (float64(x) + 0.5) - cx
			dy := (float64(y) + 0.5) - cy
			dist := math.Hypot(dx, dy)
			c := src.NRGBAAt(x, y)
			if dist > r+0.75 {
				c.A = 0
			} else if dist > r-0.75 {
				t := 1.0 - (dist-(r-0.75))/1.5
				if t < 0 {
					t = 0
				}
				c.A = uint8(float64(c.A) * t)
			}
			out.SetNRGBA(x, y, c)
		}
	}
	return out
}

func makeWhiteSilhouette(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	out := image.NewNRGBA(b)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			c := src.NRGBAAt(x, y)
			out.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: c.A})
		}
	}
	return out
}

func writePNG(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		panic(err)
	}
	if err := f.Close(); err != nil {
		panic(err)
	}
}
