//go:build linux && !android

package linux

import (
	"bytes"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/overlaydraw"
	xdraw "golang.org/x/image/draw"
)

type overlayBackend interface {
	ApplyConfig(cfg config.Config)
	UpdateLyric(ov OverlayState)
	UpdateShell(st ShellState)
	Close()
}

func buildLyricStyleFromConfig(cfg config.Config, dpi float32) overlaydraw.LyricStyle {
	config.NormalizeLyricConfig(&cfg.Lyric)
	hr, hg, hb := config.ParseHexColor(cfg.Lyric.HighlightColor, 56, 189, 248)
	nr, ng, nb := config.ParseHexColor(cfg.Lyric.NormalColor, 248, 250, 252)
	sr, sg, sb := config.ParseHexColor(cfg.Lyric.SubColor, 203, 213, 225)
	or, og, ob := config.ParseHexColor(cfg.Lyric.OutlineColor, 8, 12, 20)
	regF, boldF := ResolveOverlayFonts(cfg.Lyric.FontFamily, cfg.Lyric.FontWeight)
	return overlaydraw.LyricStyle{
		Width:          cfg.Lyric.Width,
		FontSize:       cfg.Lyric.FontSize,
		FontWeight:     cfg.Lyric.FontWeight,
		DPI:            dpi,
		DoubleLine:     cfg.Lyric.DoubleLine,
		OutlineEnabled: cfg.Lyric.OutlineEnabled,
		OutlineWidth:   cfg.Lyric.OutlineWidth,
		Highlight:      color.NRGBA{R: hr, G: hg, B: hb, A: 255},
		Normal:         color.NRGBA{R: nr, G: ng, B: nb, A: 255},
		Sub:            color.NRGBA{R: sr, G: sg, B: sb, A: 255},
		Outline:        color.NRGBA{R: or, G: og, B: ob, A: 255},
		RegFont:        regF,
		BoldFont:       boldF,
	}
}

func normalizeMiniCoverURL(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "http://") && strings.Contains(strings.ToLower(u), "music.126.net") {
		u = "https://" + strings.TrimPrefix(u, "http://")
	}
	if !strings.Contains(u, "param=") {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + "param=120y120"
	}
	return u
}

type miniCoverLoader struct {
	mu       sync.Mutex
	cache    map[string]*image.RGBA
	inFlight map[string]bool
	scaled   *image.RGBA
	scaledK  string
	scaledPx int
	onReady  func()
}

func newMiniCoverLoader(onReady func()) *miniCoverLoader {
	return &miniCoverLoader{
		cache:    make(map[string]*image.RGBA),
		inFlight: make(map[string]bool),
		onReady:  onReady,
	}
}

func (c *miniCoverLoader) Get(trackID int64, picURL, proxyMode string, targetPx int) *image.RGBA {
	norm := normalizeMiniCoverURL(picURL)
	if norm == "" || targetPx <= 0 {
		return nil
	}
	key := strconv.FormatInt(trackID, 10) + "|" + norm

	c.mu.Lock()
	if c.scaled != nil && c.scaledK == key && c.scaledPx == targetPx {
		out := c.scaled
		c.mu.Unlock()
		return out
	}
	if src, ok := c.cache[key]; ok && src != nil {
		if src.Bounds().Dx() == targetPx && src.Bounds().Dy() == targetPx {
			c.scaled = src
			c.scaledK = key
			c.scaledPx = targetPx
			c.mu.Unlock()
			return src
		}
		dst := image.NewRGBA(image.Rect(0, 0, targetPx, targetPx))
		xdraw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)
		c.scaled = dst
		c.scaledK = key
		c.scaledPx = targetPx
		c.mu.Unlock()
		return dst
	}
	if !c.inFlight[key] {
		c.inFlight[key] = true
		go c.fetch(key, norm, proxyMode)
	}
	c.mu.Unlock()
	return nil
}

func (c *miniCoverLoader) fetch(key, rawURL, proxyMode string) {
	defer func() {
		c.mu.Lock()
		delete(c.inFlight, key)
		c.mu.Unlock()
	}()
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.TLSHandshakeTimeout = 4 * time.Second
	if strings.EqualFold(strings.TrimSpace(proxyMode), "system") {
		tr.Proxy = config.SystemProxyForRequest
	} else {
		tr.Proxy = nil
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: tr}
	resp, err := client.Get(rawURL)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return
	}
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return
	}
	crop := b
	if b.Dx() > b.Dy() {
		d := (b.Dx() - b.Dy()) / 2
		crop = image.Rect(b.Min.X+d, b.Min.Y, b.Min.X+d+b.Dy(), b.Max.Y)
	} else if b.Dy() > b.Dx() {
		d := (b.Dy() - b.Dx()) / 2
		crop = image.Rect(b.Min.X, b.Min.Y+d, b.Max.X, b.Min.Y+d+b.Dx())
	}
	rgba := image.NewRGBA(image.Rect(0, 0, 120, 120))
	xdraw.BiLinear.Scale(rgba, rgba.Bounds(), src, crop, xdraw.Over, nil)

	c.mu.Lock()
	if len(c.cache) > 8 {
		clear(c.cache)
	}
	c.cache[key] = rgba
	c.scaled = nil
	c.mu.Unlock()
	if c.onReady != nil {
		c.onReady()
	}
}
