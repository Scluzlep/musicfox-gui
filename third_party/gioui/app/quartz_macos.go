// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios

package app

/*
#cgo LDFLAGS: -framework CoreGraphics
#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>

static CGContextRef gio_bitmap(size_t w, size_t h) {
	CGColorSpaceRef rgb = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGContextRef ctx = CGBitmapContextCreate(NULL, w, h, 8, 0, rgb,
		kCGBitmapByteOrder32Big | (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
	CGColorSpaceRelease(rgb);
	if (ctx) {
		CGContextTranslateCTM(ctx, 0, h);
		CGContextScaleCTM(ctx, 1, -1);
		CGContextSetRGBFillColor(ctx, 1, 1, 1, 1);
		CGContextFillRect(ctx, CGRectMake(0, 0, w, h));
	}
	return ctx;
}

static int gio_presentBitmap(CFTypeRef viewRef, CGContextRef ctx) {
	@autoreleasepool {
		CGImageRef image = CGBitmapContextCreateImage(ctx);
		if (!image) return 0;
		NSView *view = (__bridge NSView *)viewRef;
		[CATransaction begin];
		[CATransaction setDisableActions:YES];
		view.layer.contents = (__bridge id)image;
		[CATransaction commit];
		CGImageRelease(image);
		return 1;
	}
}

static void gio_bitmapColor(CGContextRef ctx, const uint8_t *rgba) {
	CGContextSetRGBFillColor(ctx, rgba[0]/255., rgba[1]/255., rgba[2]/255., rgba[3]/255.);
	CGContextFillRect(ctx, CGContextGetClipBoundingBox(ctx));
}

static void gio_bitmapGradient(CGContextRef ctx, CGAffineTransform t, CGPoint a, CGPoint b, const uint8_t *colors) {
	CGFloat components[8];
	for (int i=0; i<8; i++) components[i] = colors[i]/255.;
	CGGradientRef grad = CGGradientCreateWithColorComponents(CGBitmapContextGetColorSpace(ctx), components, NULL, 2);
	CGContextSaveGState(ctx);
	CGContextConcatCTM(ctx, t);
	CGContextDrawLinearGradient(ctx, grad, a, b, kCGGradientDrawsBeforeStartLocation | kCGGradientDrawsAfterEndLocation);
	CGContextRestoreGState(ctx);
	CGGradientRelease(grad);
}

static int gio_bitmapImage(CGContextRef ctx, CGAffineTransform t, const uint8_t *pixels,
	size_t w, size_t h, size_t stride, int nearest) {
	// Quartz can keep an image alive beyond the draw call. Own a copy, including
	// only the valid bytes of the last row of an RGBA subimage.
	CFDataRef data = CFDataCreate(NULL, pixels, (h-1)*stride + w*4);
	if (!data) return 0;
	CGDataProviderRef provider = CGDataProviderCreateWithCFData(data);
	CFRelease(data);
	CGImageRef image = CGImageCreate(w, h, 8, 32, stride, CGBitmapContextGetColorSpace(ctx),
		kCGBitmapByteOrder32Big | (CGBitmapInfo)kCGImageAlphaPremultipliedLast,
		provider, NULL, !nearest, kCGRenderingIntentDefault);
	CGDataProviderRelease(provider);
	if (!image) return 0;
	CGContextSaveGState(ctx);
	CGContextConcatCTM(ctx, t);
	CGContextTranslateCTM(ctx, 0, h);
	CGContextScaleCTM(ctx, 1, -1);
	CGContextSetInterpolationQuality(ctx, nearest ? kCGInterpolationNone : kCGInterpolationLow);
	CGContextDrawImage(ctx, CGRectMake(0,0,w,h), image);
	CGContextRestoreGState(ctx);
	CGImageRelease(image);
	return 1;
}
*/
import "C"

import (
	"encoding/binary"
	"errors"
	"image"
	"math"
	"unsafe"

	"gioui.org/f32"
	"gioui.org/internal/ops"
	"gioui.org/internal/scene"
	"gioui.org/op"
)

