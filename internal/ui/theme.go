package ui

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget/material"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
	fontapi "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
)

type ThemePalette struct {
	Dark        bool
	Bg          color.NRGBA
	Card        color.NRGBA
	CardHover   color.NRGBA
	InputBg     color.NRGBA
	Text        color.NRGBA
	Muted       color.NRGBA
	Accent      color.NRGBA
	AccentSoft  color.NRGBA
	AccentFg    color.NRGBA
	Heart       color.NRGBA
	BottomBar   color.NRGBA
	Border      color.NRGBA
	Placeholder color.NRGBA
	ModalScrim  color.NRGBA
	Success     color.NRGBA
	Warning     color.NRGBA
	Danger      color.NRGBA
}

func lightPalette() ThemePalette {
	return ThemePalette{
		Dark:        false,
		Bg:          color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Card:        color.NRGBA{R: 0xF4, G: 0xF4, B: 0xF6, A: 0xFF},
		CardHover:   color.NRGBA{R: 0xE8, G: 0xE8, B: 0xED, A: 0xFF},
		InputBg:     color.NRGBA{R: 0xEC, G: 0xEC, B: 0xF0, A: 0xFF},
		Text:        color.NRGBA{R: 0x11, G: 0x11, B: 0x14, A: 0xFF},
		Muted:       color.NRGBA{R: 0x68, G: 0x68, B: 0x73, A: 0xFF},
		Accent:      color.NRGBA{R: 0x33, G: 0x5E, B: 0xEA, A: 0xFF},
		AccentSoft:  color.NRGBA{R: 0xEA, G: 0xEF, B: 0xFD, A: 0xFF},
		AccentFg:    color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Heart:       color.NRGBA{R: 0xEA, G: 0x33, B: 0x48, A: 0xFF},
		BottomBar:   color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Border:      color.NRGBA{R: 11, G: 11, B: 13, A: 18},
		Placeholder: color.NRGBA{R: 0xE4, G: 0xE4, B: 0xE8, A: 0xFF},
		ModalScrim:  color.NRGBA{R: 0, G: 0, B: 0, A: 96},
		Success:     color.NRGBA{R: 0x16, G: 0xA3, B: 0x4A, A: 0xFF},
		Warning:     color.NRGBA{R: 0xD9, G: 0x77, B: 0x06, A: 0xFF},
		Danger:      color.NRGBA{R: 0xDC, G: 0x26, B: 0x26, A: 0xFF},
	}
}

func darkPalette() ThemePalette {
	return ThemePalette{
		Dark:        true,
		Bg:          color.NRGBA{R: 0x12, G: 0x12, B: 0x15, A: 0xFF},
		Card:        color.NRGBA{R: 0x1B, G: 0x1B, B: 0x1F, A: 0xFF},
		CardHover:   color.NRGBA{R: 0x26, G: 0x26, B: 0x2C, A: 0xFF},
		InputBg:     color.NRGBA{R: 0x23, G: 0x23, B: 0x29, A: 0xFF},
		Text:        color.NRGBA{R: 0xF7, G: 0xF7, B: 0xF8, A: 0xFF},
		Muted:       color.NRGBA{R: 0xA1, G: 0xA1, B: 0xAA, A: 0xFF},
		Accent:      color.NRGBA{R: 0x4C, G: 0x74, B: 0xFF, A: 0xFF},
		AccentSoft:  color.NRGBA{R: 76, G: 116, B: 255, A: 48},
		AccentFg:    color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Heart:       color.NRGBA{R: 0xFF, G: 0x4D, B: 0x6A, A: 0xFF},
		BottomBar:   color.NRGBA{R: 0x16, G: 0x16, B: 0x1A, A: 0xFF},
		Border:      color.NRGBA{R: 255, G: 255, B: 255, A: 20},
		Placeholder: color.NRGBA{R: 0x27, G: 0x27, B: 0x2D, A: 0xFF},
		ModalScrim:  color.NRGBA{R: 0, G: 0, B: 0, A: 158},
		Success:     color.NRGBA{R: 0x30, G: 0xD1, B: 0x58, A: 0xFF},
		Warning:     color.NRGBA{R: 0xFF, G: 0x9F, B: 0x0A, A: 0xFF},
		Danger:      color.NRGBA{R: 0xFF, G: 0x45, B: 0x3A, A: 0xFF},
	}
}

