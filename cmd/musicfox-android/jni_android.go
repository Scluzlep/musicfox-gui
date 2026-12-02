//go:build android

package main

/*
#cgo LDFLAGS: -llog
#include <jni.h>
#include <stdlib.h>
#include <android/log.h>

static JavaVM *mf_jvm = NULL;
static jclass mf_bridge_cls = NULL;

static jmethodID mf_mid_updateMedia = NULL;
static jmethodID mf_mid_stopService = NULL;
static jmethodID mf_mid_updateOverlayLyric = NULL;
static jmethodID mf_mid_hasOverlayPermission = NULL;
static jmethodID mf_mid_requestOverlayPermission = NULL;
static jmethodID mf_mid_installApk = NULL;
static jmethodID mf_mid_openUrl = NULL;
static jmethodID mf_mid_isDarkMode = NULL;
static jmethodID mf_mid_syncSystemBars = NULL;

static void mf_log_err(const char *msg) {
	__android_log_write(ANDROID_LOG_ERROR, "MusicFoxGo", msg);
}

static jmethodID mf_get_static_mid(JNIEnv *env, const char *name, const char *sig) {
	jmethodID mid = (*env)->GetStaticMethodID(env, mf_bridge_cls, name, sig);
	if ((*env)->ExceptionCheck(env) || !mid) {
		if ((*env)->ExceptionCheck(env)) {
			(*env)->ExceptionDescribe(env);
			(*env)->ExceptionClear(env);
		}
		return NULL;
	}
	return mid;
}

static int mf_jni_init_bridge(JNIEnv *env, jclass bridgeCls) {
	if ((*env)->GetJavaVM(env, &mf_jvm) != 0 || !mf_jvm) {
		mf_log_err("GetJavaVM failed");
		return 0;
	}
	if (mf_bridge_cls) {
		(*env)->DeleteGlobalRef(env, mf_bridge_cls);
		mf_bridge_cls = NULL;
	}
	mf_bridge_cls = (jclass)(*env)->NewGlobalRef(env, bridgeCls);
	if (!mf_bridge_cls) {
		mf_log_err("NewGlobalRef(bridgeCls) failed");
		return 0;
	}
	if (!(mf_mid_updateMedia = mf_get_static_mid(env, "updateMedia",
		"(JLjava/lang/String;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;ZJJ)V"))) return 0;
	if (!(mf_mid_stopService = mf_get_static_mid(env, "stopService", "()V"))) return 0;
	if (!(mf_mid_updateOverlayLyric = mf_get_static_mid(env, "updateOverlayLyric",
		"(ZZZZLjava/lang/String;Ljava/lang/String;DFLjava/lang/String;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;Z)V"))) return 0;
	if (!(mf_mid_hasOverlayPermission = mf_get_static_mid(env, "hasOverlayPermission", "()Z"))) return 0;
	if (!(mf_mid_requestOverlayPermission = mf_get_static_mid(env, "requestOverlayPermission", "()V"))) return 0;
	if (!(mf_mid_installApk = mf_get_static_mid(env, "installApk", "(Ljava/lang/String;)Z"))) return 0;
	if (!(mf_mid_openUrl = mf_get_static_mid(env, "openUrl", "(Ljava/lang/String;)Z"))) return 0;
	if (!(mf_mid_isDarkMode = mf_get_static_mid(env, "isDarkMode", "()Z"))) return 0;
	if (!(mf_mid_syncSystemBars = mf_get_static_mid(env, "syncSystemBars", "(Z)V"))) return 0;
	return 1;
}

static JNIEnv *mf_jni_attach(int *attached) {
	*attached = 0;
	if (!mf_jvm || !mf_bridge_cls) return NULL;
	JNIEnv *env = NULL;
	jint rc = (*mf_jvm)->GetEnv(mf_jvm, (void **)&env, JNI_VERSION_1_6);
	if (rc == JNI_EDETACHED) {
		if ((*mf_jvm)->AttachCurrentThread(mf_jvm, &env, NULL) != 0) {
			return NULL;
		}
		*attached = 1;
	} else if (rc != JNI_OK) {
		return NULL;
	}
	return env;
}

static void mf_jni_detach(int attached) {
	if (attached && mf_jvm) {
		(*mf_jvm)->DetachCurrentThread(mf_jvm);
	}
}

static void mf_clear_exc(JNIEnv *env) {
	if ((*env)->ExceptionCheck(env)) {
		(*env)->ExceptionClear(env);
	}
}

static jstring mf_new_jstring_u16(JNIEnv *env, const uint16_t *u16, int len) {
	jstring js = NULL;
	if (!u16 || len <= 0) {
		jchar empty = 0;
		js = (*env)->NewString(env, &empty, 0);
	} else {
		js = (*env)->NewString(env, (const jchar *)u16, (jsize)len);
	}
	if ((*env)->ExceptionCheck(env)) {
		(*env)->ExceptionClear(env);
		return NULL;
	}
	return js;
}

static void mf_call_update_media(
	int64_t trackId,
	const uint16_t *title, int titleLen,
	const uint16_t *artist, int artistLen,
	const uint16_t *album, int albumLen,
	const uint16_t *pic, int picLen,
	int playing, int64_t posMs, int64_t durMs
) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mf_mid_updateMedia) return;
	if ((*env)->PushLocalFrame(env, 16) == 0) {
		jstring jTitle = mf_new_jstring_u16(env, title, titleLen);
		jstring jArtist = mf_new_jstring_u16(env, artist, artistLen);
		jstring jAlbum = mf_new_jstring_u16(env, album, albumLen);
		jstring jPic = mf_new_jstring_u16(env, pic, picLen);
		if (jTitle && jArtist && jAlbum && jPic) {
			(*env)->CallStaticVoidMethod(env, mf_bridge_cls, mf_mid_updateMedia,
				(jlong)trackId, jTitle, jArtist, jAlbum, jPic,
				playing ? JNI_TRUE : JNI_FALSE, (jlong)posMs, (jlong)durMs);
			mf_clear_exc(env);
		}
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
}

static void mf_call_stop_service(void) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mf_mid_stopService) return;
	if ((*env)->PushLocalFrame(env, 8) == 0) {
		(*env)->CallStaticVoidMethod(env, mf_bridge_cls, mf_mid_stopService);
		mf_clear_exc(env);
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
}

static void mf_call_update_overlay(
	int enabled, int locked, int doubleLine, int playing,
	const uint16_t *l1, int l1Len,
	const uint16_t *l2, int l2Len,
	double sweep, float fontSize,
	const uint16_t *hi, int hiLen,
	const uint16_t *norm, int normLen,
	const uint16_t *sub, int subLen,
	const uint16_t *out, int outLen,
	int outlineEnabled
) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mf_mid_updateOverlayLyric) return;
	if ((*env)->PushLocalFrame(env, 16) == 0) {
		jstring j1 = mf_new_jstring_u16(env, l1, l1Len);
		jstring j2 = mf_new_jstring_u16(env, l2, l2Len);
		jstring jhi = mf_new_jstring_u16(env, hi, hiLen);
		jstring jno = mf_new_jstring_u16(env, norm, normLen);
		jstring jsu = mf_new_jstring_u16(env, sub, subLen);
		jstring jou = mf_new_jstring_u16(env, out, outLen);
		if (j1 && j2 && jhi && jno && jsu && jou) {
			(*env)->CallStaticVoidMethod(env, mf_bridge_cls, mf_mid_updateOverlayLyric,
				enabled ? JNI_TRUE : JNI_FALSE,
				locked ? JNI_TRUE : JNI_FALSE,
				doubleLine ? JNI_TRUE : JNI_FALSE,
				playing ? JNI_TRUE : JNI_FALSE,
				j1, j2, (jdouble)sweep, (jfloat)fontSize, jhi, jno, jsu, jou,
				outlineEnabled ? JNI_TRUE : JNI_FALSE);
			mf_clear_exc(env);
		}
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
}

static int mf_call_has_overlay_perm(void) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mf_mid_hasOverlayPermission) return 0;
	int res = 0;
	if ((*env)->PushLocalFrame(env, 8) == 0) {
		jboolean ok = (*env)->CallStaticBooleanMethod(env, mf_bridge_cls, mf_mid_hasOverlayPermission);
		mf_clear_exc(env);
		res = (ok == JNI_TRUE) ? 1 : 0;
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
	return res;
}

static void mf_call_req_overlay_perm(void) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mf_mid_requestOverlayPermission) return;
	if ((*env)->PushLocalFrame(env, 8) == 0) {
		(*env)->CallStaticVoidMethod(env, mf_bridge_cls, mf_mid_requestOverlayPermission);
		mf_clear_exc(env);
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
}

static int mf_call_bool_str(jmethodID mid, const uint16_t *u16, int len) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mid) return 0;
	int res = 0;
	if ((*env)->PushLocalFrame(env, 8) == 0) {
		jstring js = mf_new_jstring_u16(env, u16, len);
		jboolean ok = (*env)->CallStaticBooleanMethod(env, mf_bridge_cls, mid, js);
		mf_clear_exc(env);
		res = (ok == JNI_TRUE) ? 1 : 0;
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
	return res;
}

static int mf_call_install_apk(const uint16_t *u16, int len) {
	return mf_call_bool_str(mf_mid_installApk, u16, len);
}

static int mf_call_open_url(const uint16_t *u16, int len) {
	return mf_call_bool_str(mf_mid_openUrl, u16, len);
}

static int mf_call_is_dark_mode(void) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mf_mid_isDarkMode) return 0;
	int res = 0;
	if ((*env)->PushLocalFrame(env, 8) == 0) {
		jboolean ok = (*env)->CallStaticBooleanMethod(env, mf_bridge_cls, mf_mid_isDarkMode);
		mf_clear_exc(env);
		res = (ok == JNI_TRUE) ? 1 : 0;
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
	return res;
}

static void mf_call_sync_system_bars(int lightIcons) {
	int att = 0;
	JNIEnv *env = mf_jni_attach(&att);
	if (!env || !mf_mid_syncSystemBars) return;
	if ((*env)->PushLocalFrame(env, 8) == 0) {
		(*env)->CallStaticVoidMethod(env, mf_bridge_cls, mf_mid_syncSystemBars,
			lightIcons ? JNI_TRUE : JNI_FALSE);
		mf_clear_exc(env);
		(*env)->PopLocalFrame(env, NULL);
	}
	mf_jni_detach(att);
}

static jint mf_js_len(JNIEnv *env, jstring s) {
	return s ? (*env)->GetStringLength(env, s) : 0;
}

static const jchar *mf_js_chars(JNIEnv *env, jstring s) {
	return s ? (*env)->GetStringChars(env, s, NULL) : NULL;
}

static void mf_js_release(JNIEnv *env, jstring s, const jchar *p) {
	if (s && p) {
		(*env)->ReleaseStringChars(env, s, p);
	}
}

static jsize mf_arr_len(JNIEnv *env, jobjectArray arr) {
	return arr ? (*env)->GetArrayLength(env, arr) : 0;
}

static jstring mf_arr_elem(JNIEnv *env, jobjectArray arr, jsize idx) {
	return (jstring)(*env)->GetObjectArrayElement(env, arr, idx);
}

static void mf_delete_local_ref(JNIEnv *env, jobject obj) {
	if (obj) (*env)->DeleteLocalRef(env, obj);
}
*/
import "C"