// drawSoftware runs in the AppKit frame callback. Only the finished bitmap is
// handed to Core Animation. No Metal device, drawable or GL context is needed.
func (w *window) drawSoftware(frame *op.Ops, size image.Point) error {
	return renderBitmap(frame, size, func(b bitmap) error {
		if C.gio_presentBitmap(w.view, b.ctx) == 0 {
			return errors.New("quartz: unable to present bitmap")
		}
		return nil
	})
}

type bitmap struct{ ctx C.CGContextRef }

// pixels is a borrowed view valid only during the renderBitmap callback.
func (b bitmap) pixels() *image.RGBA {
	stride := int(C.CGBitmapContextGetBytesPerRow(b.ctx))
	w, h := int(C.CGBitmapContextGetWidth(b.ctx)), int(C.CGBitmapContextGetHeight(b.ctx))
	return &image.RGBA{Pix: unsafe.Slice((*byte)(C.CGBitmapContextGetData(b.ctx)), stride*h), Stride: stride, Rect: image.Rect(0, 0, w, h)}
}

func quartzTransform(t f32.Affine2D) C.CGAffineTransform {
	a, c, x, b, d, y := t.Elems()
	return C.CGAffineTransform{a: C.CGFloat(a), b: C.CGFloat(b), c: C.CGFloat(c), d: C.CGFloat(d), tx: C.CGFloat(x), ty: C.CGFloat(y)}
}

func quartzFloat(p []byte) C.CGFloat {
	return C.CGFloat(math.Float32frombits(binary.LittleEndian.Uint32(p)))
}

func renderBitmap(frame *op.Ops, size image.Point, present func(bitmap) error) error {
	if size.X <= 0 || size.Y <= 0 {
		return nil
	}
	ctx := C.gio_bitmap(C.size_t(size.X), C.size_t(size.Y))
	if ctx == 0 {
		return errors.New("quartz: unable to allocate bitmap")
	}
	defer C.CGContextRelease(ctx)
	var r ops.Reader
	r.Reset(&frame.Internal)
	var t f32.Affine2D
	var stack []f32.Affine2D
	saved := make(map[int]f32.Affine2D)
	var path []byte
	var width C.CGFloat
	var brush ops.EncodedOp
	for enc, ok := r.Decode(); ok; enc, ok = r.Decode() {
		data := enc.Data
		switch ops.OpType(data[0]) {
		case ops.TypeTransform:
			m, push := ops.DecodeTransform(data)
			if push {
				stack = append(stack, t)
			}
			t = t.Mul(m)
		case ops.TypePopTransform:
			t = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case ops.TypeSave:
			saved[ops.DecodeSave(data)] = t
		case ops.TypeLoad:
			t = saved[ops.DecodeLoad(data)]
			brush = ops.EncodedOp{}
		case ops.TypePushOpacity:
			C.CGContextSaveGState(ctx)
			C.CGContextSetAlpha(ctx, C.CGFloat(ops.DecodeOpacity(data)))
			C.CGContextBeginTransparencyLayer(ctx, 0)
		case ops.TypePopOpacity:
			C.CGContextEndTransparencyLayer(ctx)
			C.CGContextRestoreGState(ctx)
		case ops.TypePath:
			aux, ok := r.Decode()
			if !ok || ops.OpType(aux.Data[0]) != ops.TypeAux {
				return errors.New("quartz: missing path data")
			}
			path = aux.Data[ops.TypeAuxLen:]
		case ops.TypeStroke:
			width = quartzFloat(data[1:])
		case ops.TypeClip:
			var clip ops.ClipOp
			clip.Decode(data)
			C.CGContextSaveGState(ctx)
			quartzClip(ctx, t, clip.Bounds, path, width)
			path, width = nil, 0
		case ops.TypePopClip:
			C.CGContextRestoreGState(ctx)
		case ops.TypeColor, ops.TypeImage, ops.TypeLinearGradient:
			brush = enc
		case ops.TypePaint:
			if err := quartzPaint(ctx, t, brush); err != nil {
				return err
			}
		}
	}
	return present(bitmap{ctx})
}

