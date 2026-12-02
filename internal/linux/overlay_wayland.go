//go:build linux && !android

package linux

/*
#cgo linux pkg-config: wayland-client
#include <errno.h>
#include <linux/input-event-codes.h>
#include <poll.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <unistd.h>
#include <wayland-client.h>
#include "wlr_layer_shell_unstable_v1.h"

#ifndef MFD_CLOEXEC
#define MFD_CLOEXEC 0x0001U
#endif

enum {
	MF_WL_SURF_LYRIC = 0,
	MF_WL_SURF_MINI  = 1,
	MF_WL_SURF_VOL   = 2,
	MF_WL_SURF_QUEUE = 3,
	MF_WL_SURF_COUNT = 4,
};

enum {
	MF_WL_EV_NONE = 0,
	MF_WL_EV_ENTER = 1,
	MF_WL_EV_LEAVE = 2,
	MF_WL_EV_MOTION = 3,
	MF_WL_EV_BTN_PRESS = 4,
	MF_WL_EV_BTN_RELEASE = 5,
	MF_WL_EV_AXIS = 6,
	MF_WL_EV_CLOSED = 7,
	MF_WL_EV_RELEASE = 8,
};

typedef struct {
	int type;
	int kind;
	int x;
	int y;
	int button;
	int delta;
} mf_wl_event;

typedef struct {
	int fd;
	void *data;
	size_t cap;
	struct wl_shm_pool *pool;
	struct wl_buffer *buf;
	int w;
	int h;
	int busy;
} mf_wl_slot;

struct mf_wl_app;

typedef struct {
	struct mf_wl_app *app;
	int kind;
	struct wl_surface *surface;
	struct zwlr_layer_surface_v1 *layer_surface;
	int configured;
	int w;
	int h;
	mf_wl_slot slots[4];
} mf_wl_win;

#define MF_WL_EV_CAP 128

typedef struct mf_wl_app {
	struct wl_display *display;
	struct wl_registry *registry;
	struct wl_compositor *compositor;
	struct wl_shm *shm;
	struct zwlr_layer_shell_v1 *layer_shell;
	struct wl_seat *seat;
	struct wl_pointer *pointer;
	struct wl_output *output;

	int out_w;
	int out_h;
	int out_scale;

	mf_wl_win wins[MF_WL_SURF_COUNT];
	int pointer_kind;
	int pointer_x;
	int pointer_y;
	int drag_kind;
	int suppress_motion;

	mf_wl_event events[MF_WL_EV_CAP];
	int ev_head;
	int ev_tail;
} mf_wl_app;

static int mf_wl_memfd_create(size_t size) {
	int fd = (int)syscall(SYS_memfd_create, "musicfox-wl", MFD_CLOEXEC);
	if (fd < 0) return -1;
	if (ftruncate(fd, (off_t)size) < 0) {
		close(fd);
		return -1;
	}
	return fd;
}

static void mf_wl_push_ev(mf_wl_app *app, int type, int kind, int x, int y, int btn, int delta) {
	if (!app) return;
	int next = (app->ev_tail + 1) % MF_WL_EV_CAP;
	if (next == app->ev_head) {
		app->ev_head = (app->ev_head + 1) % MF_WL_EV_CAP;
	}
	app->events[app->ev_tail].type = type;
	app->events[app->ev_tail].kind = kind;
	app->events[app->ev_tail].x = x;
	app->events[app->ev_tail].y = y;
	app->events[app->ev_tail].button = btn;
	app->events[app->ev_tail].delta = delta;
	app->ev_tail = next;
}

static int mf_wl_pop_ev(mf_wl_app *app, mf_wl_event *out) {
	if (!app || app->ev_head == app->ev_tail) return 0;
	*out = app->events[app->ev_head];
	app->ev_head = (app->ev_head + 1) % MF_WL_EV_CAP;
	return 1;
}

static int mf_wl_find_surface_kind(mf_wl_app *app, struct wl_surface *surf) {
	if (!app || !surf) return -1;
	for (int i = 0; i < MF_WL_SURF_COUNT; i++) {
		if (app->wins[i].surface == surf) return i;
	}
	return -1;
}

static void mf_wl_slot_free(mf_wl_slot *s) {
	if (!s) return;
	if (s->buf) {
		wl_buffer_destroy(s->buf);
		s->buf = NULL;
	}
	if (s->pool) {
		wl_shm_pool_destroy(s->pool);
		s->pool = NULL;
	}
	if (s->data && s->data != MAP_FAILED && s->cap > 0) {
		munmap(s->data, s->cap);
		s->data = NULL;
	}
	if (s->fd >= 0) {
		close(s->fd);
		s->fd = -1;
	}
	s->cap = 0;
	s->w = 0;
	s->h = 0;
	s->busy = 0;
}

static void mf_wl_on_buf_release(void *data, struct wl_buffer *buffer) {
	(void)buffer;
	mf_wl_slot *slot = (mf_wl_slot *)data;
	if (slot) {
		slot->busy = 0;
	}
}

static const struct wl_buffer_listener mf_wl_buf_listener = {
	.release = mf_wl_on_buf_release,
};

static int mf_wl_slot_ensure(mf_wl_app *app, mf_wl_slot *s, int w, int h) {
	if (!app || !app->shm || w <= 0 || h <= 0) return 0;
	size_t bytes = (size_t)w * (size_t)h * 4U;
	if (s->buf && s->w == w && s->h == h) {
		return 1;
	}
	mf_wl_slot_free(s);
	s->fd = mf_wl_memfd_create(bytes);
	if (s->fd < 0) return 0;
	void *p = mmap(NULL, bytes, PROT_READ | PROT_WRITE, MAP_SHARED, s->fd, 0);
	if (p == MAP_FAILED) {
		close(s->fd);
		s->fd = -1;
		return 0;
	}
	memset(p, 0, bytes);
	struct wl_shm_pool *pool = wl_shm_create_pool(app->shm, s->fd, (int32_t)bytes);
	if (!pool) {
		munmap(p, bytes);
		close(s->fd);
		s->fd = -1;
		return 0;
	}
	struct wl_buffer *buf = wl_shm_pool_create_buffer(pool, 0, w, h, w * 4, WL_SHM_FORMAT_ARGB8888);
	if (!buf) {
		wl_shm_pool_destroy(pool);
		munmap(p, bytes);
		close(s->fd);
		s->fd = -1;
		return 0;
	}
	wl_buffer_add_listener(buf, &mf_wl_buf_listener, s);
	s->data = p;
	s->cap = bytes;
	s->pool = pool;
	s->buf = buf;
	s->w = w;
	s->h = h;
	s->busy = 0;
	return 1;
}

static void mf_wl_on_layer_configure(void *data, struct zwlr_layer_surface_v1 *lsurf, uint32_t serial, uint32_t w, uint32_t h) {
	(void)w;
	(void)h;
	mf_wl_win *win = (mf_wl_win *)data;
	mf_zwlr_layer_surface_v1_ack_configure(lsurf, serial);
	if (win) {
		win->configured = 1;
	}
}

static void mf_wl_on_layer_closed(void *data, struct zwlr_layer_surface_v1 *lsurf) {
	(void)lsurf;
	mf_wl_win *win = (mf_wl_win *)data;
	if (win && win->app) {
		mf_wl_push_ev(win->app, MF_WL_EV_CLOSED, win->kind, 0, 0, 0, 0);
	}
}

static const struct zwlr_layer_surface_v1_listener mf_wl_layer_listener = {
	.configure = mf_wl_on_layer_configure,
	.closed = mf_wl_on_layer_closed,
};

static void mf_wl_win_hide(mf_wl_win *w) {
	if (!w) return;
	for (int i = 0; i < 4; i++) {
		mf_wl_slot_free(&w->slots[i]);
	}
	if (w->layer_surface) {
		mf_zwlr_layer_surface_v1_destroy(w->layer_surface);
		w->layer_surface = NULL;
	}
	if (w->surface) {
		wl_surface_destroy(w->surface);
		w->surface = NULL;
	}
	if (w->app && w->app->pointer_kind == w->kind) {
		w->app->pointer_kind = -1;
	}
	w->configured = 0;
	w->w = 0;
	w->h = 0;
}

static void mf_wl_set_input_region(mf_wl_app *app, struct wl_surface *surf, int click_through) {
	if (!app || !app->compositor || !surf) return;
	if (click_through) {
		struct wl_region *reg = wl_compositor_create_region(app->compositor);
		wl_surface_set_input_region(surf, reg);
		wl_region_destroy(reg);
	} else {
		wl_surface_set_input_region(surf, NULL);
	}
}

static int mf_wl_win_ensure(mf_wl_app *app, int kind, const char *ns, int x, int y, int w, int h, int scale, int click_through) {
	if (!app || !app->compositor || !app->layer_shell || kind < 0 || kind >= MF_WL_SURF_COUNT || w <= 0 || h <= 0) {
		return 0;
	}
	if (scale < 1) scale = 1;
	mf_wl_win *win = &app->wins[kind];
	if (!win->surface) {
		win->surface = wl_compositor_create_surface(app->compositor);
		if (!win->surface) return 0;
		win->layer_surface = mf_zwlr_layer_shell_v1_get_layer_surface(
			app->layer_shell, win->surface, NULL,
			MF_ZWLR_LAYER_SHELL_V1_LAYER_OVERLAY, ns);
		if (!win->layer_surface) {
			wl_surface_destroy(win->surface);
			win->surface = NULL;
			return 0;
		}
		win->configured = 0;
		win->w = w;
		win->h = h;
		if (scale > 1) {
			wl_surface_set_buffer_scale(win->surface, scale);
		}
		mf_zwlr_layer_surface_v1_add_listener(win->layer_surface, &mf_wl_layer_listener, win);
		mf_zwlr_layer_surface_v1_set_anchor(win->layer_surface,
			MF_ZWLR_LAYER_SURFACE_V1_ANCHOR_TOP | MF_ZWLR_LAYER_SURFACE_V1_ANCHOR_LEFT);
		mf_zwlr_layer_surface_v1_set_exclusive_zone(win->layer_surface, -1);
		mf_zwlr_layer_surface_v1_set_keyboard_interactivity(win->layer_surface,
			MF_ZWLR_LAYER_SURFACE_V1_KEYBOARD_INTERACTIVITY_NONE);
		mf_zwlr_layer_surface_v1_set_size(win->layer_surface, (uint32_t)w, (uint32_t)h);
		mf_zwlr_layer_surface_v1_set_margin(win->layer_surface, y, 0, 0, x);
		mf_wl_set_input_region(app, win->surface, click_through);
		wl_surface_commit(win->surface);
		wl_display_roundtrip(app->display);
		return 1;
	}
	if (scale > 1) {
		wl_surface_set_buffer_scale(win->surface, scale);
	}
	if (win->w != w || win->h != h) {
		win->w = w;
		win->h = h;
		mf_zwlr_layer_surface_v1_set_size(win->layer_surface, (uint32_t)w, (uint32_t)h);
	}
	mf_zwlr_layer_surface_v1_set_margin(win->layer_surface, y, 0, 0, x);
	mf_wl_set_input_region(app, win->surface, click_through);
	wl_surface_commit(win->surface);
	return 1;
}

static void mf_wl_win_move(mf_wl_app *app, int kind, int x, int y) {
	if (!app || kind < 0 || kind >= MF_WL_SURF_COUNT) return;
	mf_wl_win *win = &app->wins[kind];
	if (!win->surface || !win->layer_surface) return;
	mf_zwlr_layer_surface_v1_set_margin(win->layer_surface, y, 0, 0, x);
	wl_surface_commit(win->surface);
	app->suppress_motion = 1;
	wl_display_roundtrip(app->display);
	app->suppress_motion = 0;
}

static void mf_wl_win_set_click_through(mf_wl_app *app, int kind, int click_through) {
	if (!app || kind < 0 || kind >= MF_WL_SURF_COUNT) return;
	mf_wl_win *win = &app->wins[kind];
	if (!win->surface) return;
	mf_wl_set_input_region(app, win->surface, click_through);
	wl_surface_commit(win->surface);
	wl_display_flush(app->display);
}

static void *mf_wl_win_begin_buffer(mf_wl_app *app, int kind, int w, int h, int *out_slot) {
	if (!app || kind < 0 || kind >= MF_WL_SURF_COUNT) return NULL;
	mf_wl_win *win = &app->wins[kind];
	int idx = -1;
	for (int i = 0; i < 4; i++) {
		if (!win->slots[i].busy) {
			idx = i;
			break;
		}
	}
	if (idx < 0) {
		wl_display_roundtrip(app->display);
		for (int i = 0; i < 4; i++) {
			if (!win->slots[i].busy) {
				idx = i;
				break;
			}
		}
		if (idx < 0) {
			return NULL;
		}
	}
	if (!mf_wl_slot_ensure(app, &win->slots[idx], w, h)) {
		return NULL;
	}
	*out_slot = idx;
	return win->slots[idx].data;
}

static void mf_wl_win_commit_buffer(mf_wl_app *app, int kind, int slot_idx, int w, int h) {
	if (!app || kind < 0 || kind >= MF_WL_SURF_COUNT || slot_idx < 0 || slot_idx >= 4) return;
	mf_wl_win *win = &app->wins[kind];
	mf_wl_slot *s = &win->slots[slot_idx];
	if (!win->surface || !s->buf) return;
	s->busy = 1;
	wl_surface_attach(win->surface, s->buf, 0, 0);
	wl_surface_damage(win->surface, 0, 0, w, h);
	wl_surface_commit(win->surface);
	wl_display_flush(app->display);
}

static void mf_wl_ptr_enter(void *data, struct wl_pointer *ptr, uint32_t serial, struct wl_surface *surf, wl_fixed_t sx, wl_fixed_t sy) {
	(void)ptr;
	(void)serial;
	mf_wl_app *app = (mf_wl_app *)data;
	int kind = mf_wl_find_surface_kind(app, surf);
	app->pointer_kind = kind;
	app->pointer_x = wl_fixed_to_int(sx);
	app->pointer_y = wl_fixed_to_int(sy);
	if (kind >= 0) {
		mf_wl_push_ev(app, MF_WL_EV_ENTER, kind, app->pointer_x, app->pointer_y, 0, 0);
	}
}

static void mf_wl_ptr_leave(void *data, struct wl_pointer *ptr, uint32_t serial, struct wl_surface *surf) {
	(void)ptr;
	(void)serial;
	mf_wl_app *app = (mf_wl_app *)data;
	int kind = mf_wl_find_surface_kind(app, surf);
	if (app->pointer_kind == kind) {
		app->pointer_kind = -1;
	}
	if (kind >= 0) {
		mf_wl_push_ev(app, MF_WL_EV_LEAVE, kind, 0, 0, 0, 0);
	}
}

static void mf_wl_ptr_motion(void *data, struct wl_pointer *ptr, uint32_t time, wl_fixed_t sx, wl_fixed_t sy) {
	(void)ptr;
	(void)time;
	mf_wl_app *app = (mf_wl_app *)data;
	if (app->suppress_motion) return;
	app->pointer_x = wl_fixed_to_int(sx);
	app->pointer_y = wl_fixed_to_int(sy);
	if (app->pointer_kind >= 0) {
		mf_wl_push_ev(app, MF_WL_EV_MOTION, app->pointer_kind, app->pointer_x, app->pointer_y, 0, 0);
	}
}

static void mf_wl_ptr_button(void *data, struct wl_pointer *ptr, uint32_t serial, uint32_t time, uint32_t button, uint32_t state) {
	(void)ptr;
	(void)serial;
	(void)time;
	mf_wl_app *app = (mf_wl_app *)data;
	int btn = 0;
	if (button == BTN_LEFT) {
		btn = 1;
	} else if (button == BTN_RIGHT) {
		btn = 3;
	}
	if (btn == 0) return;
	if (state == WL_POINTER_BUTTON_STATE_PRESSED) {
		if (app->pointer_kind < 0) return;
		app->drag_kind = app->pointer_kind;
		mf_wl_push_ev(app, MF_WL_EV_BTN_PRESS, app->pointer_kind, app->pointer_x, app->pointer_y, btn, 0);
	} else {
		int target = (app->pointer_kind >= 0) ? app->pointer_kind : app->drag_kind;
		app->drag_kind = -1;
		if (target < 0) return;
		mf_wl_push_ev(app, MF_WL_EV_BTN_RELEASE, target, app->pointer_x, app->pointer_y, btn, 0);
	}
}

static void mf_wl_ptr_axis(void *data, struct wl_pointer *ptr, uint32_t time, uint32_t axis, wl_fixed_t value) {
	(void)ptr;
	(void)time;
	mf_wl_app *app = (mf_wl_app *)data;
	if (app->pointer_kind < 0 || axis != WL_POINTER_AXIS_VERTICAL_SCROLL || value == 0) return;
	int dv = wl_fixed_to_int(value);
	if (dv == 0) {
		dv = (value < 0) ? -1 : 1;
	}
	mf_wl_push_ev(app, MF_WL_EV_AXIS, app->pointer_kind, app->pointer_x, app->pointer_y, 0, dv);
}

static const struct wl_pointer_listener mf_wl_ptr_listener = {
	.enter = mf_wl_ptr_enter,
	.leave = mf_wl_ptr_leave,
	.motion = mf_wl_ptr_motion,
	.button = mf_wl_ptr_button,
	.axis = mf_wl_ptr_axis,
};

static void mf_wl_seat_caps(void *data, struct wl_seat *seat, uint32_t caps) {
	mf_wl_app *app = (mf_wl_app *)data;
	if ((caps & WL_SEAT_CAPABILITY_POINTER) && !app->pointer) {
		app->pointer = wl_seat_get_pointer(seat);
		if (app->pointer) {
			wl_pointer_add_listener(app->pointer, &mf_wl_ptr_listener, app);
		}
	} else if (!(caps & WL_SEAT_CAPABILITY_POINTER) && app->pointer) {
		wl_pointer_destroy(app->pointer);
		app->pointer = NULL;
	}
}

static void mf_wl_seat_name(void *data, struct wl_seat *seat, const char *name) {
	(void)data;
	(void)seat;
	(void)name;
}

static const struct wl_seat_listener mf_wl_seat_listener = {
	.capabilities = mf_wl_seat_caps,
	.name = mf_wl_seat_name,
};

static void mf_wl_out_geom(void *data, struct wl_output *out, int32_t x, int32_t y, int32_t pw, int32_t ph, int32_t sub, const char *make, const char *model, int32_t trans) {
	(void)data; (void)out; (void)x; (void)y; (void)pw; (void)ph; (void)sub; (void)make; (void)model; (void)trans;
}

static void mf_wl_out_mode(void *data, struct wl_output *out, uint32_t flags, int32_t w, int32_t h, int32_t refresh) {
	(void)out; (void)refresh;
	mf_wl_app *app = (mf_wl_app *)data;
	if ((flags & WL_OUTPUT_MODE_CURRENT) && w > 0 && h > 0) {
		app->out_w = w;
		app->out_h = h;
	}
}

static void mf_wl_out_done(void *data, struct wl_output *out) {
	(void)data; (void)out;
}

static void mf_wl_out_scale(void *data, struct wl_output *out, int32_t factor) {
	(void)out;
	mf_wl_app *app = (mf_wl_app *)data;
	if (factor >= 1 && factor <= 8) {
		app->out_scale = factor;
	}
}

static const struct wl_output_listener mf_wl_out_listener = {
	.geometry = mf_wl_out_geom,
	.mode = mf_wl_out_mode,
	.done = mf_wl_out_done,
	.scale = mf_wl_out_scale,
};

static void mf_wl_reg_global(void *data, struct wl_registry *reg, uint32_t name, const char *iface, uint32_t ver) {
	mf_wl_app *app = (mf_wl_app *)data;
	if (strcmp(iface, wl_compositor_interface.name) == 0) {
		uint32_t v = ver < 4 ? ver : 4;
		app->compositor = (struct wl_compositor *)wl_registry_bind(reg, name, &wl_compositor_interface, v);
	} else if (strcmp(iface, wl_shm_interface.name) == 0) {
		app->shm = (struct wl_shm *)wl_registry_bind(reg, name, &wl_shm_interface, 1);
	} else if (strcmp(iface, "zwlr_layer_shell_v1") == 0 && !app->layer_shell) {
		uint32_t v = ver < 4 ? ver : 4;
		app->layer_shell = (struct zwlr_layer_shell_v1 *)wl_registry_bind(reg, name, &mf_zwlr_layer_shell_v1_interface, v);
	} else if (strcmp(iface, wl_seat_interface.name) == 0 && !app->seat) {
		uint32_t v = ver < 4 ? ver : 4;
		app->seat = (struct wl_seat *)wl_registry_bind(reg, name, &wl_seat_interface, v);
		if (app->seat) {
			wl_seat_add_listener(app->seat, &mf_wl_seat_listener, app);
		}
	} else if (strcmp(iface, wl_output_interface.name) == 0 && !app->output) {
		uint32_t v = ver < 2 ? ver : 2;
		app->output = (struct wl_output *)wl_registry_bind(reg, name, &wl_output_interface, v);
		if (app->output) {
			wl_output_add_listener(app->output, &mf_wl_out_listener, app);
		}
	}
}

static void mf_wl_reg_remove(void *data, struct wl_registry *reg, uint32_t name) {
	(void)data; (void)reg; (void)name;
}

static const struct wl_registry_listener mf_wl_reg_listener = {
	.global = mf_wl_reg_global,
	.global_remove = mf_wl_reg_remove,
};

static mf_wl_app *mf_wl_open(int *err_code) {
	mf_wl_app *app = (mf_wl_app *)calloc(1, sizeof(mf_wl_app));
	if (!app) {
		*err_code = 1;
		return NULL;
	}
	app->out_scale = 1;
	app->pointer_kind = -1;
	app->drag_kind = -1;
	for (int i = 0; i < MF_WL_SURF_COUNT; i++) {
		app->wins[i].app = app;
		app->wins[i].kind = i;
		for (int s = 0; s < 4; s++) {
			app->wins[i].slots[s].fd = -1;
		}
	}
	app->display = wl_display_connect(NULL);
	if (!app->display) {
		free(app);
		*err_code = 2;
		return NULL;
	}
	app->registry = wl_display_get_registry(app->display);
	if (!app->registry) {
		wl_display_disconnect(app->display);
		free(app);
		*err_code = 3;
		return NULL;
	}
	wl_registry_add_listener(app->registry, &mf_wl_reg_listener, app);
	wl_display_roundtrip(app->display);
	wl_display_roundtrip(app->display);
	if (!app->compositor || !app->shm) {
		*err_code = 4;
		goto fail;
	}
	if (!app->layer_shell) {
		*err_code = 5;
		goto fail;
	}
	*err_code = 0;
	return app;

fail:
	if (app->pointer) wl_pointer_destroy(app->pointer);
	if (app->seat) wl_seat_destroy(app->seat);
	if (app->output) wl_output_destroy(app->output);
	if (app->layer_shell) mf_zwlr_layer_shell_v1_destroy(app->layer_shell);
	if (app->shm) wl_shm_destroy(app->shm);
	if (app->compositor) wl_compositor_destroy(app->compositor);
	if (app->registry) wl_registry_destroy(app->registry);
	if (app->display) wl_display_disconnect(app->display);
	free(app);
	return NULL;
}

static void mf_wl_close(mf_wl_app *app) {
	if (!app) return;
	for (int i = 0; i < MF_WL_SURF_COUNT; i++) {
		mf_wl_win_hide(&app->wins[i]);
	}
	if (app->pointer) wl_pointer_destroy(app->pointer);
	if (app->seat) wl_seat_destroy(app->seat);
	if (app->output) wl_output_destroy(app->output);
	if (app->layer_shell) mf_zwlr_layer_shell_v1_destroy(app->layer_shell);
	if (app->shm) wl_shm_destroy(app->shm);
	if (app->compositor) wl_compositor_destroy(app->compositor);
	if (app->registry) wl_registry_destroy(app->registry);
	if (app->display) wl_display_disconnect(app->display);
	free(app);
}

static int mf_wl_poll_dispatch(mf_wl_app *app, int wake_fd, int timeout_ms) {
	if (!app || !app->display) return -1;
	while (wl_display_prepare_read(app->display) != 0) {
		if (wl_display_dispatch_pending(app->display) < 0) return -1;
	}
	if (wl_display_flush(app->display) < 0 && errno != EAGAIN) {
		wl_display_cancel_read(app->display);
		return -1;
	}
	struct pollfd fds[2];
	fds[0].fd = wl_display_get_fd(app->display);
	fds[0].events = POLLIN;
	fds[0].revents = 0;
	fds[1].fd = wake_fd;
	fds[1].events = POLLIN;
	fds[1].revents = 0;
	int rc = poll(fds, 2, timeout_ms);
	if (rc < 0) {
		wl_display_cancel_read(app->display);
		return (errno == EINTR) ? 0 : -1;
	}
	if ((fds[0].revents & (POLLERR | POLLHUP | POLLNVAL)) || (fds[1].revents & (POLLERR | POLLNVAL))) {
		wl_display_cancel_read(app->display);
		return -1;
	}
	if (rc > 0 && (fds[0].revents & POLLIN)) {
		if (wl_display_read_events(app->display) < 0) return -1;
	} else {
		wl_display_cancel_read(app->display);
	}
	if (wl_display_dispatch_pending(app->display) < 0) return -1;
	if (rc > 0 && (fds[1].revents & POLLIN)) {
		return 2;
	}
	return 0;
}
*/
import "C"

