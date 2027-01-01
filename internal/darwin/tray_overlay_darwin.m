//go:build darwin && !ios

#include <TargetConditionals.h>
#if !TARGET_OS_IOS

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreText/CoreText.h>
#include <math.h>
#include <string.h>

#include "darwin_bridge.h"
#include "_cgo_export.h"

// ============================================================
// Menu Bar Tray (NSStatusItem + NSMenu)
// macOS 26 (Tahoe) safe: NEVER add custom NSView subviews to
// statusItem.button — use the native template image and menu.
// ============================================================

@interface MFTrayTarget : NSObject
- (void)handleMenuItem:(NSMenuItem *)sender;
@end

@implementation MFTrayTarget
- (void)handleMenuItem:(NSMenuItem *)sender {
    goDarwinOnTrayAction((int)sender.tag);
}
@end

static NSStatusItem *gStatusItem = nil;
static NSImage *gTrayIcon = nil;
static NSTimer *gLyricTimer = nil;
static NSMenu *gTrayMenu = nil;
static MFTrayTarget *gTrayTarget = nil;

static NSMenuItem *gItemNowPlaying = nil;
static NSMenuItem *gItemPlayPause = nil;
static NSMenuItem *gItemLike = nil;
static NSMenuItem *gItemModeLoop = nil;
static NSMenuItem *gItemModeList = nil;
static NSMenuItem *gItemModeSingle = nil;
static NSMenuItem *gItemModeShuffle = nil;
static NSMenuItem *gItemLyricEnabled = nil;
static NSMenuItem *gItemMenuBarLyric = nil;
static NSMenuItem *gItemLyricLocked = nil;
static NSMenuItem *gItemDoubleLine = nil;

static NSImage *mf_image_from_rgba(const uint8_t *rgba, int w, int h, CGFloat ptSize) {
    if (!rgba || w <= 0 || h <= 0) return nil;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
        initWithBitmapDataPlanes:NULL
                      pixelsWide:w
                      pixelsHigh:h
                   bitsPerSample:8
                 samplesPerPixel:4
                        hasAlpha:YES
                        isPlanar:NO
                  colorSpaceName:NSCalibratedRGBColorSpace
                    bitmapFormat:0
                     bytesPerRow:w * 4
                    bitsPerPixel:32];
    if (!rep) return nil;
    uint8_t *dst = [rep bitmapData];
    if (!dst) return nil;
    memcpy(dst, rgba, (size_t)(w * h * 4));
    NSImage *img = [[NSImage alloc] initWithSize:NSMakeSize(ptSize, ptSize)];
    [img addRepresentation:rep];
    [img setTemplate:YES];
    return img;
}

static NSMenuItem *mf_make_item(NSString *title, NSInteger tag) {
    NSMenuItem *it = [[NSMenuItem alloc] initWithTitle:title
                                                action:@selector(handleMenuItem:)
                                         keyEquivalent:@""];
    it.target = gTrayTarget;
    it.tag = tag;
    return it;
}

