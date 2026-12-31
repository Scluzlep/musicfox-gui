//go:build darwin && !ios

#include <TargetConditionals.h>
#if !TARGET_OS_IOS

#import <AppKit/AppKit.h>
#import <AudioToolbox/AudioServices.h>
#import <CoreAudio/CoreAudio.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreText/CoreText.h>
#include <stdlib.h>
#include <string.h>

#include "darwin_bridge.h"
#include "_cgo_export.h"

static void mf_on_main_sync(dispatch_block_t block) {
    if ([NSThread isMainThread]) {
        block();
    } else {
        dispatch_sync(dispatch_get_main_queue(), block);
    }
}

void mf_app_prepare_accessory(void) {
    mf_on_main_sync(^{
        @autoreleasepool {
            NSApplication *app = [NSApplication sharedApplication];
            [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
            [app finishLaunching];
        }
    });
}

void mf_app_run_loop(void) {
    @autoreleasepool {
        [NSApp run];
    }
}

void mf_app_stop_loop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            [NSApp stop:nil];
            NSEvent *ev = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                             location:NSMakePoint(0, 0)
                                        modifierFlags:0
                                            timestamp:0
                                         windowNumber:0
                                              context:nil
                                              subtype:0
                                                data1:0
                                                data2:0];
            if (ev) {
                [NSApp postEvent:ev atStart:YES];
            }
        }
    });
}

// --- CoreText Fonts ---

static void mf_copy_cstr(char *dst, int cap, NSString *s) {
    if (!dst || cap <= 0) return;
    dst[0] = '\0';
    if (!s) return;
    const char *utf8 = [s UTF8String];
    if (!utf8) return;
    strncpy(dst, utf8, (size_t)(cap - 1));
    dst[cap - 1] = '\0';
}

char *mf_fonts_list_json(void) {
    @autoreleasepool {
        CFArrayRef fams = CTFontManagerCopyAvailableFontFamilyNames();
        if (!fams) return NULL;
        NSArray *arr = (__bridge_transfer NSArray *)fams;
        NSError *err = nil;
        NSData *data = [NSJSONSerialization dataWithJSONObject:arr options:0 error:&err];
        if (!data || err) return NULL;
        char *out = (char *)malloc(data.length + 1);
        if (!out) return NULL;
        memcpy(out, data.bytes, data.length);
        out[data.length] = '\0';
        return out;
    }
}

static CTFontRef mf_create_ctfont(NSString *family, int weight) {
    CGFloat ctWeight = 0.0;
    if (weight <= 320) ctWeight = -0.4;
    else if (weight < 450) ctWeight = 0.0;
    else if (weight < 550) ctWeight = 0.23;
    else if (weight < 650) ctWeight = 0.30;
    else if (weight < 800) ctWeight = 0.40;
    else ctWeight = 0.56;

    NSDictionary *traits = @{ (id)kCTFontWeightTrait: @(ctWeight) };
    NSDictionary *attrs = @{
        (id)kCTFontFamilyNameAttribute: family,
        (id)kCTFontTraitsAttribute: traits,
    };
    CTFontDescriptorRef desc = CTFontDescriptorCreateWithAttributes((__bridge CFDictionaryRef)attrs);
    if (!desc) return NULL;
    CTFontRef font = CTFontCreateWithFontDescriptor(desc, 16.0, NULL);
    CFRelease(desc);
    return font;
}

static int mf_extract_font_info(CTFontRef font, char *path_out, int path_cap, char *ps_out, int ps_cap) {
    if (!font) return 0;
    CFURLRef url = (CFURLRef)CTFontCopyAttribute(font, kCTFontURLAttribute);
    if (!url) return 0;
    NSString *path = [(__bridge NSURL *)url path];
    CFRelease(url);
    if (!path || path.length == 0) return 0;
    mf_copy_cstr(path_out, path_cap, path);

    CFStringRef ps = CTFontCopyPostScriptName(font);
    if (ps) {
        mf_copy_cstr(ps_out, ps_cap, (__bridge NSString *)ps);
        CFRelease(ps);
    } else if (ps_out && ps_cap > 0) {
        ps_out[0] = '\0';
    }
    return 1;
}