import (
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/overlaydraw"
)

func IsWaylandAvailable() bool {
	return strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
}

type wlSurfaceWrap struct {
	kind   C.int
	ns     *C.char
	w, h   int
	mapped bool
	surf   overlaydraw.Surface
}

type waylandOverlay struct {
	cb     ActionCallbacks
	covers *miniCoverLoader

	mu       sync.Mutex
	cfg      config.Config
	ov       OverlayState
	shell    ShellState
	dirtyAll bool
	dirtyLyr bool
	dirtyMin bool
	closed   bool

	wakeR *os.File
	wakeW *os.File
	done  chan struct{}

	app  *C.mf_wl_app
	scrW int
	scrH int
	dpi  float32

	lyricWin   wlSurfaceWrap
	miniWin    wlSurfaceWrap
	volWin     wlSurfaceWrap
	queueWin   wlSurfaceWrap
	lyricStyle overlaydraw.LyricStyle
	lyricLay   overlaydraw.LyricLayout
	lyricMask  *image.Alpha
	lyricX     int
	lyricY     int
	lyricLock  bool

	miniFonts      overlaydraw.FontSet
	miniLay        overlaydraw.MiniLayout
	miniX, miniY   int
	miniHovered    bool
	miniHoverHit   overlaydraw.MiniHitKind
	miniDragging   bool
	miniDragDownX  int
	miniDragDownY  int

	volOpen      bool
	volFromWheel bool
	volHideAt    time.Time
	volTrack     image.Rectangle
	volDragging  bool
	volX, volY   int
	volW, volH   int

	queueOpen     bool
	queueLay      overlaydraw.MiniQueueLayout
	queueScroll   int
	queueHoverRow int
	queueX        int
	queueY        int

	lyricDragging   bool
	lyricDragMoved  bool
	lyricDragDownX  int
	lyricDragDownY  int
	lyricClickTimes []time.Time
	lastLyricSig    string
}