void mf_tray_create(const uint8_t *icon_rgba, int icon_w, int icon_h) {
    NSData *rgbaCopy = nil;
    if (icon_rgba && icon_w > 0 && icon_h > 0) {
        rgbaCopy = [NSData dataWithBytes:icon_rgba length:(NSUInteger)(icon_w * icon_h * 4)];
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (gStatusItem) return;
            gTrayTarget = [[MFTrayTarget alloc] init];
            gStatusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
            if (gStatusItem.button) {
                if (rgbaCopy) {
                    NSImage *img = mf_image_from_rgba((const uint8_t *)rgbaCopy.bytes, icon_w, icon_h, 18.0);
                    if (img) {
                        gTrayIcon = img;
                        gStatusItem.button.image = img;
                    }
                }
                gStatusItem.button.imagePosition = NSImageOnly;
                gStatusItem.button.toolTip = @"MusicFox";
            }

            gTrayMenu = [[NSMenu alloc] initWithTitle:@"MusicFox"];
            gTrayMenu.autoenablesItems = NO;

            gItemNowPlaying = [[NSMenuItem alloc] initWithTitle:@"MusicFox · 未播放" action:nil keyEquivalent:@""];
            gItemNowPlaying.enabled = NO;
            [gTrayMenu addItem:gItemNowPlaying];
            [gTrayMenu addItem:[NSMenuItem separatorItem]];

            [gTrayMenu addItem:mf_make_item(@"打开主界面", 1)];
            gItemPlayPause = mf_make_item(@"播放", 2);
            [gTrayMenu addItem:gItemPlayPause];
            [gTrayMenu addItem:mf_make_item(@"上一首", 3)];
            [gTrayMenu addItem:mf_make_item(@"下一首", 4)];
            gItemLike = mf_make_item(@"喜欢歌曲", 5);
            gItemLike.enabled = NO;
            [gTrayMenu addItem:gItemLike];

            NSMenuItem *modeItem = [[NSMenuItem alloc] initWithTitle:@"播放模式" action:nil keyEquivalent:@""];
            NSMenu *modeMenu = [[NSMenu alloc] initWithTitle:@"播放模式"];
            modeMenu.autoenablesItems = NO;
            gItemModeLoop = mf_make_item(@"列表循环", 20);
            gItemModeList = mf_make_item(@"顺序播放", 21);
            gItemModeSingle = mf_make_item(@"单曲循环", 22);
            gItemModeShuffle = mf_make_item(@"随机播放", 23);
            [modeMenu addItem:gItemModeLoop];
            [modeMenu addItem:gItemModeList];
            [modeMenu addItem:gItemModeSingle];
            [modeMenu addItem:gItemModeShuffle];
            modeItem.submenu = modeMenu;
            [gTrayMenu addItem:modeItem];

            [gTrayMenu addItem:[NSMenuItem separatorItem]];

            gItemLyricEnabled = mf_make_item(@"桌面悬浮歌词", 6);
            [gTrayMenu addItem:gItemLyricEnabled];
            gItemMenuBarLyric = mf_make_item(@"菜单栏歌词", 7);
            [gTrayMenu addItem:gItemMenuBarLyric];
            gItemLyricLocked = mf_make_item(@"锁定歌词", 8);
            [gTrayMenu addItem:gItemLyricLocked];
            gItemDoubleLine = mf_make_item(@"双行显示", 9);
            [gTrayMenu addItem:gItemDoubleLine];
            [gTrayMenu addItem:mf_make_item(@"歌词归位", 10)];
            [gTrayMenu addItem:mf_make_item(@"设置", 11)];

            [gTrayMenu addItem:[NSMenuItem separatorItem]];
            [gTrayMenu addItem:mf_make_item(@"退出 MusicFox", 12)];

            gStatusItem.menu = gTrayMenu;
        }
    });
}

void mf_tray_update_menu(const char *track_label, int playing, int liked, int has_track,
                         const char *play_mode, int lyric_enabled, int menubar_enabled,
                         int lyric_locked, int double_line) {
    NSString *nsTrack = track_label ? [NSString stringWithUTF8String:track_label] : @"MusicFox · 未播放";
    NSString *nsMode = play_mode ? [NSString stringWithUTF8String:play_mode] : @"loop";
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!gStatusItem) return;
            gItemNowPlaying.title = nsTrack ?: @"MusicFox · 未播放";
            gStatusItem.button.toolTip = nsTrack ?: @"MusicFox";
            gItemPlayPause.title = playing ? @"暂停" : @"播放";
            gItemLike.title = liked ? @"取消喜欢" : @"喜欢歌曲";
            gItemLike.enabled = (has_track != 0);

            gItemModeLoop.state = [nsMode isEqualToString:@"loop"] ? NSControlStateValueOn : NSControlStateValueOff;
            gItemModeList.state = [nsMode isEqualToString:@"list"] ? NSControlStateValueOn : NSControlStateValueOff;
            gItemModeSingle.state = [nsMode isEqualToString:@"single"] ? NSControlStateValueOn : NSControlStateValueOff;
            gItemModeShuffle.state = [nsMode isEqualToString:@"shuffle"] ? NSControlStateValueOn : NSControlStateValueOff;

            gItemLyricEnabled.state = lyric_enabled ? NSControlStateValueOn : NSControlStateValueOff;
            gItemMenuBarLyric.state = menubar_enabled ? NSControlStateValueOn : NSControlStateValueOff;
            gItemLyricLocked.state = lyric_locked ? NSControlStateValueOn : NSControlStateValueOff;
            gItemDoubleLine.state = double_line ? NSControlStateValueOn : NSControlStateValueOff;
        }
    });
}

