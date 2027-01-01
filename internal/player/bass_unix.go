//go:build (darwin && !ios && cgo) || (linux && !android && cgo) || (android && cgo)

package player

/*
#cgo android LDFLAGS: -ldl -lm
#cgo !android LDFLAGS: -ldl -lpthread -lm
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <math.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

typedef uint32_t MF_DWORD;
typedef uint64_t MF_QWORD;
typedef int MF_BOOL;
typedef MF_DWORD MF_HPLUGIN;
typedef MF_DWORD MF_HSTREAM;
typedef MF_DWORD MF_HSYNC;
typedef MF_DWORD MF_HDSP;

typedef void (*MF_FILECLOSEPROC)(void *user);
typedef MF_QWORD (*MF_FILELENPROC)(void *user);
typedef MF_DWORD (*MF_FILEREADPROC)(void *buffer, MF_DWORD length, void *user);
typedef MF_BOOL (*MF_FILESEEKPROC)(MF_QWORD offset, void *user);

typedef struct {
	MF_FILECLOSEPROC close;
	MF_FILELENPROC length;
	MF_FILEREADPROC read;
	MF_FILESEEKPROC seek;
} MF_BASS_FILEPROCS;

typedef struct {
	const char *name;
	const char *driver;
	MF_DWORD flags;
} MF_BASS_DEVICEINFO;

typedef struct {
	MF_DWORD freq;
	MF_DWORD chans;
	MF_DWORD flags;
	MF_DWORD ctype;
	MF_DWORD origres;
	MF_HPLUGIN plugin;
	MF_DWORD sample;
	const char *filename;
} MF_BASS_CHANNELINFO;

typedef void (*MF_SYNCPROC)(MF_HSYNC handle, MF_DWORD channel, MF_DWORD data, void *user);
typedef void (*MF_DSPPROC)(MF_HDSP handle, MF_DWORD channel, void *buffer, MF_DWORD length, void *user);

typedef struct {
	void *handle;
	void *flac_handle;
	MF_HPLUGIN flac_plugin;

	MF_DWORD (*GetVersion)(void);
	int (*ErrorGetCode)(void);
	MF_BOOL (*SetConfig)(MF_DWORD option, MF_DWORD value);
	MF_DWORD (*GetConfig)(MF_DWORD option);
	MF_BOOL (*GetDeviceInfo)(MF_DWORD device, MF_BASS_DEVICEINFO *info);
	MF_BOOL (*Init)(int device, MF_DWORD freq, MF_DWORD flags, void *win, const void *dsguid);
	MF_BOOL (*Free)(void);
	MF_BOOL (*SetDevice)(MF_DWORD device);
	MF_DWORD (*GetDevice)(void);
	MF_BOOL (*Start)(void);
	MF_BOOL (*Stop)(void);

	MF_HPLUGIN (*PluginLoad)(const char *file, MF_DWORD flags);
	MF_BOOL (*PluginFree)(MF_HPLUGIN handle);

	MF_HSTREAM (*StreamCreateFile)(MF_DWORD filetype, const void *file, MF_QWORD offset, MF_QWORD length, MF_DWORD flags);
	MF_HSTREAM (*StreamCreateFileUser)(MF_DWORD system, MF_DWORD flags, const MF_BASS_FILEPROCS *proc, void *user);
	MF_BOOL (*StreamFree)(MF_HSTREAM handle);

	MF_BOOL (*ChannelPlay)(MF_DWORD handle, MF_BOOL restart);
	MF_BOOL (*ChannelPause)(MF_DWORD handle);
	MF_BOOL (*ChannelStop)(MF_DWORD handle);
	MF_DWORD (*ChannelIsActive)(MF_DWORD handle);
	MF_BOOL (*ChannelGetInfo)(MF_DWORD handle, MF_BASS_CHANNELINFO *info);
	MF_QWORD (*ChannelGetLength)(MF_DWORD handle, MF_DWORD mode);
	MF_QWORD (*ChannelGetPosition)(MF_DWORD handle, MF_DWORD mode);
	MF_BOOL (*ChannelSetPosition)(MF_DWORD handle, MF_QWORD pos, MF_DWORD mode);
	double (*ChannelBytes2Seconds)(MF_DWORD handle, MF_QWORD pos);
	MF_QWORD (*ChannelSeconds2Bytes)(MF_DWORD handle, double pos);
	MF_BOOL (*ChannelSetAttribute)(MF_DWORD handle, MF_DWORD attrib, float value);
	MF_BOOL (*ChannelGetAttribute)(MF_DWORD handle, MF_DWORD attrib, float *value);
	MF_BOOL (*ChannelSetDevice)(MF_DWORD handle, MF_DWORD device);
	MF_DWORD (*ChannelGetData)(MF_DWORD handle, void *buffer, MF_DWORD length);

	MF_HSYNC (*ChannelSetSync)(MF_DWORD handle, MF_DWORD type, MF_QWORD param, MF_SYNCPROC proc, void *user);
	MF_BOOL (*ChannelRemoveSync)(MF_DWORD handle, MF_HSYNC sync);
	MF_HDSP (*ChannelSetDSP)(MF_DWORD handle, MF_DSPPROC proc, void *user, int priority);
	MF_BOOL (*ChannelRemoveDSP)(MF_DWORD handle, MF_HDSP dsp);
} mf_bass_api;

static int mf_bind_sym(void *h, void **dst, const char *name) {
	void *p = dlsym(h, name);
	if (!p) {
		return 0;
	}
	*dst = p;
	return 1;
}

static mf_bass_api *mf_bass_load(const char *bass_path, const char *flac_path, int use_global, int noload_only, uint32_t *out_version, int *out_flac_ok, char *err_buf, size_t err_cap) {
	if (out_version) *out_version = 0;
	if (out_flac_ok) *out_flac_ok = 0;
	if (err_buf && err_cap > 0) err_buf[0] = '\0';

	int flags = RTLD_NOW | (use_global ? RTLD_GLOBAL : RTLD_LOCAL);
	void *h = NULL;
	if (noload_only) {
		h = dlopen(bass_path, RTLD_NOW | RTLD_NOLOAD);
		if (!h) {
			h = dlopen(bass_path, flags);
		}
	} else {
		h = dlopen(bass_path, flags);
	}
	if (!h) {
		if (err_buf && err_cap > 0) {
			const char *e = dlerror();
			snprintf(err_buf, err_cap, "%s", e ? e : "dlopen failed");
		}
		return NULL;
	}

	mf_bass_api *api = (mf_bass_api *)calloc(1, sizeof(mf_bass_api));
	if (!api) {
		if (!noload_only) dlclose(h);
		return NULL;
	}
	api->handle = h;

	int ok = 1;
	ok &= mf_bind_sym(h, (void **)&api->GetVersion, "BASS_GetVersion");
	ok &= mf_bind_sym(h, (void **)&api->ErrorGetCode, "BASS_ErrorGetCode");
	ok &= mf_bind_sym(h, (void **)&api->SetConfig, "BASS_SetConfig");
	ok &= mf_bind_sym(h, (void **)&api->GetConfig, "BASS_GetConfig");
	ok &= mf_bind_sym(h, (void **)&api->GetDeviceInfo, "BASS_GetDeviceInfo");
	ok &= mf_bind_sym(h, (void **)&api->Init, "BASS_Init");
	ok &= mf_bind_sym(h, (void **)&api->Free, "BASS_Free");
	ok &= mf_bind_sym(h, (void **)&api->SetDevice, "BASS_SetDevice");
	ok &= mf_bind_sym(h, (void **)&api->GetDevice, "BASS_GetDevice");
	ok &= mf_bind_sym(h, (void **)&api->Start, "BASS_Start");
	ok &= mf_bind_sym(h, (void **)&api->Stop, "BASS_Stop");
	ok &= mf_bind_sym(h, (void **)&api->PluginLoad, "BASS_PluginLoad");
	ok &= mf_bind_sym(h, (void **)&api->PluginFree, "BASS_PluginFree");
	ok &= mf_bind_sym(h, (void **)&api->StreamCreateFile, "BASS_StreamCreateFile");
	ok &= mf_bind_sym(h, (void **)&api->StreamCreateFileUser, "BASS_StreamCreateFileUser");
	ok &= mf_bind_sym(h, (void **)&api->StreamFree, "BASS_StreamFree");
	ok &= mf_bind_sym(h, (void **)&api->ChannelPlay, "BASS_ChannelPlay");
	ok &= mf_bind_sym(h, (void **)&api->ChannelPause, "BASS_ChannelPause");
	ok &= mf_bind_sym(h, (void **)&api->ChannelStop, "BASS_ChannelStop");
	ok &= mf_bind_sym(h, (void **)&api->ChannelIsActive, "BASS_ChannelIsActive");
	ok &= mf_bind_sym(h, (void **)&api->ChannelGetInfo, "BASS_ChannelGetInfo");
	ok &= mf_bind_sym(h, (void **)&api->ChannelGetLength, "BASS_ChannelGetLength");
	ok &= mf_bind_sym(h, (void **)&api->ChannelGetPosition, "BASS_ChannelGetPosition");
	ok &= mf_bind_sym(h, (void **)&api->ChannelSetPosition, "BASS_ChannelSetPosition");
	ok &= mf_bind_sym(h, (void **)&api->ChannelBytes2Seconds, "BASS_ChannelBytes2Seconds");
	ok &= mf_bind_sym(h, (void **)&api->ChannelSeconds2Bytes, "BASS_ChannelSeconds2Bytes");
	ok &= mf_bind_sym(h, (void **)&api->ChannelSetAttribute, "BASS_ChannelSetAttribute");
	ok &= mf_bind_sym(h, (void **)&api->ChannelGetAttribute, "BASS_ChannelGetAttribute");
	ok &= mf_bind_sym(h, (void **)&api->ChannelSetDevice, "BASS_ChannelSetDevice");
	ok &= mf_bind_sym(h, (void **)&api->ChannelGetData, "BASS_ChannelGetData");
	ok &= mf_bind_sym(h, (void **)&api->ChannelSetSync, "BASS_ChannelSetSync");
	ok &= mf_bind_sym(h, (void **)&api->ChannelRemoveSync, "BASS_ChannelRemoveSync");
	ok &= mf_bind_sym(h, (void **)&api->ChannelSetDSP, "BASS_ChannelSetDSP");
	ok &= mf_bind_sym(h, (void **)&api->ChannelRemoveDSP, "BASS_ChannelRemoveDSP");

	if (!ok) {
		if (err_buf && err_cap > 0) snprintf(err_buf, err_cap, "missing required BASS symbols");
		free(api);
		if (!noload_only) dlclose(h);
		return NULL;
	}

	uint32_t ver = api->GetVersion();
	if (out_version) *out_version = ver;
	if ((ver >> 16) != 0x204) {
		if (err_buf && err_cap > 0) snprintf(err_buf, err_cap, "unexpected BASS version 0x%x", ver);
		free(api);
		if (!noload_only) dlclose(h);
		return NULL;
	}

	if (flac_path && flac_path[0] != '\0') {
		MF_HPLUGIN plug = api->PluginLoad(flac_path, 0);
		if (plug != 0) {
			api->flac_plugin = plug;
			if (out_flac_ok) *out_flac_ok = 1;
		} else if (api->ErrorGetCode() == 14) {
			// BASS_ERROR_ALREADY: plugin is already loaded in process.
			if (out_flac_ok) *out_flac_ok = 1;
		}
	}

	return api;
}

static void mf_bass_unload(mf_bass_api *api, int keep_dlopen) {
	if (!api) return;
	if (api->flac_plugin != 0 && api->PluginFree) {
		api->PluginFree(api->flac_plugin);
		api->flac_plugin = 0;
	}
	if (api->handle && !keep_dlopen) {
		// Keep loaded for process lifetime on Unix to avoid dangling sync/thread teardown races.
		(void)api->handle;
	}
	free(api);
}

// --- Pure C Real-Time Safe Loudness DSP ---
typedef struct {
	_Atomic int32_t enabled;
	_Atomic uint32_t gain_bits;
	_Atomic int32_t refs;
} mf_bass_loud;

static mf_bass_loud *mf_bass_loud_create(int enabled, float linear_gain) {
	mf_bass_loud *st = (mf_bass_loud *)calloc(1, sizeof(mf_bass_loud));
	if (!st) return NULL;
	uint32_t bits = 0;
	memcpy(&bits, &linear_gain, sizeof(bits));
	atomic_init(&st->enabled, enabled ? 1 : 0);
	atomic_init(&st->gain_bits, bits);
	atomic_init(&st->refs, 1);
	return st;
}

static void mf_bass_loud_update(mf_bass_loud *st, int enabled, float linear_gain) {
	if (!st) return;
	uint32_t bits = 0;
	memcpy(&bits, &linear_gain, sizeof(bits));
	atomic_store_explicit(&st->gain_bits, bits, memory_order_release);
	atomic_store_explicit(&st->enabled, enabled ? 1 : 0, memory_order_release);
}

static void mf_bass_loud_release(mf_bass_loud *st) {
	if (!st) return;
	if (atomic_fetch_sub_explicit(&st->refs, 1, memory_order_acq_rel) == 1) {
		free(st);
	}
}

static inline float mf_soft_limit_f32(float x) {
	if (x > 0.95f) {
		return 0.95f + 0.04f * tanhf((x - 0.95f) / 0.04f);
	}
	if (x < -0.95f) {
		return -(0.95f + 0.04f * tanhf((-x - 0.95f) / 0.04f));
	}
	return x;
}

static void mf_bass_loudness_dsp(MF_HDSP handle, MF_DWORD channel, void *buffer, MF_DWORD length, void *user) {
	(void)handle;
	(void)channel;
	mf_bass_loud *st = (mf_bass_loud *)user;
	if (!st || !buffer || length < sizeof(float)) return;
	if (atomic_load_explicit(&st->enabled, memory_order_acquire) == 0) return;
	uint32_t bits = atomic_load_explicit(&st->gain_bits, memory_order_acquire);
	float g = 1.0f;
	memcpy(&g, &bits, sizeof(g));
	if (fabsf(g - 1.0f) <= 1e-4f) return;
	float *samples = (float *)buffer;
	size_t count = (size_t)length / sizeof(float);
	for (size_t i = 0; i < count; i++) {
		samples[i] = mf_soft_limit_f32(samples[i] * g);
	}
}

// --- Pure C Lock-Free Sync Event Pipe (zero CGO re-entry from BASS threads) ---
typedef struct {
	uint64_t token;
	uint32_t kind;
	uint32_t pad;
} mf_bass_evt;

static int mf_evt_pipe[2] = {-1, -1};
static pthread_mutex_t mf_evt_mu = PTHREAD_MUTEX_INITIALIZER;

static int mf_evt_init(void) {
	pthread_mutex_lock(&mf_evt_mu);
	if (mf_evt_pipe[0] >= 0 && mf_evt_pipe[1] >= 0) {
		int fd = mf_evt_pipe[0];
		pthread_mutex_unlock(&mf_evt_mu);
		return fd;
	}
	int fds[2];
	if (pipe(fds) != 0) {
		pthread_mutex_unlock(&mf_evt_mu);
		return -1;
	}
	fcntl(fds[0], F_SETFD, FD_CLOEXEC);
	fcntl(fds[1], F_SETFD, FD_CLOEXEC);
	int wflags = fcntl(fds[1], F_GETFL, 0);
	if (wflags >= 0) {
		fcntl(fds[1], F_SETFL, wflags | O_NONBLOCK);
	}
	mf_evt_pipe[0] = fds[0];
	mf_evt_pipe[1] = fds[1];
	pthread_mutex_unlock(&mf_evt_mu);
	return fds[0];
}

static void mf_evt_emit(uint64_t token, uint32_t kind) {
	int wfd = mf_evt_pipe[1];
	if (wfd < 0 || token == 0) return;
	mf_bass_evt ev;
	ev.token = token;
	ev.kind = kind;
	ev.pad = 0;
	ssize_t n;
	do {
		n = write(wfd, &ev, sizeof(ev));
	} while (n < 0 && errno == EINTR);
}

static void mf_bass_sync_end_cb(MF_HSYNC handle, MF_DWORD channel, MF_DWORD data, void *user) {
	(void)handle;
	(void)channel;
	(void)data;
	mf_evt_emit((uint64_t)(uintptr_t)user, 1);
}

static void mf_bass_sync_devfail_cb(MF_HSYNC handle, MF_DWORD channel, MF_DWORD data, void *user) {
	(void)handle;
	(void)channel;
	(void)data;
	mf_evt_emit((uint64_t)(uintptr_t)user, 2);
}

// --- Pure C Progressive File Reader (zero Go callbacks from BASS threads) ---
typedef struct {
	pthread_mutex_t mu;
	pthread_cond_t cond;
	_Atomic int32_t refs;
	_Atomic int32_t bass_closed;
	int fd;
	uint64_t base_offset;
	uint64_t pos;
	uint64_t written;
	uint64_t total_size;
	int eof;
	int aborted;
	int active_io;
} mf_bass_prog;

static mf_bass_prog *mf_bass_prog_create(const char *path, uint64_t base_offset, uint64_t written, uint64_t total_size, int eof) {
	int fd = open(path, O_RDONLY | O_CLOEXEC);
	if (fd < 0) return NULL;
	mf_bass_prog *p = (mf_bass_prog *)calloc(1, sizeof(mf_bass_prog));
	if (!p) {
		close(fd);
		return NULL;
	}
	pthread_mutex_init(&p->mu, NULL);
	pthread_cond_init(&p->cond, NULL);
	// Two owners: caller cleanup and BASS close callback.
	atomic_init(&p->refs, 2);
	atomic_init(&p->bass_closed, 0);
	p->fd = fd;
	p->base_offset = base_offset;
	p->pos = 0;
	p->written = written;
	p->total_size = total_size;
	p->eof = eof ? 1 : 0;
	p->aborted = 0;
	p->active_io = 0;
	return p;
}

static void mf_bass_prog_release(mf_bass_prog *p) {
	if (!p) return;
	if (atomic_fetch_sub_explicit(&p->refs, 1, memory_order_acq_rel) == 1) {
		pthread_mutex_lock(&p->mu);
		p->aborted = 1;
		pthread_cond_broadcast(&p->cond);
		while (p->active_io > 0) {
			pthread_cond_wait(&p->cond, &p->mu);
		}
		int fd = p->fd;
		p->fd = -1;
		pthread_mutex_unlock(&p->mu);
		if (fd >= 0) close(fd);
		pthread_cond_destroy(&p->cond);
		pthread_mutex_destroy(&p->mu);
		free(p);
	}
}

static void mf_bass_prog_update(mf_bass_prog *p, uint64_t written, uint64_t total_size, int eof) {
	if (!p) return;
	pthread_mutex_lock(&p->mu);
	if (written > p->written) p->written = written;
	if (total_size > 0) p->total_size = total_size;
	if (eof) p->eof = 1;
	pthread_cond_broadcast(&p->cond);
	pthread_mutex_unlock(&p->mu);
}

static void mf_bass_prog_abort(mf_bass_prog *p) {
	if (!p) return;
	pthread_mutex_lock(&p->mu);
	p->aborted = 1;
	pthread_cond_broadcast(&p->cond);
	pthread_mutex_unlock(&p->mu);
}

static void mf_bass_prog_close_cb(void *user) {
	mf_bass_prog *p = (mf_bass_prog *)user;
	if (!p) return;
	if (atomic_exchange_explicit(&p->bass_closed, 1, memory_order_acq_rel) == 0) {
		mf_bass_prog_abort(p);
		mf_bass_prog_release(p);
	}
}

static void mf_bass_prog_fail_cleanup(mf_bass_prog *p) {
	if (!p) return;
	mf_bass_prog_abort(p);
	if (atomic_exchange_explicit(&p->bass_closed, 1, memory_order_acq_rel) == 0) {
		mf_bass_prog_release(p);
	}
	mf_bass_prog_release(p);
}

static MF_QWORD mf_bass_prog_len_cb(void *user) {
	mf_bass_prog *p = (mf_bass_prog *)user;
	if (!p) return 0;
	pthread_mutex_lock(&p->mu);
	uint64_t total = p->total_size;
	if (total == 0 && p->eof) {
		total = p->written;
	}
	uint64_t base = p->base_offset;
	pthread_mutex_unlock(&p->mu);
	if (total == 0) return 0;
	if (base >= total) return 0;
	return total - base;
}

static MF_DWORD mf_bass_prog_read_cb(void *buffer, MF_DWORD length, void *user) {
	mf_bass_prog *p = (mf_bass_prog *)user;
	if (!p || !buffer || length == 0) return 0;
	pthread_mutex_lock(&p->mu);
	uint64_t abs_pos = p->base_offset + p->pos;
	while (!p->aborted && !p->eof && abs_pos >= p->written) {
		pthread_cond_wait(&p->cond, &p->mu);
		abs_pos = p->base_offset + p->pos;
	}
	if (p->aborted || p->fd < 0 || abs_pos >= p->written) {
		pthread_mutex_unlock(&p->mu);
		return 0;
	}
	uint64_t avail = p->written - abs_pos;
	size_t to_read = (size_t)length;
	if (avail < to_read) to_read = (size_t)avail;
	int fd = p->fd;
	p->active_io++;
	pthread_mutex_unlock(&p->mu);

	ssize_t n;
	do {
		n = pread(fd, buffer, to_read, (off_t)abs_pos);
	} while (n < 0 && errno == EINTR);

	pthread_mutex_lock(&p->mu);
	p->active_io--;
	if (n > 0) {
		p->pos += (uint64_t)n;
	}
	if (p->aborted && p->active_io == 0) {
		pthread_cond_broadcast(&p->cond);
	}
	pthread_mutex_unlock(&p->mu);

	return (n > 0) ? (MF_DWORD)n : 0;
}

static MF_BOOL mf_bass_prog_seek_cb(MF_QWORD offset, void *user) {
	mf_bass_prog *p = (mf_bass_prog *)user;
	if (!p) return 0;
	pthread_mutex_lock(&p->mu);
	if (p->aborted) {
		pthread_mutex_unlock(&p->mu);
		return 0;
	}
	uint64_t total = p->total_size;
	if (total == 0 && p->eof) {
		total = p->written;
	}
	if (total > 0) {
		if (p->base_offset > total || offset > total - p->base_offset) {
			pthread_mutex_unlock(&p->mu);
			return 0;
		}
	}
	p->pos = offset;
	pthread_mutex_unlock(&p->mu);
	return 1;
}

static MF_BASS_FILEPROCS mf_bass_prog_procs = {
	mf_bass_prog_close_cb,
	mf_bass_prog_len_cb,
	mf_bass_prog_read_cb,
	mf_bass_prog_seek_cb,
};

// --- Thin C call wrappers (function pointers cannot be invoked directly from Go) ---
static int mf_bass_set_config(mf_bass_api *a, MF_DWORD opt, MF_DWORD val) { return a->SetConfig(opt, val); }
static int mf_bass_err(mf_bass_api *a) { return a->ErrorGetCode(); }
static int mf_bass_init(mf_bass_api *a, int dev, MF_DWORD freq, MF_DWORD flags) { return a->Init(dev, freq, flags, NULL, NULL); }
static int mf_bass_free(mf_bass_api *a) { return a->Free(); }
static int mf_bass_set_dev(mf_bass_api *a, MF_DWORD dev) { return a->SetDevice(dev); }
static MF_DWORD mf_bass_get_dev(mf_bass_api *a) { return a->GetDevice(); }
static int mf_bass_get_dev_info(mf_bass_api *a, MF_DWORD dev, MF_BASS_DEVICEINFO *info) { return a->GetDeviceInfo(dev, info); }
static MF_HSTREAM mf_bass_stream_file(mf_bass_api *a, const char *path, MF_QWORD off, MF_QWORD len, MF_DWORD flags) {
	return a->StreamCreateFile(0, path, off, len, flags);
}
static MF_HSTREAM mf_bass_stream_user(mf_bass_api *a, MF_DWORD sys, MF_DWORD flags, void *user) {
	return a->StreamCreateFileUser(sys, flags, &mf_bass_prog_procs, user);
}
static int mf_bass_stream_free(mf_bass_api *a, MF_HSTREAM h) { return a->StreamFree(h); }
static int mf_bass_play(mf_bass_api *a, MF_DWORD h, int restart) { return a->ChannelPlay(h, restart); }
static int mf_bass_pause(mf_bass_api *a, MF_DWORD h) { return a->ChannelPause(h); }
static int mf_bass_stop(mf_bass_api *a, MF_DWORD h) { return a->ChannelStop(h); }
static MF_DWORD mf_bass_active(mf_bass_api *a, MF_DWORD h) { return a->ChannelIsActive(h); }
static int mf_bass_get_info(mf_bass_api *a, MF_DWORD h, MF_BASS_CHANNELINFO *info) { return a->ChannelGetInfo(h, info); }
static MF_QWORD mf_bass_get_len(mf_bass_api *a, MF_DWORD h, MF_DWORD mode) { return a->ChannelGetLength(h, mode); }
static MF_QWORD mf_bass_get_pos(mf_bass_api *a, MF_DWORD h, MF_DWORD mode) { return a->ChannelGetPosition(h, mode); }
static int mf_bass_set_pos(mf_bass_api *a, MF_DWORD h, MF_QWORD pos, MF_DWORD mode) { return a->ChannelSetPosition(h, pos, mode); }
static double mf_bass_b2s(mf_bass_api *a, MF_DWORD h, MF_QWORD pos) { return a->ChannelBytes2Seconds(h, pos); }
static MF_QWORD mf_bass_s2b(mf_bass_api *a, MF_DWORD h, double sec) { return a->ChannelSeconds2Bytes(h, sec); }
static int mf_bass_set_attr(mf_bass_api *a, MF_DWORD h, MF_DWORD attr, float val) { return a->ChannelSetAttribute(h, attr, val); }
static int mf_bass_get_attr(mf_bass_api *a, MF_DWORD h, MF_DWORD attr, float *val) { return a->ChannelGetAttribute(h, attr, val); }
static int mf_bass_set_ch_dev(mf_bass_api *a, MF_DWORD h, MF_DWORD dev) { return a->ChannelSetDevice(h, dev); }
static MF_DWORD mf_bass_get_data(mf_bass_api *a, MF_DWORD h, void *buf, MF_DWORD len) { return a->ChannelGetData(h, buf, len); }
static MF_HSYNC mf_bass_set_sync_end(mf_bass_api *a, MF_DWORD h, uint64_t token) {
	return a->ChannelSetSync(h, 2 | 0x80000000, 0, mf_bass_sync_end_cb, (void *)(uintptr_t)token);
}
static MF_HSYNC mf_bass_set_sync_devfail(mf_bass_api *a, MF_DWORD h, uint64_t token) {
	return a->ChannelSetSync(h, 14 | 0x40000000, 0, mf_bass_sync_devfail_cb, (void *)(uintptr_t)token);
}
static int mf_bass_remove_sync(mf_bass_api *a, MF_DWORD h, MF_HSYNC s) { return a->ChannelRemoveSync(h, s); }
static MF_HDSP mf_bass_set_loud_dsp(mf_bass_api *a, MF_DWORD h, mf_bass_loud *st) {
	return a->ChannelSetDSP(h, mf_bass_loudness_dsp, st, 0);
}
static int mf_bass_remove_dsp(mf_bass_api *a, MF_DWORD h, MF_HDSP d) { return a->ChannelRemoveDSP(h, d); }
static int mf_bass_read_evt(int rfd, uint64_t *out_token, uint32_t *out_kind) {
	mf_bass_evt ev;
	uint8_t *dst = (uint8_t *)&ev;
	size_t got = 0;
	while (got < sizeof(ev)) {
		ssize_t n = read(rfd, dst + got, sizeof(ev) - got);
		if (n < 0) {
			if (errno == EINTR) continue;
			return -1;
		}
		if (n == 0) return 0;
		got += (size_t)n;
	}
	*out_token = ev.token;
	*out_kind = ev.kind;
	return 1;
}
*/
import "C"

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