func startWaylandOverlay(cfg config.Config, cb ActionCallbacks) (*waylandOverlay, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	wl := &waylandOverlay{
		cb:            cb,
		cfg:           cfg,
		dirtyAll:      true,
		dirtyLyr:      true,
		dirtyMin:      true,
		wakeR:         r,
		wakeW:         w,
		done:          make(chan struct{}),
		queueHoverRow: -1,
		dpi:           1.0,
		lyricWin:      wlSurfaceWrap{kind: C.MF_WL_SURF_LYRIC, ns: C.CString("musicfox-lyric")},
		miniWin:       wlSurfaceWrap{kind: C.MF_WL_SURF_MINI, ns: C.CString("musicfox-mini")},
		volWin:        wlSurfaceWrap{kind: C.MF_WL_SURF_VOL, ns: C.CString("musicfox-mini-vol")},
		queueWin:      wlSurfaceWrap{kind: C.MF_WL_SURF_QUEUE, ns: C.CString("musicfox-mini-queue")},
	}
	wl.covers = newMiniCoverLoader(func() {
		wl.mu.Lock()
		wl.dirtyMin = true
		wl.mu.Unlock()
		wl.signal()
	})
	ready := make(chan error, 1)
	go wl.runLoop(ready)
	if err := <-ready; err != nil {
		wl.freeNamespaces()
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	return wl, nil
}

func (w *waylandOverlay) freeNamespaces() {
	for _, s := range []*wlSurfaceWrap{&w.lyricWin, &w.miniWin, &w.volWin, &w.queueWin} {
		if s.ns != nil {
			C.free(unsafe.Pointer(s.ns))
			s.ns = nil
		}
	}
}

func (w *waylandOverlay) signal() {
	if w == nil || w.wakeW == nil {
		return
	}
	_, _ = w.wakeW.Write([]byte{1})
}

func (w *waylandOverlay) ApplyConfig(cfg config.Config) {
	w.mu.Lock()
	w.cfg = cfg
	w.dirtyAll = true
	w.dirtyLyr = true
	w.dirtyMin = true
	w.mu.Unlock()
	w.signal()
}

func (w *waylandOverlay) UpdateLyric(ov OverlayState) {
	w.mu.Lock()
	w.ov = ov
	w.dirtyLyr = true
	if w.shell.MiniMode {
		w.dirtyMin = true
	}
	w.mu.Unlock()
	w.signal()
}

func (w *waylandOverlay) UpdateShell(st ShellState) {
	w.mu.Lock()
	w.shell = st
	w.dirtyMin = true
	w.mu.Unlock()
	w.signal()
}

func (w *waylandOverlay) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	w.mu.Unlock()
	w.signal()
	<-w.done
}