import (
	"fmt"
	"runtime"
	"sync"
	"unicode/utf16"
	"unsafe"
)

type androidInitData struct {
	filesDir   string
	cacheDir   string
	abis       []string
	sampleRate int
}

var (
	initOnce sync.Once
	initCh   = make(chan androidInitData, 1)
)

func goStringFromJString(env *C.JNIEnv, s C.jstring) string {
	if s == 0 {
		return ""
	}
	n := int(C.mf_js_len(env, s))
	if n <= 0 {
		return ""
	}
	chars := C.mf_js_chars(env, s)
	if chars == nil {
		return ""
	}
	defer C.mf_js_release(env, s, chars)
	u16 := unsafe.Slice((*uint16)(unsafe.Pointer(chars)), n)
	return string(utf16.Decode(u16))
}

func u16Args(s string) (*C.uint16_t, C.int, []uint16) {
	if s == "" {
		return nil, 0, nil
	}
	u16 := utf16.Encode([]rune(s))
	if len(u16) == 0 {
		return nil, 0, nil
	}
	return (*C.uint16_t)(unsafe.Pointer(&u16[0])), C.int(len(u16)), u16
}

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

//export Java_com_scluzlep_musicfox_MusicFoxBridge_nativeInit
func Java_com_scluzlep_musicfox_MusicFoxBridge_nativeInit(
	env *C.JNIEnv,
	cls C.jclass,
	appCtx C.jobject,
	bridgeCls C.jclass,
	jFiles C.jstring,
	jCache C.jstring,
	jAbis C.jobjectArray,
	jSampleRate C.jint,
) {
	_ = cls
	_ = appCtx
	if C.mf_jni_init_bridge(env, bridgeCls) == 0 {
		initOnce.Do(func() {
			initCh <- androidInitData{}
			close(initCh)
		})
		return
	}
	filesDir := goStringFromJString(env, jFiles)
	cacheDir := goStringFromJString(env, jCache)
	nABIs := int(C.mf_arr_len(env, jAbis))
	abis := make([]string, 0, nABIs)
	for i := 0; i < nABIs; i++ {
		elem := C.mf_arr_elem(env, jAbis, C.jsize(i))
		if elem != 0 {
			if s := goStringFromJString(env, elem); s != "" {
				abis = append(abis, s)
			}
			C.mf_delete_local_ref(env, C.jobject(elem))
		}
	}
	initOnce.Do(func() {
		initCh <- androidInitData{
			filesDir:   filesDir,
			cacheDir:   cacheDir,
			abis:       abis,
			sampleRate: int(jSampleRate),
		}
		close(initCh)
	})
}