type bassEventHandlers struct {
	onEnd     func()
	onDevFail func()
}

var (
	bassEvtStartOnce sync.Once
	bassEvtNextTok   atomic.Uint64
	bassEvtMu        sync.RWMutex
	bassEvtMap       = make(map[uint64]bassEventHandlers)
)

func ensureBassEventPump() {
	bassEvtStartOnce.Do(func() {
		rfd := C.mf_evt_init()
		if rfd < 0 {
			return
		}
		go func() {
			var tok C.uint64_t
			var kind C.uint32_t
			for {
				rc := C.mf_bass_read_evt(rfd, &tok, &kind)
				if rc <= 0 {
					return
				}
				bassEvtMu.RLock()
				h, ok := bassEvtMap[uint64(tok)]
				bassEvtMu.RUnlock()
				if !ok {
					continue
				}
				switch uint32(kind) {
				case 1:
					if h.onEnd != nil {
						go h.onEnd()
					}
				case 2:
					if h.onDevFail != nil {
						go h.onDevFail()
					}
				}
			}
		}()
	})
}

type unixBassAPI struct {
	mu      sync.RWMutex
	api     *C.mf_bass_api
	hasFLAC bool
	loaded  bool
	loadErr error
}

func newNativeBassAPI() bassAPI {
	return &unixBassAPI{}
}

