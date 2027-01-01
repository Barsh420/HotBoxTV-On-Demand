package com.hotboxtv.ondemand;

import android.annotation.SuppressLint;
import android.annotation.TargetApi;
import android.app.Activity;
import android.app.PendingIntent;
import android.app.PictureInPictureParams;
import android.app.RemoteAction;
import android.content.ActivityNotFoundException;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.res.Configuration;
import android.graphics.drawable.Icon;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Message;
import android.util.Rational;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.webkit.CookieManager;
import android.webkit.JavascriptInterface;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.Toast;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;

/**
 * HotBoxTV On Demand for Android - the whole app runs on the phone.
 * The HotBoxTV server (the same main.go as HotBoxTV.exe, compiled for Android as libhotbox.so) is started
 * privately on this phone (127.0.0.1 only) and the HotBoxTV screens are shown full screen.
 * Accounts, profiles, addons, Real-Debrid link and watch progress are saved on this phone, in the app's
 * private storage. Your sign-in is remembered between launches. Uninstalling the app deletes them.
 * Picture-in-picture: while a video plays, Home (or swipe up) shrinks it into a floating window with
 * Back 10 s / Play-Pause / Forward 10 s buttons.
 */
public class MainActivity extends Activity {
    private static final int PORT = 7878;
    private static final String APP_URL = "http://127.0.0.1:" + PORT + "/";
    private static final String LOADING = "file:///android_asset/loading.html";

    // Closes the video player or the top window of the HotBoxTV web app; returns true if it closed something.
    private static final String CLOSE_TOP_JS =
            "(function(){var p=document.getElementById('player');"
            + "if(p){var b=p.querySelector('#pb');if(b){b.click();return true;}}"
            + "var m=document.querySelectorAll('.modal');"
            + "if(m.length){var t=m[m.length-1],x=t.querySelector('.x');if(x)x.click();else t.remove();return true;}"
            + "return false;})()";

    // Watches the HotBoxTV player and tells the app whether a video is playing (and its size, for the PiP window).
    private static final String WATCH_JS =
            "(function(){if(window.__hbWatch)return;window.__hbWatch=1;"
            + "function st(){var v=document.querySelector('#player video');"
            + "try{HotBoxApp.videoState(!!(v&&!v.paused&&!v.ended),v?v.videoWidth:0,v?v.videoHeight:0);}catch(e){}}"
            + "['play','playing','pause','ended','loadedmetadata','emptied'].forEach(function(e){document.addEventListener(e,st,true);});"
            + "new MutationObserver(st).observe(document.body,{childList:true});st();})()";

    // In the PiP window only the video is shown, without its on-screen controls.
    private static final String PIP_ON_JS =
            "(function(){if(!document.getElementById('hbPipCss')){var c=document.createElement('style');c.id='hbPipCss';"
            + "c.textContent='html.hb-pip body *{visibility:hidden!important}html.hb-pip #player video{visibility:visible!important;"
            + "position:fixed!important;left:0!important;top:0!important;width:100vw!important;height:100vh!important;"
            + "z-index:2147483647!important;background:#000!important;object-fit:contain!important}';document.head.appendChild(c);}"
            + "document.documentElement.classList.add('hb-pip');var v=document.querySelector('#player video');if(v){v.controls=false;}})()";
    private static final String PIP_OFF_JS =
            "(function(){document.documentElement.classList.remove('hb-pip');var v=document.querySelector('#player video');if(v){v.controls=true;}})()";
    private static final String PLAY_PAUSE_JS =
            "(function(){var v=document.querySelector('#player video');if(v){if(v.paused)v.play();else v.pause();}})()";
    private static final String PAUSE_JS =
            "(function(){var v=document.querySelector('#player video');if(v)v.pause();})()";

    private static final String ACTION_PIP = "com.hotboxtv.ondemand.PIP_CONTROL";
    private static final int PIP_REWIND = 1, PIP_PLAY_PAUSE = 2, PIP_FORWARD = 3;

    // the server process lives as long as the app (static: survives the screen being recreated)
    private static Process server;
    private static volatile String lastError = "";

    private volatile boolean playing;
    private int videoW, videoH;
    private BroadcastReceiver pipReceiver;

    private FrameLayout root;
    private WebView web;
    private WebChromeClient chrome;
    private View customView;
    private WebChromeClient.CustomViewCallback customCallback;

    public class Bridge {
        @JavascriptInterface public void retry() { runOnUiThread(new Runnable() { @Override public void run() { startAndOpen(); } }); }
        @JavascriptInterface public String lastError() { return lastError; }
        @JavascriptInterface public void videoState(final boolean isPlaying, final int w, final int h) {
            runOnUiThread(new Runnable() { @Override public void run() { onVideoState(isPlaying, w, h); } });
        }
    }