//export Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnPlay
func Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnPlay(env *C.JNIEnv, cls C.jclass) {
	_ = env
	_ = cls
	dispatchCoreAction("play")
}

//export Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnPause
func Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnPause(env *C.JNIEnv, cls C.jclass) {
	_ = env
	_ = cls
	dispatchCoreAction("pause")
}

//export Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnToggle
func Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnToggle(env *C.JNIEnv, cls C.jclass) {
	_ = env
	_ = cls
	dispatchCoreAction("toggle")
}

//export Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnNext
func Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnNext(env *C.JNIEnv, cls C.jclass) {
	_ = env
	_ = cls
	dispatchCoreAction("next")
}

//export Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnPrev
func Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnPrev(env *C.JNIEnv, cls C.jclass) {
	_ = env
	_ = cls
	dispatchCoreAction("prev")
}

//export Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnSeek
func Java_com_scluzlep_musicfox_MusicFoxBridge_nativeOnSeek(env *C.JNIEnv, cls C.jclass, posMs C.jlong) {
	_ = env
	_ = cls
	dispatchCoreSeek(int64(posMs))
}

func jniUpdateMedia(trackID int64, title, artist, album, picURL string, playing bool, posMs, durMs int64) {
	tp, tl, tb := u16Args(title)
	ap, al, ab := u16Args(artist)
	bp, bl, bb := u16Args(album)
	pp, pl, pb := u16Args(picURL)
	C.mf_call_update_media(C.int64_t(trackID), tp, tl, ap, al, bp, bl, pp, pl, cBool(playing), C.int64_t(posMs), C.int64_t(durMs))
	runtime.KeepAlive(tb)
	runtime.KeepAlive(ab)
	runtime.KeepAlive(bb)
	runtime.KeepAlive(pb)
}

