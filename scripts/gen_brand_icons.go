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

	"github.com/tc-hib/winres"
)

type vec2 struct {
	x, y float64
}

func vadd(a, b vec2) vec2      { return vec2{a.x + b.x, a.y + b.y} }
func vsub(a, b vec2) vec2      { return vec2{a.x - b.x, a.y - b.y} }
func vmul(a vec2, s float64) vec2 { return vec2{a.x * s, a.y * s} }
func vdot(a, b vec2) float64   { return a.x*b.x + a.y*b.y }
func vlen(a vec2) float64      { return math.Hypot(a.x, a.y) }

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func smoothstep(e0, e1, x float64) float64 {
	t := clamp((x-e0)/(e1-e0), 0, 1)
	return t * t * (3 - 2*t)
}

func smin(a, b, k float64) float64 {
	if k <= 0 {
		return math.Min(a, b)
	}
	h := math.Max(k-math.Abs(a-b), 0) / k
	return math.Min(a, b) - h*h*k*0.25
}

func smax(a, b, k float64) float64 {
	return -smin(-a, -b, k)
}

func sdCircle(p, c vec2, r float64) float64 {
	return vlen(vsub(p, c)) - r
}

func sdRoundBox(p, c, b vec2, r float64) float64 {
	dx := math.Abs(p.x-c.x) - b.x + r
	dy := math.Abs(p.y-c.y) - b.y + r
	qx := math.Max(dx, 0)
	qy := math.Max(dy, 0)
	return math.Hypot(qx, qy) + math.Min(math.Max(dx, dy), 0) - r
}

func sdSegment(p, a, b vec2) float64 {
	pa := vsub(p, a)
	ba := vsub(b, a)
	h := clamp(vdot(pa, ba)/vdot(ba, ba), 0, 1)
	return vlen(vsub(pa, vmul(ba, h)))
}

func sdCapsule(p, a, b vec2, r float64) float64 {
	return sdSegment(p, a, b) - r
}

func sdEllipse(p, c vec2, rx, ry, angleRad float64) float64 {
	d := vsub(p, c)
	ca, sa := math.Cos(-angleRad), math.Sin(-angleRad)
	q := vec2{d.x*ca - d.y*sa, d.x*sa + d.y*ca}
	// Approximate Euclidean distance scaled nicely near contour
	k0 := math.Hypot(q.x/rx, q.y/ry)
	k1 := math.Hypot(q.x/(rx*rx), q.y/(ry*ry))
	if k1 < 1e-9 {
		return -math.Min(rx, ry)
	}
	return k0 * (k0 - 1.0) / k1
}

func sdTriangle(p, p0, p1, p2 vec2) float64 {
	e0 := vsub(p1, p0)
	e1 := vsub(p2, p1)
	e2 := vsub(p0, p2)
	v0 := vsub(p, p0)
	v1 := vsub(p, p1)
	v2 := vsub(p, p2)

	pq0 := vsub(v0, vmul(e0, clamp(vdot(v0, e0)/vdot(e0, e0), 0, 1)))
	pq1 := vsub(v1, vmul(e1, clamp(vdot(v1, e1)/vdot(e1, e1), 0, 1)))
	pq2 := vsub(v2, vmul(e2, clamp(vdot(v2, e2)/vdot(e2, e2), 0, 1)))

	s := 1.0
	if e0.x*e2.y-e0.y*e2.x < 0 {
		s = -1.0
	}
	d0x := vdot(pq0, pq0)
	d0y := s * (v0.x*e0.y - v0.y*e0.x)
	d1x := vdot(pq1, pq1)
	d1y := s * (v1.x*e1.y - v1.y*e1.x)
	d2x := vdot(pq2, pq2)
	d2y := s * (v2.x*e2.y - v2.y*e2.x)

	dx := math.Min(d0x, math.Min(d1x, d2x))
	dy := math.Min(d0y, math.Min(d1y, d2y))
	if dy < 0 {
		return math.Sqrt(dx)
	}
	return -math.Sqrt(dx)
}

func sdPolyChainTapered(p vec2, pts []vec2, radii []float64) float64 {
	best := 1e9
	for i := 0; i < len(pts)-1; i++ {
		a, b := pts[i], pts[i+1]
		ra, rb := radii[i], radii[i+1]
		pa := vsub(p, a)
		ba := vsub(b, a)
		h := clamp(vdot(pa, ba)/vdot(ba, ba), 0, 1)
		d := vlen(vsub(pa, vmul(ba, h))) - lerp(ra, rb, h)
		if d < best {
			best = d
		}
	}
	return best
}

