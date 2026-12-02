//go:build linux && !android

#ifndef MF_WLR_LAYER_SHELL_UNSTABLE_V1_H
#define MF_WLR_LAYER_SHELL_UNSTABLE_V1_H

#include <stdint.h>
#include <stddef.h>
#include "wayland-client.h"

#ifdef __cplusplus
extern "C" {
#endif

struct wl_output;
struct wl_surface;
struct zwlr_layer_shell_v1;
struct zwlr_layer_surface_v1;

extern const struct wl_interface mf_zwlr_layer_shell_v1_interface;
extern const struct wl_interface mf_zwlr_layer_surface_v1_interface;

enum mf_zwlr_layer_shell_v1_layer {
	MF_ZWLR_LAYER_SHELL_V1_LAYER_BACKGROUND = 0,
	MF_ZWLR_LAYER_SHELL_V1_LAYER_BOTTOM = 1,
	MF_ZWLR_LAYER_SHELL_V1_LAYER_TOP = 2,
	MF_ZWLR_LAYER_SHELL_V1_LAYER_OVERLAY = 3,
};

enum mf_zwlr_layer_surface_v1_anchor {
	MF_ZWLR_LAYER_SURFACE_V1_ANCHOR_TOP = 1,
	MF_ZWLR_LAYER_SURFACE_V1_ANCHOR_BOTTOM = 2,
	MF_ZWLR_LAYER_SURFACE_V1_ANCHOR_LEFT = 4,
	MF_ZWLR_LAYER_SURFACE_V1_ANCHOR_RIGHT = 8,
};

enum mf_zwlr_layer_surface_v1_keyboard_interactivity {
	MF_ZWLR_LAYER_SURFACE_V1_KEYBOARD_INTERACTIVITY_NONE = 0,
	MF_ZWLR_LAYER_SURFACE_V1_KEYBOARD_INTERACTIVITY_EXCLUSIVE = 1,
	MF_ZWLR_LAYER_SURFACE_V1_KEYBOARD_INTERACTIVITY_ON_DEMAND = 2,
};

struct zwlr_layer_surface_v1_listener {
	void (*configure)(void *data, struct zwlr_layer_surface_v1 *surface, uint32_t serial, uint32_t width, uint32_t height);
	void (*closed)(void *data, struct zwlr_layer_surface_v1 *surface);
};

static inline int
mf_zwlr_layer_surface_v1_add_listener(struct zwlr_layer_surface_v1 *surface,
	const struct zwlr_layer_surface_v1_listener *listener, void *data) {
	return wl_proxy_add_listener((struct wl_proxy *)surface, (void (**)(void))listener, data);
}

static inline struct zwlr_layer_surface_v1 *
mf_zwlr_layer_shell_v1_get_layer_surface(struct zwlr_layer_shell_v1 *shell,
	struct wl_surface *surface, struct wl_output *output, uint32_t layer, const char *ns) {
	struct wl_proxy *id = wl_proxy_marshal_constructor((struct wl_proxy *)shell,
		0 /* get_layer_surface */, &mf_zwlr_layer_surface_v1_interface,
		NULL, surface, output, layer, ns);
	return (struct zwlr_layer_surface_v1 *)id;
}

static inline void
mf_zwlr_layer_shell_v1_destroy(struct zwlr_layer_shell_v1 *shell) {
	if (wl_proxy_get_version((struct wl_proxy *)shell) >= 3) {
		wl_proxy_marshal((struct wl_proxy *)shell, 1 /* destroy */);
	}
	wl_proxy_destroy((struct wl_proxy *)shell);
}

static inline void
mf_zwlr_layer_surface_v1_set_size(struct zwlr_layer_surface_v1 *surface, uint32_t width, uint32_t height) {
	wl_proxy_marshal((struct wl_proxy *)surface, 0 /* set_size */, width, height);
}

static inline void
mf_zwlr_layer_surface_v1_set_anchor(struct zwlr_layer_surface_v1 *surface, uint32_t anchor) {
	wl_proxy_marshal((struct wl_proxy *)surface, 1 /* set_anchor */, anchor);
}

static inline void
mf_zwlr_layer_surface_v1_set_exclusive_zone(struct zwlr_layer_surface_v1 *surface, int32_t zone) {
	wl_proxy_marshal((struct wl_proxy *)surface, 2 /* set_exclusive_zone */, zone);
}

static inline void
mf_zwlr_layer_surface_v1_set_margin(struct zwlr_layer_surface_v1 *surface, int32_t top, int32_t right, int32_t bottom, int32_t left) {
	wl_proxy_marshal((struct wl_proxy *)surface, 3 /* set_margin */, top, right, bottom, left);
}

static inline void
mf_zwlr_layer_surface_v1_set_keyboard_interactivity(struct zwlr_layer_surface_v1 *surface, uint32_t ki) {
	wl_proxy_marshal((struct wl_proxy *)surface, 4 /* set_keyboard_interactivity */, ki);
}

static inline void
mf_zwlr_layer_surface_v1_ack_configure(struct zwlr_layer_surface_v1 *surface, uint32_t serial) {
	wl_proxy_marshal((struct wl_proxy *)surface, 6 /* ack_configure */, serial);
}

static inline void
mf_zwlr_layer_surface_v1_destroy(struct zwlr_layer_surface_v1 *surface) {
	wl_proxy_marshal((struct wl_proxy *)surface, 7 /* destroy */);
	wl_proxy_destroy((struct wl_proxy *)surface);
}

#ifdef __cplusplus
}
#endif

#endif
