package io.cyberdeck.kiosk;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.net.Uri;
import android.net.http.SslCertificate;
import android.net.http.SslError;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.net.wifi.WifiManager;
import android.os.BatteryManager;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.VibrationEffect;
import android.os.Vibrator;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.WindowManager;
import android.webkit.JavascriptInterface;
import android.webkit.SslErrorHandler;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import java.io.ByteArrayInputStream;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.security.MessageDigest;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;

/**
 * Pure Android Framework Kiosk shell (minSdk 19, targetSdk 35, zero AndroidX).
 * Supports NsdManager + bounded MulticastLock discovery, UDP broadcast beacon,
 * manual LAN/Tailscale/USB (127.0.0.1) profiles, IMMERSIVE_STICKY WebView,
 * escape hatch (corner double-tap or VolDown+Back), and strictly origin-pinned
 * window.CyberdeckNative bridge.
 */
public class MainActivity extends Activity {
    private static final String PREFS = "cyberdeck_kiosk";
    private static final String KEY_HOST = "active_host";
    private static final String KEY_PINNED_FP = "pinned_cert_fp";
    private static final String KEY_PROFILES = "saved_profiles";
    private static final String SERVICE_TYPE = "_cyberdeck._tcp.";
    private static final int REQ_LOCAL_NETWORK = 401;

    private final Handler uiHandler = new Handler(Looper.getMainLooper());
    private WebView webView;
    private LinearLayout setupContainer;
    private TextView discoveryLog;
    private EditText hostInput;
    private EditText fpInput;
    private SharedPreferences prefs;

    private NsdManager nsdManager;
    private NsdManager.DiscoveryListener discoveryListener;
    private WifiManager.MulticastLock multicastLock;
    private volatile boolean scanning = false;

    private String pinnedScheme = "";
    private String pinnedHost = "";
    private int pinnedPort = -1;
    private String pinnedCertFp = "";
    private long lastCornerTapMs = 0L;
    private boolean volDownHeld = false;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        prefs = getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        nsdManager = (NsdManager) getSystemService(Context.NSD_SERVICE);

        buildUI();
        applyImmersive(true);

