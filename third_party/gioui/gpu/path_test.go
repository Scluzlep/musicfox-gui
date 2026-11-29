// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"testing"

	"gioui.org/gpu/internal/driver"
)

type mockTexture struct {
	driver.Texture
	w, h     int
	released bool
}

func (t *mockTexture) Release() {
	t.released = true
}

type mockDevice struct {
	driver.Device
	maxTexSize int
	allocs     []*mockTexture
	releases   int
}

func (d *mockDevice) Caps() driver.Caps {
	return driver.Caps{MaxTextureSize: d.maxTexSize}
}

func (d *mockDevice) NewTexture(format driver.TextureFormat, width, height int, minFilter, magFilter driver.TextureFilter, bindings driver.BufferBinding) (driver.Texture, error) {
	tex := &mockTexture{w: width, h: height}
	d.allocs = append(d.allocs, tex)
	return tex, nil
}

func TestFBOSetGrowAndShrink(t *testing.T) {
	dev := &mockDevice{maxTexSize: 8192}
	var set fboSet

	// Initial allocation should grow immediately with 5% headroom.
	set.resize(dev, driver.TextureFormatFloat, []image.Point{{X: 1000, Y: 1000}})
	if len(set.fbos) != 1 || len(dev.allocs) != 1 {
		t.Fatalf("expected 1 FBO and 1 texture allocation, got fbos=%d allocs=%d", len(set.fbos), len(dev.allocs))
	}
	initial := dev.allocs[0]
	if got, want := set.fbos[0].size, image.Pt(1050, 1050); got != want {
		t.Fatalf("initial FBO size = %v, want %v", got, want)
	}

	// Growing slightly larger should reallocate immediately and release old texture.
	set.resize(dev, driver.TextureFormatFloat, []image.Point{{X: 1200, Y: 1200}})
	if len(dev.allocs) != 2 || !initial.released {
		t.Fatalf("expected immediate grow allocation and release of old texture, allocs=%d released=%v", len(dev.allocs), initial.released)
	}
	grown := dev.allocs[1]
	if got, want := set.fbos[0].size, image.Pt(1260, 1260); got != want {
		t.Fatalf("grown FBO size = %v, want %v", got, want)
	}

	// Dropping below threshold (curArea/needArea > 2.2) should NOT shrink for 44 frames.
	small := []image.Point{{X: 400, Y: 400}}
	for frame := 1; frame <= 44; frame++ {
		set.resize(dev, driver.TextureFormatFloat, small)
		if len(dev.allocs) != 2 || grown.released {
			t.Fatalf("frame %d: shrunk too early (allocs=%d, released=%v)", frame, len(dev.allocs), grown.released)
		}
		if set.fbos[0].shrinkFrames != frame {
			t.Fatalf("frame %d: shrinkFrames = %d, want %d", frame, set.fbos[0].shrinkFrames, frame)
		}
	}

	// Frame 45 should trigger shrink, release previous texture, and reset shrinkFrames.
	set.resize(dev, driver.TextureFormatFloat, small)
	if len(dev.allocs) != 3 || !grown.released {
		t.Fatalf("frame 45: expected shrink allocation and release, allocs=%d released=%v", len(dev.allocs), grown.released)
	}
	shrunk := dev.allocs[2]
	if got, want := set.fbos[0].size, image.Pt(420, 420); got != want {
		t.Fatalf("shrunk FBO size = %v, want %v", got, want)
	}
	if set.fbos[0].shrinkFrames != 0 {
		t.Fatalf("expected shrinkFrames reset to 0 after shrink, got %d", set.fbos[0].shrinkFrames)
	}

	// Transient bounce before 45 frames resets shrink counter and avoids premature shrink.
	tiny := []image.Point{{X: 100, Y: 100}}
	for frame := 1; frame <= 20; frame++ {
		set.resize(dev, driver.TextureFormatFloat, tiny)
	}
	if set.fbos[0].shrinkFrames != 20 {
		t.Fatalf("expected shrinkFrames=20, got %d", set.fbos[0].shrinkFrames)
	}
	// Demand within 2.2x area ratio resets shrinkFrames without reallocating.
	set.resize(dev, driver.TextureFormatFloat, []image.Point{{X: 350, Y: 350}})
	if len(dev.allocs) != 3 || shrunk.released || set.fbos[0].shrinkFrames != 0 {
		t.Fatalf("expected counter reset without reallocation, allocs=%d released=%v shrinkFrames=%d",
			len(dev.allocs), shrunk.released, set.fbos[0].shrinkFrames)
	}

	set.delete(dev, 0)
	if !shrunk.released || len(set.fbos) != 0 {
		t.Fatalf("expected delete to release remaining texture and clear fbos")
	}
}

func TestFBOSetZeroDimensionClamp(t *testing.T) {
	dev := &mockDevice{maxTexSize: 8192}
	var set fboSet

	set.resize(dev, driver.TextureFormatFloat, []image.Point{
		{X: 100, Y: 0},
		{X: 0, Y: 50},
	})
	if len(dev.allocs) != 2 {
		t.Fatalf("expected 2 texture allocations, got %d", len(dev.allocs))
	}
	for i, tex := range dev.allocs {
		if tex.w < 1 || tex.h < 1 {
			t.Fatalf("alloc %d had non-positive dimensions %dx%d", i, tex.w, tex.h)
		}
	}
	if set.fbos[0].size != image.Pt(105, 1) {
		t.Fatalf("fbo 0 size = %v, want (105,1)", set.fbos[0].size)
	}
	if set.fbos[1].size != image.Pt(1, 52) {
		t.Fatalf("fbo 1 size = %v, want (1,52)", set.fbos[1].size)
	}
}