func (b *unixBassAPI) Load() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return b.loadErr
	}
	b.loaded = true

	var bassPath, flacPath string
	var useGlobal, noloadOnly C.int

	switch runtime.GOOS {
	case "android":
		// Loaded into app linker namespace by MusicFoxBridge.java (System.loadLibrary).
		bassPath = "libbass.so"
		flacPath = "libbassflac.so"
		useGlobal = 1
		noloadOnly = 1
	case "darwin":
		bassPath, flacPath = findAppLocalBassLibs("", "libbass.dylib", "libbassflac.dylib")
		useGlobal = 0
		noloadOnly = 0
	default: // linux
		bassPath, flacPath = findAppLocalBassLibs("", "libbass.so", "libbassflac.so")
		useGlobal = 1
		noloadOnly = 0
	}

	if bassPath == "" {
		b.loadErr = errBassUnavailable
		return b.loadErr
	}

	ensureBassEventPump()

	cBass := C.CString(bassPath)
	defer C.free(unsafe.Pointer(cBass))
	var cFlac *C.char
	if flacPath != "" {
		cFlac = C.CString(flacPath)
		defer C.free(unsafe.Pointer(cFlac))
	}
	var cVer C.uint32_t
	var cFlacOK C.int
	var errBuf [256]C.char
	api := C.mf_bass_load(cBass, cFlac, useGlobal, noloadOnly, &cVer, &cFlacOK, &errBuf[0], C.size_t(len(errBuf)))
	if api == nil {
		b.loadErr = fmt.Errorf("load bass (%s): %s", bassPath, C.GoString(&errBuf[0]))
		return b.loadErr
	}
	b.api = api
	b.hasFLAC = cFlacOK != 0
	b.configureDefaultsLocked()
	return nil
}

