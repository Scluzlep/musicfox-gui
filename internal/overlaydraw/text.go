package overlaydraw

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"strings"
	"sync"

	"github.com/Scluzlep/musicfox-gui/internal/ui/fonts"
	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

var (
	sfntCacheMu sync.Mutex
	sfntCache   = make(map[string]*sfnt.Font)
	barlowSFNT  [2]*sfnt.Font // [0]=Regular, [1]=Bold
	barlowOnce  sync.Once
)

func parseSFNTBytes(raw []byte) (*sfnt.Font, error) {
	f, err := sfnt.Parse(raw)
	if err == nil || len(raw) < 12 {
		return f, err
	}
	numTables := int(binary.BigEndian.Uint16(raw[4:6]))
	if numTables <= 0 || 12+numTables*16 > len(raw) {
		return f, err
	}
	// Keep sorted table tags intact and clear only unsupported GPOS/GSUB entries.
	buf := append([]byte(nil), raw...)
	patched := false
	for i := 0; i < numTables; i++ {
		off := 12 + i*16
		tag := binary.BigEndian.Uint32(buf[off : off+4])
		if tag == 0x47504f53 || tag == 0x47535542 {
			clear(buf[off+8 : off+16])
			patched = true
		}
	}
	if patched {
		return sfnt.Parse(buf)
	}
	return f, err
}

func loadBarlowSFNT() [2]*sfnt.Font {
	barlowOnce.Do(func() {
		if f, err := parseSFNTBytes(fonts.BarlowRegular); err == nil {
			barlowSFNT[0] = f
		}
		if f, err := parseSFNTBytes(fonts.BarlowBold); err == nil {
			barlowSFNT[1] = f
		}
		if barlowSFNT[1] == nil {
			barlowSFNT[1] = barlowSFNT[0]
		}
	})
	return barlowSFNT
}

// LoadFontSFNT loads an sfnt.Font from a .ttf/.otf/.ttc/.otc path and face index (cached).
func LoadFontSFNT(path string, idx int) *sfnt.Font {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if idx < 0 {
		idx = 0
	}
	key := fmt.Sprintf("%s#%d", path, idx)
	sfntCacheMu.Lock()
	defer sfntCacheMu.Unlock()
	if f, ok := sfntCache[key]; ok {
		return f
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	coll, err := sfnt.ParseCollection(data)
	if err != nil || coll.NumFonts() == 0 {
		return nil
	}
	if idx >= coll.NumFonts() {
		idx = 0
	}
	ft, err := coll.Font(idx)
	if err != nil {
		return nil
	}
	sfntCache[key] = ft
	return ft
}

type FontSlot struct {
	sfFonts [2]*sfnt.Font
	faces   [2]xfont.Face
	px      int
	ascent  int
	height  int
}

func newFontSlot(primary, fallback *sfnt.Font, px int) *FontSlot {
	if px < 6 {
		px = 6
	}
	if primary == nil {
		primary = fallback
		fallback = nil
	}
	if primary == nil {
		b := loadBarlowSFNT()
		primary = b[0]
	}
	s := &FontSlot{
		sfFonts: [2]*sfnt.Font{primary, fallback},
		px:      px,
	}
	opts := &opentype.FaceOptions{
		Size:    float64(px),
		DPI:     72,
		Hinting: xfont.HintingFull,
	}
	if primary != nil {
		s.faces[0], _ = opentype.NewFace(primary, opts)
	}
	if fallback != nil && fallback != primary {
		s.faces[1], _ = opentype.NewFace(fallback, opts)
	}
	if s.faces[0] != nil {
		m := s.faces[0].Metrics()
		s.ascent = m.Ascent.Ceil()
		s.height = (m.Ascent + m.Descent).Ceil()
	}
	if s.height <= 0 {
		s.ascent = px * 4 / 5
		s.height = px + 2
	}
	return s
}

func (s *FontSlot) Close() {
	if s == nil {
		return
	}
	for i := range s.faces {
		if s.faces[i] != nil {
			_ = s.faces[i].Close()
			s.faces[i] = nil
		}
	}
}

func (s *FontSlot) faceForRune(r rune, buf *sfnt.Buffer) xfont.Face {
	if s == nil {
		return nil
	}
	for i := 0; i < 2; i++ {
		if s.sfFonts[i] == nil || s.faces[i] == nil {
			continue
		}
		if gid, err := s.sfFonts[i].GlyphIndex(buf, r); err == nil && gid != 0 {
			return s.faces[i]
		}
	}
	if s.faces[0] != nil {
		return s.faces[0]
	}
	return s.faces[1]
}

// FontSet caches scaled font slots for overlay rendering (Mini bar, queue drawer, badges).
type FontSet struct {
	DPI     float32
	Title   *FontSlot
	Body    *FontSlot
	Small   *FontSlot
	Badge   *FontSlot
	TitlePx int
	BodyPx  int
	SmallPx int

	RegFont  *sfnt.Font
	BoldFont *sfnt.Font
}

func (f *FontSet) SetFonts(reg, bold *sfnt.Font) {
	if reg == nil {
		reg = bold
	}
	if bold == nil {
		bold = reg
	}
	if f.RegFont == reg && f.BoldFont == bold {
		return
	}
	f.RegFont = reg
	f.BoldFont = bold
	f.Release()
}

func (f *FontSet) Ensure(dpi float32) {
	if dpi <= 0 {
		dpi = 1.0
	}
	if f.Title != nil && math.Abs(float64(f.DPI-dpi)) < 0.01 {
		return
	}
	f.Release()
	f.DPI = dpi

	b := loadBarlowSFNT()
	regCJK := f.RegFont
	boldCJK := f.BoldFont
	if regCJK == nil {
		regCJK = b[0]
	}
	if boldCJK == nil {
		boldCJK = regCJK
	}

	f.TitlePx = DpPx(13.0, dpi)
	f.BodyPx = DpPx(12.5, dpi)
	f.SmallPx = DpPx(11.0, dpi)
	badgePx := DpPx(10.0, dpi)

	f.Title = newFontSlot(boldCJK, b[1], f.TitlePx)
	f.Body = newFontSlot(regCJK, b[0], f.BodyPx)
	f.Small = newFontSlot(regCJK, b[0], f.SmallPx)
	f.Badge = newFontSlot(boldCJK, b[1], badgePx)
}

func (f *FontSet) Release() {
	for _, s := range []*FontSlot{f.Title, f.Body, f.Small, f.Badge} {
		s.Close()
	}
	f.Title, f.Body, f.Small, f.Badge = nil, nil, nil, nil
	f.DPI = 0
}

func MeasureString(slot *FontSlot, txt string) (w, h int) {
	if slot == nil || txt == "" {
		if slot != nil {
			return 0, slot.height
		}
		return 0, 0
	}
	var buf sfnt.Buffer
	var adv fixed.Int26_6
	for _, r := range txt {
		face := slot.faceForRune(r, &buf)
		if face == nil {
			continue
		}
		if a, ok := face.GlyphAdvance(r); ok {
			adv += a
		}
	}
	return adv.Ceil(), slot.height
}

func truncateEllipsis(slot *FontSlot, txt string, maxW int) string {
	if slot == nil || txt == "" || maxW <= 0 {
		return ""
	}
	w, _ := MeasureString(slot, txt)
	if w <= maxW {
		return txt
	}
	ellipsis := "..."
	ew, _ := MeasureString(slot, ellipsis)
	if ew >= maxW {
		return ""
	}
	runes := []rune(txt)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cw, _ := MeasureString(slot, string(runes[:mid])+ellipsis)
		if cw <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ellipsis
	}
	return string(runes[:lo]) + ellipsis
}