static BOOL mf_ctfont_matches_query(CTFontRef font, NSString *nsFam) {
    if (!font || !nsFam || nsFam.length == 0) return NO;
    NSString *normQuery = [[nsFam stringByReplacingOccurrencesOfString:@" " withString:@""]
        stringByReplacingOccurrencesOfString:@"-" withString:@""];
    CFStringRef names[3] = {
        CTFontCopyFamilyName(font),
        (CFStringRef)CTFontCopyAttribute(font, kCTFontFamilyNameAttribute),
        CTFontCopyPostScriptName(font),
    };
    BOOL matched = NO;
    for (int i = 0; i < 3; i++) {
        if (!names[i]) continue;
        NSString *cand = (__bridge NSString *)names[i];
        if (!matched) {
            if ([cand caseInsensitiveCompare:nsFam] == NSOrderedSame) {
                matched = YES;
            } else {
                NSString *normCand = [[cand stringByReplacingOccurrencesOfString:@" " withString:@""]
                    stringByReplacingOccurrencesOfString:@"-" withString:@""];
                if ([normCand caseInsensitiveCompare:normQuery] == NSOrderedSame ||
                    (i == 2 && [normCand.lowercaseString hasPrefix:normQuery.lowercaseString])) {
                    matched = YES;
                }
            }
        }
        CFRelease(names[i]);
    }
    return matched;
}

int mf_fonts_resolve(const char *family, int weight,
                     char *reg_path, int reg_path_cap, int *reg_ps_cap,
                     char *reg_ps, int reg_ps_len,
                     char *bold_path, int bold_path_cap,
                     char *bold_ps, int bold_ps_len) {
    (void)reg_ps_cap;
    @autoreleasepool {
        if (!family || family[0] == '\0') return 0;
        NSString *nsFam = [NSString stringWithUTF8String:family];
        if (!nsFam || nsFam.length == 0) return 0;

        CTFontRef regFont = mf_create_ctfont(nsFam, weight > 0 ? weight : 400);
        if (!regFont) {
            regFont = CTFontCreateWithName((__bridge CFStringRef)nsFam, 16.0, NULL);
        }
        if (!regFont) return 0;

        // Guard against CoreText silently substituting LastResort/Helvetica when family doesn't exist
        if (!mf_ctfont_matches_query(regFont, nsFam)) {
            CFRelease(regFont);
            return 0;
        }

        int ok = mf_extract_font_info(regFont, reg_path, reg_path_cap, reg_ps, reg_ps_len);
        if (ok) {
            int targetBold = (weight >= 650) ? 900 : 700;
            CTFontRef boldFont = mf_create_ctfont(nsFam, targetBold);
            if (boldFont) {
                mf_extract_font_info(boldFont, bold_path, bold_path_cap, bold_ps, bold_ps_len);
                CFRelease(boldFont);
            } else {
                mf_copy_cstr(bold_path, bold_path_cap, @"");
                mf_copy_cstr(bold_ps, bold_ps_len, @"");
            }
        }
        CFRelease(regFont);
        return ok;
    }
}

// --- CoreAudio ---

static int mf_device_has_output_streams(AudioDeviceID devID) {
    AudioObjectPropertyAddress addr = {
        kAudioDevicePropertyStreamConfiguration,
        kAudioDevicePropertyScopeOutput,
        kAudioObjectPropertyElementMain
    };
    UInt32 size = 0;
    if (AudioObjectGetPropertyDataSize(devID, &addr, 0, NULL, &size) != noErr || size == 0) {
        return 0;
    }
    AudioBufferList *abl = (AudioBufferList *)malloc(size);
    if (!abl) return 0;
    int channels = 0;
    if (AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, abl) == noErr) {
        for (UInt32 i = 0; i < abl->mNumberBuffers; i++) {
            channels += (int)abl->mBuffers[i].mNumberChannels;
        }
    }
    free(abl);
    return channels > 0;
}