func jniStopService() {
	C.mf_call_stop_service()
}

func jniUpdateOverlayLyric(
	enabled, locked, doubleLine, playing bool,
	line1, line2 string,
	sweep float64, fontSize float32,
	hiHex, normHex, subHex, outHex string,
	outlineEnabled bool,
) {
	p1, l1, b1 := u16Args(line1)
	p2, l2, b2 := u16Args(line2)
	ph, lh, bh := u16Args(hiHex)
	pn, ln, bn := u16Args(normHex)
	ps, ls, bs := u16Args(subHex)
	po, lo, bo := u16Args(outHex)
	C.mf_call_update_overlay(
		cBool(enabled), cBool(locked), cBool(doubleLine), cBool(playing),
		p1, l1, p2, l2,
		C.double(sweep), C.float(fontSize),
		ph, lh, pn, ln, ps, ls, po, lo,
		cBool(outlineEnabled),
	)
	runtime.KeepAlive(b1)
	runtime.KeepAlive(b2)
	runtime.KeepAlive(bh)
	runtime.KeepAlive(bn)
	runtime.KeepAlive(bs)
	runtime.KeepAlive(bo)
}

func jniHasOverlayPermission() bool {
	return C.mf_call_has_overlay_perm() != 0
}

func jniRequestOverlayPermission() {
	C.mf_call_req_overlay_perm()
}

func jniInstallAPK(path string) error {
	p, n, b := u16Args(path)
	ok := C.mf_call_install_apk(p, n)
	runtime.KeepAlive(b)
	if ok == 0 {
		return fmt.Errorf("未授予安装未知应用权限或无法打开安装器，请在系统设置授权后重试")
	}
	return nil
}

func jniOpenURL(rawURL string) error {
	p, n, b := u16Args(rawURL)
	ok := C.mf_call_open_url(p, n)
	runtime.KeepAlive(b)
	if ok == 0 {
		return fmt.Errorf("无法打开链接: %s", rawURL)
	}
	return nil
}

func jniIsDarkMode() bool {
	return C.mf_call_is_dark_mode() != 0
}

func jniSyncSystemBars(lightIcons bool) {
	C.mf_call_sync_system_bars(cBool(lightIcons))
}
