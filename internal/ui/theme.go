package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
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
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/ui/fonts"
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

type AccentPreset struct {
	ID    string
	Label string
	Light color.NRGBA
	Dark  color.NRGBA
}

var accentPresets = []AccentPreset{
	{ID: "default", Label: "经典蓝", Light: color.NRGBA{R: 0x33, G: 0x5E, B: 0xEA, A: 0xFF}, Dark: color.NRGBA{R: 0x4C, G: 0x74, B: 0xFF, A: 0xFF}},
	{ID: "akari", Label: "赤梨红", Light: color.NRGBA{R: 0xE6, G: 0x1D, B: 0x4F, A: 0xFF}, Dark: color.NRGBA{R: 0xF8, G: 0x3F, B: 0x6F, A: 0xFF}},
	{ID: "graphite", Label: "苍穹蓝", Light: color.NRGBA{R: 0x02, G: 0x84, B: 0xC7, A: 0xFF}, Dark: color.NRGBA{R: 0x69, G: 0xCA, B: 0xFF, A: 0xFF}},
	{ID: "aurora", Label: "极光紫", Light: color.NRGBA{R: 0x7C, G: 0x3A, B: 0xED, A: 0xFF}, Dark: color.NRGBA{R: 0xC1, G: 0xA8, B: 0xFF, A: 0xFF}},
	{ID: "sakura", Label: "樱花粉", Light: color.NRGBA{R: 0xD4, G: 0x5A, B: 0x86, A: 0xFF}, Dark: color.NRGBA{R: 0xEB, G: 0x6B, B: 0x98, A: 0xFF}},
	{ID: "mint", Label: "薄荷绿", Light: color.NRGBA{R: 0x24, G: 0x88, B: 0x73, A: 0xFF}, Dark: color.NRGBA{R: 0x34, G: 0xB3, B: 0x99, A: 0xFF}},
	{ID: "butter", Label: "奶油琥珀", Light: color.NRGBA{R: 0xC2, G: 0x7F, B: 0x22, A: 0xFF}, Dark: color.NRGBA{R: 0xE5, G: 0x9E, B: 0x38, A: 0xFF}},
	{ID: "cyber", Label: "赛博荧光", Light: color.NRGBA{R: 0x65, G: 0xA3, B: 0x0D, A: 0xFF}, Dark: color.NRGBA{R: 0xDF, G: 0xFF, B: 0x00, A: 0xFF}},
}

func parseHexColor(s string) (color.NRGBA, bool) {
	v := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(v) == 3 {
		v = string([]byte{v[0], v[0], v[1], v[1], v[2], v[2]})
	}
	if len(v) != 6 {
		return color.NRGBA{}, false
	}
	n, err := strconv.ParseUint(v, 16, 32)
	if err != nil {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n), A: 255}, true
}

func relativeLuminance(c color.NRGBA) float64 {
	return (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255.0
}

func computeAccentFg(c color.NRGBA) color.NRGBA {
	if relativeLuminance(c) > 0.62 {
		return color.NRGBA{R: 0x11, G: 0x11, B: 0x14, A: 0xFF}
	}
	return color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
}

func computeAccentSoft(c color.NRGBA, dark bool) color.NRGBA {
	if dark {
		return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 48}
	}
	return color.NRGBA{
		R: lerpUint8(255, c.R, 0.12),
		G: lerpUint8(255, c.G, 0.12),
		B: lerpUint8(255, c.B, 0.12),
		A: 255,
	}
}