func (w *waylandOverlay) runLoop(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.done)

	var errCode C.int
	app := C.mf_wl_open(&errCode)
	if app == nil {
		switch int(errCode) {
		case 5:
			ready <- fmt.Errorf("zwlr_layer_shell_v1 unavailable on compositor")
		default:
			ready <- fmt.Errorf("wayland init failed (code %d)", int(errCode))
		}
		return
	}
	w.app = app

	scale := int(app.out_scale)
	if scale < 1 {
		scale = 1
	}
	if int(app.out_w) > 0 && int(app.out_h) > 0 {
		w.scrW = int(app.out_w) / scale
		w.scrH = int(app.out_h) / scale
	}
	if w.scrW <= 0 {
		w.scrW = 1920
	}
	if w.scrH <= 0 {
		w.scrH = 1080
	}
	w.dpi = float32(scale)
	ready <- nil

	defer func() {
		w.lyricLay.Close()
		w.miniFonts.Release()
		C.mf_wl_close(app)
		w.freeNamespaces()
		_ = w.wakeR.Close()
		_ = w.wakeW.Close()
	}()

	wakeFd := C.int(w.wakeR.Fd())
	drainBuf := make([]byte, 64)
	w.processPending()

	for {
		w.mu.Lock()
		closed := w.closed
		w.mu.Unlock()
		if closed {
			return
		}

		timeout := C.int(250)
		if w.volOpen && w.volFromWheel && !w.volHideAt.IsZero() {
			rem := time.Until(w.volHideAt)
			if rem <= 0 {
				w.volOpen = false
				w.volFromWheel = false
				w.hideWindow(&w.volWin)
				w.renderMini()
			} else if rem < 250*time.Millisecond {
				timeout = C.int(rem.Milliseconds()) + 1
			}
		}

		var ev C.mf_wl_event
		for C.mf_wl_pop_ev(app, &ev) != 0 {
			w.handleWaylandEvent(&ev)
		}

		rc := C.mf_wl_poll_dispatch(app, wakeFd, timeout)
		if rc < 0 {
			return
		}
		for C.mf_wl_pop_ev(app, &ev) != 0 {
			w.handleWaylandEvent(&ev)
		}
		if rc == 2 {
			_, _ = w.wakeR.Read(drainBuf)
		}
		w.processPending()
	}
}