int mf_audio_list_devices(mf_audio_dev_t *out, int max_count, int *vol_pct, int *muted) {
    if (vol_pct) *vol_pct = 100;
    if (muted) *muted = 0;
    @autoreleasepool {
        AudioDeviceID defaultDev = kAudioObjectUnknown;
        UInt32 defSize = sizeof(defaultDev);
        AudioObjectPropertyAddress defAddr = {
            kAudioHardwarePropertyDefaultOutputDevice,
            kAudioObjectPropertyScopeGlobal,
            kAudioObjectPropertyElementMain
        };
        AudioObjectGetPropertyData(kAudioObjectSystemObject, &defAddr, 0, NULL, &defSize, &defaultDev);

        if (defaultDev != kAudioObjectUnknown) {
            if (vol_pct) {
                Float32 vol = 1.0f;
                UInt32 vs = sizeof(vol);
                AudioObjectPropertyAddress vAddr = {
                    kAudioHardwareServiceDeviceProperty_VirtualMainVolume,
                    kAudioDevicePropertyScopeOutput,
                    kAudioObjectPropertyElementMain
                };
                if (AudioObjectHasProperty(defaultDev, &vAddr) &&
                    AudioObjectGetPropertyData(defaultDev, &vAddr, 0, NULL, &vs, &vol) == noErr) {
                    int pct = (int)(vol * 100.0f + 0.5f);
                    if (pct < 0) pct = 0;
                    if (pct > 100) pct = 100;
                    *vol_pct = pct;
                }
            }
            if (muted) {
                UInt32 m = 0;
                UInt32 ms = sizeof(m);
                AudioObjectPropertyAddress mAddr = {
                    kAudioDevicePropertyMute,
                    kAudioDevicePropertyScopeOutput,
                    kAudioObjectPropertyElementMain
                };
                if (AudioObjectHasProperty(defaultDev, &mAddr) &&
                    AudioObjectGetPropertyData(defaultDev, &mAddr, 0, NULL, &ms, &m) == noErr) {
                    *muted = (m != 0) ? 1 : 0;
                }
            }
        }

        if (!out || max_count <= 0) return 0;

        AudioObjectPropertyAddress listAddr = {
            kAudioHardwarePropertyDevices,
            kAudioObjectPropertyScopeGlobal,
            kAudioObjectPropertyElementMain
        };
        UInt32 size = 0;
        if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &listAddr, 0, NULL, &size) != noErr || size == 0) {
            return 0;
        }
        int total = (int)(size / sizeof(AudioDeviceID));
        AudioDeviceID *devs = (AudioDeviceID *)malloc(size);
        if (!devs) return 0;
        if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &listAddr, 0, NULL, &size, devs) != noErr) {
            free(devs);
            return 0;
        }

        int written = 0;
        for (int i = 0; i < total && written < max_count; i++) {
            AudioDeviceID d = devs[i];
            if (!mf_device_has_output_streams(d)) continue;

            CFStringRef uidRef = NULL;
            UInt32 uidSize = sizeof(uidRef);
            AudioObjectPropertyAddress uidAddr = {
                kAudioDevicePropertyDeviceUID,
                kAudioObjectPropertyScopeGlobal,
                kAudioObjectPropertyElementMain
            };
            NSString *uid = nil;
            if (AudioObjectGetPropertyData(d, &uidAddr, 0, NULL, &uidSize, &uidRef) == noErr && uidRef) {
                uid = (__bridge_transfer NSString *)uidRef;
            }

            CFStringRef nameRef = NULL;
            UInt32 nameSize = sizeof(nameRef);
            AudioObjectPropertyAddress nameAddr = {
                kAudioObjectPropertyName,
                kAudioObjectPropertyScopeGlobal,
                kAudioObjectPropertyElementMain
            };
            NSString *name = nil;
            if (AudioObjectGetPropertyData(d, &nameAddr, 0, NULL, &nameSize, &nameRef) == noErr && nameRef) {
                name = (__bridge_transfer NSString *)nameRef;
            }

            if (uid.length == 0 || name.length == 0) continue;
            memset(&out[written], 0, sizeof(mf_audio_dev_t));
            mf_copy_cstr(out[written].id, sizeof(out[written].id), uid);
            mf_copy_cstr(out[written].name, sizeof(out[written].name), name);
            out[written].is_default = (d == defaultDev) ? 1 : 0;
            written++;
        }
        free(devs);
        return written;
    }
}