func adaptDynamicAccent(c color.NRGBA, dark bool) color.NRGBA {
	c.A = 255
	l := relativeLuminance(c)
	if dark {
		// Ensure accent pops cleanly against #121215 / #1B1B1F dark surfaces.
		if l < 0.24 {
			boost := math.Min(0.65, (0.34-l)*1.8)
			return color.NRGBA{
				R: lerpUint8(c.R, 255, float32(boost)),
				G: lerpUint8(c.G, 255, float32(boost)),
				B: lerpUint8(c.B, 255, float32(boost)),
				A: 255,
			}
		}
		return c
	}
	// Light surface: avoid overly bright yellow/pastel washing out on white.
	if l > 0.58 {
		darken := math.Min(0.55, (l-0.45)*1.4)
		return color.NRGBA{
			R: lerpUint8(c.R, 20, float32(darken)),
			G: lerpUint8(c.G, 24, float32(darken)),
			B: lerpUint8(c.B, 34, float32(darken)),
			A: 255,
		}
	}
	if l < 0.10 {
		return color.NRGBA{
			R: lerpUint8(c.R, 255, 0.22),
			G: lerpUint8(c.G, 255, 0.22),
			B: lerpUint8(c.B, 255, 0.22),
			A: 255,
		}
	}
	return c
}

func resolveAccentColor(accentSpec string, dark bool, sysAccent color.NRGBA, sysAccentOK bool, albumAccent color.NRGBA, albumAccentOK bool) color.NRGBA {
	norm := config.NormalizeAccentColor(accentSpec)
	switch norm {
	case "system":
		if sysAccentOK {
			return adaptDynamicAccent(sysAccent, dark)
		}
		norm = "default"
	case "album":
		if albumAccentOK {
			return adaptDynamicAccent(albumAccent, dark)
		}
		norm = "default"
	}
	if strings.HasPrefix(norm, "#") {
		if c, ok := parseHexColor(norm); ok {
			return c
		}
		norm = "default"
	}
	for _, p := range accentPresets {
		if p.ID == norm {
			if dark {
				return p.Dark
			}
			return p.Light
		}
	}
	if dark {
		return accentPresets[0].Dark
	}
	return accentPresets[0].Light
}

func paletteForThemeWithAccent(theme, accentSpec string, sysAccent color.NRGBA, sysAccentOK bool, albumAccent color.NRGBA, albumAccentOK bool) ThemePalette {
	normTheme := strings.ToLower(strings.TrimSpace(theme))
	sysDark := false
	if normTheme != "dark" && normTheme != "light" {
		sysDark = win32.IsSystemDarkMode()
	}
	return paletteForThemeWithAccentAndSysDark(normTheme, accentSpec, sysDark, sysAccent, sysAccentOK, albumAccent, albumAccentOK)
}

func paletteForThemeWithAccentAndSysDark(theme, accentSpec string, sysDark bool, sysAccent color.NRGBA, sysAccentOK bool, albumAccent color.NRGBA, albumAccentOK bool) ThemePalette {
	var pal ThemePalette
	if resolveEffectiveDark(theme, sysDark) {
		pal = darkPalette()
	} else {
		pal = lightPalette()
	}
	accent := resolveAccentColor(accentSpec, pal.Dark, sysAccent, sysAccentOK, albumAccent, albumAccentOK)
	pal.Accent = accent
	pal.AccentSoft = computeAccentSoft(accent, pal.Dark)
	pal.AccentFg = computeAccentFg(accent)
	return pal
}

func paletteForTheme(theme string) ThemePalette {
	return paletteForThemeWithAccent(theme, "default", color.NRGBA{}, false, color.NRGBA{}, false)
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
	ft   *fontapi.Font
	face *fontapi.Face
}

func (s singleFontFace) Face() *fontapi.Face {
	return s.face
}

type fontCandidate struct {
	path string
	idx  int
}

var (
	barlowOnce  sync.Once
	barlowFaces [4]font.Face // [Normal, Medium, SemiBold, Bold]
	barlowReady bool

	fontCacheMu     sync.Mutex
	activeFontCache = make(map[string]font.Face)
)

