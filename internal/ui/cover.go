package ui

import (
	"bytes"
	"container/list"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"gioui.org/op/paint"
	"golang.org/x/image/draw"
)

type coverEntry struct {
	key       string
	elem      *list.Element
	op        paint.ImageOp
	palette   [4]color.NRGBA
	ambientOp paint.ImageOp
	ready     bool
	loading   bool
}

type CoverManager struct {
	mu           sync.Mutex
	cache        map[string]*coverEntry
	order        *list.List
	maxEntries   int
	onInvalidate func()
	proxyMode    string
	httpClient   *http.Client
	fetchSem     chan struct{}

	ambientCache map[[4]color.NRGBA]paint.ImageOp
	dailyHeroOp  paint.ImageOp
	hasDailyHero bool
}

var defaultFluidPalette = [4]color.NRGBA{
	{R: 51, G: 94, B: 234, A: 255},
	{R: 38, G: 68, B: 146, A: 255},
	{R: 118, G: 52, B: 92, A: 255},
	{R: 28, G: 30, B: 36, A: 255},
}

func NewCoverManager(onInvalidate func()) *CoverManager {
	mode := normalizeProxyMode(os.Getenv("MUSICFOX_PROXY_MODE"))
	m := &CoverManager{
		cache:        make(map[string]*coverEntry),
		order:        list.New(),
		maxEntries:   32,
		onInvalidate: onInvalidate,
		proxyMode:    mode,
		httpClient:   buildCoverHTTPClient(mode),
		fetchSem:     make(chan struct{}, 4),
		ambientCache: make(map[[4]color.NRGBA]paint.ImageOp),
	}
	m.ambientCache[defaultFluidPalette] = buildAmbientOp(defaultFluidPalette)
	return m
}

func normalizeProxyMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), "system") {
		return "system"
	}
	return "direct"
}

func buildCoverHTTPClient(mode string) *http.Client {
	tr := &http.Transport{Proxy: nil}
	if mode == "system" {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: tr,
	}
}

func (m *CoverManager) SetProxyMode(mode string) {
	norm := normalizeProxyMode(mode)
	m.mu.Lock()
	if m.proxyMode != norm {
		m.proxyMode = norm
		m.httpClient = buildCoverHTTPClient(norm)
	}
	m.mu.Unlock()
}

func coverBucketSize(sizeParam int) int {
	if sizeParam > 0 && sizeParam <= 96 {
		return 84
	}
	if sizeParam > 0 && sizeParam <= 240 {
		return 180
	}
	return 320
}