// Keep a single template image so AppKit handles light/dark tint, selection
// and click tracking. Only the text inside the viewport moves.
static NSImage *mf_lyric_image(NSImage *icon, NSAttributedString *line, CGFloat width, CGFloat offset) {
    CGFloat x = icon ? icon.size.width + 4 : 0;
    NSSize size = NSMakeSize(x + width, 18);
    CGFloat y = floor((size.height - line.size.height) / 2);
    NSImage *image = [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect rect) {
        [icon drawAtPoint:NSZeroPoint fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1];
        [NSGraphicsContext saveGraphicsState];
        NSRectClip(NSMakeRect(x, 0, width, size.height));
        [line drawAtPoint:NSMakePoint(x - offset, y)];
        [NSGraphicsContext restoreGraphicsState];
        return YES;
    }];
    [image setTemplate:YES];
    return image;
}

// Hold both ends briefly. Timed lines reveal the tail before the next cue.
// Untimed titles scroll at a steady pace and repeat while playing.
static CGFloat mf_lyric_offset(CGFloat overflow, double duration, double elapsed) {
    if (overflow <= 0) return 0;
    double hold = duration > 0 ? fmin(0.55, duration * 0.15) : 0.65;
    double travel = duration > 0 ? duration - 2 * hold : overflow / 38.0;
    if (duration <= 0) elapsed = fmod(elapsed, travel + 2 * hold);
    return overflow * fmin(1, fmax(0, (elapsed - hold) / travel));
}

void mf_tray_update_lyric(const char *text, int show_lyric, int fixed, int width,
                          double duration, double elapsed, int playing) {
    NSString *clean = text ? [NSString stringWithUTF8String:text] : @"";
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            [gLyricTimer invalidate];
            gLyricTimer = nil;
            NSStatusBarButton *button = gStatusItem.button;
            if (!button) return;
            if (!show_lyric || (!fixed && !clean.length)) {
                button.image = gTrayIcon;
                [button setAccessibilityLabel:@"MusicFox"];
                return;
            }
            NSAttributedString *line = [[NSAttributedString alloc] initWithString:clean ?: @"" attributes:@{
                NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightMedium],
                NSForegroundColorAttributeName: NSColor.blackColor,
            }];
            CGFloat natural = ceil(line.size.width);
            CGFloat viewport = fixed ? width : MIN(natural, width);
            CGFloat overflow = natural - viewport;
            [button setAccessibilityLabel:(clean.length ? clean : @"MusicFox")];
            __block CGFloat offset = mf_lyric_offset(overflow, duration, elapsed);
            button.image = mf_lyric_image(gTrayIcon, line, viewport, offset);
            if (!playing || overflow <= 0 || (duration > 0 && offset >= overflow)) return;

            double start = NSProcessInfo.processInfo.systemUptime - elapsed;
            gLyricTimer = [NSTimer timerWithTimeInterval:1.0 / 30 repeats:YES block:^(NSTimer *timer) {
                double t = NSProcessInfo.processInfo.systemUptime - start;
                CGFloat next = mf_lyric_offset(overflow, duration, t);
                if (next != offset) {
                    offset = next;
                    button.image = mf_lyric_image(gTrayIcon, line, viewport, offset);
                }
                if (duration > 0 && offset >= overflow) {
                    [timer invalidate];
                    gLyricTimer = nil;
                }
            }];
            [[NSRunLoop mainRunLoop] addTimer:gLyricTimer forMode:NSRunLoopCommonModes];
        }
    });
}

void mf_tray_destroy(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            [gLyricTimer invalidate];
            gLyricTimer = nil;
            gTrayIcon = nil;
            if (gStatusItem) {
                [[NSStatusBar systemStatusBar] removeStatusItem:gStatusItem];
                gStatusItem = nil;
            }
            gTrayMenu = nil;
            gTrayTarget = nil;
            gItemNowPlaying = nil;
            gItemPlayPause = nil;
            gItemLike = nil;
            gItemModeLoop = nil;
            gItemModeList = nil;
            gItemModeSingle = nil;
            gItemModeShuffle = nil;
            gItemLyricEnabled = nil;
            gItemMenuBarLyric = nil;
            gItemLyricLocked = nil;
            gItemDoubleLine = nil;
        }
    });
}