func parseEmbeddedFont(data []byte) (font.Face, bool) {
	if len(data) == 0 {
		return nil, false
	}
	lds, err := ot.NewLoaders(bytes.NewReader(data))
	if err != nil || len(lds) == 0 {
		return nil, false
	}
	ft, err := fontapi.NewFont(lds[0])
	if err != nil || ft == nil {
		return nil, false
	}
	return singleFontFace{ft: ft, face: fontapi.NewFace(ft)}, true
}

func ensureBarlowFaces() ([4]font.Face, bool) {
	barlowOnce.Do(func() {
		raws := [4][]byte{fonts.BarlowRegular, fonts.BarlowMedium, fonts.BarlowSemiBold, fonts.BarlowBold}
		okCount := 0
		for i, raw := range raws {
			if f, ok := parseEmbeddedFont(raw); ok {
				barlowFaces[i] = f
				okCount++
			}
		}
		barlowReady = okCount > 0 && barlowFaces[0] != nil
		for i := range barlowFaces {
			if barlowFaces[i] == nil {
				barlowFaces[i] = barlowFaces[0]
			}
		}
	})
	return barlowFaces, barlowReady
}

func fontCacheKey(path string, faceIdx int) string {
	norm := strings.ToLower(filepath.Clean(strings.TrimSpace(path)))
	return fmt.Sprintf("%s#%d", norm, faceIdx)
}

func loadSingleFontFace(path string, faceIdx int) (font.Face, bool) {
	if strings.TrimSpace(path) == "" {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	lds, err := ot.NewLoaders(f)
	if err != nil || len(lds) == 0 {
		return nil, false
	}
	idx := faceIdx
	if idx < 0 || idx >= len(lds) {
		idx = 0
	}
	ft, err := fontapi.NewFont(lds[idx])
	lds = nil
	if err != nil || ft == nil {
		return nil, false
	}
	return singleFontFace{ft: ft, face: fontapi.NewFace(ft)}, true
}

func loadCachedFontFaceLocked(path string, faceIdx int, nextCache map[string]font.Face) (font.Face, bool) {
	key := fontCacheKey(path, faceIdx)
	if f, ok := nextCache[key]; ok && f != nil {
		return f, true
	}
	if f, ok := activeFontCache[key]; ok && f != nil {
		nextCache[key] = f
		return f, true
	}
	if f, ok := loadSingleFontFace(path, faceIdx); ok {
		nextCache[key] = f
		return f, true
	}
	return nil, false
}

func loadFirstCachedCandidateLocked(candidates []fontCandidate, nextCache map[string]font.Face) font.Face {
	for _, c := range candidates {
		if f, ok := loadCachedFontFaceLocked(c.path, c.idx, nextCache); ok {
			return f
		}
	}
	return nil
}

func defaultFontDir() string {
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	return filepath.Join(winDir, "Fonts")
}

func ensureNeededDefaultFontsLocked(needLight, needReg, needBold bool, nextCache map[string]font.Face) (regFace, boldFace, lightFace font.Face) {
	fontsDir := defaultFontDir()
	regCandidates := []fontCandidate{
		{filepath.Join(fontsDir, "msyh.ttc"), 1},
		{filepath.Join(fontsDir, "msyh.ttc"), 0},
		{filepath.Join(fontsDir, "simhei.ttf"), 0},
		{filepath.Join(fontsDir, "simsun.ttc"), 0},
	}
	boldCandidates := []fontCandidate{
		{filepath.Join(fontsDir, "msyhbd.ttc"), 1},
		{filepath.Join(fontsDir, "msyhbd.ttc"), 0},
	}
	lightCandidates := []fontCandidate{
		{filepath.Join(fontsDir, "msyhl.ttc"), 1},
		{filepath.Join(fontsDir, "msyhl.ttc"), 0},
	}

	if needReg {
		regFace = loadFirstCachedCandidateLocked(regCandidates, nextCache)
	}
	if needBold {
		boldFace = loadFirstCachedCandidateLocked(boldCandidates, nextCache)
		if boldFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCandidates, nextCache)
			}
			boldFace = regFace
		}
	}
	if needLight {
		lightFace = loadFirstCachedCandidateLocked(lightCandidates, nextCache)
		if lightFace == nil {
			if regFace == nil {
				regFace = loadFirstCachedCandidateLocked(regCandidates, nextCache)
			}
			lightFace = regFace
		}
	}
	return regFace, boldFace, lightFace
}