func quartzPaint(ctx C.CGContextRef, t f32.Affine2D, brush ops.EncodedOp) error {
	d := brush.Data
	if len(d) == 0 {
		d = []byte{byte(ops.TypeColor), 0, 0, 0, 255}
	}
	switch ops.OpType(d[0]) {
	case ops.TypeColor:
		C.gio_bitmapColor(ctx, (*C.uint8_t)(&d[1]))
	case ops.TypeLinearGradient:
		a := C.CGPoint{x: quartzFloat(d[1:]), y: quartzFloat(d[5:])}
		b := C.CGPoint{x: quartzFloat(d[9:]), y: quartzFloat(d[13:])}
		C.gio_bitmapGradient(ctx, quartzTransform(t), a, b, (*C.uint8_t)(&d[17]))
	case ops.TypeImage:
		src := brush.Refs[0].(*image.RGBA)
		if C.gio_bitmapImage(ctx, quartzTransform(t), (*C.uint8_t)(&src.Pix[0]), C.size_t(src.Rect.Dx()), C.size_t(src.Rect.Dy()), C.size_t(src.Stride), C.int(d[1])) == 0 {
			return errors.New("quartz: unable to draw image")
		}
	}
	return nil
}

// Clip in device coordinates so a subsequent Gio transform can be popped
// independently of this clip. Gio paths include a contour ID per segment.
func quartzClip(ctx C.CGContextRef, t f32.Affine2D, bounds image.Rectangle, data []byte, width C.CGFloat) {
	m := quartzTransform(t)
	if m.a*m.d == m.b*m.c {
		C.CGContextClipToRect(ctx, C.CGRect{})
		return
	}
	C.CGContextConcatCTM(ctx, m)
	if len(data) == 0 {
		C.CGContextClipToRect(ctx, C.CGRectMake(C.CGFloat(bounds.Min.X), C.CGFloat(bounds.Min.Y), C.CGFloat(bounds.Dx()), C.CGFloat(bounds.Dy())))
	} else {
		C.CGContextBeginPath(ctx)
		var contour uint32
		first := true
		for len(data) >= scene.CommandSize+4 {
			id := binary.LittleEndian.Uint32(data)
			cmd := ops.DecodeCommand(data[4:])
			data = data[scene.CommandSize+4:]
			if first || id != contour {
				first, contour = false, id
				x, y := math.Float32frombits(cmd[1]), math.Float32frombits(cmd[2])
				C.CGContextMoveToPoint(ctx, C.CGFloat(x), C.CGFloat(y))
			}
			switch cmd.Op() {
			case scene.OpLine:
				_, p := scene.DecodeLine(cmd)
				C.CGContextAddLineToPoint(ctx, C.CGFloat(p.X), C.CGFloat(p.Y))
			case scene.OpQuad:
				_, a, p := scene.DecodeQuad(cmd)
				C.CGContextAddQuadCurveToPoint(ctx, C.CGFloat(a.X), C.CGFloat(a.Y), C.CGFloat(p.X), C.CGFloat(p.Y))
			case scene.OpCubic:
				_, a, b, p := scene.DecodeCubic(cmd)
				C.CGContextAddCurveToPoint(ctx, C.CGFloat(a.X), C.CGFloat(a.Y), C.CGFloat(b.X), C.CGFloat(b.Y), C.CGFloat(p.X), C.CGFloat(p.Y))
			case scene.OpGap:
				if width == 0 {
					C.CGContextClosePath(ctx)
				}
			}
		}
		if width > 0 {
			C.CGContextSetLineWidth(ctx, width)
			C.CGContextSetLineCap(ctx, C.kCGLineCapRound)
			C.CGContextSetLineJoin(ctx, C.kCGLineJoinRound)
			C.CGContextReplacePathWithStrokedPath(ctx)
		}
		C.CGContextClip(ctx)
	}
	C.CGContextConcatCTM(ctx, C.CGAffineTransformInvert(m))
}