// ============================================================
// Desktop Floating Lyrics (NSPanel + CoreText/CoreGraphics)
// macOS 26 (Tahoe) safe:
//   collectionBehavior = CanJoinAllSpaces | FullScreenAuxiliary
//   (do NOT add Stationary or Transient!)
// ============================================================

static NSColor *mf_color_rgb(uint32_t rgb, CGFloat alpha) {
    CGFloat r = ((rgb >> 16) & 0xFF) / 255.0;
    CGFloat g = ((rgb >> 8) & 0xFF) / 255.0;
    CGFloat b = (rgb & 0xFF) / 255.0;
    return [NSColor colorWithSRGBRed:r green:g blue:b alpha:alpha];
}

static CGFloat mf_primary_h(void) {
    NSArray<NSScreen *> *screens = [NSScreen screens];
    if (screens.count > 0) return screens[0].frame.size.height;
    return 900.0;
}

@interface MFOverlayPanel : NSPanel
@end

@implementation MFOverlayPanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface MFOverlayView : NSView
@property (nonatomic, assign) mf_overlay_cfg_t cfg;
@property (nonatomic, copy) NSString *line1;
@property (nonatomic, copy) NSString *line2;
@property (nonatomic, assign) double sweepRatio;
@property (nonatomic, assign) BOOL playing;
@property (nonatomic, assign) NSPoint dragStartMouse;
@property (nonatomic, assign) NSPoint dragStartOrigin;
@property (nonatomic, assign) BOOL dragging;
- (CGFloat)desiredHeight;
@end

static MFOverlayPanel *gOverlayPanel = nil;
static MFOverlayView *gOverlayView = nil;

static CTFontRef mf_overlay_ctfont(const mf_overlay_cfg_t *cfg, CGFloat ptSize) {
    NSString *fam = (cfg->font_family[0] != '\0') ? [NSString stringWithUTF8String:cfg->font_family] : @"PingFang SC";
    CGFloat ctWeight = 0.0;
    int w = cfg->font_weight;
    if (w <= 320) ctWeight = -0.35;
    else if (w < 450) ctWeight = 0.0;
    else if (w < 550) ctWeight = 0.18;
    else if (w < 650) ctWeight = 0.28;
    else if (w < 800) ctWeight = 0.38;
    else ctWeight = 0.50;

    if (fam && fam.length > 0) {
        NSDictionary *attrs = @{
            (id)kCTFontFamilyNameAttribute: fam,
            (id)kCTFontTraitsAttribute: @{ (id)kCTFontWeightTrait: @(ctWeight) },
        };
        CTFontDescriptorRef desc = CTFontDescriptorCreateWithAttributes((__bridge CFDictionaryRef)attrs);
        if (desc) {
            CTFontRef f = CTFontCreateWithFontDescriptor(desc, ptSize, NULL);
            CFRelease(desc);
            if (f) {
                CFStringRef attrFam = (CFStringRef)CTFontCopyAttribute(f, kCTFontFamilyNameAttribute);
                CFStringRef actualFam = CTFontCopyFamilyName(f);
                BOOL ok = (attrFam && [(__bridge NSString *)attrFam caseInsensitiveCompare:fam] == NSOrderedSame) ||
                          (actualFam && [(__bridge NSString *)actualFam caseInsensitiveCompare:fam] == NSOrderedSame);
                if (attrFam) CFRelease(attrFam);
                if (actualFam) CFRelease(actualFam);
                if (ok) return f;
                CFRelease(f);
            }
        }
    }
    NSFontWeight nw = NSFontWeightBold;
    if (w <= 320) nw = NSFontWeightLight;
    else if (w < 450) nw = NSFontWeightRegular;
    else if (w < 550) nw = NSFontWeightMedium;
    else if (w < 650) nw = NSFontWeightSemibold;
    NSFont *sys = [NSFont systemFontOfSize:ptSize weight:nw];
    return (__bridge_retained CTFontRef)sys;
}