func pickBarlowByWeight(bf [4]font.Face, w int) font.Face {
	switch {
	case w <= 425:
		return bf[0]
	case w <= 550:
		return bf[1]
	case w <= 650:
		return bf[2]
	default:
		return bf[3]
	}
}

var weightSlots = [4]struct {
	w      font.Weight
	offset int
}{
	{font.Normal, 0},
	{font.Medium, 100},
	{font.SemiBold, 200},
	{font.Bold, 300},
}

func resolveCJKWeightFaces(lightF, regF, boldF font.Face, baseWeight int) [4]font.Face {
	var out [4]font.Face
	for i, s := range weightSlots {
		targetW := baseWeight + s.offset
		if targetW > 700 {
			targetW = 700
		}
		switch {
		case targetW < 360 && lightF != nil:
			out[i] = lightF
		case targetW >= 600 && boldF != nil:
			out[i] = boldF
		case regF != nil:
			out[i] = regF
		case boldF != nil:
			out[i] = boldF
		default:
			out[i] = lightF
		}
	}
	return out
}

func appendCJKSlotFaces(coll []font.FontFace, tf font.Typeface, faces [4]font.Face) []font.FontFace {
	for i, s := range weightSlots {
		if faces[i] != nil {
			coll = append(coll, font.FontFace{Font: font.Font{Typeface: tf, Weight: s.w}, Face: faces[i]})
		}
	}
	return coll
}

func appendFamilyWeights(coll []font.FontFace, tf font.Typeface, lightF, regF, boldF font.Face, baseWeight int, isBarlow bool, bf [4]font.Face) []font.FontFace {
	if !isBarlow {
		return appendCJKSlotFaces(coll, tf, resolveCJKWeightFaces(lightF, regF, boldF, baseWeight))
	}
	for _, s := range weightSlots {
		targetW := baseWeight + s.offset
		if targetW > 700 {
			targetW = 700
		}
		if face := pickBarlowByWeight(bf, targetW); face != nil {
			coll = append(coll, font.FontFace{Font: font.Font{Typeface: tf, Weight: s.w}, Face: face})
		}
	}
	return coll
}

func isDefaultFamilyName(fam string) bool {
	fam = strings.TrimSpace(fam)
	return fam == "" || strings.EqualFold(fam, "Microsoft YaHei UI") || strings.EqualFold(fam, "默认") || strings.EqualFold(fam, "Barlow")
}

func resolveCustomSlotFacesLocked(fam string, baseWeight int, nextCache map[string]font.Face) (lightF, regF, boldF font.Face, isCustom bool) {
	if isDefaultFamilyName(fam) {
		return nil, nil, nil, false
	}
	regPath, regIdx, boldPath, boldIdx, ok := win32.ResolveFontFilesForWeight(fam, baseWeight)
	if !ok {
		return nil, nil, nil, false
	}
	if f, loaded := loadCachedFontFaceLocked(regPath, regIdx, nextCache); loaded {
		regF = f
		isCustom = true
	}
	if boldPath != "" && (boldPath != regPath || boldIdx != regIdx) {
		if f, loaded := loadCachedFontFaceLocked(boldPath, boldIdx, nextCache); loaded {
			boldF = f
		}
	}
	if regF == nil {
		return nil, nil, nil, false
	}
	if boldF == nil {
		boldF = regF
	}
	return regF, regF, boldF, isCustom
}

