//go:build darwin && !ios

#ifndef MUSICFOX_DARWIN_BRIDGE_H
#define MUSICFOX_DARWIN_BRIDGE_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

// Main loop (musicfox-core daemon runs NSApplication accessory loop on thread 0)
void mf_app_prepare_accessory(void);
void mf_app_run_loop(void);
void mf_app_stop_loop(void);

// Fonts (CoreText)
char *mf_fonts_list_json(void);
int mf_fonts_resolve(const char *family, int weight,
                     char *reg_path, int reg_path_cap, int *reg_ps_cap,
                     char *reg_ps, int reg_ps_len,
                     char *bold_path, int bold_path_cap,
                     char *bold_ps, int bold_ps_len);

// CoreAudio
typedef struct {
    char id[256];
    char name[256];
    int is_default;
} mf_audio_dev_t;

int mf_audio_list_devices(mf_audio_dev_t *out, int max_count, int *vol_pct, int *muted);

// App activation
int mf_activate_pid(int pid);
int mf_activate_by_name(const char *name);
int mf_terminate_pid(int pid);

// Tray (NSStatusItem + NSMenu)
void mf_tray_create(const uint8_t *icon_rgba, int icon_w, int icon_h);
void mf_tray_update_menu(const char *track_label, int playing, int liked, int has_track,
                         const char *play_mode, int lyric_enabled, int menubar_enabled,
                         int lyric_locked, int double_line);
void mf_tray_update_lyric(const char *text, int show_lyric, int fixed, int width, double duration, double elapsed, int playing);
void mf_tray_destroy(void);

// Desktop floating lyric overlay (NSPanel + CoreText/CoreGraphics)
typedef struct {
    int enabled;
    int locked;
    int x;
    int y;
    int width;
    float font_size;
    char font_family[128];
    int font_weight;
    int double_line;
    int outline_enabled;
    int outline_width;
    uint32_t highlight_rgb;
    uint32_t normal_rgb;
    uint32_t sub_rgb;
    uint32_t outline_rgb;
} mf_overlay_cfg_t;

void mf_overlay_create(const mf_overlay_cfg_t *cfg);
void mf_overlay_apply_config(const mf_overlay_cfg_t *cfg);
void mf_overlay_update_lyric(const char *line1, const char *line2, double sweep,
                             int locked, int double_line, int playing);
void mf_overlay_destroy(void);

// MediaPlayer (MPNowPlayingInfoCenter + MPRemoteCommandCenter)
void mf_media_init(void);
void mf_media_update_track(const char *title, const char *artist, const char *album,
                           const uint8_t *art_bytes, int art_len);
void mf_media_update_playback(int playing, double pos_sec, double dur_sec);
void mf_media_destroy(void);

// Carbon global hotkeys
typedef struct {
    uint32_t id;
    uint32_t keycode;
    uint32_t mods;
} mf_hotkey_spec_t;

void mf_hotkeys_init(void);
void mf_hotkeys_set(const mf_hotkey_spec_t *specs, int count);
void mf_hotkeys_clear(void);
void mf_hotkeys_destroy(void);

// System appearance / UI helpers
int mf_is_dark_mode(void);
int mf_system_accent_rgb(uint8_t *r, uint8_t *g, uint8_t *b);
int mf_browse_folder(const char *title, const char *initial_dir, char *out_path, int out_cap);
void mf_view_attach_window(uintptr_t view_ptr, int apply_pos, int x, int y, int w, int h);
void mf_view_detach_window(void);
void mf_view_refresh_frame_async(uintptr_t view_ptr);
void mf_view_set_appearance(uintptr_t view_ptr, int dark);

#ifdef __cplusplus
}
#endif

#endif // MUSICFOX_DARWIN_BRIDGE_H
