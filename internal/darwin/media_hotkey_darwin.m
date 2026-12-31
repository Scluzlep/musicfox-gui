//go:build darwin && !ios

#include <TargetConditionals.h>
#if !TARGET_OS_IOS

#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#import <MediaPlayer/MediaPlayer.h>

#include "darwin_bridge.h"
#include "_cgo_export.h"

// ============================================================
// MediaPlayer (MPNowPlayingInfoCenter + MPRemoteCommandCenter)
// ============================================================

static BOOL gMediaReady = NO;
static NSMutableDictionary *gNowPlayingInfo = nil;

static id gTokPlay = nil;
static id gTokPause = nil;
static id gTokToggle = nil;
static id gTokNext = nil;
static id gTokPrev = nil;
static id gTokSeek = nil;

void mf_media_init(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (gMediaReady) return;
            gMediaReady = YES;
            gNowPlayingInfo = [NSMutableDictionary dictionary];

            MPRemoteCommandCenter *cc = [MPRemoteCommandCenter sharedCommandCenter];
            cc.playCommand.enabled = YES;
            gTokPlay = [cc.playCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *event) {
                (void)event;
                goDarwinOnMediaCommand(1, 0);
                return MPRemoteCommandHandlerStatusSuccess;
            }];

            cc.pauseCommand.enabled = YES;
            gTokPause = [cc.pauseCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *event) {
                (void)event;
                goDarwinOnMediaCommand(2, 0);
                return MPRemoteCommandHandlerStatusSuccess;
            }];

            cc.togglePlayPauseCommand.enabled = YES;
            gTokToggle = [cc.togglePlayPauseCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *event) {
                (void)event;
                goDarwinOnMediaCommand(3, 0);
                return MPRemoteCommandHandlerStatusSuccess;
            }];

            cc.nextTrackCommand.enabled = YES;
            gTokNext = [cc.nextTrackCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *event) {
                (void)event;
                goDarwinOnMediaCommand(4, 0);
                return MPRemoteCommandHandlerStatusSuccess;
            }];

            cc.previousTrackCommand.enabled = YES;
            gTokPrev = [cc.previousTrackCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *event) {
                (void)event;
                goDarwinOnMediaCommand(5, 0);
                return MPRemoteCommandHandlerStatusSuccess;
            }];

            cc.changePlaybackPositionCommand.enabled = YES;
            gTokSeek = [cc.changePlaybackPositionCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *event) {
                MPChangePlaybackPositionCommandEvent *posEv = (MPChangePlaybackPositionCommandEvent *)event;
                int64_t ms = (int64_t)(posEv.positionTime * 1000.0);
                if (ms < 0) ms = 0;
                goDarwinOnMediaCommand(6, ms);
                return MPRemoteCommandHandlerStatusSuccess;
            }];
        }
    });
}

void mf_media_update_track(const char *title, const char *artist, const char *album,
                           const uint8_t *art_bytes, int art_len) {
    NSString *nsTitle = title ? [NSString stringWithUTF8String:title] : @"";
    NSString *nsArtist = artist ? [NSString stringWithUTF8String:artist] : @"";
    NSString *nsAlbum = album ? [NSString stringWithUTF8String:album] : @"";
    NSData *artData = (art_bytes && art_len > 0) ? [NSData dataWithBytes:art_bytes length:(NSUInteger)art_len] : nil;

    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!gMediaReady) return;
            MPNowPlayingInfoCenter *center = [MPNowPlayingInfoCenter defaultCenter];
            if (nsTitle.length == 0) {
                [gNowPlayingInfo removeAllObjects];
                center.nowPlayingInfo = nil;
                center.playbackState = MPNowPlayingPlaybackStateStopped;
                return;
            }
            gNowPlayingInfo[MPMediaItemPropertyTitle] = nsTitle;
            gNowPlayingInfo[MPMediaItemPropertyArtist] = nsArtist ?: @"";
            gNowPlayingInfo[MPMediaItemPropertyAlbumTitle] = nsAlbum ?: @"";
            if (artData) {
                NSImage *img = [[NSImage alloc] initWithData:artData];
                if (img && img.size.width > 0 && img.size.height > 0) {
                    MPMediaItemArtwork *artwork = [[MPMediaItemArtwork alloc]
                        initWithBoundsSize:img.size
                            requestHandler:^NSImage *(CGSize size) {
                                (void)size;
                                return img;
                            }];
                    gNowPlayingInfo[MPMediaItemPropertyArtwork] = artwork;
                }
            } else {
                [gNowPlayingInfo removeObjectForKey:MPMediaItemPropertyArtwork];
            }
            center.nowPlayingInfo = [gNowPlayingInfo copy];
        }
    });
}