// sdFoxSwirl computes the SDF of the unified Fox + NetEase vinyl swirl + note mark.
// Coordinates p are centered at (0, 0), spanning roughly [-0.36, +0.36].
func sdFoxSwirl(p vec2) float64 {
	headC := vec2{0.0, 0.050}

	// 1. Central vinyl ring acting as the Fox head silhouette
	outerHead := sdCircle(p, headC, 0.195)
	innerHole := sdCircle(p, headC, 0.122)

	// 2. Symmetric pointed geometric Fox ears fused on upper shoulders
	earLeftOuter := sdTriangle(p,
		vec2{-0.180, -0.020},
		vec2{-0.182, -0.285},
		vec2{-0.036, -0.105},
	) - 0.015
	earRightOuter := sdTriangle(p,
		vec2{0.180, -0.020},
		vec2{0.036, -0.105},
		vec2{0.182, -0.285},
	) - 0.015

	headAndEars := smin(outerHead, earLeftOuter, 0.016)
	headAndEars = smin(headAndEars, earRightOuter, 0.016)

	// Negative-space inner-ear triangles + circular vinyl cutout
	earLeftCut := sdTriangle(p,
		vec2{-0.140, -0.068},
		vec2{-0.150, -0.212},
		vec2{-0.072, -0.118},
	) - 0.006
	earRightCut := sdTriangle(p,
		vec2{0.140, -0.068},
		vec2{0.072, -0.118},
		vec2{0.150, -0.212},
	) - 0.006

	headRing := smax(headAndEars, -innerHole, 0.004)
	headRing = smax(headRing, -earLeftCut, 0.003)
	headRing = smax(headRing, -earRightCut, 0.003)

	// Tiny sleek notch between lower cheek and swirl entry + subtle vinyl groove look
	// 3. Outer NetEase vinyl C-swirl tapering into an expressive curling Fox tail on right/bottom
	var tailPts []vec2
	var tailRadii []float64
	const steps = 28
	// Arc around head from lower-left (145 deg) counter-clockwise through bottom (90 deg) and right (0 deg) up to Fox-tail curl (-26 deg)
	startDeg := 142.0
	endDeg := -26.0
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		ang := (startDeg + (endDeg-startDeg)*t) * math.Pi / 180.0
		// Gradually spiral outward slightly toward the tail tip then flick gracefully up-outward
		rad := 0.258 + 0.042*smoothstep(0.35, 1.0, t)
		pt := vec2{headC.x + rad*math.Cos(ang), headC.y + rad*math.Sin(ang)}
		if t > 0.72 {
			f := (t - 0.72) / 0.28
			// Gentle S-flick of fox tail tip
			pt.x += 0.018 * math.Sin(f*math.Pi*0.85)
			pt.y -= 0.032 * f * f
		}
		// Bold in middle/bottom, cleanly tapered ends
		r := 0.025
		if t < 0.18 {
			r = lerp(0.011, 0.028, t/0.18)
		} else if t < 0.78 {
			r = 0.028
		} else {
			r = lerp(0.028, 0.010, (t-0.78)/0.22)
		}
		tailPts = append(tailPts, pt)
		tailRadii = append(tailRadii, r)
	}
	tailSwirl := sdPolyChainTapered(p, tailPts, tailRadii)

	// 4. Musical note centered inside the Fox-vinyl circle
	noteHead := sdEllipse(p, vec2{-0.024, 0.088}, 0.042, 0.031, -0.36)
	noteStem := sdCapsule(p, vec2{0.008, 0.082}, vec2{0.008, -0.020}, 0.013)
	noteFlag := sdCapsule(p, vec2{0.008, -0.020}, vec2{0.068, 0.004}, 0.0125)
	noteFlag2 := sdCapsule(p, vec2{0.068, 0.004}, vec2{0.082, 0.024}, 0.0105)
	note := math.Min(math.Min(noteHead, noteStem), math.Min(noteFlag, noteFlag2))

	d := math.Min(headRing, tailSwirl)
	d = math.Min(d, note)
	return d
}

type bgShape int

const (
	shapeSquircle bgShape = iota
	shapeCircle
	shapeFullRect
	shapeNoneTransparent
)

