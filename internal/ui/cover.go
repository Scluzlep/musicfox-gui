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
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"golang.org/x/image/draw"
)

type coverEntry struct {
	key        string
	bucket     int
	elem       *list.Element
	op         paint.ImageOp
	blurOp     paint.ImageOp
	blurSoftOp paint.ImageOp
	hasBlur    bool
	palette    [4]color.NRGBA
	accent     color.NRGBA
	hasAccent  bool
	bytes      int
	ready      bool
	loading    bool
}

func (e *coverEntry) isHero() bool {
	if e.bucket >= 400 {
		return true
	}
	if idx := strings.IndexByte(e.key, '|'); idx > 0 {
		if b, err := strconv.Atoi(e.key[:idx]); err == nil && b >= 400 {
			return true
		}
	}
	return false
}

type CoverHero struct {
	Op           paint.ImageOp
	Ready        bool
	BgBlurOp     paint.ImageOp
	BgBlurSoftOp paint.ImageOp
	HasBlur      bool
	Palette      [4]color.NRGBA
	Accent       color.NRGBA
	HasAccent    bool
}

type CoverManager struct {
	mu             sync.Mutex
	cache          map[string]*coverEntry
	order          *list.List
	maxEntries     int
	totalBytes     int
	maxBytes       int
	maxHeroEntries int
	onInvalidate   func()
	proxyMode      string
	httpClient     *http.Client
	fetchSem       chan struct{}

	ambientCache map[[4]color.NRGBA]paint.ImageOp
	dailyHeroOp  paint.ImageOp
	hasDailyHero bool

	pinnedKey string
	lastHero  CoverHero
}

var defaultFluidPalette = [4]color.NRGBA{
	{R: 32, G: 34, B: 40, A: 255},
	{R: 26, G: 28, B: 34, A: 255},
	{R: 36, G: 36, B: 42, A: 255},
	{R: 22, G: 24, B: 28, A: 255},
}