    @SuppressLint({"SetJavaScriptEnabled", "AddJavascriptInterface"})
    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);

        root = new FrameLayout(this);
        root.setBackgroundColor(0xFF0D0418);
        web = new WebView(this);
        web.setBackgroundColor(0xFF0D0418);
        root.addView(web, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        setContentView(root);

        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);                 // keeps you signed in (the app stores its login token here)
        s.setDatabaseEnabled(true);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setMixedContentMode(WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE);
        s.setSupportMultipleWindows(true);            // pop-ups / new tabs open in the phone's browser
        s.setJavaScriptCanOpenWindowsAutomatically(true);
        s.setUseWideViewPort(true);
        s.setLoadWithOverviewMode(true);
        s.setUserAgentString(s.getUserAgentString() + " HotBoxTV-App/1.0");
        CookieManager.getInstance().setAcceptCookie(true);

        web.addJavascriptInterface(new Bridge(), "HotBoxApp");

        web.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                return handleUrl(request.getUrl());
            }

            @SuppressWarnings("deprecation")
            @Override
            public boolean shouldOverrideUrlLoading(WebView view, String url) {
                return handleUrl(Uri.parse(url));
            }

            @Override
            public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
                if (request.isForMainFrame()) serverLost(request.getUrl().toString());
            }

            @SuppressWarnings("deprecation")
            @Override
            public void onReceivedError(WebView view, int errorCode, String description, String failingUrl) {
                if (Build.VERSION.SDK_INT < 23) serverLost(failingUrl);
            }

            @Override
            public void onPageFinished(WebView view, String url) {
                if (url != null && url.startsWith(APP_URL)) {
                    view.clearHistory();               // Back never returns to the "Starting..." screen
                    view.evaluateJavascript(WATCH_JS, null);
                }
            }
        });

        chrome = new WebChromeClient() {
            // full-screen video (the player's Fullscreen button)
            @Override
            public void onShowCustomView(View view, CustomViewCallback callback) {
                if (customView != null) { callback.onCustomViewHidden(); return; }
                customView = view;
                customCallback = callback;
                root.addView(view, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
                web.setVisibility(View.GONE);
                getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
                immersive(true);
            }

            @Override
            public void onHideCustomView() {
                if (customView == null) return;
                root.removeView(customView);
                customView = null;
                web.setVisibility(View.VISIBLE);
                if (!playing) getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
                immersive(false);
                if (customCallback != null) customCallback.onCustomViewHidden();
                customCallback = null;
            }

            // window.open / target=_blank (Real-Debrid token page, Trakt, addon setup pages) -> phone's browser
            @Override
            public boolean onCreateWindow(WebView view, boolean isDialog, boolean isUserGesture, Message resultMsg) {
                WebView temp = new WebView(MainActivity.this);
                temp.setWebViewClient(new WebViewClient() {
                    @Override
                    public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest request) {
                        openExternal(request.getUrl());
                        v.destroy();
                        return true;
                    }

                    @SuppressWarnings("deprecation")
                    @Override
                    public boolean shouldOverrideUrlLoading(WebView v, String url) {
                        openExternal(Uri.parse(url));
                        v.destroy();
                        return true;
                    }
                });
                WebView.WebViewTransport transport = (WebView.WebViewTransport) resultMsg.obj;
                transport.setWebView(temp);
                resultMsg.sendToTarget();
                return true;
            }
        };
        web.setWebChromeClient(chrome);

        // buttons in the picture-in-picture window
        if (Build.VERSION.SDK_INT >= 26) {
            pipReceiver = new BroadcastReceiver() {
                @Override
                public void onReceive(Context c, Intent i) {
                    int cmd = i.getIntExtra("cmd", 0);
                    if (cmd == PIP_PLAY_PAUSE) web.evaluateJavascript(PLAY_PAUSE_JS, null);
                    else if (cmd == PIP_REWIND || cmd == PIP_FORWARD) web.evaluateJavascript(
                            "(function(){var v=document.querySelector('#player video');if(v)v.currentTime+=" + (cmd == PIP_FORWARD ? "10" : "-10") + ";})()", null);
                }
            };
            IntentFilter f = new IntentFilter(ACTION_PIP);
            if (Build.VERSION.SDK_INT >= 33) registerReceiver(pipReceiver, f, Context.RECEIVER_NOT_EXPORTED);
            else registerReceiver(pipReceiver, f);
        }

        if (savedInstanceState != null && server != null) web.restoreState(savedInstanceState);
        else startAndOpen();
    }

    // ---------- the built-in HotBoxTV server ----------

    /** Shows the loading screen, starts the server if needed, then opens HotBoxTV. */
    private void startAndOpen() {
        web.loadUrl(LOADING);
        new Thread(new Runnable() {
            @Override
            public void run() {
                final boolean ok = ensureServer();
                runOnUiThread(new Runnable() {
                    @Override
                    public void run() { web.loadUrl(ok ? APP_URL : LOADING + "?err=1"); }
                });
            }
        }).start();
    }

    private static boolean serverAnswers() {
        Socket sock = new Socket();
        try {
            sock.connect(new InetSocketAddress("127.0.0.1", PORT), 300);
            return true;
        } catch (Exception e) {
            return false;
        } finally {
            try { sock.close(); } catch (Exception ignored) { }
        }
    }

    private static boolean alive(Process p) {
        if (p == null) return false;
        try { p.exitValue(); return false; } catch (IllegalThreadStateException e) { return true; }
    }

    private synchronized boolean ensureServer() {
        if (serverAnswers()) return true;
        if (!alive(server)) {
            try {
                File bin = new File(getApplicationInfo().nativeLibraryDir, "libhotbox.so");
                File data = new File(getFilesDir(), "data");
                if (!data.isDirectory() && !data.mkdirs()) { lastError = "Can't create the data folder."; return false; }
                ProcessBuilder pb = new ProcessBuilder(bin.getAbsolutePath());
                pb.directory(getFilesDir());
                pb.redirectErrorStream(true);
                Map<String, String> env = pb.environment();
                env.put("DATA_DIR", data.getAbsolutePath());
                env.put("PORT", String.valueOf(PORT));
                env.put("LISTEN_ADDR", "127.0.0.1");          // private to this phone
                env.put("HB_DNS", phoneDns());
                env.put("HOME", getFilesDir().getAbsolutePath());
                env.put("TMPDIR", getCacheDir().getAbsolutePath());
                final Process p = pb.start();
                server = p;
                try { p.getOutputStream().close(); } catch (Exception ignored) { } // no keyboard input
                // keep the server's messages in files/server.log (useful if something goes wrong)
                final File log = new File(getFilesDir(), "server.log");
                new Thread(new Runnable() {
                    @Override
                    public void run() {
                        byte[] buf = new byte[4096];
                        InputStream in = p.getInputStream();
                        OutputStream out = null;
                        try {
                            out = new FileOutputStream(log, false);
                            int n;
                            while ((n = in.read(buf)) > 0) { out.write(buf, 0, n); out.flush(); }
                        } catch (Exception ignored) {
                        } finally {
                            try { if (out != null) out.close(); } catch (Exception ignored) { }
                        }
                    }
                }).start();
            } catch (Exception e) {
                lastError = "Could not start the server: " + e.getMessage();
                return false;
            }
        }
        for (int i = 0; i < 100; i++) {                          // wait up to ~10 seconds
            if (serverAnswers()) return true;
            if (!alive(server)) break;
            try { Thread.sleep(100); } catch (InterruptedException ignored) { }
        }
        lastError = alive(server) ? "The server did not answer in time." : "The server stopped right after starting.";
        return false;
    }

    /** The phone's current DNS servers, so the server can look up addon and Real-Debrid addresses. */
    private String phoneDns() {
        StringBuilder sb = new StringBuilder();
        try {
            if (Build.VERSION.SDK_INT >= 23) {
                ConnectivityManager cm = (ConnectivityManager) getSystemService(Context.CONNECTIVITY_SERVICE);
                Network n = cm == null ? null : cm.getActiveNetwork();
                LinkProperties lp = n == null ? null : cm.getLinkProperties(n);
                if (lp != null) {
                    for (InetAddress a : lp.getDnsServers()) {
                        String h = a.getHostAddress();
                        if (h == null) continue;
                        int pct = h.indexOf('%');
                        if (pct >= 0) h = h.substring(0, pct);
                        if (sb.length() > 0) sb.append(',');
                        sb.append(h);
                    }
                }
            }
        } catch (Exception ignored) { }
        return sb.toString();
    }

    private void stopServer() {
        if (server != null) {
            server.destroy();
            server = null;
        }
    }

    // ---------- picture-in-picture ----------

    private void onVideoState(boolean isPlaying, int w, int h) {
        playing = isPlaying;
        if (w > 0 && h > 0) { videoW = w; videoH = h; }
        if (isPlaying) getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        else if (customView == null) getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        if (Build.VERSION.SDK_INT >= 26) {
            try { setPictureInPictureParams(pipParams()); } catch (Exception ignored) { }
        }
    }

    @TargetApi(26)
    private PictureInPictureParams pipParams() {
        PictureInPictureParams.Builder b = new PictureInPictureParams.Builder();
        if (videoW > 0 && videoH > 0) {
            // Android only accepts ratios between 1:2.39 and 2.39:1
            double r = (double) videoW / videoH;
            if (r > 2.39) b.setAspectRatio(new Rational(239, 100));
            else if (r < 1 / 2.39) b.setAspectRatio(new Rational(100, 239));
            else b.setAspectRatio(new Rational(videoW, videoH));
        } else {
            b.setAspectRatio(new Rational(16, 9));
        }
        List<RemoteAction> actions = new ArrayList<>();
        actions.add(pipAction(PIP_REWIND, android.R.drawable.ic_media_rew, "Back 10 seconds"));
        actions.add(pipAction(PIP_PLAY_PAUSE, playing ? android.R.drawable.ic_media_pause : android.R.drawable.ic_media_play, playing ? "Pause" : "Play"));
        actions.add(pipAction(PIP_FORWARD, android.R.drawable.ic_media_ff, "Forward 10 seconds"));
        b.setActions(actions);
        if (Build.VERSION.SDK_INT >= 31) b.setAutoEnterEnabled(playing); // Android 12+: Home goes straight to PiP
        return b.build();
    }

    @TargetApi(26)
    private RemoteAction pipAction(int cmd, int icon, String title) {
        Intent i = new Intent(ACTION_PIP).setPackage(getPackageName()).putExtra("cmd", cmd);
        PendingIntent pi = PendingIntent.getBroadcast(this, cmd, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        return new RemoteAction(Icon.createWithResource(this, icon), title, title, pi);
    }

    /** Android 8-11: leaving the app while a video plays opens the PiP window. */
    @Override
    protected void onUserLeaveHint() {
        super.onUserLeaveHint();
        if (playing && Build.VERSION.SDK_INT >= 26 && Build.VERSION.SDK_INT < 31) {
            try { enterPictureInPictureMode(pipParams()); } catch (Exception ignored) { }
        }
    }

    @Override
    public void onPictureInPictureModeChanged(boolean inPip, Configuration newConfig) {
        super.onPictureInPictureModeChanged(inPip, newConfig);
        web.evaluateJavascript(inPip ? PIP_ON_JS : PIP_OFF_JS, null);
    }

    private boolean inPip() {
        return Build.VERSION.SDK_INT >= 24 && isInPictureInPictureMode();
    }

    // ---------- links, errors, screen ----------

    /** Web pages stay in the app; magnet:, intent:, vlc:// and similar links go to the app that handles them. */
    private boolean handleUrl(Uri uri) {
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase();
        if (scheme.equals("http") || scheme.equals("https") || scheme.equals("file") || scheme.equals("about")
                || scheme.equals("data") || scheme.equals("blob")) return false;
        openExternal(uri);
        return true;
    }

    private void openExternal(Uri uri) {
        try {
            Intent i = new Intent(Intent.ACTION_VIEW, uri);
            i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            startActivity(i);
        } catch (ActivityNotFoundException e) {
            Toast.makeText(this, "No app on this phone can open:\n" + uri, Toast.LENGTH_LONG).show();
        }
    }

    /** The HotBoxTV page didn't load: restart the server (if it stopped) and try again. */
    private void serverLost(String url) {
        if (url == null || !url.startsWith(APP_URL)) return;
        startAndOpen();
    }

    @SuppressWarnings("deprecation")
    private void immersive(boolean on) {
        View d = getWindow().getDecorView();
        if (on) {
            d.setSystemUiVisibility(View.SYSTEM_UI_FLAG_FULLSCREEN | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                    | View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                    | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION | View.SYSTEM_UI_FLAG_LAYOUT_STABLE);
        } else {
            d.setSystemUiVisibility(View.SYSTEM_UI_FLAG_VISIBLE);
        }
    }

    /** Back: leave full screen, then close the player / open window, then go back a page, then exit. */
    @SuppressWarnings("deprecation")
    @Override
    public void onBackPressed() {
        if (customView != null) {
            chrome.onHideCustomView();
            return;
        }
        web.evaluateJavascript(CLOSE_TOP_JS, new ValueCallback<String>() {
            @Override
            public void onReceiveValue(String closed) {
                if ("true".equals(closed)) return;
                if (web.canGoBack()) web.goBack();
                else finish();
            }
        });
    }

    @Override protected void onSaveInstanceState(Bundle out) { super.onSaveInstanceState(out); web.saveState(out); }
    // In PiP the app counts as "paused" but the video must keep playing, so the WebView is only paused when hidden.
    @Override protected void onPause() { super.onPause(); CookieManager.getInstance().flush(); if (!inPip()) web.onPause(); }
    @Override protected void onResume() { super.onResume(); web.onResume(); }
    /** The app is no longer visible (e.g. the PiP window was closed): stop the video. */
    @Override protected void onStop() { super.onStop(); web.evaluateJavascript(PAUSE_JS, null); web.onPause(); }
    @Override protected void onDestroy() {
        if (pipReceiver != null) try { unregisterReceiver(pipReceiver); } catch (Exception ignored) { }
        if (web != null) { root.removeView(web); web.destroy(); }
        if (isFinishing()) stopServer();                         // leaving the app stops the server
        super.onDestroy();
    }
}