func evalGradient(u, v float64) (uint8, uint8, uint8) {
	// Classic NetEase Cloud Music red diagonal gradient (#F24949 -> #EC4141 -> #CE2525)
	t := clamp(0.60*u+0.40*v, 0, 1)
	var r, g, b float64
	if t < 0.45 {
		k := t / 0.45
		r = lerp(244, 236, k)
		g = lerp(74, 65, k)
		b = lerp(74, 65, k)
	} else {
		k := (t - 0.45) / 0.55
		r = lerp(236, 204, k)
		g = lerp(65, 34, k)
		b = lerp(65, 34, k)
	}
	// Subtle top specular glow
	sheen := math.Exp(-((u-0.25)*(u-0.25)+(v-0.18)*(v-0.18))/0.12) * 14.0
	r = clamp(r+sheen, 0, 255)
	g = clamp(g+sheen*0.45, 0, 255)
	b = clamp(b+sheen*0.45, 0, 255)
	return uint8(math.Round(r)), uint8(math.Round(g)), uint8(math.Round(b))
}

func evalDarkGradient(u, v float64) (uint8, uint8, uint8) {
	// Deep crimson-charcoal gradient (#321114 -> #180A0C) for macOS Dark appearance
	t := clamp(0.60*u+0.40*v, 0, 1)
	r := lerp(50, 24, t)
	g := lerp(17, 10, t)
	b := lerp(20, 12, t)
	sheen := math.Exp(-((u-0.25)*(u-0.25)+(v-0.18)*(v-0.18))/0.12) * 10.0
	r = clamp(r+sheen, 0, 255)
	g = clamp(g+sheen*0.40, 0, 255)
	b = clamp(b+sheen*0.40, 0, 255)
	return uint8(math.Round(r)), uint8(math.Round(g)), uint8(math.Round(b))
}

func renderIconWithPalette(size int, shape bgShape, markScale, markOffsetX, markOffsetY float64, grad func(u, v float64) (uint8, uint8, uint8), markR, markG, markB float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	// 4x4 stratified supersampling keeps edges razor-sharp from 16px to 1024px
	const ss = 4
	aa := 0.9 / float64(size)
	markAA := aa / markScale

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var accR, accG, accB, accA float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(px) + (float64(sx)+0.5)/float64(ss)) / float64(size)
					v := (float64(py) + (float64(sy)+0.5)/float64(ss)) / float64(size)
					p := vec2{u - 0.5, v - 0.5}

					var bgAlpha float64
					var br, bg, bb float64
					switch shape {
					case shapeSquircle:
						dBg := sdRoundBox(p, vec2{0, 0}, vec2{0.465, 0.465}, 0.195)
						bgAlpha = clamp(0.5-dBg/aa, 0, 1)
						r, g, b := grad(u, v)
						br, bg, bb = float64(r), float64(g), float64(b)
					case shapeCircle:
						dBg := sdCircle(p, vec2{0, 0}, 0.468)
						bgAlpha = clamp(0.5-dBg/aa, 0, 1)
						r, g, b := grad(u, v)
						br, bg, bb = float64(r), float64(g), float64(b)
					case shapeFullRect:
						bgAlpha = 1.0
						r, g, b := grad(u, v)
						br, bg, bb = float64(r), float64(g), float64(b)
					case shapeNoneTransparent:
						bgAlpha = 0.0
					}

					mp := vec2{(p.x - markOffsetX) / markScale, (p.y - markOffsetY) / markScale}
					dMark := sdFoxSwirl(mp)
					markAlpha := clamp(0.5-dMark/markAA, 0, 1)

					var sr, sg, sb, sa float64
					if shape == shapeNoneTransparent {
						sr, sg, sb = markR, markG, markB
						sa = markAlpha
					} else {
						sr = lerp(br, markR, markAlpha)
						sg = lerp(bg, markG, markAlpha)
						sb = lerp(bb, markB, markAlpha)
						sa = bgAlpha
					}
					accR += sr * sa
					accG += sg * sa
					accB += sb * sa
					accA += sa
				}
			}
			n := float64(ss * ss)
			outA := accA / n
			var outR, outG, outB uint8
			if outA > 1e-4 {
				outR = uint8(clamp(math.Round(accR/accA), 0, 255))
				outG = uint8(clamp(math.Round(accG/accA), 0, 255))
				outB = uint8(clamp(math.Round(accB/accA), 0, 255))
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: outR,
				G: outG,
				B: outB,
				A: uint8(clamp(math.Round(outA*255.0), 0, 255)),
			})
		}
	}
	return img
}

func renderIcon(size int, shape bgShape, markScale, markOffsetX, markOffsetY float64) *image.NRGBA {
	return renderIconWithPalette(size, shape, markScale, markOffsetX, markOffsetY, evalGradient, 255, 255, 255)
}

func renderDarkIcon(size int, markScale, markOffsetX, markOffsetY float64) *image.NRGBA {
	return renderIconWithPalette(size, shapeSquircle, markScale, markOffsetX, markOffsetY, evalDarkGradient, 255, 92, 92)
}

