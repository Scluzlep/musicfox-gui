// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"image/color"
	"testing"

	f32pub "gioui.org/f32"
	"gioui.org/gpu/internal/driver"
	"gioui.org/internal/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/shader"
)

func TestBoundsForTransformedRectFastPathZeroAlloc(t *testing.T) {
	var ops drawOps

	cases := []struct {
		name string
		rect f32.Rectangle
		tr   f32.Affine2D
		want f32.Rectangle
	}{
		{
			name: "blur64_at_1920x1080_100pct",
			rect: f32.Rect(0, 0, 64, 64),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(1920.0/64.0, 1920.0/64.0)).Offset(f32.Pt(0, -420)),
			want: f32.Rect(0, -420, 1920, 1500),
		},
		{
			name: "blur64_scaled_dynamic_148pct_dpi125",
			rect: f32.Rect(0, 0, 64, 64),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(float32(2842)/64.0, float32(2842)/64.0)).Offset(f32.Pt(-240, -610)),
			want: f32.Rect(-240, -610, 2602, 2232),
		},
		{
			name: "ambient64x32_fill_150pct",
			rect: f32.Rect(0, 0, 64, 32),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(1901.0/64.0, 1081.0/32.0)),
			want: f32.Rect(0, 0, 1901, 1081),
		},
		{
			name: "cover480_dpi125_rounding_eps",
			rect: f32.Rect(0, 0, 480, 480),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(float32(64)/480.0, float32(64)/480.0)),
			want: f32.Rect(0, 0, 64, 64),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aux, bnd, ptr := ops.boundsForTransformedRect(tc.rect, tc.tr)
			if aux != nil {
				t.Fatalf("expected nil aux fast path, got %d bytes", len(aux))
			}
			if ptr != f32.AffineId() {
				t.Fatalf("expected identity ptr, got %v", ptr)
			}
			if bnd != tc.want {
				t.Fatalf("bnd = %v, want %v", bnd, tc.want)
			}
			allocs := testing.AllocsPerRun(100, func() {
				a, _, _ := ops.boundsForTransformedRect(tc.rect, tc.tr)
				if a != nil {
					t.Fatal("unexpected non-nil aux")
				}
			})
			if allocs != 0 {
				t.Fatalf("expected 0 allocations on fast path, got %v", allocs)
			}
		})
	}

	// Non-integer subpixel bounds, shears, rotations, and negative flips must still take slow path.
	slowCases := []struct {
		name string
		tr   f32.Affine2D
	}{
		{
			name: "subpixel_half",
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(1.5, 1.5)).Offset(f32.Pt(0.5, 0.25)),
		},
		{
			name: "sheared",
			tr:   f32.NewAffine2D(1, 0.2, 0, 0, 1, 0),
		},
		{
			name: "rotated",
			tr:   f32.AffineId().Rotate(f32.Point{}, 0.25),
		},
		{
			name: "flipped_negative_x",
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(-1, 1)),
		},
	}

	r := f32.Rect(0, 0, 100, 100)
	for _, sc := range slowCases {
		t.Run("slow_"+sc.name, func(t *testing.T) {
			ops.reset(image.Point{})
			aux, _, _ := ops.boundsForTransformedRect(r, sc.tr)
			if aux == nil {
				t.Fatalf("expected slow path (aux != nil) for %s transform", sc.name)
			}
		})
	}
}

type mockGPUBuffer struct {
	onRelease func()
}

func (b *mockGPUBuffer) Release() {
	if b.onRelease != nil {
		b.onRelease()
	}
}
func (b *mockGPUBuffer) Upload([]byte)       {}
func (b *mockGPUBuffer) Download([]byte) error { return nil }

type mockGPUShader struct{}

func (mockGPUShader) Release() {}

type mockGPUPipeline struct{}

func (mockGPUPipeline) Release() {}

type mockGPUProgram struct{}

func (mockGPUProgram) Release() {}

type mockGPUTexture struct{}

func (mockGPUTexture) Upload(image.Point, image.Point, []byte, int)  {}
func (mockGPUTexture) ReadPixels(image.Rectangle, []byte, int) error { return nil }
func (mockGPUTexture) Release()                                      {}
func (mockGPUTexture) ImplementsRenderTarget()                       {}

type mockFullDevice struct {
	vertBufCreates  int
	vertBufReleases int
}