static void mf_draw_ctline(CGContextRef ctx, NSString *text, CTFontRef font, CGFloat centerX, CGFloat baselineY,
                           CGColorRef fillColor, CGColorRef outlineColor, int outlineEnabled, int outlineWidth,
                           CGColorRef sweepHighlightColor, double sweepRatio) {
    if (!text || text.length == 0 || !font) return;
    NSDictionary *attrs = @{
        (id)kCTFontAttributeName: (__bridge id)font,
        (id)kCTForegroundColorFromContextAttributeName: @YES,
    };
    NSAttributedString *attrStr = [[NSAttributedString alloc] initWithString:text attributes:attrs];
    CTLineRef line = CTLineCreateWithAttributedString((__bridge CFAttributedStringRef)attrStr);
    if (!line) return;

    CGFloat ascent = 0, descent = 0, leading = 0;
    double lineW = CTLineGetTypographicBounds(line, &ascent, &descent, &leading);
    CGFloat x = centerX - (CGFloat)(lineW * 0.5);
    if (x < 8.0) x = 8.0;

    if (outlineEnabled && outlineWidth > 0 && outlineColor) {
        // Subtle drop shadow
        CGContextSaveGState(ctx);
        CGContextSetTextDrawingMode(ctx, kCGTextFill);
        CGContextSetRGBFillColor(ctx, 0.0, 0.0, 0.0, 0.55);
        CGContextSetTextMatrix(ctx, CGAffineTransformIdentity);
        CGContextSetTextPosition(ctx, x + 1.2, baselineY - 1.5);
        CTLineDraw(line, ctx);
        CGContextRestoreGState(ctx);

        // Crisp rounded stroke outline
        CGContextSaveGState(ctx);
        CGContextSetLineJoin(ctx, kCGLineJoinRound);
        CGContextSetLineCap(ctx, kCGLineCapRound);
        CGContextSetLineWidth(ctx, (CGFloat)outlineWidth * 2.0);
        CGContextSetStrokeColorWithColor(ctx, outlineColor);
        CGContextSetTextDrawingMode(ctx, kCGTextStroke);
        CGContextSetTextMatrix(ctx, CGAffineTransformIdentity);
        CGContextSetTextPosition(ctx, x, baselineY);
        CTLineDraw(line, ctx);
        CGContextRestoreGState(ctx);
    }

    // Normal fill
    CGContextSaveGState(ctx);
    CGContextSetFillColorWithColor(ctx, fillColor);
    CGContextSetTextDrawingMode(ctx, kCGTextFill);
    CGContextSetTextMatrix(ctx, CGAffineTransformIdentity);
    CGContextSetTextPosition(ctx, x, baselineY);
    CTLineDraw(line, ctx);
    CGContextRestoreGState(ctx);

    // Karaoke sweep highlight clip
    if (sweepHighlightColor && sweepRatio > 0.001 && lineW > 0.5) {
        double clamped = sweepRatio;
        if (clamped > 1.0) clamped = 1.0;
        CGFloat clipW = (CGFloat)(lineW * clamped);
        CGContextSaveGState(ctx);
        CGContextClipToRect(ctx, CGRectMake(x - 1.0, baselineY - descent - 4.0, clipW + 1.0, ascent + descent + 8.0));
        CGContextSetFillColorWithColor(ctx, sweepHighlightColor);
        CGContextSetTextDrawingMode(ctx, kCGTextFill);
        CGContextSetTextMatrix(ctx, CGAffineTransformIdentity);
        CGContextSetTextPosition(ctx, x, baselineY);
        CTLineDraw(line, ctx);
        CGContextRestoreGState(ctx);
    }

    CFRelease(line);
}

static void mf_overlay_save_frame(MFOverlayPanel *panel, mf_overlay_cfg_t cfg) {
    if (!panel) return;
    NSRect f = panel.frame;
    CGFloat primH = mf_primary_h();
    int topY = (int)llround(primH - (f.origin.y + f.size.height));
    goDarwinOnOverlayPositionSaved((int)llround(f.origin.x), topY, (int)llround(f.size.width), cfg.font_size);
}

@implementation MFOverlayView