func (b *unixBassAPI) configureDefaultsLocked() {
	if b.api == nil {
		return
	}
	C.mf_bass_set_config(b.api, bassConfigDevDefault, 1)
	C.mf_bass_set_config(b.api, bassConfigFloatDSP, 1)
	C.mf_bass_set_config(b.api, bassConfigBuffer, bassBufferMS)
	C.mf_bass_set_config(b.api, bassConfigUpdatePeriod, bassUpdatePeriodMS)
	C.mf_bass_set_config(b.api, bassConfigUpdateThreads, bassUpdateThreads)
	C.mf_bass_set_config(b.api, bassConfigDevBuffer, bassDevBufferMS)
	C.mf_bass_set_config(b.api, bassConfigAsyncFileBuffer, bassAsyncFileBufBytes)
	C.mf_bass_set_config(b.api, bassConfigNetBuffer, bassNetBufferMS)
	C.mf_bass_set_config(b.api, bassConfigNetPrebuf, bassNetPrebufPercent)
	C.mf_bass_set_config(b.api, bassConfigNetPrebufWait, bassNetPrebufWaitState)
	if runtime.GOOS == "android" {
		C.mf_bass_set_config(b.api, bassConfigAndroidAAudio, 1)
	}
}

func (b *unixBassAPI) Available() bool {
	b.mu.RLock()
	ok := b.api != nil
	b.mu.RUnlock()
	return ok
}