func (d *mockFullDevice) BeginFrame(driver.RenderTarget, bool, image.Point) driver.Texture {
	return mockGPUTexture{}
}
func (d *mockFullDevice) EndFrame() {}
func (d *mockFullDevice) Caps() driver.Caps {
	return driver.Caps{
		Features:       driver.FeatureFloatRenderTargets | driver.FeatureSRGB,
		MaxTextureSize: 4096,
	}
}
func (d *mockFullDevice) NewTimer() driver.Timer { return nil }
func (d *mockFullDevice) IsTimeContinuous() bool { return false }
func (d *mockFullDevice) NewTexture(driver.TextureFormat, int, int, driver.TextureFilter, driver.TextureFilter, driver.BufferBinding) (driver.Texture, error) {
	return mockGPUTexture{}, nil
}
func (d *mockFullDevice) NewImmutableBuffer(typ driver.BufferBinding, data []byte) (driver.Buffer, error) {
	if typ == driver.BufferBindingVertices {
		d.vertBufCreates++
		return &mockGPUBuffer{onRelease: func() { d.vertBufReleases++ }}, nil
	}
	return &mockGPUBuffer{}, nil
}
func (d *mockFullDevice) NewBuffer(driver.BufferBinding, int) (driver.Buffer, error) {
	return &mockGPUBuffer{}, nil
}
func (d *mockFullDevice) NewComputeProgram(shader.Sources) (driver.Program, error) {
	return mockGPUProgram{}, nil
}
func (d *mockFullDevice) NewVertexShader(shader.Sources) (driver.VertexShader, error) {
	return mockGPUShader{}, nil
}
func (d *mockFullDevice) NewFragmentShader(shader.Sources) (driver.FragmentShader, error) {
	return mockGPUShader{}, nil
}
func (d *mockFullDevice) NewPipeline(driver.PipelineDesc) (driver.Pipeline, error) {
	return mockGPUPipeline{}, nil
}
func (d *mockFullDevice) Viewport(int, int, int, int)                                {}
func (d *mockFullDevice) DrawArrays(int, int)                                        {}
func (d *mockFullDevice) DrawElements(int, int)                                      {}
func (d *mockFullDevice) BeginRenderPass(driver.Texture, driver.LoadDesc)            {}
func (d *mockFullDevice) EndRenderPass()                                             {}
func (d *mockFullDevice) PrepareTexture(driver.Texture)                              {}
func (d *mockFullDevice) BindProgram(driver.Program)                                 {}
func (d *mockFullDevice) BindPipeline(driver.Pipeline)                               {}
func (d *mockFullDevice) BindTexture(int, driver.Texture)                            {}
func (d *mockFullDevice) BindVertexBuffer(driver.Buffer, int)                        {}
func (d *mockFullDevice) BindIndexBuffer(driver.Buffer)                              {}
func (d *mockFullDevice) BindImageTexture(int, driver.Texture)                       {}
func (d *mockFullDevice) BindUniforms(driver.Buffer)                                 {}
func (d *mockFullDevice) BindStorageBuffer(int, driver.Buffer)                       {}
func (d *mockFullDevice) BeginCompute()                                              {}
func (d *mockFullDevice) EndCompute()                                                {}
func (d *mockFullDevice) CopyTexture(driver.Texture, image.Point, driver.Texture, image.Rectangle) {
}
func (d *mockFullDevice) DispatchCompute(int, int, int) {}
func (d *mockFullDevice) Release()                      {}

func TestPathCacheHitAcrossOpsReset(t *testing.T) {
	dev := &mockFullDevice{}
	g, err := NewWithDevice(dev)
	if err != nil {
		t.Fatalf("NewWithDevice failed: %v", err)
	}
	baseCreates := dev.vertBufCreates

	recordScene := func(o *op.Ops) {
		o.Reset()
		rr := clip.UniformRRect(image.Rect(10, 10, 220, 70), 12)
		st1 := rr.Push(o)
		paint.ColorOp{Color: color.NRGBA{R: 255, A: 255}}.Add(o)
		paint.PaintOp{}.Add(o)
		st1.Pop()

		var p clip.Path
		p.Begin(o)
		p.MoveTo(f32pub.Pt(20, 120))
		p.LineTo(f32pub.Pt(200, 120))
		p.LineTo(f32pub.Pt(200, 200))
		spec := p.End()
		st2 := clip.Stroke{Path: spec, Width: 2}.Op().Push(o)
		paint.ColorOp{Color: color.NRGBA{G: 255, A: 255}}.Add(o)
		paint.PaintOp{}.Add(o)
		st2.Pop()
	}

	var o op.Ops
	viewport := image.Pt(800, 600)

	// Frame 1: builds vertex buffers for both paths.
	recordScene(&o)
	if err := g.Frame(&o, nil, viewport); err != nil {
		t.Fatalf("Frame 1 failed: %v", err)
	}
	firstFrameBufs := dev.vertBufCreates - baseCreates
	if firstFrameBufs != 2 {
		t.Fatalf("expected 2 vertex buffers created on first frame, got %d", firstFrameBufs)
	}

	// Frames 2..10 with ops.Reset(): must reuse cached path buffers with zero new uploads.
	for i := 2; i <= 10; i++ {
		recordScene(&o)
		if err := g.Frame(&o, nil, viewport); err != nil {
			t.Fatalf("Frame %d failed: %v", i, err)
		}
		if got := dev.vertBufCreates - baseCreates; got != firstFrameBufs {
			t.Fatalf("frame %d created new vertex buffer across ops.Reset(): total=%d, want %d", i, got, firstFrameBufs)
		}
	}

	// Transient empty frame should keep entries alive during grace period.
	o.Reset()
	if err := g.Frame(&o, nil, viewport); err != nil {
		t.Fatalf("Empty frame failed: %v", err)
	}
	recordScene(&o)
	if err := g.Frame(&o, nil, viewport); err != nil {
		t.Fatalf("Post-empty frame failed: %v", err)
	}
	if got := dev.vertBufCreates - baseCreates; got != firstFrameBufs {
		t.Fatalf("expected path cache to survive transient empty frame within grace window, total=%d want %d", got, firstFrameBufs)
	}

	// Release must free all cached vertex buffers despite grace period.
	g.Release()
	if dev.vertBufReleases != dev.vertBufCreates {
		t.Fatalf("expected all vertex buffers released (%d), got %d", dev.vertBufCreates, dev.vertBufReleases)
	}
}
