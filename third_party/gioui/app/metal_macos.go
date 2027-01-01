// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && !nometal

package app

/*
#cgo CFLAGS: -Werror -xobjective-c -fobjc-arc

#import <AppKit/AppKit.h>
#import <Metal/Metal.h>
#import <QuartzCore/CAMetalLayer.h>
#include <CoreFoundation/CoreFoundation.h>

CALayer *gio_layerFactory(BOOL presentWithTrans) {
	@autoreleasepool {
		CAMetalLayer *l = [CAMetalLayer layer];
		l.autoresizingMask = kCALayerHeightSizable|kCALayerWidthSizable;
		l.needsDisplayOnBoundsChange = YES;
		l.presentsWithTransaction = presentWithTrans;
		return l;
	}
}

static int needsFullscreenSync(CFTypeRef device) {
	@autoreleasepool {
		NSString *name = ((__bridge id<MTLDevice>)device).name.lowercaseString;
		return [name containsString:@"adreno"] || [name containsString:@"unixnu"];
	}
}

static void logFullscreenSync(CFTypeRef device, int enabled) {
	@autoreleasepool {
		NSLog(@"MusicFox Metal device=%@ fullscreenSync=%d", ((__bridge id<MTLDevice>)device).name, enabled);
	}
}

static CFTypeRef getMetalLayer(CFTypeRef viewRef) {
	@autoreleasepool {
		NSView *view = (__bridge NSView *)viewRef;
		return CFBridgingRetain(view.layer);
	}
}

static void resizeDrawable(CFTypeRef viewRef, CFTypeRef layerRef) {
	@autoreleasepool {
		NSView *view = (__bridge NSView *)viewRef;
		CAMetalLayer *layer = (__bridge CAMetalLayer *)layerRef;
		CGSize size = layer.bounds.size;
		size.width *= layer.contentsScale;
		size.height *= layer.contentsScale;
		if (size.width > 0 && size.height > 0 && !CGSizeEqualToSize(layer.drawableSize, size)) {
			layer.drawableSize = size;
		}
	}
}
*/
import "C"

import (
	"os"
)

// Only serialize native fullscreen frames on affected GPUs. The override
// allows an A/B comparison without changing layouts or the window mode.
func metalFramePolicy(w *window, device C.CFTypeRef) func() bool {
	policy := fullscreenWaitPolicy(w, C.needsFullscreenSync(device) != 0, os.Getenv("MUSICFOX_METAL_FULLSCREEN_SYNC"))
	var enabled C.int
	if policy != nil {
		enabled = 1
	}
	C.logFullscreenSync(device, enabled)
	return policy
}

func fullscreenWaitPolicy(w *window, affected bool, override string) func() bool {
	if override == "0" || (override != "1" && !affected) {
		return nil
	}
	return w.metalFullscreen.Load
}

func getMetalLayer(view C.CFTypeRef) C.CFTypeRef {
	return C.getMetalLayer(view)
}

func resizeDrawable(view, layer C.CFTypeRef) {
	C.resizeDrawable(view, layer)
}
