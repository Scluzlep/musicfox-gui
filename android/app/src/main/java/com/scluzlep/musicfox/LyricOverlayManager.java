package com.scluzlep.musicfox;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.graphics.PixelFormat;
import android.graphics.Typeface;
import android.provider.Settings;
import android.util.DisplayMetrics;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.WindowManager;

public final class LyricOverlayManager {
    private static LyricOverlayManager instance;
    private final Context appCtx;
    private final WindowManager wm;
    private OverlayView view;
    private WindowManager.LayoutParams lp;
    private boolean attached = false;

    private boolean enabled;
    private boolean locked = true;
    private boolean doubleLine = true;
    private boolean playing;
    private String line1 = "";
    private String line2 = "";
    private double sweepRatio;
    private float fontSize = 26f;
    private int hiColor = Color.rgb(56, 189, 248);
    private int normColor = Color.rgb(248, 250, 252);
    private int subColor = Color.rgb(203, 213, 225);
    private int outColor = Color.rgb(8, 12, 20);
    private boolean outlineEnabled = true;

    private int savedX = -1;
    private int savedY = -1;

    private LyricOverlayManager(Context ctx) {
        this.appCtx = ctx.getApplicationContext();
        this.wm = (WindowManager) appCtx.getSystemService(Context.WINDOW_SERVICE);
    }

    public static synchronized LyricOverlayManager getInstance(Context ctx) {
        if (instance == null) {
            instance = new LyricOverlayManager(ctx);
        }
        return instance;
    }

    public void update(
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
        this.enabled = enabled;
        this.locked = locked;
        this.doubleLine = doubleLine;
        this.playing = playing;
        this.line1 = line1 != null ? line1 : "";
        this.line2 = line2 != null ? line2 : "";
        this.sweepRatio = Math.max(0.0, Math.min(1.0, sweepRatio));
        this.fontSize = fontSize > 10f ? fontSize : 26f;
        this.hiColor = parseHex(highlightHex, Color.rgb(56, 189, 248));
        this.normColor = parseHex(normalHex, Color.rgb(248, 250, 252));
        this.subColor = parseHex(subHex, Color.rgb(203, 213, 225));
        this.outColor = parseHex(outlineHex, Color.rgb(8, 12, 20));
        this.outlineEnabled = outlineEnabled;

        boolean hasContent = !this.line1.isEmpty() || !this.line2.isEmpty();
        if (!this.enabled || !Settings.canDrawOverlays(appCtx) || (this.locked && !hasContent)) {
            detach();
            return;
        }
        ensureAttached();
        if (view != null) {
            view.invalidate();
        }
    }

    private void ensureAttached() {
        if (wm == null) {
            return;
        }
        DisplayMetrics dm = appCtx.getResources().getDisplayMetrics();
        int widthPx = Math.min(dm.widthPixels - (int) (24 * dm.density), (int) (540 * dm.density));
        int heightPx = (int) ((doubleLine ? 88 : 54) * dm.density);
        int flags = WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE
            | WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN;
        if (locked) {
            flags |= WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE;
        }
        if (!attached) {
            view = new OverlayView(appCtx);
            int targetX = savedX >= 0 ? Math.min(savedX, Math.max(0, dm.widthPixels - Math.max(240, widthPx))) : 0;
            int targetY = savedY >= 0 ? Math.min(savedY, Math.max(0, dm.heightPixels - Math.max(80, heightPx))) : (int) (48 * dm.density);
            int gravity = (savedX >= 0 || savedY >= 0) ? (Gravity.TOP | Gravity.START) : (Gravity.TOP | Gravity.CENTER_HORIZONTAL);
            lp = new WindowManager.LayoutParams(
                Math.max(240, widthPx),
                Math.max(80, heightPx),
                WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
                flags,
                PixelFormat.TRANSLUCENT
            );
            lp.gravity = gravity;
            lp.x = targetX;
            lp.y = targetY;
            try {
                wm.addView(view, lp);
                attached = true;
            } catch (Throwable ignored) {
                attached = false;
                view = null;
                lp = null;
            }
        } else if (lp != null && view != null) {
            if (lp.flags != flags || lp.width != Math.max(240, widthPx) || lp.height != Math.max(80, heightPx)) {
                lp.flags = flags;
                lp.width = Math.max(240, widthPx);
                lp.height = Math.max(80, heightPx);
                try {
                    wm.updateViewLayout(view, lp);
                } catch (Throwable ignored) {
                }
            }
        }
    }

    private void detach() {
        if (attached && wm != null && view != null) {
            try {
                wm.removeViewImmediate(view);
            } catch (Throwable ignored) {
            }
        }
        attached = false;
        view = null;
    }

