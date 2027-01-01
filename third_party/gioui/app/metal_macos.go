// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && !nometal

package app

/*
#cgo CFLAGS: -Werror -xobjective-c -fobjc-arc

#import <AppKit/AppKit.h>
#import <Metal/Metal.h>
#import <QuartzCore/CAMetalLayer.h>
#import <QuartzCore/CATransaction.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdbool.h>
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

static void refreshDrawable(CFTypeRef layerRef, bool composite) {
	@autoreleasepool {
		CAMetalLayer *layer = (__bridge CAMetalLayer *)layerRef;
		// CAMetalLayer defaults to opaque. Allow Core Animation to blend
		// NativeMetal fullscreen content even without a menu bar overlay.
		// Gio still clears with alpha 1. Do not dim or scale the content.
		BOOL opaque = composite ? NO : YES;
		if (!layer.presentsWithTransaction && layer.opaque != opaque) {
			[CATransaction begin];
			[CATransaction setDisableActions:YES];
			layer.opaque = opaque;
			[CATransaction commit];
		}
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

// The menu bar can appear without an AppKit mode change. Keep the same
// composition and fence policy for the entire native fullscreen session.
func (c *mtlContext) framePolicy() metalFramePolicy {
	if !c.transaction && c.window.metalFullscreen.Load() {
		return metalFramePolicy{composite: true, waitForCompletion: true}
	}
	return metalFramePolicy{}
}

func getMetalLayer(view C.CFTypeRef) C.CFTypeRef {
	return C.getMetalLayer(view)
}

func (c *mtlContext) refreshDrawable() {
	C.refreshDrawable(c.layer, C.bool(c.framePolicy().composite))
}