func (w *waylandOverlay) toLogicalPx(px int) int {
	s := max(1, int(w.dpi))
	return (px + s - 1) / s
}

func (w *waylandOverlay) ensureWindow(b *wlSurfaceWrap, wx, wy, width, height int, clickThrough bool) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	scale := max(1, int(w.dpi))
	logW := (width + scale - 1) / scale
	logH := (height + scale - 1) / scale
	bufW := logW * scale
	bufH := logH * scale
	ok := C.mf_wl_win_ensure(w.app, b.kind, b.ns, C.int(wx), C.int(wy), C.int(logW), C.int(logH), C.int(scale), boolToCInt(clickThrough))
	if ok == 0 {
		return false
	}
	b.w, b.h = bufW, bufH
	b.mapped = true
	b.surf.EnsureSize(bufW, bufH)
	return true
}

func (w *waylandOverlay) hideWindow(b *wlSurfaceWrap) {
	if b.mapped {
		C.mf_wl_win_hide(&w.app.wins[b.kind])
		b.mapped = false
	}
}

func (w *waylandOverlay) commitSurface(b *wlSurfaceWrap) {
	if !b.mapped || b.surf.W <= 0 || b.surf.H <= 0 {
		return
	}
	var slotIdx C.int
	ptr := C.mf_wl_win_begin_buffer(w.app, b.kind, C.int(b.surf.W), C.int(b.surf.H), &slotIdx)
	if ptr == nil {
		return
	}
	nBytes := b.surf.W * b.surf.H * 4
	dst := unsafe.Slice((*byte)(ptr), nBytes)
	b.surf.CopyPremultipliedBGRA(dst)
	C.mf_wl_win_commit_buffer(w.app, b.kind, slotIdx, C.int(b.surf.W), C.int(b.surf.H))
}

