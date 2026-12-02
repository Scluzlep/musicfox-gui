//go:build linux && !android

#include <stdlib.h>
#include <stdint.h>
#include "wayland-util.h"
#include "wlr_layer_shell_unstable_v1.h"

extern const struct wl_interface wl_output_interface;
extern const struct wl_interface wl_surface_interface;

static const struct wl_interface mf_xdg_popup_stub_interface = {
	"xdg_popup", 1, 0, NULL, 0, NULL,
};

static const struct wl_interface *mf_wlr_layer_shell_types[] = {
	NULL,
	NULL,
	NULL,
	NULL,
	&mf_zwlr_layer_surface_v1_interface,
	&wl_surface_interface,
	&wl_output_interface,
	NULL,
	NULL,
	&mf_xdg_popup_stub_interface,
};

static const struct wl_message mf_zwlr_layer_shell_v1_requests[] = {
	{ "get_layer_surface", "no?ous", mf_wlr_layer_shell_types + 4 },
	{ "destroy", "3", mf_wlr_layer_shell_types + 0 },
};

const struct wl_interface mf_zwlr_layer_shell_v1_interface = {
	"zwlr_layer_shell_v1", 4,
	2, mf_zwlr_layer_shell_v1_requests,
	0, NULL,
};

static const struct wl_message mf_zwlr_layer_surface_v1_requests[] = {
	{ "set_size", "uu", mf_wlr_layer_shell_types + 0 },
	{ "set_anchor", "u", mf_wlr_layer_shell_types + 0 },
	{ "set_exclusive_zone", "i", mf_wlr_layer_shell_types + 0 },
	{ "set_margin", "iiii", mf_wlr_layer_shell_types + 0 },
	{ "set_keyboard_interactivity", "u", mf_wlr_layer_shell_types + 0 },
	{ "get_popup", "o", mf_wlr_layer_shell_types + 9 },
	{ "ack_configure", "u", mf_wlr_layer_shell_types + 0 },
	{ "destroy", "", mf_wlr_layer_shell_types + 0 },
	{ "set_layer", "2u", mf_wlr_layer_shell_types + 0 },
};

static const struct wl_message mf_zwlr_layer_surface_v1_events[] = {
	{ "configure", "uuu", mf_wlr_layer_shell_types + 0 },
	{ "closed", "", mf_wlr_layer_shell_types + 0 },
};

const struct wl_interface mf_zwlr_layer_surface_v1_interface = {
	"zwlr_layer_surface_v1", 4,
	9, mf_zwlr_layer_surface_v1_requests,
	2, mf_zwlr_layer_surface_v1_events,
};