func NewCoverManager(onInvalidate func()) *CoverManager {
	mode := normalizeProxyMode(os.Getenv("MUSICFOX_PROXY_MODE"))
	m := &CoverManager{
		cache:          make(map[string]*coverEntry),
		order:          list.New(),
		maxEntries:     64,
		maxBytes:       12 << 20, // 12 MiB
		maxHeroEntries: 2,
		onInvalidate:   onInvalidate,
		proxyMode:      mode,
		httpClient:     buildCoverHTTPClient(mode),
		fetchSem:       make(chan struct{}, 4),
		ambientCache:   make(map[[4]color.NRGBA]paint.ImageOp),
		lastHero:       CoverHero{Palette: defaultFluidPalette},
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
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.TLSHandshakeTimeout = 8 * time.Second
	if mode == "system" {
		tr.Proxy = config.SystemProxyForRequest
	} else {
		tr.Proxy = nil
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
	if sizeParam > 0 && sizeParam <= 64 {
		return 56
	}
	if sizeParam > 0 && sizeParam <= 110 {
		return 88
	}
	if sizeParam > 0 && sizeParam <= 240 {
		return 192
	}
	if sizeParam > 0 && sizeParam <= 380 {
		return 260
	}
	return 480
}

func (m *CoverManager) removeEntryLocked(evict *coverEntry) {
	if evict == nil {
		return
	}
	if evict.elem != nil {
		m.order.Remove(evict.elem)
		evict.elem = nil
	}
	if cur, exists := m.cache[evict.key]; exists && cur == evict {
		delete(m.cache, evict.key)
	}
	m.totalBytes -= evict.bytes
	if m.totalBytes < 0 {
		m.totalBytes = 0
	}
	evict.bytes = 0
	evict.op = paint.ImageOp{}
	evict.blurOp = paint.ImageOp{}
	evict.blurSoftOp = paint.ImageOp{}
	evict.hasBlur = false
}

func (m *CoverManager) evictLocked() {
	if m.maxHeroEntries > 0 {
		heroCount := 0
		for el := m.order.Front(); el != nil; el = el.Next() {
			if el.Value.(*coverEntry).isHero() {
				heroCount++
			}
		}
		for heroCount > m.maxHeroEntries {
			var victim *coverEntry
			for el := m.order.Front(); el != nil; el = el.Next() {
				e := el.Value.(*coverEntry)
				if !e.isHero() || (e.key != "" && e.key == m.pinnedKey) {
					continue
				}
				victim = e
				break
			}
			if victim == nil {
				break
			}
			m.removeEntryLocked(victim)
			heroCount--
		}
	}

	for m.order.Len() > m.maxEntries || (m.maxBytes > 0 && m.totalBytes > m.maxBytes) {
		var victim *coverEntry
		for el := m.order.Front(); el != nil; el = el.Next() {
			evict := el.Value.(*coverEntry)
			if evict.key != "" && evict.key == m.pinnedKey {
				continue
			}
			victim = evict
			break
		}
		if victim == nil {
			break
		}
		m.removeEntryLocked(victim)
	}
}

// TrimToPinned evicts all ready/non-loading cover entries except the currently pinned hero
// and resets ambientCache to only the default and pinned palettes.
func (m *CoverManager) TrimToPinned() {
	m.mu.Lock()
	for el := m.order.Front(); el != nil; {
		next := el.Next()
		e := el.Value.(*coverEntry)
		if e.key != m.pinnedKey && !e.loading {
			m.removeEntryLocked(e)
		}
		el = next
	}

	pinnedPal := m.lastHero.Palette
	if m.pinnedKey != "" {
		if pinnedEntry, ok := m.cache[m.pinnedKey]; ok && pinnedEntry.ready {
			pinnedPal = pinnedEntry.palette
		}
	}
	var pinnedOp paint.ImageOp
	hasPinnedPal := false
	if pinnedPal != ([4]color.NRGBA{}) && pinnedPal != defaultFluidPalette {
		if op, ok := m.ambientCache[pinnedPal]; ok {
			pinnedOp = op
			hasPinnedPal = true
		}
	}
	defOp, hasDef := m.ambientCache[defaultFluidPalette]
	clear(m.ambientCache)
	if hasDef {
		m.ambientCache[defaultFluidPalette] = defOp
	} else {
		m.ambientCache[defaultFluidPalette] = buildAmbientOp(defaultFluidPalette)
	}
	if hasPinnedPal {
		m.ambientCache[pinnedPal] = pinnedOp
	}
	m.mu.Unlock()
}

func (m *CoverManager) GetHero(rawURL string) CoverHero {
	if rawURL == "" {
		m.mu.Lock()
		m.pinnedKey = ""
		m.mu.Unlock()
		return CoverHero{Palette: defaultFluidPalette}
	}
	bucket := coverBucketSize(0)
	url := normalizeCoverURL(rawURL, bucket)
	key := fmt.Sprintf("%d|%s", bucket, url)

	m.mu.Lock()
	m.pinnedKey = key
	if entry, ok := m.cache[key]; ok {
		if entry.elem != nil {
			m.order.MoveToBack(entry.elem)
		}
		if entry.ready {
			m.lastHero = CoverHero{
				Op:           entry.op,
				Ready:        true,
				BgBlurOp:     entry.blurOp,
				BgBlurSoftOp: entry.blurSoftOp,
				HasBlur:      entry.hasBlur,
				Palette:      entry.palette,
				Accent:       entry.accent,
				HasAccent:    entry.hasAccent,
			}
			res := m.lastHero
			m.mu.Unlock()
			return res
		}
		// Still loading: keep last ready hero background & accent to avoid blue/blank flicker.
		res := CoverHero{
			BgBlurOp:     m.lastHero.BgBlurOp,
			BgBlurSoftOp: m.lastHero.BgBlurSoftOp,
			HasBlur:      m.lastHero.HasBlur,
			Palette:      m.lastHero.Palette,
			Accent:       m.lastHero.Accent,
			HasAccent:    m.lastHero.HasAccent,
		}
		if res.Palette == ([4]color.NRGBA{}) {
			res.Palette = defaultFluidPalette
		}
		m.mu.Unlock()
		return res
	}
	entry := &coverEntry{key: key, bucket: bucket, loading: true, palette: defaultFluidPalette}
	entry.elem = m.order.PushBack(entry)
	m.cache[key] = entry
	m.evictLocked()
	client := m.httpClient
	res := CoverHero{
		BgBlurOp:     m.lastHero.BgBlurOp,
		BgBlurSoftOp: m.lastHero.BgBlurSoftOp,
		HasBlur:      m.lastHero.HasBlur,
		Palette:      m.lastHero.Palette,
		Accent:       m.lastHero.Accent,
		HasAccent:    m.lastHero.HasAccent,
	}
	if res.Palette == ([4]color.NRGBA{}) {
		res.Palette = defaultFluidPalette
	}
	m.mu.Unlock()

	go m.fetch(client, key, url, bucket, entry)
	return res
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
	entry = &coverEntry{key: key, bucket: bucket, loading: true, palette: defaultFluidPalette}
	entry.elem = m.order.PushBack(entry)
	m.cache[key] = entry
	m.evictLocked()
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
				m.removeEntryLocked(entry)
			} else if entry.elem != nil {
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

	imgOp := paint.NewImageOp(dst)
	pal := defaultFluidPalette
	var (
		ambOp      paint.ImageOp
		hasAmb     bool
		blurOp     paint.ImageOp
		blurSoftOp paint.ImageOp
		blurBytes  int
		hasBlur    bool
		accent     color.NRGBA
		hasAccent  bool
	)
	if bucket >= 400 {
		pal = extractQuadrantPalette(dst)
		ambOp = buildAmbientOp(pal)
		hasAmb = true
		accent, hasAccent = extractDominantAccent(dst)
		blurOp, blurSoftOp, blurBytes = buildBlurredCoverOp(dst)
		hasBlur = true
	}
	entryBytes := dst.Bounds().Dx()*dst.Bounds().Dy()*4 + blurBytes

	m.mu.Lock()
	if m.cache[key] != entry {
		m.mu.Unlock()
		return
	}
	m.totalBytes -= entry.bytes
	entry.bytes = entryBytes
	m.totalBytes += entryBytes
	entry.op = imgOp
	entry.blurOp = blurOp
	entry.blurSoftOp = blurSoftOp
	entry.hasBlur = hasBlur
	entry.palette = pal
	entry.accent = accent
	entry.hasAccent = hasAccent
	entry.ready = true
	entry.loading = false
	if hasAmb {
		if len(m.ambientCache) >= 6 {
			clear(m.ambientCache)
		}
		m.ambientCache[pal] = ambOp
	}
	if key == m.pinnedKey {
		m.lastHero = CoverHero{
			Op:           imgOp,
			Ready:        true,
			BgBlurOp:     blurOp,
			BgBlurSoftOp: blurSoftOp,
			HasBlur:      hasBlur,
			Palette:      pal,
			Accent:       accent,
			HasAccent:    hasAccent,
		}
	}
	m.evictLocked()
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
	if len(m.ambientCache) >= 6 {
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
	const w, h = 64, 32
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

func extractDominantAccent(img *image.RGBA) (color.NRGBA, bool) {
	if img == nil {
		return color.NRGBA{}, false
	}
	b := img.Bounds()
	step := b.Dx() / 24
	if step < 2 {
		step = 2
	}
	var buckets [12]struct {
		rSum, gSum, bSum float64
		weight           float64
	}
	var meanR, meanG, meanB, meanN float64
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			c := img.RGBAAt(x, y)
			r, g, bl := float64(c.R), float64(c.G), float64(c.B)
			meanR += r
			meanG += g
			meanB += bl
			meanN++
			mx := math.Max(r, math.Max(g, bl))
			mn := math.Min(r, math.Min(g, bl))
			if mx < 22 || mn > 238 {
				continue
			}
			sat := 0.0
			if mx > 0 {
				sat = (mx - mn) / mx
			}
			if sat < 0.14 {
				continue
			}
			delta := mx - mn
			var hue float64
			switch mx {
			case r:
				hue = math.Mod((g-bl)/delta, 6.0)
			case g:
				hue = (bl-r)/delta + 2.0
			default:
				hue = (r-g)/delta + 4.0
			}
			if hue < 0 {
				hue += 6.0
			}
			idx := int(hue*2.0) % 12
			w := 0.25 + sat*sat*1.6
			buckets[idx].rSum += r * w
			buckets[idx].gSum += g * w
			buckets[idx].bSum += bl * w
			buckets[idx].weight += w
		}
	}
	best := -1
	bestW := 0.0
	for i := range buckets {
		if buckets[i].weight > bestW {
			bestW = buckets[i].weight
			best = i
		}
	}
	if best >= 0 && bestW > 0 {
		return color.NRGBA{
			R: clampByte(buckets[best].rSum / bestW),
			G: clampByte(buckets[best].gSum / bestW),
			B: clampByte(buckets[best].bSum / bestW),
			A: 255,
		}, true
	}
	if meanN > 0 {
		return color.NRGBA{
			R: clampByte(meanR / meanN),
			G: clampByte(meanG / meanN),
			B: clampByte(meanB / meanN),
			A: 255,
		}, true
	}
	return color.NRGBA{}, false
}

func buildBlurredCoverOp(src *image.RGBA) (paint.ImageOp, paint.ImageOp, int) {
	const w, h = 64, 64
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(small, small.Bounds(), src, src.Bounds(), draw.Over, nil)

	tmp := make([]float64, w*h*3)
	cur := make([]float64, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := y*small.Stride + x*4
			idx := (y*w + x) * 3
			cur[idx+0] = float64(small.Pix[off+0])
			cur[idx+1] = float64(small.Pix[off+1])
			cur[idx+2] = float64(small.Pix[off+2])
		}
	}

	const rad = 7
	// Three passes of separable box blur approximate a wide silky Gaussian blur.
	for pass := 0; pass < 3; pass++ {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var sr, sg, sb, cnt float64
				for dx := -rad; dx <= rad; dx++ {
					xx := x + dx
					if xx < 0 {
						xx = 0
					} else if xx >= w {
						xx = w - 1
					}
					idx := (y*w + xx) * 3
					sr += cur[idx+0]
					sg += cur[idx+1]
					sb += cur[idx+2]
					cnt++
				}
				out := (y*w + x) * 3
				tmp[out+0] = sr / cnt
				tmp[out+1] = sg / cnt
				tmp[out+2] = sb / cnt
			}
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var sr, sg, sb, cnt float64
				for dy := -rad; dy <= rad; dy++ {
					yy := y + dy
					if yy < 0 {
						yy = 0
					} else if yy >= h {
						yy = h - 1
					}
					idx := (yy*w + x) * 3
					sr += tmp[idx+0]
					sg += tmp[idx+1]
					sb += tmp[idx+2]
					cnt++
				}
				out := (y*w + x) * 3
				cur[out+0] = sr / cnt
				cur[out+1] = sg / cnt
				cur[out+2] = sb / cnt
			}
		}
	}

	soft := image.NewRGBA(image.Rect(0, 0, w, h))
	const softAlpha = 110
	for y := 0; y < h; y++ {
		ny := float64(y)/float64(h-1) - 0.5
		row := y * small.Stride
		for x := 0; x < w; x++ {
			nx := float64(x)/float64(w-1) - 0.5
			idx := (y*w + x) * 3
			vig := (1.0 - 0.36*(nx*nx+ny*ny)) * 0.54
			r := cur[idx+0] * vig
			g := cur[idx+1] * vig
			b := cur[idx+2] * vig
			// Mild floor keeps pitch-black covers softly illuminated rather than flat black.
			if r < 14 && g < 14 && b < 14 {
				r, g, b = math.Max(r, 14), math.Max(g, 15), math.Max(b, 18)
			}
			sr := clampByte(r)
			sg := clampByte(g)
			sb := clampByte(b)
			off := row + x*4
			small.Pix[off+0] = sr
			small.Pix[off+1] = sg
			small.Pix[off+2] = sb
			small.Pix[off+3] = 255

			soft.Pix[off+0] = uint8((uint32(sr)*softAlpha + 127) / 255)
			soft.Pix[off+1] = uint8((uint32(sg)*softAlpha + 127) / 255)
			soft.Pix[off+2] = uint8((uint32(sb)*softAlpha + 127) / 255)
			soft.Pix[off+3] = softAlpha
		}
	}
	return paint.NewImageOp(small), paint.NewImageOp(soft), small.Bounds().Dx() * small.Bounds().Dy() * 4 * 2
}

func drawCoverShadow(ops *op.Ops, coverSz image.Point, radius int) {
	if coverSz.X <= 0 || coverSz.Y <= 0 {
		return
	}
	layers := []struct {
		expand int
		yOff   int
		alpha  uint8
	}{
		{18, 12, 16},
		{12, 9, 22},
		{7, 6, 26},
		{3, 3, 30},
	}
	for _, l := range layers {
		r := image.Rect(-l.expand, -l.expand+l.yOff, coverSz.X+l.expand, coverSz.Y+l.expand+l.yOff)
		rr := clip.UniformRRect(r, radius+l.expand/2)
		paint.FillShape(ops, color.NRGBA{A: l.alpha}, rr.Op(ops))
	}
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