    private static int parseHex(String hex, int fallback) {
        if (hex == null) {
            return fallback;
        }
        String s = hex.trim();
        if (!s.startsWith("#")) {
            s = "#" + s;
        }
        try {
            return Color.parseColor(s);
        } catch (Throwable t) {
            return fallback;
        }
    }

    private final class OverlayView extends View {
        private final Paint fillPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Paint strokePaint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Paint bgPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private float downRawX;
        private float downRawY;
        private int startX;
        private int startY;

        OverlayView(Context ctx) {
            super(ctx);
            fillPaint.setTextAlign(Paint.Align.CENTER);
            fillPaint.setTypeface(Typeface.DEFAULT_BOLD);
            strokePaint.setTextAlign(Paint.Align.CENTER);
            strokePaint.setTypeface(Typeface.DEFAULT_BOLD);
            strokePaint.setStyle(Paint.Style.STROKE);
            strokePaint.setStrokeJoin(Paint.Join.ROUND);
            bgPaint.setColor(Color.argb(64, 15, 23, 42));
        }

        @Override
        public boolean onTouchEvent(MotionEvent ev) {
            if (locked || lp == null || wm == null) {
                return false;
            }
            switch (ev.getActionMasked()) {
                case MotionEvent.ACTION_DOWN:
                    downRawX = ev.getRawX();
                    downRawY = ev.getRawY();
                    if ((lp.gravity & Gravity.CENTER_HORIZONTAL) == Gravity.CENTER_HORIZONTAL) {
                        lp.gravity = Gravity.TOP | Gravity.START;
                        int[] loc = new int[2];
                        getLocationOnScreen(loc);
                        lp.x = Math.max(0, loc[0]);
                    }
                    startX = lp.x;
                    startY = lp.y;
                    return true;
                case MotionEvent.ACTION_MOVE:
                    lp.x = Math.max(0, startX + (int) (ev.getRawX() - downRawX));
                    lp.y = Math.max(0, startY + (int) (ev.getRawY() - downRawY));
                    savedX = lp.x;
                    savedY = lp.y;
                    try {
                        wm.updateViewLayout(this, lp);
                    } catch (Throwable ignored) {
                    }
                    return true;
                default:
                    return super.onTouchEvent(ev);
            }
        }

        @Override
        protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            float density = getResources().getDisplayMetrics().density;
            float spPx = fontSize * density * 0.85f;
            if (!locked) {
                canvas.drawRoundRect(0, 0, getWidth(), getHeight(), 14f * density, 14f * density, bgPaint);
            }

            String l1 = (line1 != null && !line1.isEmpty()) ? line1 : (locked ? "" : "♪ Desktop Lyric (Unlocked)");
            if (l1.isEmpty() && (line2 == null || line2.isEmpty())) {
                return;
            }

            fillPaint.setTextSize(spPx);
            strokePaint.setTextSize(spPx);
            strokePaint.setStrokeWidth(Math.max(2f, spPx * 0.10f));
            strokePaint.setColor(outColor);

            float cx = getWidth() / 2f;
            Paint.FontMetrics fm1 = fillPaint.getFontMetrics();
            float y1 = doubleLine ? (getHeight() * 0.42f - (fm1.ascent + fm1.descent) / 2f)
                                  : (getHeight() * 0.5f - (fm1.ascent + fm1.descent) / 2f);

            if (outlineEnabled) {
                canvas.drawText(l1, cx, y1, strokePaint);
            }
            fillPaint.setColor(normColor);
            canvas.drawText(l1, cx, y1, fillPaint);

            float textW = fillPaint.measureText(l1);
            if (textW > 0 && sweepRatio > 0) {
                float left = cx - textW / 2f;
                canvas.save();
                canvas.clipRect(left, 0, left + (float) (textW * sweepRatio), getHeight());
                fillPaint.setColor(hiColor);
                canvas.drawText(l1, cx, y1, fillPaint);
                canvas.restore();
            }

            if (doubleLine && line2 != null && !line2.isEmpty()) {
                float subPx = spPx * 0.68f;
                fillPaint.setTextSize(subPx);
                strokePaint.setTextSize(subPx);
                Paint.FontMetrics fm2 = fillPaint.getFontMetrics();
                float y2 = getHeight() * 0.78f - (fm2.ascent + fm2.descent) / 2f;
                if (outlineEnabled) {
                    canvas.drawText(line2, cx, y2, strokePaint);
                }
                fillPaint.setColor(subColor);
                canvas.drawText(line2, cx, y2, fillPaint);
            }
        }
    }
}