func paletteForTheme(theme string) ThemePalette {
	if resolveEffectiveDark(theme, win32.IsSystemDarkMode()) {
		return darkPalette()
	}
	return lightPalette()
}

func resolveEffectiveDark(theme string, sysDark bool) bool {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "dark":
		return true
	case "light":
		return false
	default:
		return sysDark
	}
}

func lerpUint8(a, b uint8, t float32) uint8 {
	v := float32(a) + (float32(b)-float32(a))*t
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func lerpNRGBA(a, b color.NRGBA, t float32) color.NRGBA {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return color.NRGBA{
		R: lerpUint8(a.R, b.R, t),
		G: lerpUint8(a.G, b.G, t),
		B: lerpUint8(a.B, b.B, t),
		A: lerpUint8(a.A, b.A, t),
	}
}

func lerpPalette(a, b ThemePalette, t float32) ThemePalette {
	if t <= 0.001 {
		return a
	}
	if t >= 0.999 {
		return b
	}
	return ThemePalette{
		Dark:        t >= 0.5,
		Bg:          lerpNRGBA(a.Bg, b.Bg, t),
		Card:        lerpNRGBA(a.Card, b.Card, t),
		CardHover:   lerpNRGBA(a.CardHover, b.CardHover, t),
		InputBg:     lerpNRGBA(a.InputBg, b.InputBg, t),
		Text:        lerpNRGBA(a.Text, b.Text, t),
		Muted:       lerpNRGBA(a.Muted, b.Muted, t),
		Accent:      lerpNRGBA(a.Accent, b.Accent, t),
		AccentSoft:  lerpNRGBA(a.AccentSoft, b.AccentSoft, t),
		AccentFg:    lerpNRGBA(a.AccentFg, b.AccentFg, t),
		Heart:       lerpNRGBA(a.Heart, b.Heart, t),
		BottomBar:   lerpNRGBA(a.BottomBar, b.BottomBar, t),
		Border:      lerpNRGBA(a.Border, b.Border, t),
		Placeholder: lerpNRGBA(a.Placeholder, b.Placeholder, t),
		ModalScrim:  lerpNRGBA(a.ModalScrim, b.ModalScrim, t),
		Success:     lerpNRGBA(a.Success, b.Success, t),
		Warning:     lerpNRGBA(a.Warning, b.Warning, t),
		Danger:      lerpNRGBA(a.Danger, b.Danger, t),
	}
}

type singleFontFace struct {
	ft *fontapi.Font
}

func (s singleFontFace) Face() *fontapi.Face {
	return fontapi.NewFace(s.ft)
}

var (
	defaultFontsOnce sync.Once
	defaultRegFace   font.Face
	defaultFontFiles []*os.File

	customFontMu    sync.Mutex
	customFontFiles []*os.File
)

func loadSingleFontFace(path string, faceIdx int) (font.Face, *os.File, bool) {
	if strings.TrimSpace(path) == "" {
		return nil, nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, false
	}
	lds, err := ot.NewLoaders(f)
	if err != nil || len(lds) == 0 {
		_ = f.Close()
		return nil, nil, false
	}
	idx := faceIdx
	if idx < 0 || idx >= len(lds) {
		idx = 0
	}
	ft, err := fontapi.NewFont(lds[idx])
	lds = nil
	if err != nil || ft == nil {
		_ = f.Close()
		return nil, nil, false
	}
	// Keep f open while singleFontFace / text.Shaper may lazily ReadAt glyph tables.
	return singleFontFace{ft: ft}, f, true
}

func ensureDefaultFonts() font.Face {
	defaultFontsOnce.Do(func() {
		winDir := os.Getenv("WINDIR")
		if winDir == "" {
			winDir = `C:\Windows`
		}
		regCandidates := []struct {
			path string
			idx  int
		}{
			{filepath.Join(winDir, "Fonts", "msyh.ttc"), 1},
			{filepath.Join(winDir, "Fonts", "msyh.ttc"), 0},
			{filepath.Join(winDir, "Fonts", "simhei.ttf"), 0},
			{filepath.Join(winDir, "Fonts", "simsun.ttc"), 0},
		}
		for _, c := range regCandidates {
			if face, f, ok := loadSingleFontFace(c.path, c.idx); ok {
				defaultRegFace = face
				defaultFontFiles = append(defaultFontFiles, f)
				break
			}
		}
	})
	return defaultRegFace
}

func buildUIFontCollection(uiFontFamily string) ([]font.FontFace, []*os.File, bool) {
	defReg := ensureDefaultFonts()
	fam := strings.TrimSpace(uiFontFamily)
	isDefault := fam == "" || strings.EqualFold(fam, "Microsoft YaHei UI")

	var newCustomFiles []*os.File
	regFace := defReg
	customLoaded := false

	if !isDefault {
		if regPath, regIdx, _, _, ok := win32.ResolveFontFiles(fam); ok {
			if face, f, loaded := loadSingleFontFace(regPath, regIdx); loaded {
				regFace = face
				newCustomFiles = append(newCustomFiles, f)
				customLoaded = true
			}
		}
	}

	if regFace == nil {
		return nil, newCustomFiles, false
	}

	coll := []font.FontFace{
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.Normal}, Face: regFace},
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.Medium}, Face: regFace},
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.SemiBold}, Face: regFace},
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.Bold}, Face: regFace},
	}
	if customLoaded && defReg != nil {
		coll = append(coll,
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.Normal}, Face: defReg},
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.Medium}, Face: defReg},
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.SemiBold}, Face: defReg},
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.Bold}, Face: defReg},
		)
	}
	return coll, newCustomFiles, true
}