func (w *waylandOverlay) processPending() {
	w.mu.Lock()
	doAll := w.dirtyAll
	doLyr := w.dirtyLyr
	doMin := w.dirtyMin
	cfg := w.cfg
	ov := w.ov
	st := w.shell
	w.dirtyAll = false
	w.dirtyLyr = false
	w.dirtyMin = false
	w.mu.Unlock()

	if doAll || doLyr {
		w.renderLyric(cfg, ov, doAll)
	}
	if doAll || doMin {
		w.updateMiniState(cfg, st, ov)
	}
}

func (w *waylandOverlay) renderLyric(cfg config.Config, ov OverlayState, styleDirty bool) {
	if !cfg.Lyric.Enabled {
		w.hideWindow(&w.lyricWin)
		return
	}
	line1, line2 := ov.Line1, ov.Line2
	if !ov.DoubleLine {
		line2 = ""
	}
	if line1 == "" && line2 == "" && cfg.Lyric.Locked {
		w.hideWindow(&w.lyricWin)
		return
	}

	if styleDirty || w.lyricLay.MainSlot == nil {
		w.lyricLay.Close()
		w.lyricStyle = buildLyricStyleFromConfig(cfg, w.dpi)
		w.lyricLay = overlaydraw.ComputeLyricLayout(w.lyricStyle, w.scrW*max(1, int(w.dpi)))
		lx := cfg.Lyric.X
		logW := w.toLogicalPx(w.lyricLay.Width)
		logH := w.toLogicalPx(w.lyricLay.Height)
		if lx == -1 {
			lx = (w.scrW - logW) / 2
		}
		ly := cfg.Lyric.Y
		lx, ly = overlaydraw.ClampRectToBounds(lx, ly, logW, logH, 0, -4, w.scrW, w.scrH)
		w.lyricX, w.lyricY = lx, ly
	}

	wasMapped := w.lyricWin.mapped
	if w.ensureWindow(&w.lyricWin, w.lyricX, w.lyricY, w.lyricLay.Width, w.lyricLay.Height, cfg.Lyric.Locked) {
		if w.lyricLock != cfg.Lyric.Locked {
			w.lyricLock = cfg.Lyric.Locked
			C.mf_wl_win_set_click_through(w.app, C.MF_WL_SURF_LYRIC, boolToCInt(cfg.Lyric.Locked))
		}
		sig := fmt.Sprintf("%s|%s|%d|%v|%v|%dx%d", line1, line2, int(ov.SweepRatio*50), cfg.Lyric.Locked, ov.DoubleLine, w.lyricLay.Width, w.lyricLay.Height)
		if styleDirty || sig != w.lastLyricSig || !wasMapped {
			w.lastLyricSig = sig
			if w.lyricMask == nil || w.lyricMask.Bounds().Dx() != w.lyricLay.Width || w.lyricMask.Bounds().Dy() != w.lyricLay.Height {
				w.lyricMask = image.NewAlpha(image.Rect(0, 0, w.lyricLay.Width, w.lyricLay.Height))
			}
			overlaydraw.RenderDesktopLyric(&w.lyricWin.surf, w.lyricMask, w.lyricLay, w.lyricStyle, overlaydraw.LyricState{
				Line1:      line1,
				Line2:      line2,
				SweepRatio: ov.SweepRatio,
				Locked:     cfg.Lyric.Locked,
				DoubleLine: ov.DoubleLine,
				Playing:    ov.Playing,
			})
			w.commitSurface(&w.lyricWin)
		}
	}
}

func (w *waylandOverlay) updateMiniState(cfg config.Config, st ShellState, ov OverlayState) {
	if !st.MiniMode {
		w.volOpen = false
		w.queueOpen = false
		w.hideWindow(&w.volWin)
		w.hideWindow(&w.queueWin)
		w.hideWindow(&w.miniWin)
		return
	}
	w.miniLay = overlaydraw.ComputeMiniLayout(w.dpi)
	miniLogW := w.toLogicalPx(w.miniLay.WinW)
	miniLogH := w.toLogicalPx(w.miniLay.WinH)
	if !w.miniDragging {
		if cfg.MiniX < 0 || cfg.MiniY < 0 {
			margin := w.toLogicalPx(overlaydraw.DpPx(20, w.dpi))
			w.miniX, w.miniY = overlaydraw.ClampRectToBounds(w.scrW-miniLogW-margin, margin, miniLogW, miniLogH, 0, 0, w.scrW, w.scrH)
		} else {
			w.miniX, w.miniY = overlaydraw.ClampRectToBounds(cfg.MiniX, cfg.MiniY, miniLogW, miniLogH, 0, 0, w.scrW, w.scrH)
		}
	}
	w.renderMini()
	if w.volOpen {
		w.renderMiniVol()
	}
	if w.queueOpen {
		w.renderMiniQueue()
	}
}

func (w *waylandOverlay) renderMini() {
	w.mu.Lock()
	cfg := w.cfg
	st := w.shell
	ov := w.ov
	w.mu.Unlock()
	if !st.MiniMode {
		return
	}
	l := w.miniLay
	if l.WinW <= 0 {
		l = overlaydraw.ComputeMiniLayout(w.dpi)
		w.miniLay = l
	}
	covSz := l.CoverRect.Dx() - 1
	cov := w.covers.Get(st.TrackID, st.PicURL, cfg.ProxyMode, covSz)
	if w.ensureWindow(&w.miniWin, w.miniX, w.miniY, l.WinW, l.WinH, false) {
		overlaydraw.RenderMiniBar(&w.miniWin.surf, &w.miniFonts, l, overlaydraw.MiniBarState{
			TrackName: st.TrackName,
			Artist:    st.Artist,
			LyricLine: ov.Line1,
			Liked:     st.Liked,
			Playing:   st.Playing,
			Volume:    st.Volume,
			QueueOpen: w.queueOpen,
			VolOpen:   w.volOpen,
			Hovered:   w.miniHovered,
			HoverHit:  w.miniHoverHit,
			Cover:     cov,
		})
		w.commitSurface(&w.miniWin)
	}
}

func (w *waylandOverlay) renderMiniVol() {
	w.mu.Lock()
	st := w.shell
	w.mu.Unlock()
	w.volW = overlaydraw.DpPx(overlaydraw.MiniVolCapWDP, w.dpi)
	w.volH = overlaydraw.DpPx(overlaydraw.MiniVolCapHDP, w.dpi)
	gap := w.toLogicalPx(overlaydraw.DpPx(6, w.dpi))
	volLogW := w.toLogicalPx(w.volW)
	volLogH := w.toLogicalPx(w.volH)
	miniLogH := w.toLogicalPx(w.miniLay.WinH)
	cx := w.miniX + w.toLogicalPx((w.miniLay.VolBtn.Min.X+w.miniLay.VolBtn.Max.X)/2)
	vy := w.miniY + miniLogH + gap
	if vy+volLogH > w.scrH && w.miniY-gap-volLogH >= 0 {
		vy = w.miniY - gap - volLogH
	}
	w.volX, w.volY = overlaydraw.ClampRectToBounds(cx-volLogW/2, vy, volLogW, volLogH, 0, 0, w.scrW, w.scrH)
	if w.ensureWindow(&w.volWin, w.volX, w.volY, w.volW, w.volH, false) {
		w.volTrack = overlaydraw.RenderMiniVolume(&w.volWin.surf, &w.miniFonts, w.dpi, st.Volume)
		w.commitSurface(&w.volWin)
	}
}