func (b *unixBassAPI) HasFLACPlugin() bool {
	b.mu.RLock()
	ok := b.api != nil && b.hasFLAC
	b.mu.RUnlock()
	return ok
}

func (b *unixBassAPI) Close() {
	b.mu.Lock()
	api := b.api
	// Keep C API table and dlopen handle alive for process lifetime so no concurrent/async
	// callback or teardown call can ever dereference freed memory.
	if api != nil && api.flac_plugin != 0 && api.PluginFree != nil {
		C.mf_bass_unload(api, 1)
		b.api = nil
		b.hasFLAC = false
	}
	b.mu.Unlock()
}

func (b *unixBassAPI) resolveDefaultIndexLockedThread(api *C.mf_bass_api) int {
	for i := uint32(1); i < 128; i++ {
		var info C.MF_BASS_DEVICEINFO
		if C.mf_bass_get_dev_info(api, C.MF_DWORD(i), &info) == 0 {
			break
		}
		if uint32(info.flags)&bassDeviceEnabled != 0 && uint32(info.flags)&bassDeviceDefault != 0 {
			return int(i)
		}
	}
	return 1
}

func (b *unixBassAPI) InitDevice(device int, freq uint32) (int, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	api := b.api
	if api == nil {
		return 0, errBassUnavailable
	}
	if freq == 0 {
		freq = bassDefaultFreqHz
	}
	if C.mf_bass_init(api, C.int(device), C.MF_DWORD(freq), 0) == 0 {
		code := int(C.mf_bass_err(api))
		if code != bassErrAlready {
			return 0, &bassError{op: "BASS_Init", code: code}
		}
		if device >= 0 {
			return device, nil
		}
		return b.resolveDefaultIndexLockedThread(api), nil
	}
	if device >= 0 {
		return device, nil
	}
	cur := int(C.mf_bass_get_dev(api))
	if cur >= 0 {
		return cur, nil
	}
	return b.resolveDefaultIndexLockedThread(api), nil
}