func applyUIFontToTheme(th *material.Theme, uiFontFamily string) {
	if th == nil {
		return
	}
	coll, newCustomFiles, ok := buildUIFontCollection(uiFontFamily)
	var oldCustomFiles []*os.File

	customFontMu.Lock()
	if ok {
		oldCustomFiles = customFontFiles
		customFontFiles = newCustomFiles
		th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(coll))
		th.Face = "MusicFoxUI"
	} else {
		oldCustomFiles = customFontFiles
		customFontFiles = nil
		th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
		th.Face = "Go"
	}
	customFontMu.Unlock()

	for _, f := range oldCustomFiles {
		_ = f.Close()
	}
	runtime.GC()
	debug.FreeOSMemory()
}

func UpdateThemeFont(th *material.Theme, uiFontFamily string) {
	applyUIFontToTheme(th, uiFontFamily)
}

func NewTheme(uiFontFamily string) *material.Theme {
	th := material.NewTheme()
	applyUIFontToTheme(th, uiFontFamily)
	th.TextSize = 14
	applyThemePalette(th, lightPalette())
	return th
}

func applyThemePalette(th *material.Theme, pal ThemePalette) {
	th.Palette = material.Palette{
		Bg:         pal.Bg,
		Fg:         pal.Text,
		ContrastBg: pal.Accent,
		ContrastFg: pal.AccentFg,
	}
}

// drawBox measures content with Min reset to zero (or fullWidth) via op.Record
// and paints rounded background/border using the exact measured dims.Size so
// pills, chips, badges, and cards never collapse or clip.
func drawBox(gtx layout.Context, radius int, bg, border color.NRGBA, borderW float32, fullWidth bool, content layout.Widget) layout.Dimensions {
	c := gtx
	c.Constraints.Min = image.Point{}
	if fullWidth {
		c.Constraints.Min.X = gtx.Constraints.Max.X
	}
	macro := op.Record(c.Ops)
	dims := content(c)
	call := macro.Stop()
	if fullWidth && dims.Size.X < gtx.Constraints.Max.X {
		dims.Size.X = gtx.Constraints.Max.X
	}
	if bg.A > 0 {
		fillRoundRect(gtx.Ops, dims.Size, radius, bg)
	}
	if border.A > 0 && borderW > 0 {
		strokeRoundRect(gtx.Ops, dims.Size, radius, borderW, border)
	}
	call.Add(gtx.Ops)
	return dims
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
	if r < 0 {
		r = 0
	}
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, r)
	paint.FillShape(ops, c, rr.Op(ops))
}

func strokeRoundRect(ops *op.Ops, sz image.Point, radius int, width float32, c color.NRGBA) {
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
	if r < 0 {
		r = 0
	}
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, r)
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