func (w *waylandOverlay) renderMiniQueue() {
	w.mu.Lock()
	st := w.shell
	w.mu.Unlock()
	ql := overlaydraw.ComputeMiniQueueLayout(len(st.Queue), w.dpi)
	w.queueLay = ql
	gap := w.toLogicalPx(overlaydraw.DpPx(4, w.dpi))
	qLogW := w.toLogicalPx(ql.Width)
	qLogH := w.toLogicalPx(ql.Height)
	miniLogH := w.toLogicalPx(w.miniLay.WinH)
	qy := w.miniY + miniLogH + gap
	if qy+qLogH > w.scrH && w.miniY-gap-qLogH >= 0 {
		qy = w.miniY - gap - qLogH
	}
	w.queueX, w.queueY = overlaydraw.ClampRectToBounds(w.miniX, qy, qLogW, qLogH, 0, 0, w.scrW, w.scrH)
	w.queueScroll = overlaydraw.EnsureQueueIndexVisible(w.queueScroll, st.QueueIndex, len(st.Queue))
	items := make([]overlaydraw.MiniTrackItem, len(st.Queue))
	for i, it := range st.Queue {
		items[i] = overlaydraw.MiniTrackItem{ID: it.ID, Name: it.Name, Artist: it.Artist}
	}
	if w.ensureWindow(&w.queueWin, w.queueX, w.queueY, ql.Width, ql.Height, false) {
		overlaydraw.RenderMiniQueue(&w.queueWin.surf, &w.miniFonts, ql, overlaydraw.MiniQueueState{
			Queue:      items,
			QueueIndex: st.QueueIndex,
			Playing:    st.Playing,
			Scroll:     w.queueScroll,
			HoverRow:   w.queueHoverRow,
		})
		w.commitSurface(&w.queueWin)
	}
}

func (w *waylandOverlay) handleWaylandEvent(ev *C.mf_wl_event) {
	if int(ev._type) == C.MF_WL_EV_CLOSED {
		switch ev.kind {
		case C.MF_WL_SURF_LYRIC:
			w.hideWindow(&w.lyricWin)
		case C.MF_WL_SURF_MINI:
			w.hideWindow(&w.miniWin)
		case C.MF_WL_SURF_VOL:
			w.volOpen = false
			w.hideWindow(&w.volWin)
		case C.MF_WL_SURF_QUEUE:
			w.queueOpen = false
			w.hideWindow(&w.queueWin)
		}
		return
	}
	switch ev.kind {
	case C.MF_WL_SURF_LYRIC:
		w.handleLyricEvent(ev)
	case C.MF_WL_SURF_MINI:
		w.handleMiniEvent(ev)
	case C.MF_WL_SURF_VOL:
		w.handleVolEvent(ev)
	case C.MF_WL_SURF_QUEUE:
		w.handleQueueEvent(ev)
	}
}

func (w *waylandOverlay) handleLyricEvent(ev *C.mf_wl_event) {
	switch ev._type {
	case C.MF_WL_EV_BTN_PRESS:
		if ev.button == 1 {
			w.lyricDragging = true
			w.lyricDragMoved = false
			w.lyricDragDownX = int(ev.x)
			w.lyricDragDownY = int(ev.y)
		} else if ev.button == 3 && w.cb.OnToggleLock != nil {
			go w.cb.OnToggleLock()
		}
	case C.MF_WL_EV_MOTION:
		if !w.lyricDragging {
			return
		}
		dx := int(ev.x) - w.lyricDragDownX
		dy := int(ev.y) - w.lyricDragDownY
		if math.Abs(float64(dx)) > 4 || math.Abs(float64(dy)) > 4 {
			w.lyricDragMoved = true
		}
		nx, ny := overlaydraw.ClampRectToBounds(w.lyricX+dx, w.lyricY+dy, w.toLogicalPx(w.lyricLay.Width), w.toLogicalPx(w.lyricLay.Height), 0, -4, w.scrW, w.scrH)
		w.lyricX, w.lyricY = nx, ny
		C.mf_wl_win_move(w.app, C.MF_WL_SURF_LYRIC, C.int(nx), C.int(ny))
	case C.MF_WL_EV_BTN_RELEASE:
		if ev.button != 1 || !w.lyricDragging {
			return
		}
		w.lyricDragging = false
		if w.lyricDragMoved {
			w.mu.Lock()
			w.cfg.Lyric.X = w.lyricX
			w.cfg.Lyric.Y = w.lyricY
			wid := w.cfg.Lyric.Width
			fs := w.cfg.Lyric.FontSize
			w.mu.Unlock()
			if w.cb.OnPositionSaved != nil {
				go w.cb.OnPositionSaved(w.lyricX, w.lyricY, wid, fs)
			}
			return
		}
		now := time.Now()
		w.mu.Lock()
		triple := w.cfg.Lyric.TripleClickControl
		w.mu.Unlock()
		if triple {
			w.lyricClickTimes = append(w.lyricClickTimes, now)
			if len(w.lyricClickTimes) >= 3 && now.Sub(w.lyricClickTimes[len(w.lyricClickTimes)-3]) <= 700*time.Millisecond {
				w.lyricClickTimes = nil
				if w.cb.OnToggleLock != nil {
					go w.cb.OnToggleLock()
				}
			}
		} else if w.cb.OnToggleLock != nil {
			go w.cb.OnToggleLock()
		}
	case C.MF_WL_EV_AXIS:
		delta := float32(2)
		if ev.delta > 0 {
			delta = -2
		}
		w.mu.Lock()
		nextSz := w.cfg.Lyric.FontSize + delta
		if nextSz < 12 {
			nextSz = 12
		}
		if nextSz > 72 {
			nextSz = 72
		}
		w.cfg.Lyric.FontSize = nextSz
		wid := w.cfg.Lyric.Width
		lx, ly := w.lyricX, w.lyricY
		w.dirtyAll = true
		w.mu.Unlock()
		if w.cb.OnPositionSaved != nil {
			go w.cb.OnPositionSaved(lx, ly, wid, nextSz)
		}
	}
}

