package ui

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget/material"
)

var (
	colBg           = color.NRGBA{R: 11, G: 15, B: 23, A: 255}
	colSidebar      = color.NRGBA{R: 15, G: 21, B: 33, A: 255}
	colSurface      = color.NRGBA{R: 22, G: 30, B: 46, A: 255}
	colSurfaceHover = color.NRGBA{R: 32, G: 43, B: 65, A: 255}
	colSurfaceHi    = color.NRGBA{R: 38, G: 52, B: 79, A: 255}
	colBottomBar    = color.NRGBA{R: 14, G: 20, B: 32, A: 245}
	colBorder       = color.NRGBA{R: 255, G: 255, B: 255, A: 24}
	colTextPrimary  = color.NRGBA{R: 248, G: 250, B: 252, A: 255}
	colTextMuted    = color.NRGBA{R: 148, G: 163, B: 184, A: 255}
	colAccent       = color.NRGBA{R: 56, G: 189, B: 248, A: 255}
	colAccentSoft   = color.NRGBA{R: 56, G: 189, B: 248, A: 36}
	colHeart        = color.NRGBA{R: 244, G: 63, B: 94, A: 255}
	colGold         = color.NRGBA{R: 250, G: 204, B: 21, A: 255}
	colGreen        = color.NRGBA{R: 52, G: 211, B: 153, A: 255}
)

func NewTheme() *material.Theme {
	th := material.NewTheme()
	th.Palette = material.Palette{
		Bg:         colBg,
		Fg:         colTextPrimary,
		ContrastBg: colAccent,
		ContrastFg: color.NRGBA{R: 10, G: 14, B: 22, A: 255},
	}
	th.TextSize = 14

	var faces []font.FontFace
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	ttcPaths := []string{
		filepath.Join(winDir, "Fonts", "msyh.ttc"),
		filepath.Join(winDir, "Fonts", "msyhbd.ttc"),
		filepath.Join(winDir, "Fonts", "simsun.ttc"),
	}
	for _, p := range ttcPaths {
		if data, err := os.ReadFile(p); err == nil {
			if parsed, err := opentype.ParseCollection(data); err == nil {
				faces = append(faces, parsed...)
			}
		}
	}
	if len(faces) == 0 {
		ttfPaths := []string{
			filepath.Join(winDir, "Fonts", "msyh.ttf"),
			filepath.Join(winDir, "Fonts", "simhei.ttf"),
		}
		for _, p := range ttfPaths {
			if data, err := os.ReadFile(p); err == nil {
				if face, err := opentype.Parse(data); err == nil {
					faces = append(faces, font.FontFace{Font: face.Font(), Face: face.Face()})
				}
			}
		}
	}
	faces = append(faces, gofont.Collection()...)
	th.Shaper = text.NewShaper(text.WithCollection(faces))
	return th
}

func fillRoundRect(ops *op.Ops, sz image.Point, radius int, c color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	r := radius
	if r > sz.X/2 {
		r = sz.X / 2
	}
	if r > sz.Y/2 {
		r = sz.Y / 2
	}
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, r)
	paint.FillShape(ops, c, rr.Op(ops))
}

func strokeRoundRect(ops *op.Ops, sz image.Point, radius int, width float32, c color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, radius)
	st := clip.Stroke{
		Path:  rr.Path(ops),
		Width: width,
	}
	paint.FillShape(ops, c, st.Op())
}

func formatDurationMs(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}