func accumulateDefaultWeightNeeds(baseWeight int, needLight, needReg, needBold *bool) {
	if baseWeight < 360 {
		*needLight = true
	}
	if baseWeight < 600 {
		*needReg = true
	}
	*needBold = true
}

func buildDualFontCollection(uiFamily string, uiWeight int, lyricFamily string, lyricWeight int) ([]font.FontFace, font.Typeface, font.Typeface, bool) {
	uiW := config.NormalizeUIFontWeight(uiWeight)
	npW := config.NormalizeNPLyricFontWeight(lyricWeight)

	fontCacheMu.Lock()
	defer fontCacheMu.Unlock()

	nextCache := make(map[string]font.Face, 4)
	uiLight, uiReg, uiBold, uiCustom := resolveCustomSlotFacesLocked(uiFamily, uiW, nextCache)
	npLight, npReg, npBold, npCustom := resolveCustomSlotFacesLocked(lyricFamily, npW, nextCache)

	var needLight, needReg, needBold bool
	if !uiCustom {
		accumulateDefaultWeightNeeds(uiW, &needLight, &needReg, &needBold)
	}
	if !npCustom {
		accumulateDefaultWeightNeeds(npW, &needLight, &needReg, &needBold)
	}
	// Only keep default CJK faces when at least one slot uses default fonts (or fallback for a single custom slot).
	// When both UI and NP use custom fonts, default msyh.ttc/msyhbd.ttc/msyhl.ttc are evicted.
	if uiCustom != npCustom {
		accumulateDefaultWeightNeeds(400, &needLight, &needReg, &needBold)
	}

	var defReg, defBold, defLight font.Face
	if needLight || needReg || needBold {
		defReg, defBold, defLight = ensureNeededDefaultFontsLocked(needLight, needReg, needBold, nextCache)
		if defReg == nil && defBold == nil && defLight == nil {
			return nil, "", "", false
		}
	}

	if !uiCustom {
		uiLight, uiReg, uiBold = defLight, defReg, defBold
	}
	if !npCustom {
		npLight, npReg, npBold = defLight, defReg, defBold
	}

	bf, hasBarlow := ensureBarlowFaces()
	var coll []font.FontFace
	if hasBarlow {
		if !uiCustom {
			coll = appendFamilyWeights(coll, "MusicFoxBarlowUI", nil, nil, nil, uiW, true, bf)
		}
		if !npCustom {
			coll = appendFamilyWeights(coll, "MusicFoxBarlowLyric", nil, nil, nil, npW, true, bf)
		}
	}

	uiFaces := resolveCJKWeightFaces(uiLight, uiReg, uiBold, uiW)
	npFaces := resolveCJKWeightFaces(npLight, npReg, npBold, npW)

	var uiTypeface, npTypeface font.Typeface
	if uiFaces == npFaces {
		// Deduplicate: share a single CJK family when UI and NP resolve to identical faces.
		coll = appendCJKSlotFaces(coll, "MusicFoxCJK", uiFaces)
		if !uiCustom && hasBarlow {
			uiTypeface = "MusicFoxBarlowUI, MusicFoxCJK"
		} else {
			uiTypeface = "MusicFoxCJK"
		}
		if !npCustom && hasBarlow {
			npTypeface = "MusicFoxBarlowLyric, MusicFoxCJK"
		} else {
			npTypeface = "MusicFoxCJK"
		}
		if uiCustom != npCustom {
			coll = appendFamilyWeights(coll, "MusicFoxFallback", defLight, defReg, defBold, 400, false, bf)
			uiTypeface += ", MusicFoxFallback"
			npTypeface += ", MusicFoxFallback"
		}
	} else {
		coll = appendCJKSlotFaces(coll, "MusicFoxUI", uiFaces)
		coll = appendCJKSlotFaces(coll, "MusicFoxLyric", npFaces)
		if uiCustom || npCustom {
			if uiCustom != npCustom {
				coll = appendFamilyWeights(coll, "MusicFoxFallback", defLight, defReg, defBold, 400, false, bf)
				uiTypeface = "MusicFoxUI, MusicFoxFallback"
				npTypeface = "MusicFoxLyric, MusicFoxFallback"
			} else {
				uiTypeface = "MusicFoxUI, MusicFoxLyric"
				npTypeface = "MusicFoxLyric, MusicFoxUI"
			}
		} else {
			uiTypeface = "MusicFoxUI"
			npTypeface = "MusicFoxLyric"
		}
		if !uiCustom && hasBarlow {
			uiTypeface = "MusicFoxBarlowUI, " + uiTypeface
		}
		if !npCustom && hasBarlow {
			npTypeface = "MusicFoxBarlowLyric, " + npTypeface
		}
	}
	const sysFallbackTail = ", Microsoft YaHei UI, Microsoft YaHei, Segoe UI, Segoe UI Symbol, Segoe UI Emoji, SimSun-ExtB, sans-serif, emoji"
	uiTypeface += sysFallbackTail
	npTypeface += sysFallbackTail

	activeFontCache = nextCache
	return coll, uiTypeface, npTypeface, true
}