func (m *CoverManager) Get(rawURL string, sizeParam int) (paint.ImageOp, [4]color.NRGBA, bool) {
	if rawURL == "" {
		return paint.ImageOp{}, defaultFluidPalette, false
	}
	bucket := coverBucketSize(sizeParam)
	url := normalizeCoverURL(rawURL, bucket)
	key := fmt.Sprintf("%d|%s", bucket, url)

	m.mu.Lock()
	entry, ok := m.cache[key]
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
	entry = &coverEntry{key: key, loading: true, palette: defaultFluidPalette}
	entry.elem = m.order.PushBack(entry)
	m.cache[key] = entry
	for m.order.Len() > m.maxEntries {
		front := m.order.Front()
		if front == nil {
			break
		}
		evict := front.Value.(*coverEntry)
		m.order.Remove(front)
		evict.elem = nil
		if cur, exists := m.cache[evict.key]; exists && cur == evict {
			delete(m.cache, evict.key)
		}
	}
	client := m.httpClient
	m.mu.Unlock()

	go m.fetch(client, key, url, bucket, entry)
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

func (m *CoverManager) fetch(client *http.Client, key, url string, bucket int, entry *coverEntry) {
	ok := false
	defer func() {
		if !ok {
			m.mu.Lock()
			if cur, exists := m.cache[key]; exists && cur == entry {
				delete(m.cache, key)
			}
			if entry.elem != nil {
				m.order.Remove(entry.elem)
				entry.elem = nil
			}
			m.mu.Unlock()
		}
	}()

	m.fetchSem <- struct{}{}
	defer func() { <-m.fetchSem }()

	m.mu.Lock()
	stillActive := m.cache[key] == entry
	m.mu.Unlock()
	if !stillActive {
		return
	}

	resp, err := client.Get(url)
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
	srcRect := b
	if b.Dx() > b.Dy() {
		diff := (b.Dx() - b.Dy()) / 2
		srcRect = image.Rect(b.Min.X+diff, b.Min.Y, b.Min.X+diff+b.Dy(), b.Max.Y)
	} else if b.Dy() > b.Dx() {
		diff := (b.Dy() - b.Dx()) / 2
		srcRect = image.Rect(b.Min.X, b.Min.Y+diff, b.Max.X, b.Min.Y+diff+b.Dx())
	}

	targetSize := bucket
	if srcRect.Dx() > 0 && srcRect.Dx() < targetSize {
		targetSize = srcRect.Dx()
	}
	if targetSize < 48 {
		targetSize = 48
	}
	dst := image.NewRGBA(image.Rect(0, 0, targetSize, targetSize))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, srcRect, draw.Over, nil)

	pal := extractQuadrantPalette(dst)
	imgOp := paint.NewImageOp(dst)
	ambOp := buildAmbientOp(pal)

	m.mu.Lock()
	entry.op = imgOp
	entry.palette = pal
	entry.ambientOp = ambOp
	entry.ready = true
	entry.loading = false
	if len(m.ambientCache) >= 12 {
		clear(m.ambientCache)
	}
	m.ambientCache[pal] = ambOp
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
	step := b.Dx() / 16
	if step < 2 {
		step = 2
	}
	var out [4]color.NRGBA
	for qi, q := range quads {
		var sr, sg, sb, count uint64
		for y := q.Min.Y; y < q.Max.Y; y += step {
			for x := q.Min.X; x < q.Max.X; x += step {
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
		avg := (r + g + bl) / 3.0
		r = avg + (r-avg)*1.3
		g = avg + (g-avg)*1.3
		bl = avg + (bl-avg)*1.3
		maxC := math.Max(r, math.Max(g, bl))
		if maxC > 148 {
			scale := 148.0 / maxC
			r *= scale
			g *= scale
			bl *= scale
		}
		if maxC < 44 {
			r = math.Max(r, 28)
			g = math.Max(g, 32)
			bl = math.Max(bl, 42)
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

// RenderFluidBackground returns a cached static smooth gradient ImageOp for pal.
// It never calls paint.NewImageOp per frame so idle CPU/GPU usage stays near zero.
func (m *CoverManager) RenderFluidBackground(pal [4]color.NRGBA, _ float64) paint.ImageOp {
	m.mu.Lock()
	if op, ok := m.ambientCache[pal]; ok {
		m.mu.Unlock()
		return op
	}
	m.mu.Unlock()

	op := buildAmbientOp(pal)

	m.mu.Lock()
	if len(m.ambientCache) >= 12 {
		clear(m.ambientCache)
	}
	m.ambientCache[pal] = op
	m.mu.Unlock()
	return op
}

func (m *CoverManager) DailyHeroGradientOp() paint.ImageOp {
	m.mu.Lock()
	if m.hasDailyHero {
		op := m.dailyHeroOp
		m.mu.Unlock()
		return op
	}
	m.mu.Unlock()

	const w, h = 64, 32
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	c0 := color.NRGBA{R: 51, G: 94, B: 234, A: 255}  // YesPlayMusic indigo
	c1 := color.NRGBA{R: 132, G: 76, B: 214, A: 255} // soft violet midpoint
	c2 := color.NRGBA{R: 235, G: 96, B: 112, A: 255} // warm coral accent
	for y := 0; y < h; y++ {
		ny := float64(y) / float64(h-1)
		row := y * img.Stride
		for x := 0; x < w; x++ {
			nx := float64(x) / float64(w-1)
			t := 0.72*nx + 0.28*ny
			var r, g, b float64
			if t < 0.55 {
				u := t / 0.55
				r = float64(c0.R)*(1-u) + float64(c1.R)*u
				g = float64(c0.G)*(1-u) + float64(c1.G)*u
				b = float64(c0.B)*(1-u) + float64(c1.B)*u
			} else {
				u := (t - 0.55) / 0.45
				r = float64(c1.R)*(1-u) + float64(c2.R)*u
				g = float64(c1.G)*(1-u) + float64(c2.G)*u
				b = float64(c1.B)*(1-u) + float64(c2.B)*u
			}
			off := row + x*4
			img.Pix[off+0] = clampByte(r)
			img.Pix[off+1] = clampByte(g)
			img.Pix[off+2] = clampByte(b)
			img.Pix[off+3] = 255
		}
	}
	op := paint.NewImageOp(img)
	m.mu.Lock()
	m.dailyHeroOp = op
	m.hasDailyHero = true
	m.mu.Unlock()
	return op
}

func buildAmbientOp(pal [4]color.NRGBA) paint.ImageOp {
	const w, h = 48, 32
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cx := [4]float64{0.22, 0.78, 0.28, 0.74}
	cy := [4]float64{0.26, 0.30, 0.76, 0.74}

	for y := 0; y < h; y++ {
		ny := float64(y) / float64(h-1)
		row := y * img.Stride
		for x := 0; x < w; x++ {
			nx := float64(x) / float64(w-1)
			var wr, wg, wb, wsum float64
			for i := 0; i < 4; i++ {
				dx := nx - cx[i]
				dy := ny - cy[i]
				weight := 1.0 / (0.11 + dx*dx + dy*dy)
				wr += float64(pal[i].R) * weight
				wg += float64(pal[i].G) * weight
				wb += float64(pal[i].B) * weight
				wsum += weight
			}
			vx := nx - 0.5
			vy := ny - 0.5
			vig := 1.0 - 0.34*(vx*vx+vy*vy)
			off := row + x*4
			img.Pix[off+0] = clampByte((wr / wsum) * vig)
			img.Pix[off+1] = clampByte((wg / wsum) * vig)
			img.Pix[off+2] = clampByte((wb / wsum) * vig)
			img.Pix[off+3] = 255
		}
	}
	return paint.NewImageOp(img)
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
