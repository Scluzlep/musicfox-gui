package ui

import (
	"bytes"
	"container/list"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"gioui.org/op/paint"
	"golang.org/x/image/draw"
)

type coverEntry struct {
	url     string
	elem    *list.Element
	op      paint.ImageOp
	palette [4]color.NRGBA
	ready   bool
	loading bool
}

type CoverManager struct {
	mu           sync.Mutex
	cache        map[string]*coverEntry
	order        *list.List
	maxEntries   int
	onInvalidate func()
	httpClient   *http.Client

	fluidBuf *image.RGBA
}

var defaultFluidPalette = [4]color.NRGBA{
	{R: 28, G: 58, B: 112, A: 255},
	{R: 18, G: 84, B: 116, A: 255},
	{R: 88, G: 36, B: 84, A: 255},
	{R: 16, G: 32, B: 56, A: 255},
}

func NewCoverManager(onInvalidate func()) *CoverManager {
	return &CoverManager{
		cache:        make(map[string]*coverEntry),
		order:        list.New(),
		maxEntries:   160,
		onInvalidate: onInvalidate,
		httpClient:   &http.Client{Timeout: 15 * time.Second},
		fluidBuf:     image.NewRGBA(image.Rect(0, 0, 48, 32)),
	}
}

func (m *CoverManager) Get(rawURL string, sizeParam int) (paint.ImageOp, [4]color.NRGBA, bool) {
	if rawURL == "" {
		return paint.ImageOp{}, defaultFluidPalette, false
	}
	url := normalizeCoverURL(rawURL, sizeParam)

	m.mu.Lock()
	entry, ok := m.cache[url]
	if ok {
		if entry.elem != nil {
			m.order.MoveToBack(entry.elem)
		}
		op := entry.op
		pal := entry.palette
		ready := entry.ready
		m.mu.Unlock()
		return op, pal, ready
	}
	entry = &coverEntry{url: url, loading: true, palette: defaultFluidPalette}
	entry.elem = m.order.PushBack(entry)
	m.cache[url] = entry
	for m.order.Len() > m.maxEntries {
		front := m.order.Front()
		if front == nil {
			break
		}
		evict := front.Value.(*coverEntry)
		m.order.Remove(front)
		evict.elem = nil
		if cur, exists := m.cache[evict.url]; exists && cur == evict {
			delete(m.cache, evict.url)
		}
	}
	m.mu.Unlock()

	go m.fetch(url, entry)
	return paint.ImageOp{}, defaultFluidPalette, false
}

func normalizeCoverURL(raw string, sizeParam int) string {
	u := strings.Replace(raw, "http://", "https://", 1)
	if sizeParam > 0 && strings.Contains(u, "music.126.net") && !strings.Contains(u, "param=") {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u = u + sep + "param=" + itoa(sizeParam) + "y" + itoa(sizeParam)
	}
	return u
}

func (m *CoverManager) fetch(url string, entry *coverEntry) {
	ok := false
	defer func() {
		if !ok {
			m.mu.Lock()
			if cur, exists := m.cache[url]; exists && cur == entry {
				delete(m.cache, url)
			}
			if entry.elem != nil {
				m.order.Remove(entry.elem)
				entry.elem = nil
			}
			m.mu.Unlock()
		}
	}()

	resp, err := m.httpClient.Get(url)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return
	}
	src, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return
	}

	b := src.Bounds()
	targetSize := 320
	if b.Dx() < targetSize {
		targetSize = b.Dx()
	}
	if targetSize < 64 {
		targetSize = 64
	}
	dst := image.NewRGBA(image.Rect(0, 0, targetSize, targetSize))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)

	pal := extractQuadrantPalette(dst)
	imgOp := paint.NewImageOp(dst)

	m.mu.Lock()
	entry.op = imgOp
	entry.palette = pal
	entry.ready = true
	entry.loading = false
	ok = true
	m.mu.Unlock()

	if m.onInvalidate != nil {
		m.onInvalidate()
	}
}