func (b *unixBassAPI) FreeDevice(device int) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	api := b.api
	if api == nil {
		return
	}
	if device >= 0 {
		_ = C.mf_bass_set_dev(api, C.MF_DWORD(device))
	}
	_ = C.mf_bass_free(api)
}

func (b *unixBassAPI) SetDevice(device int) error {
	if device < 0 {
		return &bassError{op: "BASS_SetDevice", code: bassErrDevice}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	api := b.api
	if api == nil {
		return errBassUnavailable
	}
	if C.mf_bass_set_dev(api, C.MF_DWORD(device)) == 0 {
		return &bassError{op: "BASS_SetDevice", code: int(C.mf_bass_err(api))}
	}
	return nil
}

func (b *unixBassAPI) GetDeviceInfo(device uint32) (bassDeviceInfo, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	api := b.api
	if api == nil {
		return bassDeviceInfo{}, false
	}
	var info C.MF_BASS_DEVICEINFO
	if C.mf_bass_get_dev_info(api, C.MF_DWORD(device), &info) == 0 {
		return bassDeviceInfo{}, false
	}
	var name, driver string
	if info.name != nil {
		name = C.GoString(info.name)
	}
	if info.driver != nil {
		driver = C.GoString(info.driver)
	}
	return bassDeviceInfo{
		Name:   name,
		Driver: driver,
		Flags:  uint32(info.flags),
	}, true
}

func (b *unixBassAPI) CreateFileStream(device int, path string, offset, length uint64, flags uint32) (uint32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.RLock()
	defer b.mu.RUnlock()
	api := b.api
	if api == nil {
		return 0, errBassUnavailable
	}
	if device >= 0 {
		if C.mf_bass_set_dev(api, C.MF_DWORD(device)) == 0 {
			return 0, &bassError{op: "BASS_SetDevice", code: int(C.mf_bass_err(api))}
		}
	}
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	h := C.mf_bass_stream_file(api, cPath, C.MF_QWORD(offset), C.MF_QWORD(length), C.MF_DWORD(flags))
	if h == 0 {
		return 0, &bassError{op: "BASS_StreamCreateFile", code: int(C.mf_bass_err(api))}
	}
	return uint32(h), nil
}

func (b *unixBassAPI) CreateProgressiveStream(device int, pf *progressiveFile, baseOffset uint64, flags uint32) (uint32, func(), func(), error) {
	b.mu.RLock()
	api := b.api
	b.mu.RUnlock()
	if api == nil {
		return 0, nil, nil, errBassUnavailable
	}
	if pf == nil || pf.path == "" {
		return 0, nil, nil, errBassUnavailable
	}
	total, written, eof, _, closed := pf.progress()
	if closed {
		return 0, nil, nil, errBassUnavailable
	}
	if total < 0 {
		total = 0
	}
	if written < 0 {
		written = 0
	}
	cPath := C.CString(pf.path)
	defer C.free(unsafe.Pointer(cPath))
	eofFlag := C.int(0)
	if eof {
		eofFlag = 1
	}
	prog := C.mf_bass_prog_create(cPath, C.MF_QWORD(baseOffset), C.uint64_t(written), C.uint64_t(total), eofFlag)
	if prog == nil {
		return 0, nil, nil, fmt.Errorf("open progressive file for BASS failed: %s", pf.path)
	}

	var progMu sync.Mutex
	progReleased := false
	pf.setProgressHooks(
		func(w, tot int64, isEOF bool) {
			progMu.Lock()
			if !progReleased {
				if tot < 0 {
					tot = 0
				}
				if w < 0 {
					w = 0
				}
				ef := C.int(0)
				if isEOF {
					ef = 1
				}
				C.mf_bass_prog_update(prog, C.uint64_t(w), C.uint64_t(tot), ef)
			}
			progMu.Unlock()
		},
		func() {
			progMu.Lock()
			if !progReleased {
				C.mf_bass_prog_abort(prog)
			}
			progMu.Unlock()
		},
	)

	// Re-sync after installing hooks so no write between progress() and setProgressHooks is missed.
	total2, written2, eof2, _, closed2 := pf.progress()
	if closed2 {
		pf.setProgressHooks(nil, nil)
		progMu.Lock()
		progReleased = true
		progMu.Unlock()
		C.mf_bass_prog_fail_cleanup(prog)
		return 0, nil, nil, errBassUnavailable
	}
	if total2 < 0 {
		total2 = 0
	}
	if written2 < 0 {
		written2 = 0
	}
	eofFlag2 := C.int(0)
	if eof2 {
		eofFlag2 = 1
	}
	C.mf_bass_prog_update(prog, C.uint64_t(written2), C.uint64_t(total2), eofFlag2)

	runtime.LockOSThread()
	b.mu.RLock()
	api = b.api
	if api == nil {
		b.mu.RUnlock()
		runtime.UnlockOSThread()
		pf.setProgressHooks(nil, nil)
		progMu.Lock()
		progReleased = true
		progMu.Unlock()
		C.mf_bass_prog_fail_cleanup(prog)
		return 0, nil, nil, errBassUnavailable
	}
	if device >= 0 && C.mf_bass_set_dev(api, C.MF_DWORD(device)) == 0 {
		code := int(C.mf_bass_err(api))
		b.mu.RUnlock()
		runtime.UnlockOSThread()
		pf.setProgressHooks(nil, nil)
		progMu.Lock()
		progReleased = true
		progMu.Unlock()
		C.mf_bass_prog_fail_cleanup(prog)
		return 0, nil, nil, &bassError{op: "BASS_SetDevice", code: code}
	}
	h := C.mf_bass_stream_user(api, streamFileBuffer, C.MF_DWORD(flags), unsafe.Pointer(prog))
	var errCode int
	if h == 0 {
		errCode = int(C.mf_bass_err(api))
	}
	b.mu.RUnlock()
	runtime.UnlockOSThread()

	if h == 0 {
		pf.setProgressHooks(nil, nil)
		progMu.Lock()
		progReleased = true
		progMu.Unlock()
		C.mf_bass_prog_fail_cleanup(prog)
		return 0, nil, nil, &bassError{op: "BASS_StreamCreateFileUser", code: errCode}
	}

	var abortOnce sync.Once
	abortIO := func() {
		abortOnce.Do(func() {
			progMu.Lock()
			if !progReleased {
				C.mf_bass_prog_abort(prog)
			}
			progMu.Unlock()
		})
	}
	var cleanOnce sync.Once
	cleanup := func() {
		cleanOnce.Do(func() {
			pf.setProgressHooks(nil, nil)
			progMu.Lock()
			progReleased = true
			C.mf_bass_prog_abort(prog)
			progMu.Unlock()
			C.mf_bass_prog_release(prog)
		})
	}
	return uint32(h), abortIO, cleanup, nil
}

func (b *unixBassAPI) apiPtr() (*C.mf_bass_api, error) {
	b.mu.RLock()
	api := b.api
	b.mu.RUnlock()
	if api == nil {
		return nil, errBassUnavailable
	}
	return api, nil
}

func (b *unixBassAPI) StreamFree(handle uint32) {
	if handle == 0 {
		return
	}
	api, err := b.apiPtr()
	if err != nil {
		return
	}
	_ = C.mf_bass_stream_free(api, C.MF_HSTREAM(handle))
}

func (b *unixBassAPI) ChannelPlay(handle uint32, restart bool) error {
	api, err := b.apiPtr()
	if err != nil {
		return err
	}
	r := C.int(0)
	if restart {
		r = 1
	}
	if C.mf_bass_play(api, C.MF_DWORD(handle), r) == 0 {
		return &bassError{op: "BASS_ChannelPlay", code: int(C.mf_bass_err(api))}
	}
	return nil
}

func (b *unixBassAPI) ChannelPause(handle uint32) error {
	api, err := b.apiPtr()
	if err != nil {
		return err
	}
	if C.mf_bass_pause(api, C.MF_DWORD(handle)) == 0 {
		return &bassError{op: "BASS_ChannelPause", code: int(C.mf_bass_err(api))}
	}
	return nil
}

func (b *unixBassAPI) ChannelStop(handle uint32) error {
	api, err := b.apiPtr()
	if err != nil {
		return err
	}
	if C.mf_bass_stop(api, C.MF_DWORD(handle)) == 0 {
		return &bassError{op: "BASS_ChannelStop", code: int(C.mf_bass_err(api))}
	}
	return nil
}

func (b *unixBassAPI) ChannelIsActive(handle uint32) uint32 {
	api, err := b.apiPtr()
	if err != nil {
		return bassActiveStopped
	}
	return uint32(C.mf_bass_active(api, C.MF_DWORD(handle)))
}

func (b *unixBassAPI) ChannelGetInfo(handle uint32) (bassChannelInfo, error) {
	api, err := b.apiPtr()
	if err != nil {
		return bassChannelInfo{}, err
	}
	var ci C.MF_BASS_CHANNELINFO
	if C.mf_bass_get_info(api, C.MF_DWORD(handle), &ci) == 0 {
		return bassChannelInfo{}, &bassError{op: "BASS_ChannelGetInfo", code: int(C.mf_bass_err(api))}
	}
	return bassChannelInfo{
		Freq:    uint32(ci.freq),
		Chans:   uint32(ci.chans),
		Flags:   uint32(ci.flags),
		CType:   uint32(ci.ctype),
		OrigRes: uint32(ci.origres),
	}, nil
}

func (b *unixBassAPI) ChannelGetLength(handle uint32) (uint64, error) {
	api, err := b.apiPtr()
	if err != nil {
		return 0, err
	}
	v := uint64(C.mf_bass_get_len(api, C.MF_DWORD(handle), bassPosByte))
	if v == ^uint64(0) {
		return 0, &bassError{op: "BASS_ChannelGetLength", code: int(C.mf_bass_err(api))}
	}
	return v, nil
}

func (b *unixBassAPI) ChannelGetPosition(handle uint32) (uint64, error) {
	api, err := b.apiPtr()
	if err != nil {
		return 0, err
	}
	v := uint64(C.mf_bass_get_pos(api, C.MF_DWORD(handle), bassPosByte))
	if v == ^uint64(0) {
		return 0, &bassError{op: "BASS_ChannelGetPosition", code: int(C.mf_bass_err(api))}
	}
	return v, nil
}

func (b *unixBassAPI) ChannelSetPosition(handle uint32, pos uint64, mode uint32) error {
	api, err := b.apiPtr()
	if err != nil {
		return err
	}
	if C.mf_bass_set_pos(api, C.MF_DWORD(handle), C.MF_QWORD(pos), C.MF_DWORD(mode)) == 0 {
		return &bassError{op: "BASS_ChannelSetPosition", code: int(C.mf_bass_err(api))}
	}
	return nil
}

func (b *unixBassAPI) ChannelBytes2Seconds(handle uint32, pos uint64) float64 {
	api, err := b.apiPtr()
	if err != nil {
		return -1
	}
	return float64(C.mf_bass_b2s(api, C.MF_DWORD(handle), C.MF_QWORD(pos)))
}

func (b *unixBassAPI) ChannelSeconds2Bytes(handle uint32, sec float64) uint64 {
	api, err := b.apiPtr()
	if err != nil {
		return ^uint64(0)
	}
	return uint64(C.mf_bass_s2b(api, C.MF_DWORD(handle), C.double(sec)))
}

func (b *unixBassAPI) ChannelSetAttribute(handle uint32, attrib uint32, val float32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	api, err := b.apiPtr()
	if err != nil {
		return err
	}
	if C.mf_bass_set_attr(api, C.MF_DWORD(handle), C.MF_DWORD(attrib), C.float(val)) == 0 {
		return &bassError{op: "BASS_ChannelSetAttribute", code: int(C.mf_bass_err(api))}
	}
	return nil
}

func (b *unixBassAPI) ChannelGetAttribute(handle uint32, attrib uint32) (float32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	api, err := b.apiPtr()
	if err != nil {
		return 0, err
	}
	var val C.float
	if C.mf_bass_get_attr(api, C.MF_DWORD(handle), C.MF_DWORD(attrib), &val) == 0 {
		return 0, &bassError{op: "BASS_ChannelGetAttribute", code: int(C.mf_bass_err(api))}
	}
	return float32(val), nil
}

func (b *unixBassAPI) ChannelSetDevice(handle uint32, device uint32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	api, err := b.apiPtr()
	if err != nil {
		return err
	}
	if C.mf_bass_set_ch_dev(api, C.MF_DWORD(handle), C.MF_DWORD(device)) == 0 {
		return &bassError{op: "BASS_ChannelSetDevice", code: int(C.mf_bass_err(api))}
	}
	return nil
}

func (b *unixBassAPI) ChannelGetData(handle uint32, dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	api, err := b.apiPtr()
	if err != nil {
		return 0, err
	}
	n := uint32(C.mf_bass_get_data(api, C.MF_DWORD(handle), unsafe.Pointer(&dst[0]), C.MF_DWORD(len(dst))))
	if n == ^uint32(0) {
		return 0, &bassError{op: "BASS_ChannelGetData", code: int(C.mf_bass_err(api))}
	}
	return int(n), nil
}

func (b *unixBassAPI) AttachLoudness(handle uint32, enabled bool, linearGain float64) (func(bool, float64), func()) {
	api, err := b.apiPtr()
	if err != nil || handle == 0 {
		return func(bool, float64) {}, func() {}
	}
	en := C.int(0)
	if enabled {
		en = 1
	}
	st := C.mf_bass_loud_create(en, C.float(linearGain))
	if st == nil {
		return func(bool, float64) {}, func() {}
	}
	dsp := C.mf_bass_set_loud_dsp(api, C.MF_DWORD(handle), st)
	if dsp == 0 {
		C.mf_bass_loud_release(st)
		return func(bool, float64) {}, func() {}
	}
	var mu sync.Mutex
	detached := false
	update := func(e bool, g float64) {
		mu.Lock()
		if !detached {
			ei := C.int(0)
			if e {
				ei = 1
			}
			C.mf_bass_loud_update(st, ei, C.float(g))
		}
		mu.Unlock()
	}
	detach := func() {
		mu.Lock()
		if !detached {
			detached = true
			_ = C.mf_bass_remove_dsp(api, C.MF_DWORD(handle), dsp)
			// Only safe to release after RemoveDSP guarantees callback will not run again.
			C.mf_bass_loud_release(st)
		}
		mu.Unlock()
	}
	return update, detach
}

func (b *unixBassAPI) SetSyncCallbacks(handle uint32, onEnd func(), onDevFail func()) func() {
	api, err := b.apiPtr()
	if err != nil || handle == 0 {
		return func() {}
	}
	ensureBassEventPump()
	tok := bassEvtNextTok.Add(1)
	bassEvtMu.Lock()
	bassEvtMap[tok] = bassEventHandlers{onEnd: onEnd, onDevFail: onDevFail}
	bassEvtMu.Unlock()

	var endSync, failSync C.MF_HSYNC
	if onEnd != nil {
		endSync = C.mf_bass_set_sync_end(api, C.MF_DWORD(handle), C.uint64_t(tok))
	}
	if onDevFail != nil {
		failSync = C.mf_bass_set_sync_devfail(api, C.MF_DWORD(handle), C.uint64_t(tok))
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if endSync != 0 {
				_ = C.mf_bass_remove_sync(api, C.MF_DWORD(handle), endSync)
			}
			if failSync != 0 {
				_ = C.mf_bass_remove_sync(api, C.MF_DWORD(handle), failSync)
			}
			bassEvtMu.Lock()
			delete(bassEvtMap, tok)
			bassEvtMu.Unlock()
		})
	}
}
