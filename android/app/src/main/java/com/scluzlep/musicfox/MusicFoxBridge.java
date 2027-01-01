package com.scluzlep.musicfox;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.res.Configuration;
import android.graphics.Color;
import android.media.AudioManager;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.view.Window;

import androidx.core.content.ContextCompat;
import androidx.core.content.FileProvider;
import androidx.core.view.WindowInsetsControllerCompat;

import org.gioui.Gio;

import java.io.File;
import java.lang.ref.WeakReference;

public final class MusicFoxBridge {
    private static final Object INIT_LOCK = new Object();
    private static volatile boolean initialized = false;
    private static volatile Context appContext;
    private static volatile WeakReference<Activity> activityRef = new WeakReference<>(null);
    private static final Handler MAIN_HANDLER = new Handler(Looper.getMainLooper());
    private static volatile boolean serviceRunning = false;
    private static volatile boolean serviceStarting = false;
    private static volatile Boolean lastLightIcons = null;

    private MusicFoxBridge() {}

    public static void ensureInit(Context ctx) {
        if (ctx == null) {
            return;
        }
        Context app = ctx.getApplicationContext();
        synchronized (INIT_LOCK) {
            if (initialized) {
                return;
            }
            appContext = app;
            try {
                System.loadLibrary("bass");
                try {
                    System.loadLibrary("bassflac");
                } catch (Throwable ignored) {
                }
            } catch (Throwable ignored) {
            }
            Gio.init(app);
            int sampleRate = queryNativeOutputSampleRate(app);
            nativeInit(
                app,
                MusicFoxBridge.class,
                app.getFilesDir().getAbsolutePath(),
                app.getCacheDir().getAbsolutePath(),
                Build.SUPPORTED_ABIS != null ? Build.SUPPORTED_ABIS : new String[0],
                sampleRate
            );
            initialized = true;
        }
    }

    private static int queryNativeOutputSampleRate(Context app) {
        if (app == null) {
            return 48000;
        }
        try {
            AudioManager am = (AudioManager) app.getSystemService(Context.AUDIO_SERVICE);
            if (am != null) {
                String raw = am.getProperty(AudioManager.PROPERTY_OUTPUT_SAMPLE_RATE);
                if (raw != null && !raw.trim().isEmpty()) {
                    int hz = Integer.parseInt(raw.trim());
                    if (hz >= 44100 && hz <= 96000) {
                        return hz;
                    }
                    if (hz > 0) {
                        return Math.max(44100, Math.min(96000, hz));
                    }
                }
            }
        } catch (Throwable ignored) {
        }
        return 48000;
    }

    public static void setActivity(Activity act) {
        activityRef = new WeakReference<>(act);
        Boolean li = lastLightIcons;
        if (act != null && li != null) {
            final boolean light = li;
            MAIN_HANDLER.post(() -> applySystemBars(activityRef.get(), light));
        }
    }

    public static void clearActivity(Activity act) {
        Activity cur = activityRef.get();
        if (cur == act) {
            activityRef = new WeakReference<>(null);
        }
    }

    static void setServiceRunning(boolean running) {
        serviceRunning = running;
        serviceStarting = false;
    }

    public static void updateMedia(
        long trackId,
        String title,
        String artist,
        String album,
        String picUrl,
        boolean playing,
        long posMs,
        long durMs
    ) {
        Context ctx = appContext;
        if (ctx == null) {
            return;
        }
        MusicFoxPlaybackService.updateState(trackId, title, artist, album, picUrl, playing, posMs, durMs);
        if ((playing || (trackId > 0 && activityRef.get() != null)) && !serviceRunning && !serviceStarting) {
            serviceStarting = true;
            MAIN_HANDLER.post(() -> {
                if (!serviceRunning && serviceStarting) {
                    Intent svc = new Intent(ctx, MusicFoxPlaybackService.class);
                    svc.setAction(MusicFoxPlaybackService.ACTION_SYNC);
                    try {
                        ContextCompat.startForegroundService(ctx, svc);
                    } catch (Throwable ignored) {
                        serviceStarting = false;
                    }
                }
            });
        }
    }

    public static void stopService() {
        Context ctx = appContext;
        if (ctx == null) {
            return;
        }
        serviceStarting = false;
        MAIN_HANDLER.post(() -> {
            serviceRunning = false;
            serviceStarting = false;
            try {
                ctx.stopService(new Intent(ctx, MusicFoxPlaybackService.class));
            } catch (Throwable ignored) {
            }
        });
    }