// --- App Activation & Appearance ---

static void mf_activate_running_app(NSRunningApplication *app) {
    if (!app) return;
    if ([app isHidden]) {
        [app unhide];
    }
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    [app activateWithOptions:(NSApplicationActivateAllWindows | NSApplicationActivateIgnoringOtherApps)];
#pragma clang diagnostic pop
}

int mf_activate_pid(int pid) {
    if (pid <= 0) return 0;
    __block int found = 0;
    mf_on_main_sync(^{
        @autoreleasepool {
            NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
            if (app && !app.terminated) {
                mf_activate_running_app(app);
                found = 1;
            }
        }
    });
    return found;
}

int mf_activate_by_name(const char *name) {
    if (!name || name[0] == '\0') return 0;
    NSString *target = [NSString stringWithUTF8String:name];
    __block int found = 0;
    mf_on_main_sync(^{
        @autoreleasepool {
            for (NSRunningApplication *app in [NSWorkspace sharedWorkspace].runningApplications) {
                if (app.terminated) continue;
                NSString *loc = app.localizedName ?: @"";
                NSString *exe = app.executableURL.lastPathComponent ?: @"";
                if ([exe caseInsensitiveCompare:target] == NSOrderedSame ||
                    [loc caseInsensitiveCompare:target] == NSOrderedSame) {
                    if ([exe caseInsensitiveCompare:@"musicfox-core"] == NSOrderedSame) {
                        continue;
                    }
                    mf_activate_running_app(app);
                    found = 1;
                    break;
                }
            }
        }
    });
    return found;
}

int mf_terminate_pid(int pid) {
    if (pid <= 0) return 0;
    __block int ok = 0;
    mf_on_main_sync(^{
        @autoreleasepool {
            NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
            if (app && !app.terminated) {
                ok = [app terminate] ? 1 : 0;
            }
        }
    });
    return ok;
}

int mf_is_dark_mode(void) {
    @autoreleasepool {
        CFPropertyListRef val = CFPreferencesCopyAppValue(CFSTR("AppleInterfaceStyle"), kCFPreferencesAnyApplication);
        if (!val) return 0;
        int dark = 0;
        if (CFGetTypeID(val) == CFStringGetTypeID()) {
            NSString *s = (__bridge NSString *)val;
            if ([s caseInsensitiveCompare:@"Dark"] == NSOrderedSame) {
                dark = 1;
            }
        }
        CFRelease(val);
        return dark;
    }
}

int mf_system_accent_rgb(uint8_t *r, uint8_t *g, uint8_t *b) {
    @autoreleasepool {
        CFPropertyListRef val = CFPreferencesCopyAppValue(CFSTR("AppleAccentColor"), kCFPreferencesAnyApplication);
        if (!val) {
            // Default macOS blue
            if (r) *r = 0;
            if (g) *g = 122;
            if (b) *b = 255;
            return 1;
        }
        int code = 4;
        if (CFGetTypeID(val) == CFNumberGetTypeID()) {
            CFNumberGetValue((CFNumberRef)val, kCFNumberIntType, &code);
        }
        CFRelease(val);
        uint8_t cr = 0, cg = 122, cb = 255;
        switch (code) {
            case -1: cr = 142; cg = 142; cb = 147; break; // Graphite
            case 0:  cr = 255; cg = 69;  cb = 58;  break; // Red
            case 1:  cr = 255; cg = 159; cb = 10;  break; // Orange
            case 2:  cr = 255; cg = 214; cb = 10;  break; // Yellow
            case 3:  cr = 48;  cg = 209; cb = 88;  break; // Green
            case 4:  cr = 10;  cg = 132; cb = 255; break; // Blue
            case 5:  cr = 191; cg = 90;  cb = 242; break; // Purple
            case 6:  cr = 255; cg = 55;  cb = 95;  break; // Pink
            default: break;
        }
        if (r) *r = cr;
        if (g) *g = cg;
        if (b) *b = cb;
        return 1;
    }
}

