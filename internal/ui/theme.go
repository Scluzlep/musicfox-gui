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
		Card:        color.NRGBA{R: 0xF5, G: 0xF5, B: 0xF7, A: 0xFF},
		CardHover:   color.NRGBA{R: 0xEA, G: 0xEA, B: 0xEF, A: 0xFF},
		InputBg:     color.NRGBA{R: 0xF2, G: 0xF2, B: 0xF7, A: 0xFF},
		Text:        color.NRGBA{R: 0x1E, G: 0x1E, B: 0x20, A: 0xFF},
		Muted:       color.NRGBA{R: 0x7A, G: 0x7A, B: 0x80, A: 0xFF},
		Accent:      color.NRGBA{R: 0x33, G: 0x5E, B: 0xEA, A: 0xFF},
		AccentSoft:  color.NRGBA{R: 0xEA, G: 0xEF, B: 0xFD, A: 0xFF},
		AccentFg:    color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Heart:       color.NRGBA{R: 0xEA, G: 0x33, B: 0x23, A: 0xFF},
		BottomBar:   color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Border:      color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 20},
		Placeholder: color.NRGBA{R: 0xE5, G: 0xE5, B: 0xEA, A: 0xFF},
		ModalScrim:  color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 96},
		Success:     color.NRGBA{R: 0x16, G: 0xA3, B: 0x4A, A: 0xFF},
		Warning:     color.NRGBA{R: 0xD9, G: 0x77, B: 0x06, A: 0xFF},
		Danger:      color.NRGBA{R: 0xDC, G: 0x26, B: 0x26, A: 0xFF},
	}
}

func darkPalette() ThemePalette {
	return ThemePalette{
		Dark:        true,
		Bg:          color.NRGBA{R: 0x22, G: 0x22, B: 0x22, A: 0xFF},
		Card:        color.NRGBA{R: 0x2C, G: 0x2C, B: 0x2E, A: 0xFF},
		CardHover:   color.NRGBA{R: 0x36, G: 0x36, B: 0x38, A: 0xFF},
		InputBg:     color.NRGBA{R: 0x2C, G: 0x2C, B: 0x2E, A: 0xFF},
		Text:        color.NRGBA{R: 0xF5, G: 0xF5, B: 0xF7, A: 0xFF},
		Muted:       color.NRGBA{R: 0x98, G: 0x98, B: 0x9F, A: 0xFF},
		Accent:      color.NRGBA{R: 0x33, G: 0x5E, B: 0xEA, A: 0xFF},
		AccentSoft:  color.NRGBA{R: 0x33, G: 0x5E, B: 0xEA, A: 56},
		AccentFg:    color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Heart:       color.NRGBA{R: 0xFF, G: 0x45, B: 0x3A, A: 0xFF},
		BottomBar:   color.NRGBA{R: 0x1C, G: 0x1C, B: 0x1E, A: 0xFF},
		Border:      color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 23},
		Placeholder: color.NRGBA{R: 0x3A, G: 0x3A, B: 0x3C, A: 0xFF},
		ModalScrim:  color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 158},
		Success:     color.NRGBA{R: 0x30, G: 0xD1, B: 0x58, A: 0xFF},
		Warning:     color.NRGBA{R: 0xFF, G: 0x9F, B: 0x0A, A: 0xFF},
		Danger:      color.NRGBA{R: 0xFF, G: 0x45, B: 0x3A, A: 0xFF},
	}
}

func paletteForTheme(theme string) ThemePalette {
	if strings.EqualFold(strings.TrimSpace(theme), "dark") {
		return darkPalette()
	}
	return lightPalette()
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
	defaultBoldFace  font.Face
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

func ensureDefaultFonts() (reg, bold font.Face) {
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
		boldCandidates := []struct {
			path string
			idx  int
		}{
			{filepath.Join(winDir, "Fonts", "msyhbd.ttc"), 1},
			{filepath.Join(winDir, "Fonts", "msyhbd.ttc"), 0},
		}
		for _, c := range boldCandidates {
			if face, f, ok := loadSingleFontFace(c.path, c.idx); ok {
				defaultBoldFace = face
				defaultFontFiles = append(defaultFontFiles, f)
				break
			}
		}
		if defaultBoldFace == nil {
			defaultBoldFace = defaultRegFace
		}
	})
	return defaultRegFace, defaultBoldFace
}

func buildUIFontCollection(uiFontFamily string) ([]font.FontFace, []*os.File, bool) {
	defReg, defBold := ensureDefaultFonts()
	fam := strings.TrimSpace(uiFontFamily)
	isDefault := fam == "" || strings.EqualFold(fam, "Microsoft YaHei UI")

	var newCustomFiles []*os.File
	regFace := defReg
	boldFace := defBold
	customLoaded := false

	if !isDefault {
		if regPath, regIdx, boldPath, boldIdx, ok := win32.ResolveFontFiles(fam); ok {
			if face, f, loaded := loadSingleFontFace(regPath, regIdx); loaded {
				regFace = face
				newCustomFiles = append(newCustomFiles, f)
				customLoaded = true
				if boldPath != "" && (!strings.EqualFold(boldPath, regPath) || boldIdx != regIdx) {
					if bFace, bf, bLoaded := loadSingleFontFace(boldPath, boldIdx); bLoaded {
						boldFace = bFace
						newCustomFiles = append(newCustomFiles, bf)
					} else {
						boldFace = face
					}
				} else {
					boldFace = face
				}
			}
		}
	}

	if regFace == nil {
		return nil, newCustomFiles, false
	}
	if boldFace == nil {
		boldFace = regFace
	}

	coll := []font.FontFace{
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.Normal}, Face: regFace},
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.Medium}, Face: regFace},
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.SemiBold}, Face: boldFace},
		{Font: font.Font{Typeface: "MusicFoxUI", Weight: font.Bold}, Face: boldFace},
	}
	if customLoaded && defReg != nil {
		if defBold == nil {
			defBold = defReg
		}
		coll = append(coll,
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.Normal}, Face: defReg},
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.Medium}, Face: defReg},
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.SemiBold}, Face: defBold},
			font.FontFace{Font: font.Font{Typeface: "MusicFoxFallback", Weight: font.Bold}, Face: defBold},
		)
	}
	return coll, newCustomFiles, true
}

func applyUIFontToTheme(th *material.Theme, uiFontFamily string, manualSwitch bool) {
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
	if manualSwitch {
		runtime.GC()
		debug.FreeOSMemory()
	}
}

func UpdateThemeFont(th *material.Theme, uiFontFamily string) {
	applyUIFontToTheme(th, uiFontFamily, true)
}

func NewTheme(uiFontFamily string) *material.Theme {
	th := material.NewTheme()
	applyUIFontToTheme(th, uiFontFamily, false)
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