    public static void updateOverlayLyric(
        boolean enabled,
        boolean locked,
        boolean doubleLine,
        boolean playing,
        String line1,
        String line2,
        double sweepRatio,
        float fontSize,
        String highlightHex,
        String normalHex,
        String subHex,
        String outlineHex,
        boolean outlineEnabled
    ) {
        Context ctx = appContext;
        if (ctx == null) {
            return;
        }
        MAIN_HANDLER.post(() -> LyricOverlayManager.getInstance(ctx).update(
            enabled,
            locked,
            doubleLine,
            playing,
            line1,
            line2,
            sweepRatio,
            fontSize,
            highlightHex,
            normalHex,
            subHex,
            outlineHex,
            outlineEnabled
        ));
    }

    public static boolean hasOverlayPermission() {
        Context ctx = appContext;
        return ctx != null && Settings.canDrawOverlays(ctx);
    }

    public static void requestOverlayPermission() {
        Context ctx = appContext;
        if (ctx == null) {
            return;
        }
        MAIN_HANDLER.post(() -> {
            Intent intent = new Intent(
                Settings.ACTION_MANAGE_OVERLAY_PERMISSION,
                Uri.parse("package:" + ctx.getPackageName())
            );
            Activity act = activityRef.get();
            try {
                if (act != null && !act.isFinishing() && !act.isDestroyed()) {
                    act.startActivity(intent);
                } else {
                    intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
                    ctx.startActivity(intent);
                }
            } catch (Throwable ignored) {
                try {
                    Intent fallback = new Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION);
                    fallback.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
                    ctx.startActivity(fallback);
                } catch (Throwable ignored2) {
                }
            }
        });
    }

    public static boolean installApk(String apkPath) {
        Context ctx = appContext;
        if (ctx == null || apkPath == null || apkPath.isEmpty()) {
            return false;
        }
        File file = new File(apkPath);
        if (!file.isFile()) {
            return false;
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !ctx.getPackageManager().canRequestPackageInstalls()) {
            MAIN_HANDLER.post(() -> {
                Intent perm = new Intent(
                    Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                    Uri.parse("package:" + ctx.getPackageName())
                );
                perm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
                try {
                    ctx.startActivity(perm);
                } catch (Throwable ignored) {
                }
            });
            return false;
        }
        try {
            Uri contentUri = FileProvider.getUriForFile(ctx, ctx.getPackageName() + ".fileprovider", file);
            Intent install = new Intent(Intent.ACTION_VIEW);
            install.setDataAndType(contentUri, "application/vnd.android.package-archive");
            install.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_GRANT_READ_URI_PERMISSION);
            ctx.startActivity(install);
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    public static boolean openUrl(String url) {
        Context ctx = appContext;
        if (ctx == null || url == null || url.isEmpty()) {
            return false;
        }
        Uri uri = Uri.parse(url);
        String scheme = uri.getScheme();
        if (!"http".equalsIgnoreCase(scheme) && !"https".equalsIgnoreCase(scheme)) {
            return false;
        }
        Intent intent = new Intent(Intent.ACTION_VIEW, uri);
        intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        try {
            ctx.startActivity(intent);
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    public static boolean isDarkMode() {
        Context ctx = appContext;
        if (ctx == null) {
            return false;
        }
        int night = ctx.getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK;
        return night == Configuration.UI_MODE_NIGHT_YES;
    }

    private static void applySystemBars(Activity cur, boolean lightIcons) {
        if (cur == null || cur.isFinishing()) {
            return;
        }
        Window w = cur.getWindow();
        if (w == null) {
            return;
        }
        w.setStatusBarColor(Color.TRANSPARENT);
        w.setNavigationBarColor(Color.TRANSPARENT);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            w.setNavigationBarContrastEnforced(false);
        }
        WindowInsetsControllerCompat ctrl = new WindowInsetsControllerCompat(w, w.getDecorView());
        ctrl.setAppearanceLightStatusBars(!lightIcons);
        ctrl.setAppearanceLightNavigationBars(!lightIcons);
    }

    public static void syncSystemBars(boolean lightIcons) {
        lastLightIcons = lightIcons;
        Activity act = activityRef.get();
        if (act == null || act.isFinishing()) {
            return;
        }
        MAIN_HANDLER.post(() -> applySystemBars(activityRef.get(), lightIcons));
    }

    private static native void nativeInit(
        Context appContext,
        Class<?> bridgeClass,
        String filesDir,
        String cacheDir,
        String[] supportedAbis,
        int sampleRate
    );

    public static native void nativeOnPlay();
    public static native void nativeOnPause();
    public static native void nativeOnToggle();
    public static native void nativeOnNext();
    public static native void nativeOnPrev();
    public static native void nativeOnSeek(long posMs);
}