void mf_media_update_playback(int playing, double pos_sec, double dur_sec) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!gMediaReady) return;
            MPNowPlayingInfoCenter *center = [MPNowPlayingInfoCenter defaultCenter];
            gNowPlayingInfo[MPNowPlayingInfoPropertyElapsedPlaybackTime] = @(pos_sec);
            gNowPlayingInfo[MPMediaItemPropertyPlaybackDuration] = @(dur_sec);
            gNowPlayingInfo[MPNowPlayingInfoPropertyPlaybackRate] = @(playing ? 1.0 : 0.0);
            center.playbackState = playing ? MPNowPlayingPlaybackStatePlaying : MPNowPlayingPlaybackStatePaused;
            if (gNowPlayingInfo[MPMediaItemPropertyTitle]) {
                center.nowPlayingInfo = [gNowPlayingInfo copy];
            }
        }
    });
}

void mf_media_destroy(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!gMediaReady) return;
            gMediaReady = NO;
            MPRemoteCommandCenter *cc = [MPRemoteCommandCenter sharedCommandCenter];
            if (gTokPlay)   { [cc.playCommand removeTarget:gTokPlay]; gTokPlay = nil; }
            if (gTokPause)  { [cc.pauseCommand removeTarget:gTokPause]; gTokPause = nil; }
            if (gTokToggle) { [cc.togglePlayPauseCommand removeTarget:gTokToggle]; gTokToggle = nil; }
            if (gTokNext)   { [cc.nextTrackCommand removeTarget:gTokNext]; gTokNext = nil; }
            if (gTokPrev)   { [cc.previousTrackCommand removeTarget:gTokPrev]; gTokPrev = nil; }
            if (gTokSeek)   { [cc.changePlaybackPositionCommand removeTarget:gTokSeek]; gTokSeek = nil; }
            MPNowPlayingInfoCenter *center = [MPNowPlayingInfoCenter defaultCenter];
            center.nowPlayingInfo = nil;
            center.playbackState = MPNowPlayingPlaybackStateStopped;
            gNowPlayingInfo = nil;
        }
    });
}

// ============================================================
// Carbon Global Hotkeys
// ============================================================

static const OSType kMFHotkeySig = 'MFXG';
static EventHandlerRef gHotKeyHandler = NULL;
static EventHotKeyRef gHotKeyRefs[16];
static int gHotKeyCount = 0;

static OSStatus mf_hotkey_cb(EventHandlerCallRef next, EventRef ev, void *userData) {
    (void)next;
    (void)userData;
    EventHotKeyID hkID;
    OSStatus st = GetEventParameter(ev, kEventParamDirectObject, typeEventHotKeyID, NULL, sizeof(hkID), NULL, &hkID);
    if (st == noErr && hkID.signature == kMFHotkeySig) {
        goDarwinOnHotkey(hkID.id);
    }
    return noErr;
}

static void mf_hotkeys_clear_locked(void) {
    for (int i = 0; i < gHotKeyCount; i++) {
        if (gHotKeyRefs[i]) {
            UnregisterEventHotKey(gHotKeyRefs[i]);
            gHotKeyRefs[i] = NULL;
        }
    }
    gHotKeyCount = 0;
}

void mf_hotkeys_init(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gHotKeyHandler) return;
        EventTypeSpec spec;
        spec.eventClass = kEventClassKeyboard;
        spec.eventKind = kEventHotKeyPressed;
        InstallApplicationEventHandler(&mf_hotkey_cb, 1, &spec, NULL, &gHotKeyHandler);
    });
}

void mf_hotkeys_set(const mf_hotkey_spec_t *specs, int count) {
    if (!specs || count <= 0) {
        mf_hotkeys_clear();
        return;
    }
    int n = count > 16 ? 16 : count;
    mf_hotkey_spec_t local[16];
    memcpy(local, specs, (size_t)n * sizeof(mf_hotkey_spec_t));
    NSData *copy = [NSData dataWithBytes:local length:(NSUInteger)n * sizeof(mf_hotkey_spec_t)];
    dispatch_async(dispatch_get_main_queue(), ^{
        mf_hotkeys_clear_locked();
        const mf_hotkey_spec_t *arr = (const mf_hotkey_spec_t *)copy.bytes;
        for (int i = 0; i < n; i++) {
            EventHotKeyID hkID;
            hkID.signature = kMFHotkeySig;
            hkID.id = arr[i].id;
            EventHotKeyRef ref = NULL;
            if (RegisterEventHotKey(arr[i].keycode, arr[i].mods, hkID, GetApplicationEventTarget(), 0, &ref) == noErr && ref) {
                gHotKeyRefs[gHotKeyCount++] = ref;
            }
        }
    });
}

void mf_hotkeys_clear(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        mf_hotkeys_clear_locked();
    });
}

void mf_hotkeys_destroy(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        mf_hotkeys_clear_locked();
        if (gHotKeyHandler) {
            RemoveEventHandler(gHotKeyHandler);
            gHotKeyHandler = NULL;
        }
    });
}

#endif // !TARGET_OS_IOS