- (BOOL)isOpaque { return NO; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { (void)event; return YES; }

- (CGFloat)desiredHeight {
    CGFloat fs = (_cfg.font_size > 0) ? _cfg.font_size : 24.0;
    CGFloat mainH = fs * 1.48;
    CGFloat pad = (_cfg.outline_enabled ? (CGFloat)_cfg.outline_width : 0.0) * 2.0 + 12.0;
    if (_cfg.double_line) {
        return ceil(mainH + fs * 0.80 * 1.45 + 4.0 + pad);
    }
    return ceil(mainH + pad);
}

- (void)drawRect:(NSRect)dirtyRect {
    (void)dirtyRect;
    NSRect b = self.bounds;
    CGContextRef ctx = [[NSGraphicsContext currentContext] CGContext];
    if (!ctx) return;

    CGContextClearRect(ctx, b);

    NSColor *hiNS = mf_color_rgb(_cfg.highlight_rgb, 1.0);
    NSColor *normNS = mf_color_rgb(_cfg.normal_rgb, 1.0);
    NSColor *subNS = mf_color_rgb(_cfg.sub_rgb, 1.0);
    NSColor *outNS = mf_color_rgb(_cfg.outline_rgb, 0.94);

    if (!_cfg.locked) {
        NSBezierPath *bg = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(b, 1.5, 1.5) xRadius:10.0 yRadius:10.0];
        [[NSColor colorWithSRGBRed:0.06 green:0.06 blue:0.08 alpha:0.68] setFill];
        [bg fill];
        [[mf_color_rgb(_cfg.highlight_rgb, 0.85) colorWithAlphaComponent:0.85] setStroke];
        bg.lineWidth = 1.8;
        [bg stroke];

        // Side drag/resize hint bars
        [hiNS setFill];
        CGFloat gripH = b.size.height * 0.45;
        CGFloat gripY = (b.size.height - gripH) * 0.5;
        NSRectFill(NSMakeRect(4.0, gripY, 2.5, gripH));
        NSRectFill(NSMakeRect(b.size.width - 6.5, gripY, 2.5, gripH));
    }

    NSString *l1 = self.line1 ?: @"";
    NSString *l2 = _cfg.double_line ? (self.line2 ?: @"") : @"";
    if (l1.length == 0 && l2.length == 0 && !_cfg.locked) {
        l1 = @"拖动移动 · 滚轮调字号 · 右键锁定";
    }

    CGFloat fs = (_cfg.font_size > 0) ? _cfg.font_size : 24.0;
    CTFontRef mainFont = mf_overlay_ctfont(&_cfg, fs * 1.12);
    CTFontRef subFont = nil;
    if (_cfg.double_line) {
        mf_overlay_cfg_t subCfg = _cfg;
        if (subCfg.font_weight > 500) subCfg.font_weight = 400;
        subFont = mf_overlay_ctfont(&subCfg, fs * 0.80 * 1.12);
    }

    CGFloat cx = b.size.width * 0.5;
    if (_cfg.double_line && l2.length > 0) {
        CGFloat mainAsc = mainFont ? CTFontGetAscent(mainFont) : fs;
        CGFloat mainDesc = mainFont ? CTFontGetDescent(mainFont) : fs * 0.25;
        CGFloat subAsc = subFont ? CTFontGetAscent(subFont) : fs * 0.8;
        CGFloat subDesc = subFont ? CTFontGetDescent(subFont) : fs * 0.2;
        CGFloat totalH = (mainAsc + mainDesc) + 4.0 + (subAsc + subDesc);
        CGFloat topY = (b.size.height + totalH) * 0.5;
        CGFloat y1 = topY - mainAsc;
        CGFloat y2 = y1 - mainDesc - 4.0 - subAsc;
        mf_draw_ctline(ctx, l1, mainFont, cx, y1, normNS.CGColor, outNS.CGColor,
                       _cfg.outline_enabled, _cfg.outline_width, hiNS.CGColor, self.sweepRatio);
        mf_draw_ctline(ctx, l2, subFont, cx, y2, subNS.CGColor, outNS.CGColor,
                       _cfg.outline_enabled, _cfg.outline_width, nil, 0.0);
    } else {
        CGFloat mainAsc = mainFont ? CTFontGetAscent(mainFont) : fs;
        CGFloat mainDesc = mainFont ? CTFontGetDescent(mainFont) : fs * 0.25;
        CGFloat y1 = (b.size.height - (mainAsc + mainDesc)) * 0.5 + mainDesc;
        mf_draw_ctline(ctx, l1, mainFont, cx, y1, normNS.CGColor, outNS.CGColor,
                       _cfg.outline_enabled, _cfg.outline_width, hiNS.CGColor, self.sweepRatio);
    }

    if (mainFont) CFRelease(mainFont);
    if (subFont) CFRelease(subFont);
}