func applyFontsToTheme(th *material.Theme, uiFamily string, uiWeight int, lyricFamily string, lyricWeight int) (uiFace, lyricFace font.Typeface) {
	if th == nil {
		return "Go", "Go"
	}
	coll, uiTF, npTF, ok := buildDualFontCollection(uiFamily, uiWeight, lyricFamily, lyricWeight)

	fontCacheMu.Lock()
	if ok {
		th.Shaper = text.NewShaper(text.WithCollection(coll))
		th.Face = uiTF
	} else {
		th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
		th.Face = "Go"
		uiTF = "Go"
		npTF = "Go"
	}
	fontCacheMu.Unlock()

	return uiTF, npTF
}

func UpdateThemeFonts(th *material.Theme, uiFamily string, uiWeight int, lyricFamily string, lyricWeight int) (uiFace, lyricFace font.Typeface) {
	return applyFontsToTheme(th, uiFamily, uiWeight, lyricFamily, lyricWeight)
}

func UpdateThemeFont(th *material.Theme, uiFontFamily string) {
	applyFontsToTheme(th, uiFontFamily, 400, "", 600)
}

func NewThemeWithFonts(uiFam string, uiWeight int, lyricFam string, lyricWeight int) (*material.Theme, font.Typeface, font.Typeface) {
	th := material.NewTheme()
	uiTF, lyricTF := applyFontsToTheme(th, uiFam, uiWeight, lyricFam, lyricWeight)
	th.TextSize = 14
	applyThemePalette(th, lightPalette())
	return th, uiTF, lyricTF
}

func NewTheme(uiFontFamily string) *material.Theme {
	th, _, _ := NewThemeWithFonts(uiFontFamily, 400, "", 600)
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

var (
	durationStrTable   [3600]string
	percentStrTable    [101]string
	trackIndexStrTable [1000]string
)

func init() {
	for i := range durationStrTable {
		durationStrTable[i] = fmt.Sprintf("%02d:%02d", i/60, i%60)
	}
	for i := range percentStrTable {
		percentStrTable[i] = strconv.Itoa(i) + "%"
	}
	for i := range trackIndexStrTable {
		trackIndexStrTable[i] = strconv.Itoa(i)
	}
}

func formatDurationMs(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	if sec < int64(len(durationStrTable)) {
		return durationStrTable[sec]
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

func formatPercent(pct int) string {
	if pct >= 0 && pct < len(percentStrTable) {
		return percentStrTable[pct]
	}
	return strconv.Itoa(pct) + "%"
}

func formatTrackIndex(n int) string {
	if n >= 0 && n < len(trackIndexStrTable) {
		return trackIndexStrTable[n]
	}
	return strconv.Itoa(n)
}