func extractQuadrantPalette(img *image.RGBA) [4]color.NRGBA {
	b := img.Bounds()
	midX := b.Min.X + b.Dx()/2
	midY := b.Min.Y + b.Dy()/2
	quads := [4]image.Rectangle{
		image.Rect(b.Min.X, b.Min.Y, midX, midY),
		image.Rect(midX, b.Min.Y, b.Max.X, midY),
		image.Rect(b.Min.X, midY, midX, b.Max.Y),
		image.Rect(midX, midY, b.Max.X, b.Max.Y),
	}
	var out [4]color.NRGBA
	for qi, q := range quads {
		var sr, sg, sb, count uint64
		for y := q.Min.Y; y < q.Max.Y; y += 6 {
			for x := q.Min.X; x < q.Max.X; x += 6 {
				c := img.RGBAAt(x, y)
				sr += uint64(c.R)
				sg += uint64(c.G)
				sb += uint64(c.B)
				count++
			}
		}
		if count == 0 {
			out[qi] = defaultFluidPalette[qi]
			continue
		}
		r := float64(sr / count)
		g := float64(sg / count)
		bl := float64(sb / count)
		// Gently enrich saturation and clamp luminance so text contrast stays legible.
		avg := (r + g + bl) / 3.0
		r = avg + (r-avg)*1.35
		g = avg + (g-avg)*1.35
		bl = avg + (bl-avg)*1.35
		maxC := math.Max(r, math.Max(g, bl))
		if maxC > 145 {
			scale := 145.0 / maxC
			r *= scale
			g *= scale
			bl *= scale
		}
		if maxC < 45 {
			r = math.Max(r, 24)
			g = math.Max(g, 34)
			bl = math.Max(bl, 54)
		}
		out[qi] = color.NRGBA{
			R: clampByte(r),
			G: clampByte(g),
			B: clampByte(bl),
			A: 255,
		}
	}
	return out
}

// RenderFluidBackground generates a low-res smooth animated mesh texture scaled by D3D11.
func (m *CoverManager) RenderFluidBackground(pal [4]color.NRGBA, phase float64) paint.ImageOp {
	const w, h = 48, 32
	pix := m.fluidBuf.Pix
	stride := m.fluidBuf.Stride

	// Four gently orbiting color centers
	cx := [4]float64{
		0.25 + 0.18*math.Sin(phase*0.55),
		0.75 + 0.18*math.Cos(phase*0.43),
		0.30 + 0.20*math.Cos(phase*0.37+1.1),
		0.72 + 0.19*math.Sin(phase*0.49+2.2),
	}
	cy := [4]float64{
		0.28 + 0.18*math.Cos(phase*0.47),
		0.32 + 0.18*math.Sin(phase*0.51+0.8),
		0.74 + 0.17*math.Sin(phase*0.41+1.9),
		0.76 + 0.16*math.Cos(phase*0.39+2.7),
	}

	for y := 0; y < h; y++ {
		ny := float64(y) / float64(h-1)
		row := y * stride
		for x := 0; x < w; x++ {
			nx := float64(x) / float64(w-1)
			var wr, wg, wb, wsum float64
			for i := 0; i < 4; i++ {
				dx := nx - cx[i]
				dy := ny - cy[i]
				weight := 1.0 / (0.09 + dx*dx + dy*dy)
				wr += float64(pal[i].R) * weight
				wg += float64(pal[i].G) * weight
				wb += float64(pal[i].B) * weight
				wsum += weight
			}
			// Subtle vignette darkening
			vx := nx - 0.5
			vy := ny - 0.5
			vig := 1.0 - 0.38*(vx*vx+vy*vy)
			off := row + x*4
			pix[off+0] = clampByte((wr / wsum) * vig)
			pix[off+1] = clampByte((wg / wsum) * vig)
			pix[off+2] = clampByte((wb / wsum) * vig)
			pix[off+3] = 255
		}
	}
	return paint.NewImageOp(m.fluidBuf)
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