- (void)mouseDown:(NSEvent *)event {
    if (_cfg.locked || !gOverlayPanel) return;
    self.dragging = YES;
    self.dragStartMouse = [NSEvent mouseLocation];
    self.dragStartOrigin = gOverlayPanel.frame.origin;
}

- (void)mouseDragged:(NSEvent *)event {
    (void)event;
    if (!self.dragging || _cfg.locked || !gOverlayPanel) return;
    NSPoint now = [NSEvent mouseLocation];
    NSPoint next = NSMakePoint(self.dragStartOrigin.x + (now.x - self.dragStartMouse.x),
                               self.dragStartOrigin.y + (now.y - self.dragStartMouse.y));
    [gOverlayPanel setFrameOrigin:next];
}

- (void)mouseUp:(NSEvent *)event {
    (void)event;
    if (!self.dragging || !gOverlayPanel) return;
    self.dragging = NO;
    NSPoint now = [NSEvent mouseLocation];
    if (fabs(now.x - self.dragStartMouse.x) > 1.0 || fabs(now.y - self.dragStartMouse.y) > 1.0) {
        mf_overlay_save_frame(gOverlayPanel, _cfg);
    }
}

- (void)scrollWheel:(NSEvent *)event {
    if (_cfg.locked || !gOverlayPanel) return;
    CGFloat dy = event.scrollingDeltaY;
    if (fabs(dy) < 0.1) return;
    float next = _cfg.font_size + (dy > 0 ? 1.0f : -1.0f);
    if (next < 12.0f) next = 12.0f;
    if (next > 72.0f) next = 72.0f;
    if (fabsf(next - _cfg.font_size) < 0.1f) return;
    _cfg.font_size = next;
    NSRect f = gOverlayPanel.frame;
    CGFloat oldTop = f.origin.y + f.size.height;
    CGFloat newH = [self desiredHeight];
    f.size.height = newH;
    f.origin.y = oldTop - newH;
    [gOverlayPanel setFrame:f display:YES];
    [self setNeedsDisplay:YES];
    mf_overlay_save_frame(gOverlayPanel, _cfg);
}

- (NSMenu *)menuForEvent:(NSEvent *)event {
    (void)event;
    if (_cfg.locked) return nil;
    NSMenu *m = [[NSMenu alloc] initWithTitle:@"歌词"];
    m.autoenablesItems = NO;
    [m addItem:mf_make_item(@"锁定歌词", 8)];
    [m addItem:mf_make_item(_cfg.double_line ? @"单行显示" : @"双行显示", 9)];
    [m addItem:mf_make_item(@"歌词归位", 10)];
    [m addItem:mf_make_item(@"隐藏桌面歌词", 6)];
    return m;
}

@end

static void mf_overlay_position_panel(const mf_overlay_cfg_t *cfg) {
    if (!gOverlayPanel || !gOverlayView) return;
    NSScreen *scr = [NSScreen mainScreen] ?: [[NSScreen screens] firstObject];
    NSRect vis = scr ? scr.visibleFrame : NSMakeRect(0, 0, 1440, 875);

    CGFloat w = (cfg->width > 0) ? (CGFloat)cfg->width : 1100.0;
    if (w < 400.0) w = 400.0;
    if (w > vis.size.width - 24.0 && vis.size.width > 424.0) w = vis.size.width - 24.0;
    CGFloat h = [gOverlayView desiredHeight];

    CGFloat x = vis.origin.x + (vis.size.width - w) * 0.5;
    CGFloat y = vis.origin.y + vis.size.height - h - 4.0;

    if (cfg->x != -1 || cfg->y != -3) {
        CGFloat primH = mf_primary_h();
        if (cfg->x != -1) x = (CGFloat)cfg->x;
        if (cfg->y != -3) y = primH - (CGFloat)cfg->y - h;
        NSRect desired = NSMakeRect(x, y, w, h);
        BOOL visibleOnAny = NO;
        for (NSScreen *s in [NSScreen screens]) {
            if (NSIntersectsRect(NSInsetRect(desired, 24, 12), s.frame)) {
                visibleOnAny = YES;
                break;
            }
        }
        if (!visibleOnAny) {
            x = vis.origin.x + (vis.size.width - w) * 0.5;
            y = vis.origin.y + vis.size.height - h - 4.0;
        }
    }

    [gOverlayPanel setFrame:NSMakeRect(x, y, w, h) display:YES];
}

