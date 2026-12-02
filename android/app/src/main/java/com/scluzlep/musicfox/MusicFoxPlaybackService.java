package com.scluzlep.musicfox;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.ServiceInfo;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.media.AudioAttributes;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.support.v4.media.MediaMetadataCompat;
import android.support.v4.media.session.MediaSessionCompat;
import android.support.v4.media.session.PlaybackStateCompat;

import androidx.core.app.NotificationCompat;
import androidx.core.content.ContextCompat;
import androidx.media.app.NotificationCompat.MediaStyle;

import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

public final class MusicFoxPlaybackService extends Service {
    public static final String ACTION_SYNC = "com.scluzlep.musicfox.action.SYNC";
    private static final String ACTION_PREV = "com.scluzlep.musicfox.action.PREV";
    private static final String ACTION_TOGGLE = "com.scluzlep.musicfox.action.TOGGLE";
    private static final String ACTION_NEXT = "com.scluzlep.musicfox.action.NEXT";

    private static final String CHANNEL_ID = "musicfox_playback";
    private static final int NOTIFICATION_ID = 1001;

    private static final Object STATE_LOCK = new Object();
    private static long sTrackId;
    private static String sTitle = "";
    private static String sArtist = "";
    private static String sAlbum = "";
    private static String sPicUrl = "";
    private static boolean sPlaying;
    private static long sPosMs;
    private static long sDurMs;
    private static volatile MusicFoxPlaybackService sInstance;

    private MediaSessionCompat mediaSession;
    private NotificationManager notifMgr;
    private AudioManager audioMgr;
    private AudioFocusRequest focusRequest;
    private boolean hasAudioFocus = false;
    private boolean pausedByFocusLoss = false;
    private boolean focusLost = false;
    private boolean lastWasPlaying = false;
    private boolean lastNotifInit = false;
    private String lastNotifTitle = "";
    private String lastNotifArtist = "";
    private boolean lastNotifPlaying = false;
    private Bitmap lastNotifArtBmp = null;
    private PowerManager.WakeLock wakeLock;
    private WifiManager.WifiLock wifiLock;

    private final Handler mainHandler = new Handler(Looper.getMainLooper());
    private final ExecutorService artExec = Executors.newSingleThreadExecutor();
    private volatile String loadedArtUrl = "";
    private volatile Bitmap loadedArtBmp;
    private BroadcastReceiver noisyReceiver;

    private void scheduleApplySnapshot() {
        mainHandler.post(() -> {
            if (sInstance == this) {
                applySnapshot();
            }
        });
    }