func (w *waylandOverlay) handleMiniEvent(ev *C.mf_wl_event) {
	switch ev._type {
	case C.MF_WL_EV_ENTER:
		w.miniHovered = true
		w.renderMini()
	case C.MF_WL_EV_LEAVE:
		if !w.miniDragging {
			w.miniHovered = false
			w.miniHoverHit = overlaydraw.MiniHitNone
			w.renderMini()
		}
	case C.MF_WL_EV_MOTION:
		scale := max(1, int(w.dpi))
		if w.miniDragging {
			dx := int(ev.x) - w.miniDragDownX
			dy := int(ev.y) - w.miniDragDownY
			nx, ny := overlaydraw.ClampRectToBounds(w.miniX+dx, w.miniY+dy, w.toLogicalPx(w.miniLay.WinW), w.toLogicalPx(w.miniLay.WinH), 0, 0, w.scrW, w.scrH)
			w.miniX, w.miniY = nx, ny
			C.mf_wl_win_move(w.app, C.MF_WL_SURF_MINI, C.int(nx), C.int(ny))
			if w.volOpen {
				w.renderMiniVol()
			}
			if w.queueOpen {
				w.renderMiniQueue()
			}
			return
		}
		hit := overlaydraw.HitTestMiniTopBar(w.miniLay, w.miniHovered, int(ev.x)*scale, int(ev.y)*scale)
		if hit != w.miniHoverHit {
			w.miniHoverHit = hit
			w.renderMini()
		}
	case C.MF_WL_EV_AXIS:
		delta := 0.05
		if ev.delta > 0 {
			delta = -0.05
		}
		w.mu.Lock()
		v := w.shell.Volume + delta
		if v < 0 {
			v = 0
		} else if v > 1 {
			v = 1
		}
		w.shell.Volume = v
		w.mu.Unlock()
		if w.cb.OnSetVolume != nil {
			go w.cb.OnSetVolume(v)
		}
		w.volOpen = true
		w.volFromWheel = true
		w.volHideAt = time.Now().Add(1600 * time.Millisecond)
		w.renderMiniVol()
		w.renderMini()
	case C.MF_WL_EV_BTN_PRESS:
		if ev.button != 1 {
			return
		}
		scale := max(1, int(w.dpi))
		hit := overlaydraw.HitTestMiniTopBar(w.miniLay, w.miniHovered, int(ev.x)*scale, int(ev.y)*scale)
		switch hit {
		case overlaydraw.MiniHitDrag:
			w.miniDragging = true
			w.miniDragDownX = int(ev.x)
			w.miniDragDownY = int(ev.y)
		case overlaydraw.MiniHitPrev:
			if w.cb.OnPrev != nil {
				go w.cb.OnPrev()
			}
		case overlaydraw.MiniHitPlayPause:
			if w.cb.OnToggle != nil {
				go w.cb.OnToggle()
			}
		case overlaydraw.MiniHitNext:
			if w.cb.OnNext != nil {
				go w.cb.OnNext()
			}
		case overlaydraw.MiniHitLike:
			if w.cb.OnLike != nil {
				go w.cb.OnLike()
			}
		case overlaydraw.MiniHitVolume:
			w.volOpen = !w.volOpen
			w.volFromWheel = false
			if w.volOpen {
				w.renderMiniVol()
			} else {
				w.hideWindow(&w.volWin)
			}
			w.renderMini()
		case overlaydraw.MiniHitQueue:
			w.queueOpen = !w.queueOpen
			if w.queueOpen {
				w.renderMiniQueue()
			} else {
				w.hideWindow(&w.queueWin)
			}
			w.renderMini()
		case overlaydraw.MiniHitCloseToTray:
			w.volOpen = false
			w.queueOpen = false
			w.hideWindow(&w.volWin)
			w.hideWindow(&w.queueWin)
			w.hideWindow(&w.miniWin)
			if w.cb.OnCloseMiniToTray != nil {
				go w.cb.OnCloseMiniToTray()
			}
		case overlaydraw.MiniHitRestoreFull:
			w.volOpen = false
			w.queueOpen = false
			w.hideWindow(&w.volWin)
			w.hideWindow(&w.queueWin)
			w.hideWindow(&w.miniWin)
			if w.cb.OnOpenUI != nil {
				go w.cb.OnOpenUI()
			}
		}
	case C.MF_WL_EV_BTN_RELEASE:
		if ev.button == 1 && w.miniDragging {
			w.miniDragging = false
			if w.cb.OnMiniPosSaved != nil {
				go w.cb.OnMiniPosSaved(w.miniX, w.miniY)
			}
		}
	}
}

func (w *waylandOverlay) handleVolEvent(ev *C.mf_wl_event) {
	switch ev._type {
	case C.MF_WL_EV_BTN_PRESS:
		if ev.button == 1 {
			w.volDragging = true
			w.volFromWheel = false
			w.setVolAtLocalX(int(ev.x) * max(1, int(w.dpi)))
		}
	case C.MF_WL_EV_MOTION:
		if w.volDragging {
			w.setVolAtLocalX(int(ev.x) * max(1, int(w.dpi)))
		}
	case C.MF_WL_EV_BTN_RELEASE:
		w.volDragging = false
	}
}

func (w *waylandOverlay) setVolAtLocalX(px int) {
	tr := w.volTrack
	if tr.Dx() <= 0 {
		return
	}
	v := float64(px-tr.Min.X) / float64(tr.Dx())
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	w.mu.Lock()
	w.shell.Volume = v
	w.mu.Unlock()
	if w.cb.OnSetVolume != nil {
		go w.cb.OnSetVolume(v)
	}
	w.renderMiniVol()
	w.renderMini()
}

func (w *waylandOverlay) handleQueueEvent(ev *C.mf_wl_event) {
	w.mu.Lock()
	n := len(w.shell.Queue)
	w.mu.Unlock()
	switch ev._type {
	case C.MF_WL_EV_LEAVE:
		if w.queueHoverRow != -1 {
			w.queueHoverRow = -1
			w.renderMiniQueue()
		}
	case C.MF_WL_EV_MOTION:
		scale := max(1, int(w.dpi))
		row := overlaydraw.HitTestMiniQueueRow(w.queueLay, w.queueScroll, n, int(ev.x)*scale, int(ev.y)*scale)
		if row != w.queueHoverRow {
			w.queueHoverRow = row
			w.renderMiniQueue()
		}
	case C.MF_WL_EV_AXIS:
		step := 2
		if ev.delta < 0 {
			step = -2
		}
		w.queueScroll = overlaydraw.ClampQueueScroll(w.queueScroll+step, n)
		w.renderMiniQueue()
	case C.MF_WL_EV_BTN_PRESS:
		if ev.button == 1 {
			scale := max(1, int(w.dpi))
			row := overlaydraw.HitTestMiniQueueRow(w.queueLay, w.queueScroll, n, int(ev.x)*scale, int(ev.y)*scale)
			if row >= 0 && w.cb.OnPlayQueueIndex != nil {
				go w.cb.OnPlayQueueIndex(row)
			}
		}
	}
}