func renderTintedIcon(size int, markScale, markOffsetX, markOffsetY float64) *image.NRGBA {
	return renderIconWithPalette(size, shapeNoneTransparent, markScale, markOffsetX, markOffsetY, evalGradient, 255, 255, 255)
}

func writePNG(path string, img image.Image) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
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

func main() {
	// Optical horizontal centering offset for asymmetric right tail swirl
	const offX = -0.028

	// 1. Unified 512x512 Linux & UI brand PNG
	png512 := renderIcon(512, shapeSquircle, 1.0, offX, 0.015)
	writePNG(filepath.Join("assets", "musicfox.png"), png512)
	fmt.Println("generated assets/musicfox.png (512x512)")

	// 2. Multi-resolution Windows ICO (16/24/32/48/64/128/256, 256 first)
	icoSizes := []int{256, 128, 64, 48, 32, 24, 16}
	icoImgs := make([]image.Image, 0, len(icoSizes))
	for _, sz := range icoSizes {
		icoImgs = append(icoImgs, renderIcon(sz, shapeSquircle, 1.0, offX, 0.015))
	}
	winIcon, err := winres.NewIconFromImages(icoImgs)
	if err != nil {
		panic(fmt.Errorf("NewIconFromImages: %w", err))
	}
	icoFile, err := os.Create(filepath.Join("assets", "musicfox.ico"))
	if err != nil {
		panic(err)
	}
	if err := winIcon.SaveICO(icoFile); err != nil {
		_ = icoFile.Close()
		panic(err)
	}
	if err := icoFile.Close(); err != nil {
		panic(err)
	}
	fmt.Println("generated assets/musicfox.ico (256,128,64,48,32,24,16)")

	// 3. Android launcher, adaptive foreground, round, and monochrome stat notification icons
	resRoot := filepath.Join("android", "app", "src", "main", "res")
	densities := []struct {
		dir    string
		legacy int
		adapt  int
		notif  int
	}{
		{"mdpi", 48, 108, 24},
		{"hdpi", 72, 162, 36},
		{"xhdpi", 96, 216, 48},
		{"xxhdpi", 144, 324, 72},
		{"xxxhdpi", 192, 432, 96},
	}

	for _, d := range densities {
		mipDir := filepath.Join(resRoot, "mipmap-"+d.dir)
		writePNG(filepath.Join(mipDir, "ic_launcher.png"), renderIcon(d.legacy, shapeSquircle, 1.0, offX, 0.015))
		writePNG(filepath.Join(mipDir, "ic_launcher_round.png"), renderIcon(d.legacy, shapeCircle, 1.0, offX, 0.015))
		// Keep foreground emblem inside central 62% safe zone so all Android OEM masks leave ears unclipped
		writePNG(filepath.Join(mipDir, "ic_launcher_foreground.png"), renderIcon(d.adapt, shapeNoneTransparent, 0.80, offX*0.80, 0.012))

		drawDir := filepath.Join(resRoot, "drawable-"+d.dir)
		writePNG(filepath.Join(drawDir, "ic_stat_musicfox.png"), renderIcon(d.notif, shapeNoneTransparent, 1.15, offX*1.15, 0.018))
	}

	_ = os.Remove(filepath.Join(resRoot, "drawable-xxhdpi", "ic_notification.png"))
	fmt.Println("generated Android mipmaps and ic_stat_musicfox monochrome drawables")

	// 4. macOS native monochrome template menu bar icon (64x64 transparent background)
	writePNG(filepath.Join("assets", "musicfox_menubar.png"), renderIcon(64, shapeNoneTransparent, 1.24, offX*1.24, 0.015))
	fmt.Println("generated assets/musicfox_menubar.png (64x64 template)")

	// 5. macOS 26/27 Liquid Glass Icon Composer bundle (assets/macos/AppIcon.icon)
	iconBundleDir := filepath.Join("assets", "macos", "AppIcon.icon")
	writePNG(filepath.Join(iconBundleDir, "Assets", "MusicFoxForeground.png"), renderIcon(1024, shapeNoneTransparent, 0.92, offX*0.92, 0.015))
	iconJSON := `{
  "fill-specializations" : [
    {
      "value" : {
        "linear-gradient" : [
          "display-p3:0.95686,0.29020,0.29020,1.00000",
          "display-p3:0.80000,0.13333,0.13333,1.00000"
        ]
      }
    },
    {
      "appearance" : "dark",
      "value" : {
        "linear-gradient" : [
          "display-p3:0.19608,0.06667,0.07843,1.00000",
          "display-p3:0.09412,0.03922,0.04706,1.00000"
        ]
      }
    }
  ],
  "groups" : [
    {
      "layers" : [
        {
          "glass" : true,
          "image-name" : "MusicFoxForeground.png",
          "name" : "MusicFoxForeground"
        }
      ],
      "shadow" : {
        "kind" : "neutral",
        "opacity" : 0.5
      },
      "specular" : true,
      "translucency" : {
        "enabled" : true,
        "value" : 0.5
      }
    }
  ],
  "supported-platforms" : {
    "squares" : "shared"
  }
}
`
	if err := os.WriteFile(filepath.Join(iconBundleDir, "icon.json"), []byte(iconJSON), 0o644); err != nil {
		panic(err)
	}
	fmt.Println("generated assets/macos/AppIcon.icon (1024x1024 foreground + icon.json)")

	// 6. macOS fallback AppIcon.xcassets (Light / Dark / Tinted appearances for macOS 13..27)
	xcDir := filepath.Join("assets", "macos", "AppIcon.xcassets")
	appIconSet := filepath.Join(xcDir, "AppIcon.appiconset")
	if err := os.WriteFile(filepath.Join(xcDir, "Contents.json"), []byte(`{
  "info" : {
    "author" : "xcode",
    "version" : 1
  }
}
`), 0o644); err != nil {
		// Directory may not exist yet; create it first.
		if err2 := os.MkdirAll(appIconSet, 0o755); err2 != nil {
			panic(err2)
		}
		if err2 := os.WriteFile(filepath.Join(xcDir, "Contents.json"), []byte(`{
  "info" : {
    "author" : "xcode",
    "version" : 1
  }
}
`), 0o644); err2 != nil {
			panic(err2)
		}
	}
	if err := os.MkdirAll(appIconSet, 0o755); err != nil {
		panic(err)
	}
	type xcSlot struct {
		pt    string
		scale string
		px    int
	}
	slots := []xcSlot{
		{"16x16", "1x", 16},
		{"16x16", "2x", 32},
		{"32x32", "1x", 32},
		{"32x32", "2x", 64},
		{"128x128", "1x", 128},
		{"128x128", "2x", 256},
		{"256x256", "1x", 256},
		{"256x256", "2x", 512},
		{"512x512", "1x", 512},
		{"512x512", "2x", 1024},
	}
	cacheLight := map[int]*image.NRGBA{}
	cacheDark := map[int]*image.NRGBA{}
	cacheTinted := map[int]*image.NRGBA{}
	entries := ""
	for _, s := range slots {
		if cacheLight[s.px] == nil {
			cacheLight[s.px] = renderIcon(s.px, shapeSquircle, 1.0, offX, 0.015)
			cacheDark[s.px] = renderDarkIcon(s.px, 1.0, offX, 0.015)
			cacheTinted[s.px] = renderTintedIcon(s.px, 0.92, offX*0.92, 0.015)
		}
		lightName := fmt.Sprintf("icon_%s_%s.png", s.pt, s.scale)
		darkName := fmt.Sprintf("icon_dark_%s_%s.png", s.pt, s.scale)
		tintedName := fmt.Sprintf("icon_tinted_%s_%s.png", s.pt, s.scale)
		writePNG(filepath.Join(appIconSet, lightName), cacheLight[s.px])
		writePNG(filepath.Join(appIconSet, darkName), cacheDark[s.px])
		writePNG(filepath.Join(appIconSet, tintedName), cacheTinted[s.px])
		entries += fmt.Sprintf(`    {
      "filename" : %q,
      "idiom" : "mac",
      "scale" : %q,
      "size" : %q
    },
    {
      "appearances" : [
        {
          "appearance" : "luminosity",
          "value" : "dark"
        }
      ],
      "filename" : %q,
      "idiom" : "mac",
      "scale" : %q,
      "size" : %q
    },
    {
      "appearances" : [
        {
          "appearance" : "luminosity",
          "value" : "tinted"
        }
      ],
      "filename" : %q,
      "idiom" : "mac",
      "scale" : %q,
      "size" : %q
    },
`, lightName, s.scale, s.pt, darkName, s.scale, s.pt, tintedName, s.scale, s.pt)
	}
	entries = entries[:len(entries)-2] + "\n"
	contentsJSON := fmt.Sprintf("{\n  \"images\" : [\n%s  ],\n  \"info\" : {\n    \"author\" : \"xcode\",\n    \"version\" : 1\n  }\n}\n", entries)
	if err := os.WriteFile(filepath.Join(appIconSet, "Contents.json"), []byte(contentsJSON), 0o644); err != nil {
		panic(err)
	}
	fmt.Println("generated assets/macos/AppIcon.xcassets (Light / Dark / Tinted)")
}