    public static void updateState(
        long trackId,
        String title,
        String artist,
        String album,
        String picUrl,
        boolean playing,
        long posMs,
        long durMs
    ) {
        synchronized (STATE_LOCK) {
            sTrackId = trackId;
            sTitle = title != null ? title : "";
            sArtist = artist != null ? artist : "";
            sAlbum = album != null ? album : "";
            sPicUrl = picUrl != null ? picUrl : "";
            sPlaying = playing;
            sPosMs = posMs;
            sDurMs = durMs;
        }
        MusicFoxPlaybackService inst = sInstance;
        if (inst != null) {
            inst.scheduleApplySnapshot();
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        MusicFoxBridge.ensureInit(this);
        sInstance = this;
        MusicFoxBridge.setServiceRunning(true);

        notifMgr = (NotificationManager) getSystemService(Context.NOTIFICATION_SERVICE);
        audioMgr = (AudioManager) getSystemService(Context.AUDIO_SERVICE);

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && notifMgr != null) {
            NotificationChannel ch = new NotificationChannel(
                CHANNEL_ID,
                "MusicFox Playback",
                NotificationManager.IMPORTANCE_LOW
            );
            ch.setDescription("正在播放媒体控制通知");
            ch.setShowBadge(false);
            notifMgr.createNotificationChannel(ch);
        }

        mediaSession = new MediaSessionCompat(this, "MusicFoxSession");
        mediaSession.setCallback(new MediaSessionCompat.Callback() {
            @Override
            public void onPlay() {
                focusLost = false;
                requestAudioFocus();
                MusicFoxBridge.nativeOnPlay();
            }

            @Override
            public void onPause() {
                MusicFoxBridge.nativeOnPause();
            }

            @Override
            public void onSkipToNext() {
                MusicFoxBridge.nativeOnNext();
            }

            @Override
            public void onSkipToPrevious() {
                MusicFoxBridge.nativeOnPrev();
            }

            @Override
            public void onSeekTo(long pos) {
                MusicFoxBridge.nativeOnSeek(pos);
            }
        });
        mediaSession.setActive(true);

        PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
        if (pm != null) {
            wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "musicfox:playback");
            wakeLock.setReferenceCounted(false);
        }
        WifiManager wm = (WifiManager) getApplicationContext().getSystemService(Context.WIFI_SERVICE);
        if (wm != null) {
            wifiLock = wm.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "musicfox:wifi");
            wifiLock.setReferenceCounted(false);
        }

        noisyReceiver = new BroadcastReceiver() {
            @Override
            public void onReceive(Context context, Intent intent) {
                if (AudioManager.ACTION_AUDIO_BECOMING_NOISY.equals(intent.getAction())) {
                    MusicFoxBridge.nativeOnPause();
                }
            }
        };
        ContextCompat.registerReceiver(
            this,
            noisyReceiver,
            new IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY),
            ContextCompat.RECEIVER_NOT_EXPORTED
        );
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && intent.getAction() != null) {
            switch (intent.getAction()) {
                case ACTION_PREV:
                    MusicFoxBridge.nativeOnPrev();
                    break;
                case ACTION_TOGGLE:
                    MusicFoxBridge.nativeOnToggle();
                    break;
                case ACTION_NEXT:
                    MusicFoxBridge.nativeOnNext();
                    break;
                default:
                    break;
            }
        }
        Notification notif = buildNotificationLocked();
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIFICATION_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
        } else {
            startForeground(NOTIFICATION_ID, notif);
        }
        applySnapshot();
        return START_NOT_STICKY;
    }

    @Override
    public void onDestroy() {
        MusicFoxBridge.setServiceRunning(false);
        if (sInstance == this) {
            sInstance = null;
        }
        releaseLocks();
        abandonAudioFocus();
        if (noisyReceiver != null) {
            try {
                unregisterReceiver(noisyReceiver);
            } catch (Throwable ignored) {
            }
            noisyReceiver = null;
        }
        if (mediaSession != null) {
            mediaSession.setActive(false);
            mediaSession.release();
            mediaSession = null;
        }
        artExec.shutdownNow();
        super.onDestroy();
    }

    @Override
    public void onTaskRemoved(Intent rootIntent) {
        boolean playing;
        synchronized (STATE_LOCK) {
            playing = sPlaying;
        }
        if (!playing) {
            stopSelf();
        }
        super.onTaskRemoved(rootIntent);
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    private void applySnapshot() {
        long trackId;
        String title;
        String artist;
        String album;
        String picUrl;
        boolean playing;
        long posMs;
        long durMs;
        synchronized (STATE_LOCK) {
            trackId = sTrackId;
            title = sTitle;
            artist = sArtist;
            album = sAlbum;
            picUrl = sPicUrl;
            playing = sPlaying;
            posMs = sPosMs;
            durMs = sDurMs;
        }

        if (playing) {
            if (!lastWasPlaying) {
                focusLost = false;
            }
            if (!focusLost) {
                requestAudioFocus();
            }
            acquireLocks();
            if (!lastWasPlaying) {
                Notification fgNotif = buildNotificationLocked();
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    startForeground(NOTIFICATION_ID, fgNotif, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
                } else {
                    startForeground(NOTIFICATION_ID, fgNotif);
                }
            }
        } else {
            releaseLocks();
            if (lastWasPlaying) {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
                    stopForeground(STOP_FOREGROUND_DETACH);
                } else {
                    stopForeground(false);
                }
            }
        }
        lastWasPlaying = playing;

        String cleanPicUrl = picUrl != null ? picUrl : "";
        if (!cleanPicUrl.equals(loadedArtUrl)) {
            loadedArtUrl = cleanPicUrl;
            loadedArtBmp = null;
            if (!cleanPicUrl.isEmpty()) {
                final String targetUrl = normalizeCoverUrl(cleanPicUrl);
                artExec.execute(() -> fetchArtwork(targetUrl, cleanPicUrl));
            }
        }

        if (mediaSession != null) {
            MediaMetadataCompat.Builder mb = new MediaMetadataCompat.Builder()
                .putString(MediaMetadataCompat.METADATA_KEY_TITLE, title.isEmpty() ? "MusicFox" : title)
                .putString(MediaMetadataCompat.METADATA_KEY_ARTIST, artist)
                .putString(MediaMetadataCompat.METADATA_KEY_ALBUM, album)
                .putLong(MediaMetadataCompat.METADATA_KEY_DURATION, Math.max(0L, durMs));
            if (loadedArtBmp != null) {
                mb.putBitmap(MediaMetadataCompat.METADATA_KEY_ALBUM_ART, loadedArtBmp);
            }
            mediaSession.setMetadata(mb.build());

            int state = playing
                ? PlaybackStateCompat.STATE_PLAYING
                : (trackId > 0 ? PlaybackStateCompat.STATE_PAUSED : PlaybackStateCompat.STATE_STOPPED);
            long actions = PlaybackStateCompat.ACTION_PLAY
                | PlaybackStateCompat.ACTION_PAUSE
                | PlaybackStateCompat.ACTION_PLAY_PAUSE
                | PlaybackStateCompat.ACTION_SKIP_TO_NEXT
                | PlaybackStateCompat.ACTION_SKIP_TO_PREVIOUS
                | PlaybackStateCompat.ACTION_SEEK_TO;
            mediaSession.setPlaybackState(
                new PlaybackStateCompat.Builder()
                    .setActions(actions)
                    .setState(state, Math.max(0L, posMs), playing ? 1.0f : 0.0f)
                    .build()
            );
        }

        String effTitle = title.isEmpty() ? "MusicFox" : title;
        String effArtist = artist.isEmpty() ? "网易云音乐" : artist;
        Bitmap curBmp = loadedArtBmp;
        boolean notifChanged = !lastNotifInit
            || !effTitle.equals(lastNotifTitle)
            || !effArtist.equals(lastNotifArtist)
            || playing != lastNotifPlaying
            || curBmp != lastNotifArtBmp;
        if (notifMgr != null && notifChanged) {
            lastNotifInit = true;
            lastNotifTitle = effTitle;
            lastNotifArtist = effArtist;
            lastNotifPlaying = playing;
            lastNotifArtBmp = curBmp;
            notifMgr.notify(NOTIFICATION_ID, buildNotificationLocked());
        }
    }

    private Notification buildNotificationLocked() {
        String title;
        String artist;
        boolean playing;
        synchronized (STATE_LOCK) {
            title = sTitle.isEmpty() ? "MusicFox" : sTitle;
            artist = sArtist.isEmpty() ? "网易云音乐" : sArtist;
            playing = sPlaying;
        }

        Intent launch = new Intent(this, MusicFoxActivity.class);
        launch.setFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        PendingIntent contentPi = PendingIntent.getActivity(
            this,
            0,
            launch,
            PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE
        );

        PendingIntent prevPi = serviceActionPi(ACTION_PREV, 1);
        PendingIntent togglePi = serviceActionPi(ACTION_TOGGLE, 2);
        PendingIntent nextPi = serviceActionPi(ACTION_NEXT, 3);

        NotificationCompat.Builder b = new NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_musicfox)
            .setContentTitle(title)
            .setContentText(artist)
            .setContentIntent(contentPi)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .setOnlyAlertOnce(true)
            .setOngoing(playing)
            .addAction(android.R.drawable.ic_media_previous, "上一首", prevPi)
            .addAction(
                playing ? android.R.drawable.ic_media_pause : android.R.drawable.ic_media_play,
                playing ? "暂停" : "播放",
                togglePi
            )
            .addAction(android.R.drawable.ic_media_next, "下一首", nextPi)
            .setStyle(
                new MediaStyle()
                    .setMediaSession(mediaSession != null ? mediaSession.getSessionToken() : null)
                    .setShowActionsInCompactView(0, 1, 2)
            );
        if (loadedArtBmp != null) {
            b.setLargeIcon(loadedArtBmp);
        }
        return b.build();
    }

    private PendingIntent serviceActionPi(String action, int reqCode) {
        Intent it = new Intent(this, MusicFoxPlaybackService.class);
        it.setAction(action);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            return PendingIntent.getForegroundService(
                this,
                reqCode,
                it,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE
            );
        }
        return PendingIntent.getService(
            this,
            reqCode,
            it,
            PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE
        );
    }

    private void fetchArtwork(String fetchUrl, String rawKey) {
        HttpURLConnection conn = null;
        try {
            URL u = new URL(fetchUrl);
            conn = (HttpURLConnection) u.openConnection();
            conn.setConnectTimeout(4000);
            conn.setReadTimeout(5000);
            byte[] rawBytes;
            try (InputStream is = conn.getInputStream();
                 java.io.ByteArrayOutputStream bos = new java.io.ByteArrayOutputStream()) {
                byte[] buf = new byte[8192];
                int total = 0;
                int n;
                while ((n = is.read(buf)) != -1) {
                    total += n;
                    if (total > 8 * 1024 * 1024) {
                        return;
                    }
                    bos.write(buf, 0, n);
                }
                rawBytes = bos.toByteArray();
            }
            BitmapFactory.Options bounds = new BitmapFactory.Options();
            bounds.inJustDecodeBounds = true;
            BitmapFactory.decodeByteArray(rawBytes, 0, rawBytes.length, bounds);
            int sample = 1;
            int maxDim = Math.max(bounds.outWidth, bounds.outHeight);
            while (maxDim / sample > 512) {
                sample *= 2;
            }
            BitmapFactory.Options decodeOpts = new BitmapFactory.Options();
            decodeOpts.inSampleSize = Math.max(1, sample);
            Bitmap bmp = BitmapFactory.decodeByteArray(rawBytes, 0, rawBytes.length, decodeOpts);
            if (bmp != null && rawKey.equals(loadedArtUrl)) {
                loadedArtBmp = bmp;
                scheduleApplySnapshot();
            }
        } catch (Throwable ignored) {
        } finally {
            if (conn != null) {
                conn.disconnect();
            }
        }
    }

    private static String normalizeCoverUrl(String raw) {
        String u = raw.trim();
        if (u.startsWith("http://") && u.toLowerCase().contains("music.126.net")) {
            u = "https://" + u.substring("http://".length());
        }
        if (!u.contains("param=")) {
            u += (u.contains("?") ? "&" : "?") + "param=300y300";
        }
        return u;
    }

    private void requestAudioFocus() {
        if (audioMgr == null || hasAudioFocus) {
            return;
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            if (focusRequest == null) {
                focusRequest = new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                    .setAudioAttributes(
                        new AudioAttributes.Builder()
                            .setUsage(AudioAttributes.USAGE_MEDIA)
                            .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                            .build()
                    )
                    .setAcceptsDelayedFocusGain(true)
                    .setOnAudioFocusChangeListener(this::onAudioFocusChanged)
                    .build();
            }
            int res = audioMgr.requestAudioFocus(focusRequest);
            hasAudioFocus = (res == AudioManager.AUDIOFOCUS_REQUEST_GRANTED);
        }
    }

    private void abandonAudioFocus() {
        if (audioMgr != null && focusRequest != null && hasAudioFocus) {
            audioMgr.abandonAudioFocusRequest(focusRequest);
        }
        hasAudioFocus = false;
    }

    private void onAudioFocusChanged(int change) {
        switch (change) {
            case AudioManager.AUDIOFOCUS_LOSS:
                focusLost = true;
                pausedByFocusLoss = false;
                abandonAudioFocus();
                MusicFoxBridge.nativeOnPause();
                break;
            case AudioManager.AUDIOFOCUS_LOSS_TRANSIENT: {
                focusLost = true;
                boolean wasPlaying;
                synchronized (STATE_LOCK) {
                    wasPlaying = sPlaying;
                }
                pausedByFocusLoss = wasPlaying;
                if (wasPlaying) {
                    MusicFoxBridge.nativeOnPause();
                }
                break;
            }
            case AudioManager.AUDIOFOCUS_GAIN:
                focusLost = false;
                hasAudioFocus = true;
                if (pausedByFocusLoss) {
                    pausedByFocusLoss = false;
                    MusicFoxBridge.nativeOnPlay();
                }
                break;
            default:
                break;
        }
    }

    private void acquireLocks() {
        if (wakeLock != null && !wakeLock.isHeld()) {
            wakeLock.acquire(4 * 60 * 60 * 1000L);
        }
        if (wifiLock != null && !wifiLock.isHeld()) {
            wifiLock.acquire();
        }
    }

    private void releaseLocks() {
        if (wakeLock != null && wakeLock.isHeld()) {
            wakeLock.release();
        }
        if (wifiLock != null && wifiLock.isHeld()) {
            wifiLock.release();
        }
    }
}