        pinnedCertFp = prefs.getString(KEY_PINNED_FP, "").trim().toLowerCase();
        String savedHost = prefs.getString(KEY_HOST, "");
        if (!savedHost.isEmpty()) {
            openHost(savedHost);
        } else {
            showSetup();
        }
    }

    private void buildUI() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(0xFF0A0A0A);

        // Setup / multi-host connection screen.
        setupContainer = new LinearLayout(this);
        setupContainer.setOrientation(LinearLayout.VERTICAL);
        setupContainer.setPadding(32, 32, 32, 32);
        setupContainer.setBackgroundColor(0xFF0A0A0A);

        TextView title = new TextView(this);
        title.setText("CYBERDECK // KIOSK");
        title.setTextColor(0xFFF4F4F4);
        title.setTextSize(20f);
        setupContainer.addView(title);

        TextView sub = new TextView(this);
        sub.setText("LAN, Tailscale, or USB Wired (127.0.0.1:9443)");
        sub.setTextColor(0xFF8E8E8E);
        sub.setPadding(0, 8, 0, 20);
        setupContainer.addView(sub);

        hostInput = new EditText(this);
        hostInput.setHint("http://127.0.0.1:9443 or https://192.168.1.10:9443");
        hostInput.setTextColor(0xFFF4F4F4);
        hostInput.setHintTextColor(0xFF666666);
        hostInput.setBackgroundColor(0xFF141414);
        hostInput.setPadding(20, 24, 20, 24);
        hostInput.setText(prefs.getString(KEY_HOST, "http://127.0.0.1:9443"));
        setupContainer.addView(hostInput);

        fpInput = new EditText(this);
        fpInput.setHint("Optional TOFU TLS SHA-256 cert fingerprint (64 hex)");
        fpInput.setTextColor(0xFFF4F4F4);
        fpInput.setHintTextColor(0xFF666666);
        fpInput.setBackgroundColor(0xFF141414);
        fpInput.setPadding(20, 24, 20, 24);
        LinearLayout.LayoutParams fpLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT);
        fpLp.topMargin = 12;
        fpInput.setLayoutParams(fpLp);
        fpInput.setText(prefs.getString(KEY_PINNED_FP, ""));
        setupContainer.addView(fpInput);

        Button connectBtn = makeButton("CONNECT HOST", 0xFFD71921);
        connectBtn.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                String target = hostInput.getText().toString().trim();
                String fp = fpInput.getText().toString().trim().toLowerCase();
                prefs.edit().putString(KEY_PINNED_FP, fp).apply();
                pinnedCertFp = fp;
                if (!target.isEmpty()) {
                    saveProfile(target);
                    openHost(target);
                }
            }
        });
        setupContainer.addView(connectBtn);

        Button usbBtn = makeButton("USB WIRED (127.0.0.1:9443)", 0xFF141414);
        usbBtn.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                hostInput.setText("http://127.0.0.1:9443");
                saveProfile("http://127.0.0.1:9443");
                openHost("http://127.0.0.1:9443");
            }
        });
        setupContainer.addView(usbBtn);

        Button scanBtn = makeButton("SCAN LAN (mDNS + BEACON)", 0xFF141414);
        scanBtn.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                startBoundedDiscovery();
            }
        });
        setupContainer.addView(scanBtn);

        discoveryLog = new TextView(this);
        discoveryLog.setTextColor(0xFFAAAAAA);
        discoveryLog.setPadding(0, 16, 0, 16);
        discoveryLog.setText("Saved profiles:\n" + prefs.getString(KEY_PROFILES, "(none)"));
        ScrollView sv = new ScrollView(this);
        sv.addView(discoveryLog);
        setupContainer.addView(sv);

        root.addView(setupContainer, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.MATCH_PARENT));

        // Fullscreen kiosk WebView.
        webView = new WebView(this);
        webView.setBackgroundColor(0xFF0A0A0A);
        webView.setVisibility(View.GONE);
        WebSettings ws = webView.getSettings();
        ws.setJavaScriptEnabled(true);
        ws.setDomStorageEnabled(true);
        ws.setDatabaseEnabled(true);
        ws.setAllowFileAccess(false);
        ws.setAllowContentAccess(false);
        ws.setAllowFileAccessFromFileURLs(false);
        ws.setAllowUniversalAccessFromFileURLs(false);
        ws.setMediaPlaybackRequiresUserGesture(false);
        ws.setUseWideViewPort(true);
        ws.setLoadWithOverviewMode(true);
        ws.setCacheMode(WebSettings.LOAD_DEFAULT);
        if (Build.VERSION.SDK_INT >= 21) {
            ws.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        }
        webView.addJavascriptInterface(new CyberdeckNativeBridge(), "CyberdeckNative");
        webView.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView view, String url) {
                if (isPinnedOrigin(url)) {
                    return false;
                }
                return true;
            }

            @Override
            public void onReceivedSslError(WebView view, SslErrorHandler handler, SslError error) {
                // Strictly refuse blanket SSL bypass: only proceed when the failing URL matches
                // the paired host origin AND the peer leaf certificate SHA-256 matches pinnedCertFp
                // in constant time.
                if (error != null && isPinnedOrigin(error.getUrl()) && matchesPinnedCert(error.getCertificate())) {
                    handler.proceed();
                    return;
                }
                handler.cancel();
                uiHandler.post(new Runnable() {
                    @Override
                    public void run() {
                        showSetup();
                        discoveryLog.setText("TLS certificate rejected: missing or mismatched TOFU SHA-256 pin.");
                    }
                });
            }
        });
        webView.setOnTouchListener(new View.OnTouchListener() {
            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                if (ev.getAction() == MotionEvent.ACTION_DOWN) {
                    // Escape hatch: double-tap top-left 64x64 corner to reopen setup.
                    if (ev.getX() < 64f && ev.getY() < 64f) {
                        long now = System.currentTimeMillis();
                        if (now - lastCornerTapMs < 450L) {
                            showSetup();
                            return true;
                        }
                        lastCornerTapMs = now;
                    }
                }
                return false;
            }
        });

        root.addView(webView, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.MATCH_PARENT));

        setContentView(root);
    }

    private Button makeButton(String label, int bgColor) {
        Button b = new Button(this);
        b.setText(label);
        b.setTextColor(0xFFF4F4F4);
        b.setBackgroundColor(bgColor);
        b.setMinHeight(120);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = 14;
        b.setLayoutParams(lp);
        return b;
    }

    private void showSetup() {
        setupContainer.setVisibility(View.VISIBLE);
        webView.setVisibility(View.GONE);
    }

    private static int effectivePort(String scheme, int port) {
        if (port > 0) return port;
        if ("https".equals(scheme)) return 443;
        if ("http".equals(scheme)) return 80;
        return -1;
    }

    private void openHost(String rawUrl) {
        String normalized = rawUrl.trim();
        if (!normalized.startsWith("http://") && !normalized.startsWith("https://")) {
            normalized = "https://" + normalized;
        }
        Uri uri = Uri.parse(normalized);
        String scheme = uri.getScheme() != null ? uri.getScheme().toLowerCase() : "";
        String host = uri.getHost() != null ? uri.getHost().toLowerCase() : "";
        if ((!"http".equals(scheme) && !"https".equals(scheme)) || host.isEmpty() || uri.getUserInfo() != null) {
            discoveryLog.setText("Invalid host URL: " + rawUrl);
            return;
        }
        pinnedScheme = scheme;
        pinnedHost = host;
        pinnedPort = effectivePort(scheme, uri.getPort());
        prefs.edit().putString(KEY_HOST, normalized).apply();

        setupContainer.setVisibility(View.GONE);
        webView.setVisibility(View.VISIBLE);
        webView.loadUrl(normalized);
        applyImmersive(true);
    }

    private boolean isPinnedOrigin(String url) {
        if (pinnedHost.isEmpty() || pinnedScheme.isEmpty() || url == null) {
            return false;
        }
        Uri uri = Uri.parse(url);
        if (uri == null || uri.getUserInfo() != null) {
            return false;
        }
        String scheme = uri.getScheme() != null ? uri.getScheme().toLowerCase() : "";
        String host = uri.getHost() != null ? uri.getHost().toLowerCase() : "";
        int port = effectivePort(scheme, uri.getPort());
        return pinnedScheme.equals(scheme) && pinnedHost.equals(host) && pinnedPort == port;
    }

    private boolean matchesPinnedCert(SslCertificate sslCert) {
        if (sslCert == null || pinnedCertFp == null || pinnedCertFp.length() != 64) {
            return false;
        }
        byte[] expected = hexToBytes(pinnedCertFp);
        if (expected == null || expected.length != 32) {
            return false;
        }
        try {
            byte[] der = null;
            if (Build.VERSION.SDK_INT >= 29) {
                X509Certificate x509 = sslCert.getX509Certificate();
                if (x509 != null) {
                    der = x509.getEncoded();
                }
            }
            if (der == null) {
                Bundle bundle = SslCertificate.saveState(sslCert);
                if (bundle != null) {
                    byte[] raw = bundle.getByteArray("x509-certificate");
                    if (raw != null && raw.length > 0) {
                        Certificate cert = CertificateFactory.getInstance("X.509")
                                .generateCertificate(new ByteArrayInputStream(raw));
                        der = cert.getEncoded();
                    }
                }
            }
            if (der == null) {
                return false;
            }
            byte[] actual = MessageDigest.getInstance("SHA-256").digest(der);
            return MessageDigest.isEqual(expected, actual);
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static byte[] hexToBytes(String hex) {
        if (hex == null || hex.length() % 2 != 0) {
            return null;
        }
        int len = hex.length();
        byte[] out = new byte[len / 2];
        for (int i = 0; i < len; i += 2) {
            int hi = Character.digit(hex.charAt(i), 16);
            int lo = Character.digit(hex.charAt(i + 1), 16);
            if (hi < 0 || lo < 0) {
                return null;
            }
            out[i / 2] = (byte) ((hi << 4) + lo);
        }
        return out;
    }

    private void saveProfile(String target) {
        String existing = prefs.getString(KEY_PROFILES, "");
        if (!existing.contains(target)) {
            String next = existing.isEmpty() ? target : existing + "\n" + target;
            prefs.edit().putString(KEY_PROFILES, next).apply();
        }
    }

    private void startBoundedDiscovery() {
        if (scanning) {
            return;
        }
        // API 36+ runtime consent awareness for ACCESS_LOCAL_NETWORK.
        if (Build.VERSION.SDK_INT >= 36) {
            if (checkSelfPermission("android.permission.ACCESS_LOCAL_NETWORK") != 0) {
                requestPermissions(new String[]{"android.permission.ACCESS_LOCAL_NETWORK"}, REQ_LOCAL_NETWORK);
                discoveryLog.setText("Requesting ACCESS_LOCAL_NETWORK permission...");
                return;
            }
        }
        scanning = true;
        discoveryLog.setText("Scanning LAN (8s bounded window)...");
        acquireMulticastLock();

        final List<String> found = new ArrayList<String>();
        try {
            discoveryListener = new NsdManager.DiscoveryListener() {
                @Override
                public void onDiscoveryStarted(String regType) {}
                @Override
                public void onServiceFound(NsdServiceInfo service) {
                    if (nsdManager != null) {
                        nsdManager.resolveService(service, new NsdManager.ResolveListener() {
                            @Override
                            public void onResolveFailed(NsdServiceInfo info, int code) {}
                            @Override
                            public void onServiceResolved(final NsdServiceInfo info) {
                                final String addr = info.getHost().getHostAddress() + ":" + info.getPort();
                                uiHandler.post(new Runnable() {
                                    @Override
                                    public void run() {
                                        if (!found.contains(addr)) {
                                            found.add(addr);
                                            hostInput.setText("https://" + addr);
                                            discoveryLog.setText("Found: " + found.toString());
                                        }
                                    }
                                });
                            }
                        });
                    }
                }
                @Override
                public void onServiceLost(NsdServiceInfo service) {}
                @Override
                public void onDiscoveryStopped(String serviceType) {}
                @Override
                public void onStartDiscoveryFailed(String serviceType, int errorCode) { stopDiscovery(); }
                @Override
                public void onStopDiscoveryFailed(String serviceType, int errorCode) { stopDiscovery(); }
            };
            nsdManager.discoverServices(SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, discoveryListener);
        } catch (Throwable t) {
            discoveryLog.setText("mDNS error: " + t.getMessage());
        }

        // Companion UDP broadcast beacon probe.
        new Thread(new Runnable() {
            @Override
            public void run() {
                DatagramSocket sock = null;
                try {
                    sock = new DatagramSocket();
                    sock.setBroadcast(true);
                    sock.setSoTimeout(2000);
                    byte[] msg = "CYBERDECK_DISCOVER".getBytes("UTF-8");
                    DatagramPacket pkt = new DatagramPacket(msg, msg.length,
                            InetAddress.getByName("255.255.255.255"), 9445);
                    sock.send(pkt);
                    byte[] buf = new byte[1024];
                    DatagramPacket resp = new DatagramPacket(buf, buf.length);
                    sock.receive(resp);
                    final String body = new String(resp.getData(), 0, resp.getLength(), "UTF-8");
                    uiHandler.post(new Runnable() {
                        @Override
                        public void run() {
                            discoveryLog.setText("Beacon: " + body);
                        }
                    });
                } catch (Throwable ignored) {
                } finally {
                    if (sock != null) sock.close();
                }
            }
        }).start();

        // Strictly release MulticastLock after bounded 8s scan.
        uiHandler.postDelayed(new Runnable() {
            @Override
            public void run() {
                stopDiscovery();
            }
        }, 8000L);
    }

    private void acquireMulticastLock() {
        try {
            WifiManager wm = (WifiManager) getApplicationContext().getSystemService(Context.WIFI_SERVICE);
            if (wm != null) {
                multicastLock = wm.createMulticastLock("cyberdeck_mdns");
                multicastLock.setReferenceCounted(false);
                multicastLock.acquire();
            }
        } catch (Throwable ignored) {}
    }

    private void stopDiscovery() {
        scanning = false;
        if (nsdManager != null && discoveryListener != null) {
            try {
                nsdManager.stopServiceDiscovery(discoveryListener);
            } catch (Throwable ignored) {}
            discoveryListener = null;
        }
        if (multicastLock != null && multicastLock.isHeld()) {
            try {
                multicastLock.release();
            } catch (Throwable ignored) {}
            multicastLock = null;
        }
    }

    private void applyImmersive(boolean enabled) {
        View decor = getWindow().getDecorView();
        if (enabled && Build.VERSION.SDK_INT >= 19) {
            decor.setSystemUiVisibility(
                    View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
                    | View.SYSTEM_UI_FLAG_FULLSCREEN
                    | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                    | View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                    | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
                    | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN);
        } else {
            decor.setSystemUiVisibility(View.SYSTEM_UI_FLAG_VISIBLE);
        }
    }

    @Override
    public boolean onKeyDown(int keyCode, KeyEvent event) {
        if (keyCode == KeyEvent.KEYCODE_VOLUME_DOWN) {
            volDownHeld = true;
        }
        // Escape hatch: VolDown + Back reopens host setup screen.
        if (keyCode == KeyEvent.KEYCODE_BACK && volDownHeld) {
            showSetup();
            return true;
        }
        return super.onKeyDown(keyCode, event);
    }

    @Override
    public boolean onKeyUp(int keyCode, KeyEvent event) {
        if (keyCode == KeyEvent.KEYCODE_VOLUME_DOWN) {
            volDownHeld = false;
        }
        return super.onKeyUp(keyCode, event);
    }

    @Override
    protected void onPause() {
        super.onPause();
        stopDiscovery();
    }

    /**
     * Strictly origin-pinned native bridge exposed as window.CyberdeckNative.
     */
    private final class CyberdeckNativeBridge {
        private boolean checkOrigin() {
            final String[] urlBox = new String[1];
            final Object lock = new Object();
            uiHandler.post(new Runnable() {
                @Override
                public void run() {
                    synchronized (lock) {
                        urlBox[0] = webView.getUrl();
                        lock.notifyAll();
                    }
                }
            });
            synchronized (lock) {
                try {
                    lock.wait(250L);
                } catch (InterruptedException ignored) {}
            }
            return isPinnedOrigin(urlBox[0]);
        }

        @JavascriptInterface
        public String getDeviceInfo() {
            if (!checkOrigin()) {
                return "{\"error\":\"origin_denied\"}";
            }
            try {
                Intent bat = registerReceiver(null, new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
                int level = bat != null ? bat.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) : -1;
                int scale = bat != null ? bat.getIntExtra(BatteryManager.EXTRA_SCALE, 100) : 100;
                int tempTenths = bat != null ? bat.getIntExtra(BatteryManager.EXTRA_TEMPERATURE, 0) : 0;
                int status = bat != null ? bat.getIntExtra(BatteryManager.EXTRA_STATUS, -1) : -1;
                boolean charging = status == BatteryManager.BATTERY_STATUS_CHARGING
                        || status == BatteryManager.BATTERY_STATUS_FULL;
                JSONObject o = new JSONObject();
                o.put("batteryPct", scale > 0 ? (level * 100) / scale : -1);
                o.put("charging", charging);
                o.put("tempC", tempTenths / 10.0);
                o.put("model", Build.MANUFACTURER + " " + Build.MODEL);
                o.put("sdk", Build.VERSION.SDK_INT);
                return o.toString();
            } catch (Throwable t) {
                return "{\"error\":\"unavailable\"}";
            }
        }

        @JavascriptInterface
        public boolean setBrightness(final float value) {
            if (!checkOrigin()) return false;
            final float clamped = Math.max(0.02f, Math.min(1.0f, value));
            uiHandler.post(new Runnable() {
                @Override
                public void run() {
                    WindowManager.LayoutParams lp = getWindow().getAttributes();
                    lp.screenBrightness = clamped;
                    getWindow().setAttributes(lp);
                }
            });
            return true;
        }

        @JavascriptInterface
        public boolean keepScreenOn(final boolean on) {
            if (!checkOrigin()) return false;
            uiHandler.post(new Runnable() {
                @Override
                public void run() {
                    if (on) {
                        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
                    } else {
                        getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
                    }
                }
            });
            return true;
        }

        @JavascriptInterface
        public boolean setImmersive(final boolean enabled) {
            if (!checkOrigin()) return false;
            uiHandler.post(new Runnable() {
                @Override
                public void run() {
                    applyImmersive(enabled);
                }
            });
            return true;
        }

        @JavascriptInterface
        public boolean vibrate(int ms) {
            if (!checkOrigin()) return false;
            int dur = Math.max(10, Math.min(500, ms));
            try {
                Vibrator v = (Vibrator) getSystemService(Context.VIBRATOR_SERVICE);
                if (v == null) return false;
                if (Build.VERSION.SDK_INT >= 26) {
                    v.vibrate(VibrationEffect.createOneShot(dur, VibrationEffect.DEFAULT_AMPLITUDE));
                } else {
                    v.vibrate(dur);
                }
                return true;
            } catch (Throwable t) {
                return false;
            }
        }
    }
}