// NOTE: Must only be invoked from a non-event-loop goroutine (never inside Gio's event handler loop).
int mf_browse_folder(const char *title, const char *initial_dir, char *out_path, int out_cap) {
    NSString *nsTitle = (title && title[0]) ? [NSString stringWithUTF8String:title] : @"选择文件夹";
    NSString *nsInit = (initial_dir && initial_dir[0]) ? [NSString stringWithUTF8String:initial_dir] : nil;
    __block int picked = 0;
    mf_on_main_sync(^{
        @autoreleasepool {
            NSOpenPanel *panel = [NSOpenPanel openPanel];
            panel.canChooseDirectories = YES;
            panel.canChooseFiles = NO;
            panel.allowsMultipleSelection = NO;
            panel.canCreateDirectories = YES;
            panel.title = nsTitle;
            if (nsInit && nsInit.length > 0) {
                BOOL isDir = NO;
                if ([[NSFileManager defaultManager] fileExistsAtPath:nsInit isDirectory:&isDir] && isDir) {
                    panel.directoryURL = [NSURL fileURLWithPath:nsInit isDirectory:YES];
                }
            }
            if ([panel runModal] == NSModalResponseOK && panel.URL) {
                mf_copy_cstr(out_path, out_cap, panel.URL.path);
                picked = 1;
            }
        }
    });
    return picked;
}

static CGFloat mf_primary_screen_height(void) {
    NSArray<NSScreen *> *screens = [NSScreen screens];
    if (screens.count > 0) {
        return screens[0].frame.size.height;
    }
    return 900.0;
}

static void mf_emit_window_frame(NSWindow *win) {
    if (!win) return;
    NSRect f = win.frame;
    CGFloat primH = mf_primary_screen_height();
    int topY = (int)llround(primH - (f.origin.y + f.size.height));
    int zoomed = win.isZoomed ? 1 : 0;
    int mini = win.isMiniaturized ? 1 : 0;
    int fullscreen = ((win.styleMask & NSWindowStyleMaskFullScreen) != 0) ? 1 : 0;
    goDarwinOnWindowFrameChanged(
        (int)llround(f.origin.x),
        topY,
        (int)llround(f.size.width),
        (int)llround(f.size.height),
        zoomed,
        mini,
        fullscreen
    );
}

@interface MFWindowObserver : NSObject
@property (nonatomic, weak) NSWindow *window;
@property (nonatomic, strong) NSArray<id> *tokens;
- (instancetype)initWithWindow:(NSWindow *)win;
- (void)detach;
@end

@implementation MFWindowObserver
- (instancetype)initWithWindow:(NSWindow *)win {
    self = [super init];
    if (self && win) {
        _window = win;
        NSNotificationCenter *nc = [NSNotificationCenter defaultCenter];
        __weak MFWindowObserver *weakSelf = self;
        void (^onChange)(NSNotification *) = ^(NSNotification *note) {
            (void)note;
            MFWindowObserver *strongSelf = weakSelf;
            if (strongSelf && strongSelf.window) {
                mf_emit_window_frame(strongSelf.window);
            }
        };
        NSArray<NSNotificationName> *names = @[
            NSWindowDidMoveNotification,
            NSWindowDidResizeNotification,
            NSWindowDidMiniaturizeNotification,
            NSWindowDidDeminiaturizeNotification,
            NSWindowDidEnterFullScreenNotification,
            NSWindowDidExitFullScreenNotification,
        ];
        NSMutableArray<id> *toks = [NSMutableArray arrayWithCapacity:names.count + 1];
        for (NSNotificationName name in names) {
            id tok = [nc addObserverForName:name object:win queue:[NSOperationQueue mainQueue] usingBlock:onChange];
            if (tok) [toks addObject:tok];
        }
        id closeTok = [nc addObserverForName:NSWindowWillCloseNotification object:win queue:[NSOperationQueue mainQueue] usingBlock:^(NSNotification *note) {
            (void)note;
            MFWindowObserver *strongSelf = weakSelf;
            if (strongSelf && strongSelf.window) {
                mf_emit_window_frame(strongSelf.window);
                [strongSelf detach];
            }
        }];
        if (closeTok) [toks addObject:closeTok];
        _tokens = toks;
    }
    return self;
}

