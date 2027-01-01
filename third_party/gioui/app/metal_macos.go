// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && !nometal

package app

/*
#cgo CFLAGS: -Werror -xobjective-c -fobjc-arc

#import <AppKit/AppKit.h>
#import <Metal/Metal.h>
#import <QuartzCore/CAMetalLayer.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

CALayer *gio_layerFactory(BOOL presentWithTrans) {
	@autoreleasepool {
		CAMetalLayer *l = [CAMetalLayer layer];
		l.autoresizingMask = kCALayerHeightSizable|kCALayerWidthSizable;
		l.needsDisplayOnBoundsChange = YES;
		l.presentsWithTransaction = presentWithTrans;
		return l;
	}
}

static char *copyMetalDeviceName(CFTypeRef device) {
	@autoreleasepool {
		const char *name = ((__bridge id<MTLDevice>)device).name.UTF8String;
		return strdup(name ?: "");
	}
}

static void setMetalPresentation(CFTypeRef layerRef, int transaction) {
	CAMetalLayer *layer = (__bridge CAMetalLayer *)layerRef;
	layer.presentsWithTransaction = transaction != 0;
	if (@available(macOS 10.13, *)) {
		layer.displaySyncEnabled = YES;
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
	"strings"
	"unsafe"
)

// Keep one presentation policy across windowed and native fullscreen frames.
// NativeMetal needs presentDrawable: on the writer's command buffer so that
// the driver can attach its display barrier and order the handoff itself.
func configureMetalPresentation(layer, device C.CFTypeRef) bool {
	name := C.copyMetalDeviceName(device)
	defer C.free(unsafe.Pointer(name))
	transaction := metalUsesTransaction(C.GoString(name), os.Getenv("MUSICFOX_METAL_FULLSCREEN_SYNC"))
	var enabled C.int
	if transaction {
		enabled = 1
	}
	C.setMetalPresentation(layer, enabled)
	return transaction
}

func metalUsesTransaction(name, override string) bool {
	// Preserve the existing override: 1 selects the Adreno path, 0 the system path.
	switch override {
	case "0":
		return true
	case "1":
		return false
	}
	name = strings.ToLower(name)
	return !strings.Contains(name, "adreno") && !strings.Contains(name, "unixnu") && !strings.Contains(name, "nativemetal")
}

// Keep the layer policy stable even when the menu bar covers fullscreen.
// Only NativeMetal needs the render fence before acquiring another drawable.
func (c *mtlContext) waitForMetalFrame() bool {
	return !c.transaction && c.window.metalFullscreen.Load()
}

func getMetalLayer(view C.CFTypeRef) C.CFTypeRef {
	return C.getMetalLayer(view)
}

func resizeDrawable(view, layer C.CFTypeRef) {
	C.resizeDrawable(view, layer)
}
