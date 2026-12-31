//go:build darwin && !ios

package darwin

/*
#include <stdlib.h>
#include <string.h>
#include "darwin_bridge.h"
*/
import "C"

import (
	"sync"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type OverlayController struct {
	mu     sync.Mutex
	closed bool
}

func rgbHexU32(hex string, fr, fg, fb uint8) C.uint32_t {
	r, g, b := config.ParseHexColor(hex, fr, fg, fb)
	return C.uint32_t((uint32(r) << 16) | (uint32(g) << 8) | uint32(b))
}

func toCOverlayCfg(l config.LyricConfig) C.mf_overlay_cfg_t {
	var c C.mf_overlay_cfg_t
	if l.Enabled {
		c.enabled = 1
	}
	if l.Locked {
		c.locked = 1
	}
	c.x = C.int(l.X)
	c.y = C.int(l.Y)
	c.width = C.int(l.Width)
	c.font_size = C.float(l.FontSize)
	fam := l.FontFamily
	if fam == "" || fam == "Microsoft YaHei UI" || fam == "Microsoft YaHei" {
		fam = "PingFang SC"
	}
	cFam := C.CString(fam)
	defer C.free(unsafe.Pointer(cFam))
	C.strncpy(&c.font_family[0], cFam, C.size_t(len(c.font_family)-1))
	c.font_weight = C.int(l.FontWeight)
	if l.DoubleLine {
		c.double_line = 1
	}
	if l.OutlineEnabled {
		c.outline_enabled = 1
	}
	c.outline_width = C.int(l.OutlineWidth)
	c.highlight_rgb = rgbHexU32(l.HighlightColor, 0x38, 0xBD, 0xF8)
	c.normal_rgb = rgbHexU32(l.NormalColor, 0xF8, 0xFA, 0xFC)
	c.sub_rgb = rgbHexU32(l.SubColor, 0xCB, 0xD5, 0xE1)
	c.outline_rgb = rgbHexU32(l.OutlineColor, 0x08, 0x0C, 0x14)
	return c
}

func NewOverlay(cfg config.Config) *OverlayController {
	c := toCOverlayCfg(cfg.Lyric)
	C.mf_overlay_create(&c)
	return &OverlayController{}
}

func (o *OverlayController) ApplyConfig(cfg config.Config) {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.mu.Unlock()
	c := toCOverlayCfg(cfg.Lyric)
	C.mf_overlay_apply_config(&c)
}

func (o *OverlayController) UpdateLyric(ov OverlayState) {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.mu.Unlock()
	c1 := C.CString(ov.Line1)
	c2 := C.CString(ov.Line2)
	defer C.free(unsafe.Pointer(c1))
	defer C.free(unsafe.Pointer(c2))
	locked, dbl, playing := C.int(0), C.int(0), C.int(0)
	if ov.Locked {
		locked = 1
	}
	if ov.DoubleLine {
		dbl = 1
	}
	if ov.Playing {
		playing = 1
	}
	C.mf_overlay_update_lyric(c1, c2, C.double(ov.SweepRatio), locked, dbl, playing)
}

func (o *OverlayController) Close() {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.closed = true
	o.mu.Unlock()
	C.mf_overlay_destroy()
}