void mf_overlay_create(const mf_overlay_cfg_t *cfg) {
    if (!cfg) return;
    mf_overlay_cfg_t copy = *cfg;
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (gOverlayPanel) return;
            NSRect initial = NSMakeRect(100, 700, 900, 90);
            gOverlayPanel = [[MFOverlayPanel alloc]
                initWithContentRect:initial
                          styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                            backing:NSBackingStoreBuffered
                              defer:NO];
            gOverlayPanel.opaque = NO;
            gOverlayPanel.backgroundColor = [NSColor clearColor];
            gOverlayPanel.hasShadow = NO;
            gOverlayPanel.level = NSFloatingWindowLevel;
            // macOS 26 (Tahoe): do NOT combine Stationary or Transient with CanJoinAllSpaces
            gOverlayPanel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
            gOverlayPanel.hidesOnDeactivate = NO;
            gOverlayPanel.releasedWhenClosed = NO;

            gOverlayView = [[MFOverlayView alloc] initWithFrame:NSMakeRect(0, 0, initial.size.width, initial.size.height)];
            gOverlayView.cfg = copy;
            gOverlayPanel.contentView = gOverlayView;
            [gOverlayPanel setIgnoresMouseEvents:(copy.locked != 0)];
            mf_overlay_position_panel(&copy);
            if (copy.enabled) {
                [gOverlayPanel orderFrontRegardless];
            } else {
                [gOverlayPanel orderOut:nil];
            }
        }
    });
}

void mf_overlay_apply_config(const mf_overlay_cfg_t *cfg) {
    if (!cfg) return;
    mf_overlay_cfg_t copy = *cfg;
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!gOverlayPanel || !gOverlayView) return;
            gOverlayView.cfg = copy;
            [gOverlayPanel setIgnoresMouseEvents:(copy.locked != 0)];
            mf_overlay_position_panel(&copy);
            [gOverlayView setNeedsDisplay:YES];
            if (copy.enabled) {
                [gOverlayPanel orderFrontRegardless];
            } else {
                [gOverlayPanel orderOut:nil];
            }
        }
    });
}

void mf_overlay_update_lyric(const char *line1, const char *line2, double sweep,
                             int locked, int double_line, int playing) {
    NSString *s1 = line1 ? [NSString stringWithUTF8String:line1] : @"";
    NSString *s2 = line2 ? [NSString stringWithUTF8String:line2] : @"";
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!gOverlayPanel || !gOverlayView) return;
            mf_overlay_cfg_t cfg = gOverlayView.cfg;
            BOOL lockChanged = (cfg.locked != (locked != 0));
            BOOL dblChanged = (cfg.double_line != (double_line != 0));
            cfg.locked = locked ? 1 : 0;
            cfg.double_line = double_line ? 1 : 0;
            gOverlayView.cfg = cfg;
            gOverlayView.line1 = s1;
            gOverlayView.line2 = s2;
            gOverlayView.sweepRatio = sweep;
            gOverlayView.playing = (playing != 0);
            if (lockChanged) {
                [gOverlayPanel setIgnoresMouseEvents:(locked != 0)];
            }
            if (dblChanged) {
                mf_overlay_position_panel(&cfg);
            }
            if (cfg.enabled) {
                [gOverlayView setNeedsDisplay:YES];
                if (!gOverlayPanel.visible) {
                    [gOverlayPanel orderFrontRegardless];
                }
            }
        }
    });
}

void mf_overlay_destroy(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (gOverlayPanel) {
                [gOverlayPanel orderOut:nil];
                [gOverlayPanel close];
                gOverlayPanel = nil;
            }
            gOverlayView = nil;
        }
    });
}

#endif // !TARGET_OS_IOS
