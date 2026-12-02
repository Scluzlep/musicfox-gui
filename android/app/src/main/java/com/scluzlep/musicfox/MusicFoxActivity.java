package com.scluzlep.musicfox;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.Configuration;
import android.graphics.Color;
import android.os.Build;
import android.os.Bundle;
import android.view.Window;
import android.view.WindowManager;
import android.widget.FrameLayout;

import androidx.core.view.WindowCompat;

import org.gioui.GioView;

public final class MusicFoxActivity extends Activity {
    private static final int REQ_NOTIFICATIONS = 1001;
    private GioView view;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        Window w = getWindow();
        WindowCompat.setDecorFitsSystemWindows(w, false);
        w.setStatusBarColor(Color.TRANSPARENT);
        w.setNavigationBarColor(Color.TRANSPARENT);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            w.setNavigationBarContrastEnforced(false);
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            WindowManager.LayoutParams lp = w.getAttributes();
            lp.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
            w.setAttributes(lp);
        }

        MusicFoxBridge.ensureInit(this);
        MusicFoxBridge.setActivity(this);

        FrameLayout layer = new FrameLayout(this);
        view = new GioView(this);
        view.setLayoutParams(new FrameLayout.LayoutParams(
            FrameLayout.LayoutParams.MATCH_PARENT,
            FrameLayout.LayoutParams.MATCH_PARENT
        ));
        view.setFocusable(true);
        view.setFocusableInTouchMode(true);

        layer.addView(view);
        setContentView(layer);
        onNewIntent(getIntent());

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, REQ_NOTIFICATIONS);
            }
        }
    }

    @Override
    protected void onStart() {
        super.onStart();
        if (view != null) {
            view.start();
        }
    }

    @Override
    protected void onStop() {
        if (view != null) {
            view.stop();
        }
        super.onStop();
    }

    @Override
    protected void onPause() {
        super.onPause();
        if (view != null) {
            view.pause();
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        MusicFoxBridge.setActivity(this);
        if (view != null) {
            view.resume();
        }
    }

    @Override
    protected void onDestroy() {
        MusicFoxBridge.clearActivity(this);
        if (view != null) {
            view.destroy();
        }
        super.onDestroy();
    }

    @Override
    public void onConfigurationChanged(Configuration newConfig) {
        super.onConfigurationChanged(newConfig);
        if (view != null) {
            view.configurationChanged();
        }
    }

    @Override
    public void onLowMemory() {
        super.onLowMemory();
        GioView.onLowMemory();
    }

    @Override
    @SuppressWarnings("deprecation")
    public void onBackPressed() {
        if (view == null || !view.backPressed()) {
            // Keep process & playback service alive in background like desktop minimize-to-tray.
            moveTaskToBack(true);
        }
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        if (view != null && intent != null) {
            view.onIntentEvent(intent);
        }
    }
}