// DrawTextAlpha draws txt onto an alpha mask starting with top-left baseline derived from (x, topY), clipped to clipRect.
func DrawTextAlpha(dst *image.Alpha, slot *FontSlot, txt string, x, topY int, clipRect image.Rectangle) {
	if dst == nil || slot == nil || txt == "" {
		return
	}
	clip := clipRect.Intersect(dst.Bounds())
	if clip.Empty() {
		return
	}
	var buf sfnt.Buffer
	dot := fixed.Point26_6{
		X: fixed.I(x),
		Y: fixed.I(topY + slot.ascent),
	}
	for _, r := range txt {
		face := slot.faceForRune(r, &buf)
		if face == nil {
			continue
		}
		dr, mask, maskp, adv, ok := face.Glyph(dot, r)
		if !ok {
			continue
		}
		if mask != nil && !dr.Empty() {
			drawClip := dr.Intersect(clip)
			if !drawClip.Empty() {
				for py := drawClip.Min.Y; py < drawClip.Max.Y; py++ {
					my := maskp.Y + (py - dr.Min.Y)
					dstRow := (py - dst.Rect.Min.Y) * dst.Stride
					for px := drawClip.Min.X; px < drawClip.Max.X; px++ {
						mx := maskp.X + (px - dr.Min.X)
						_, _, _, ma := mask.At(mx, my).RGBA()
						a8 := uint8(ma >> 8)
						if a8 == 0 {
							continue
						}
						idx := dstRow + (px - dst.Rect.Min.X)
						if a8 > dst.Pix[idx] {
							dst.Pix[idx] = a8
						}
					}
				}
			}
		}
		dot.X += adv
	}
}

func (f *FontSet) DrawText(s *Surface, slot *FontSlot, txt string, box image.Rectangle, col color.NRGBA, align TextAlign) {
	if s == nil || s.RGBA == nil || slot == nil || txt == "" || col.A == 0 || box.Empty() {
		return
	}
	drawTxt := txt
	maxW := box.Dx()
	tw, th := MeasureString(slot, drawTxt)
	if tw > maxW {
		drawTxt = truncateEllipsis(slot, txt, maxW)
		if drawTxt == "" {
			return
		}
		tw, th = MeasureString(slot, drawTxt)
	}
	var x int
	switch align {
	case AlignCenter:
		x = box.Min.X + (box.Dx()-tw)/2
	case AlignRight:
		x = box.Max.X - tw
	default:
		x = box.Min.X
	}
	if x < box.Min.X {
		x = box.Min.X
	}
	topY := box.Min.Y + (box.Dy()-th)/2
	if topY < box.Min.Y {
		topY = box.Min.Y
	}
	mask := s.EnsureIconMask(box.Dx(), box.Dy())
	localClip := image.Rect(0, 0, box.Dx(), box.Dy())
	DrawTextAlpha(mask, slot, drawTxt, x-box.Min.X, topY-box.Min.Y, localClip)
	s.CompositeAlphaMask(box, mask, col)
}