- (void)detach {
    if (_tokens.count > 0) {
        NSNotificationCenter *nc = [NSNotificationCenter defaultCenter];
        for (id tok in _tokens) {
            [nc removeObserver:tok];
        }
        _tokens = nil;
    }
    _window = nil;
}

- (void)dealloc {
    [self detach];
}
@end

static MFWindowObserver *gWindowObserver = nil;

void mf_view_attach_window(uintptr_t view_ptr, int apply_pos, int x, int y, int w, int h) {
    if (view_ptr == 0) return;
    // Retain synchronously before dispatching asynchronously so NSView stays alive
    // until the main-queue block runs (AppKitViewEvent guarantees validity during handler).
    CFTypeRef retained = CFRetain((CFTypeRef)(void *)view_ptr);
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            NSView *view = (__bridge_transfer NSView *)retained;
            NSWindow *win = view.window;
            if (!win) return;

            win.movableByWindowBackground = NO;
            win.collectionBehavior |= NSWindowCollectionBehaviorFullScreenPrimary;
            if (@available(macOS 11.0, *)) {
                win.titlebarSeparatorStyle = NSTitlebarSeparatorStyleNone;
            }

            if (apply_pos != 0) {
                CGFloat primH = mf_primary_screen_height();
                CGFloat fw = w > 0 ? (CGFloat)w : win.frame.size.width;
                CGFloat fh = h > 0 ? (CGFloat)h : win.frame.size.height;
                CGFloat cocoaY = primH - (CGFloat)y - fh;
                NSRect desired = NSMakeRect((CGFloat)x, cocoaY, fw, fh);

                // Clamp onto an active screen if disconnected monitor left coordinates offscreen
                BOOL onScreen = NO;
                for (NSScreen *s in [NSScreen screens]) {
                    if (NSIntersectsRect(NSInsetRect(desired, 40, 40), s.visibleFrame)) {
                        onScreen = YES;
                        break;
                    }
                }
                if (!onScreen) {
                    NSScreen *mainScr = [NSScreen mainScreen] ?: [[NSScreen screens] firstObject];
                    if (mainScr) {
                        NSRect vis = mainScr.visibleFrame;
                        desired.origin.x = vis.origin.x + (vis.size.width - desired.size.width) * 0.5;
                        desired.origin.y = vis.origin.y + (vis.size.height - desired.size.height) * 0.5;
                    }
                }
                [win setFrame:desired display:YES];
            }

            if (gWindowObserver) {
                [gWindowObserver detach];
                gWindowObserver = nil;
            }
            gWindowObserver = [[MFWindowObserver alloc] initWithWindow:win];

            // Ensure musicfox-ui activates properly when launched from MusicFox.app / musicfox-core
            [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
            [NSApp activateIgnoringOtherApps:YES];
#pragma clang diagnostic pop
            [win makeKeyAndOrderFront:nil];

            mf_emit_window_frame(win);
        }
    });
}

void mf_view_detach_window(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (gWindowObserver) {
                [gWindowObserver detach];
                gWindowObserver = nil;
            }
        }
    });
}

void mf_view_refresh_frame_async(uintptr_t view_ptr) {
    if (view_ptr == 0) return;
    CFTypeRef retained = CFRetain((CFTypeRef)(void *)view_ptr);
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            NSView *view = (__bridge_transfer NSView *)retained;
            NSWindow *win = view.window;
            if (win) {
                mf_emit_window_frame(win);
            }
        }
    });
}

void mf_view_set_appearance(uintptr_t view_ptr, int dark) {
    if (view_ptr == 0) return;
    CFTypeRef retained = CFRetain((CFTypeRef)(void *)view_ptr);
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            NSView *view = (__bridge_transfer NSView *)retained;
            NSWindow *win = view.window;
            if (!win) return;
            NSAppearanceName name = dark ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua;
            win.appearance = [NSAppearance appearanceNamed:name];
        }
    });
}

#endif // !TARGET_OS_IOS
