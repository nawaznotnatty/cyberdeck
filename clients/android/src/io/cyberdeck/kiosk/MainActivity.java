package io.cyberdeck.kiosk;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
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
import android.os.SystemClock;
import android.os.VibrationEffect;
import android.os.Vibrator;
import android.text.Editable;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.HapticFeedbackConstants;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.ViewParent;
import android.view.WindowManager;
import android.webkit.JavascriptInterface;
import android.webkit.SslErrorHandler;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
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
import java.net.SocketTimeoutException;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.security.cert.X509Certificate;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import org.json.JSONArray;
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
    private static final int BEACON_PORT = 9445;
    private static final long SCAN_WINDOW_MS = 8000L;

    private final Handler uiHandler = new Handler(Looper.getMainLooper());
    private WebView webView;
    private ScrollView setupScroll;
    private LinearLayout setupContainer;
    private LinearLayout discoveredHostsContainer;
    private LinearLayout savedProfilesContainer;
    private TextView discoveryLog;
    private EditText hostInput;
    private EditText fpInput;
    private SharedPreferences prefs;

    private NsdManager nsdManager;
    private NsdManager.DiscoveryListener discoveryListener;
    private WifiManager.MulticastLock multicastLock;
    private volatile boolean scanning = false;
    private volatile DatagramSocket activeBeaconSocket;

    private final Object resolveLock = new Object();
    private final List<NsdServiceInfo> pendingResolves = new ArrayList<NsdServiceInfo>();
    private boolean resolvingService = false;

    // UI-thread only map keyed by full URL (scheme://host:port).
    private final Map<String, DiscoveredHost> discoveredHosts = new LinkedHashMap<String, DiscoveredHost>();

    private final Runnable stopDiscoveryRunnable = new Runnable() {
        @Override
        public void run() {
            stopDiscovery();
            if (discoveryLog != null) {
                int count = discoveredHosts.size();
                String current = discoveryLog.getText() != null ? discoveryLog.getText().toString() : "";
                if (current.startsWith("Scanning LAN")) {
                    discoveryLog.setText("Scan complete: " + count + " host(s) discovered.");
                }
            }
        }
    };

    private volatile String pinnedScheme = "";
    private volatile String pinnedHost = "";
    private volatile int pinnedPort = -1;
    private volatile String pinnedCertFp = "";
    private volatile String lastKnownWebUrl = "";
    private boolean volDownHeld = false;

    private Vibrator vibrator;
    private boolean hasVibrator = false;
    private final KioskGesture.HapticThrottle hapticThrottle = new KioskGesture.HapticThrottle();
    private KioskGesture.CornerDoubleTapDetector cornerDetector;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        prefs = getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        nsdManager = (NsdManager) getSystemService(Context.NSD_SERVICE);
        vibrator = (Vibrator) getSystemService(Context.VIBRATOR_SERVICE);
        hasVibrator = vibrator != null && vibrator.hasVibrator();
        cornerDetector = new KioskGesture.CornerDoubleTapDetector(
                dpToPx(64),
                dpToPx(24),
                KioskGesture.CornerDoubleTapDetector.DEFAULT_WINDOW_MS);

        buildUI();
        applyImmersive(true);

        pinnedCertFp = prefs.getString(KEY_PINNED_FP, "").trim().toLowerCase(Locale.US);
        String savedHost = prefs.getString(KEY_HOST, "");
        if (!savedHost.isEmpty()) {
            openHost(savedHost);
        } else {
            showSetup();
        }
    }

    private int dpToPx(int dp) {
        return (int) Math.ceil(TypedValue.applyDimension(
                TypedValue.COMPLEX_UNIT_DIP, dp, getResources().getDisplayMetrics()));
    }

    private GradientDrawable makeSurfaceDrawable(int bgColor, int borderColor) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(bgColor);
        d.setStroke(Math.max(1, dpToPx(1)), borderColor);
        d.setCornerRadius(0f);
        return d;
    }

    private void buildUI() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(0xFF0A0A0A);

        // Setup / multi-host connection screen inside a ScrollView so small kiosks never clip.
        setupScroll = new ScrollView(this);
        setupScroll.setBackgroundColor(0xFF0A0A0A);

        setupContainer = new LinearLayout(this);
        setupContainer.setOrientation(LinearLayout.VERTICAL);
        int pad = dpToPx(16);
        setupContainer.setPadding(pad, pad, pad, pad);
        setupContainer.setBackgroundColor(0xFF0A0A0A);

        TextView title = new TextView(this);
        title.setText("CYBERDECK // KIOSK");
        title.setTextColor(0xFFF4F4F4);
        title.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        title.setTextSize(20f);
        setupContainer.addView(title);

        TextView sub = new TextView(this);
        sub.setText("LAN, Tailscale, or USB Wired (127.0.0.1:9443)");
        sub.setTextColor(0xFF8E8E8E);
        sub.setTypeface(Typeface.MONOSPACE);
        sub.setPadding(0, dpToPx(4), 0, dpToPx(12));
        setupContainer.addView(sub);

        int minTouchPx = dpToPx(48);
        int inputPadH = dpToPx(12);
        int inputPadV = dpToPx(10);

        hostInput = new EditText(this);
        hostInput.setHint("http://127.0.0.1:9443 or https://192.168.1.10:9443");
        hostInput.setTextColor(0xFFF4F4F4);
        hostInput.setHintTextColor(0xFF666666);
        hostInput.setTypeface(Typeface.MONOSPACE);
        hostInput.setBackground(makeSurfaceDrawable(0xFF141414, 0xFF2A2A2A));
        hostInput.setMinHeight(minTouchPx);
        hostInput.setMinimumHeight(minTouchPx);
        hostInput.setPadding(inputPadH, inputPadV, inputPadH, inputPadV);
        hostInput.setSingleLine(true);
        String initialHost = prefs.getString(KEY_HOST, "http://127.0.0.1:9443");
        hostInput.setText(initialHost);
        hostInput.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {}

            @Override
            public void afterTextChanged(Editable s) {
                if (discoveryLog == null) {
                    return;
                }
                String text = s != null ? s.toString() : "";
                String warn = getCleartextWarningIfBlocked(text);
                if (warn != null) {
                    discoveryLog.setText(warn);
                } else {
                    CharSequence cur = discoveryLog.getText();
                    if (cur != null && cur.toString().startsWith("WARNING (Android 9+")) {
                        discoveryLog.setText("Ready.");
                    }
                }
            }
        });
        setupContainer.addView(hostInput);

        fpInput = new EditText(this);
        fpInput.setHint("Optional TOFU TLS SHA-256 cert fingerprint (64 hex)");
        fpInput.setTextColor(0xFFF4F4F4);
        fpInput.setHintTextColor(0xFF666666);
        fpInput.setTypeface(Typeface.MONOSPACE);
        fpInput.setBackground(makeSurfaceDrawable(0xFF141414, 0xFF2A2A2A));
        fpInput.setMinHeight(minTouchPx);
        fpInput.setMinimumHeight(minTouchPx);
        fpInput.setPadding(inputPadH, inputPadV, inputPadH, inputPadV);
        fpInput.setSingleLine(true);
        LinearLayout.LayoutParams fpLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT);
        fpLp.topMargin = dpToPx(8);
        fpInput.setLayoutParams(fpLp);
        fpInput.setText(prefs.getString(KEY_PINNED_FP, ""));
        setupContainer.addView(fpInput);

        Button connectBtn = makeButton("CONNECT HOST", 0xFFD71921);
        connectBtn.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                String target = hostInput.getText().toString().trim();
                String fp = fpInput.getText().toString().trim().toLowerCase(Locale.US);
                prefs.edit().putString(KEY_PINNED_FP, fp).apply();
                pinnedCertFp = fp;
                if (target.isEmpty()) {
                    discoveryLog.setText("Enter a host URL.");
                    return;
                }
                if (!fp.isEmpty() && !isValidSha256Hex(fp)) {
                    discoveryLog.setText("Invalid TLS SHA-256 fingerprint: expected 64 hex characters.");
                    return;
                }
                String warn = getCleartextWarningIfBlocked(target);
                if (warn != null) {
                    discoveryLog.setText(warn);
                    return;
                }
                openHost(target);
            }
        });
        setupContainer.addView(connectBtn);

        Button usbBtn = makeButton("USB WIRED (127.0.0.1:9443)", 0xFF141414);
        usbBtn.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                String usbUrl = "http://127.0.0.1:9443";
                hostInput.setText(usbUrl);
                openHost(usbUrl);
            }
        });
        setupContainer.addView(usbBtn);

        Button scanBtn = makeButton("SCAN LAN (mDNS + BEACON)", 0xFF141414);
        scanBtn.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                startBoundedDiscovery();
            }
        });
        setupContainer.addView(scanBtn);

        TextView discoveredHeader = new TextView(this);
        discoveredHeader.setText("DISCOVERED HOSTS");
        discoveredHeader.setTextColor(0xFF8E8E8E);
        discoveredHeader.setTypeface(Typeface.MONOSPACE);
        discoveredHeader.setPadding(0, dpToPx(14), 0, dpToPx(4));
        setupContainer.addView(discoveredHeader);

        discoveredHostsContainer = new LinearLayout(this);
        discoveredHostsContainer.setOrientation(LinearLayout.VERTICAL);
        setupContainer.addView(discoveredHostsContainer);
        renderDiscoveredHosts();

        TextView profilesHeader = new TextView(this);
        profilesHeader.setText("SAVED PROFILES");
        profilesHeader.setTextColor(0xFF8E8E8E);
        profilesHeader.setTypeface(Typeface.MONOSPACE);
        profilesHeader.setPadding(0, dpToPx(14), 0, dpToPx(4));
        setupContainer.addView(profilesHeader);

        savedProfilesContainer = new LinearLayout(this);
        savedProfilesContainer.setOrientation(LinearLayout.VERTICAL);
        setupContainer.addView(savedProfilesContainer);
        renderSavedProfiles();

        discoveryLog = new TextView(this);
        discoveryLog.setTextColor(0xFFAAAAAA);
        discoveryLog.setTypeface(Typeface.MONOSPACE);
        discoveryLog.setPadding(0, dpToPx(12), 0, dpToPx(10));
        String initialWarn = getCleartextWarningIfBlocked(initialHost);
        discoveryLog.setText(initialWarn != null ? initialWarn : "Ready.");
        setupContainer.addView(discoveryLog);

        setupScroll.addView(setupContainer, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT));

        root.addView(setupScroll, new LinearLayout.LayoutParams(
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
            @SuppressWarnings("deprecation")
            @Override
            public boolean shouldOverrideUrlLoading(WebView view, String url) {
                return !isPinnedOrigin(url);
            }

            @Override
            public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                if (Build.VERSION.SDK_INT >= 21 && request != null && request.getUrl() != null) {
                    return !isPinnedOrigin(request.getUrl().toString());
                }
                return true;
            }

            @Override
            public void onPageStarted(WebView view, String url, Bitmap favicon) {
                lastKnownWebUrl = url != null ? url : "";
            }

            @Override
            public void onPageFinished(WebView view, String url) {
                lastKnownWebUrl = url != null ? url : "";
            }

            @Override
            public void onReceivedSslError(WebView view, SslErrorHandler handler, SslError error) {
                lastKnownWebUrl = "";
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
                        if (discoveryLog != null) {
                            discoveryLog.setText("TLS certificate rejected: missing or mismatched TOFU SHA-256 pin.");
                        }
                    }
                });
            }

            @SuppressWarnings("deprecation")
            @Override
            public void onReceivedError(WebView view, int errorCode, String description, String failingUrl) {
                lastKnownWebUrl = "";
            }

            @Override
            public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
                if (Build.VERSION.SDK_INT >= 23 && request != null && request.isForMainFrame()) {
                    lastKnownWebUrl = "";
                }
            }
        });
        webView.setOnTouchListener(new View.OnTouchListener() {
            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                if (cornerDetector == null) {
                    return false;
                }
                long now = SystemClock.elapsedRealtime();
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        cornerDetector.onDown(ev.getX(), ev.getY(), now);
                        break;
                    case MotionEvent.ACTION_MOVE:
                        cornerDetector.onMove(ev.getX(), ev.getY());
                        break;
                    case MotionEvent.ACTION_UP:
                        if (cornerDetector.onUp(ev.getX(), ev.getY(), now)) {
                            showSetup();
                            return true;
                        }
                        break;
                    case MotionEvent.ACTION_CANCEL:
                    case MotionEvent.ACTION_POINTER_DOWN:
                        cornerDetector.onCancel();
                        break;
                    default:
                        break;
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
        b.setTypeface(Typeface.MONOSPACE);
        int borderColor = (bgColor == 0xFFD71921) ? 0xFFD71921 : 0xFF2A2A2A;
        b.setBackground(makeSurfaceDrawable(bgColor, borderColor));
        int minPx = dpToPx(48);
        b.setMinHeight(minPx);
        b.setMinimumHeight(minPx);
        int hPad = dpToPx(14);
        int vPad = dpToPx(10);
        b.setPadding(hPad, vPad, hPad, vPad);
        b.setAllCaps(false);
        b.setHapticFeedbackEnabled(true);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dpToPx(8);
        b.setLayoutParams(lp);
        return b;
    }

    private void showSetup() {
        lastKnownWebUrl = "";
        if (cornerDetector != null) {
            cornerDetector.reset();
        }
        if (webView != null) {
            webView.stopLoading();
            webView.onPause();
            webView.setVisibility(View.GONE);
        }
        if (setupScroll != null) {
            setupScroll.setVisibility(View.VISIBLE);
        }
        renderSavedProfiles();
        String cur = hostInput != null ? hostInput.getText().toString().trim() : "";
        String warn = getCleartextWarningIfBlocked(cur);
        if (warn != null && discoveryLog != null) {
            discoveryLog.setText(warn);
        }
    }

    private static int effectivePort(String scheme, int port) {
        return OriginPin.effectivePort(scheme, port);
    }

    private String getCleartextWarningIfBlocked(String rawUrl) {
        return OriginPin.cleartextWarningIfBlocked(Build.VERSION.SDK_INT, rawUrl);
    }

    private void openHost(String rawUrl) {
        String normalized = OriginPin.normalizeHostUrl(rawUrl);
        Uri uri = Uri.parse(normalized);
        String scheme = uri.getScheme() != null ? uri.getScheme().toLowerCase(Locale.US) : "";
        String host = uri.getHost() != null ? uri.getHost().toLowerCase(Locale.US) : "";
        if ((!"http".equals(scheme) && !"https".equals(scheme)) || host.isEmpty() || uri.getUserInfo() != null) {
            showSetup();
            discoveryLog.setText("Invalid host URL: " + rawUrl);
            return;
        }
        String cleartextWarn = getCleartextWarningIfBlocked(normalized);
        if (cleartextWarn != null) {
            showSetup();
            discoveryLog.setText(cleartextWarn);
            return;
        }

        lastKnownWebUrl = "";
        if (webView != null) {
            webView.stopLoading();
        }
        pinnedScheme = scheme;
        pinnedHost = host;
        pinnedPort = effectivePort(scheme, uri.getPort());
        prefs.edit().putString(KEY_HOST, normalized).apply();
        saveProfile(normalized);

        setupScroll.setVisibility(View.GONE);
        webView.setVisibility(View.VISIBLE);
        webView.onResume();
        webView.resumeTimers();
        webView.loadUrl(normalized);
        applyImmersive(true);
    }

    private boolean isPinnedOrigin(String url) {
        if (url == null || url.isEmpty()) {
            return false;
        }
        Uri uri = Uri.parse(url);
        if (uri == null) {
            return false;
        }
        return OriginPin.isSameOrigin(pinnedScheme, pinnedHost, pinnedPort, uri.getScheme(), uri.getHost(), uri.getPort(), uri.getUserInfo());
    }

    private boolean matchesPinnedCert(SslCertificate sslCert) {
        if (sslCert == null || !OriginPin.isValidSha256Hex(pinnedCertFp)) {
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
            return OriginPin.matchesDerSha256(pinnedCertFp, der);
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isValidSha256Hex(String hex) {
        return OriginPin.isValidSha256Hex(hex);
    }

    private List<String> loadSavedProfiles() {
        return ProfileList.parse(prefs.getString(KEY_PROFILES, ""));
    }

    private void saveProfile(String target) {
        List<String> updated = ProfileList.add(loadSavedProfiles(), target);
        prefs.edit().putString(KEY_PROFILES, ProfileList.serialize(updated)).apply();
        renderSavedProfiles();
    }

    private void removeProfile(String target) {
        List<String> updated = ProfileList.remove(loadSavedProfiles(), target);
        prefs.edit().putString(KEY_PROFILES, ProfileList.serialize(updated)).apply();
        renderSavedProfiles();
    }

    private void renderSavedProfiles() {
        if (savedProfilesContainer == null) {
            return;
        }
        savedProfilesContainer.removeAllViews();
        List<String> profiles = loadSavedProfiles();
        if (profiles.isEmpty()) {
            TextView empty = new TextView(this);
            empty.setText("(none)");
            empty.setTextColor(0xFF666666);
            empty.setTypeface(Typeface.MONOSPACE);
            empty.setPadding(0, dpToPx(4), 0, dpToPx(4));
            savedProfilesContainer.addView(empty);
            return;
        }
        for (int i = 0; i < profiles.size(); i++) {
            final String profileUrl = profiles.get(i);
            Button btn = makeButton("CONNECT: " + profileUrl, 0xFF141414);
            btn.setOnClickListener(new View.OnClickListener() {
                @Override
                public void onClick(View v) {
                    v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                    hostInput.setText(profileUrl);
                    String warn = getCleartextWarningIfBlocked(profileUrl);
                    if (warn != null) {
                        discoveryLog.setText(warn);
                        return;
                    }
                    openHost(profileUrl);
                }
            });
            btn.setOnLongClickListener(new View.OnLongClickListener() {
                @Override
                public boolean onLongClick(View v) {
                    v.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
                    removeProfile(profileUrl);
                    if (discoveryLog != null) {
                        discoveryLog.setText("Removed profile: " + profileUrl);
                    }
                    return true;
                }
            });
            savedProfilesContainer.addView(btn);
        }
    }

    private void addDiscoveredHost(DiscoveredHost host) {
        if (host == null || host.url == null || host.url.isEmpty()) {
            return;
        }
        DiscoveredHost existing = discoveredHosts.get(host.url);
        if (existing != null) {
            DiscoveredHost merged = existing.mergeWith(host);
            if (merged == null) {
                return;
            }
            discoveredHosts.put(host.url, merged);
        } else {
            discoveredHosts.put(host.url, host);
        }
        renderDiscoveredHosts();
    }

    private void renderDiscoveredHosts() {
        if (discoveredHostsContainer == null) {
            return;
        }
        discoveredHostsContainer.removeAllViews();
        if (discoveredHosts.isEmpty()) {
            TextView empty = new TextView(this);
            empty.setText(scanning ? "(scanning...)" : "(none discovered yet)");
            empty.setTextColor(0xFF666666);
            empty.setTypeface(Typeface.MONOSPACE);
            empty.setPadding(0, dpToPx(4), 0, dpToPx(4));
            discoveredHostsContainer.addView(empty);
            return;
        }
        for (final DiscoveredHost item : discoveredHosts.values()) {
            Button btn = makeButton(item.label, 0xFF141414);
            btn.setOnClickListener(new View.OnClickListener() {
                @Override
                public void onClick(View v) {
                    v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                    selectDiscoveredHost(item);
                }
            });
            discoveredHostsContainer.addView(btn);
        }
    }

    private void selectDiscoveredHost(DiscoveredHost host) {
        hostInput.setText(host.url);
        String currentFp = fpInput.getText().toString().trim();
        boolean populatedFp = false;
        // Populate fpInput ONLY if empty AND certFp is a valid 64-hex SHA-256 string (never truncated mDNS fp=).
        if (currentFp.isEmpty() && isValidSha256Hex(host.certFp)) {
            fpInput.setText(host.certFp.toLowerCase(Locale.US));
            populatedFp = true;
        }
        StringBuilder msg = new StringBuilder();
        String warn = getCleartextWarningIfBlocked(host.url);
        if (warn != null) {
            msg.append(warn).append('\n');
        }
        msg.append("Selected: ").append(host.url);
        if (populatedFp) {
            msg.append("\nLoaded TOFU SHA-256 fingerprint from UDP beacon.");
        } else if (host.tls && fpInput.getText().toString().trim().isEmpty()) {
            msg.append("\nTip: Enter 64-hex SHA-256 fingerprint if host uses a self-signed certificate.");
        }
        discoveryLog.setText(msg.toString());
    }

    private void startBoundedDiscovery() {
        if (scanning) {
            return;
        }
        // API 36+ runtime consent awareness for ACCESS_LOCAL_NETWORK.
        if (Build.VERSION.SDK_INT >= 36) {
            if (checkSelfPermission("android.permission.ACCESS_LOCAL_NETWORK") != PackageManager.PERMISSION_GRANTED) {
                requestPermissions(new String[]{"android.permission.ACCESS_LOCAL_NETWORK"}, REQ_LOCAL_NETWORK);
                discoveryLog.setText("Requesting ACCESS_LOCAL_NETWORK permission...");
                return;
            }
        }
        scanning = true;
        discoveredHosts.clear();
        renderDiscoveredHosts();
        discoveryLog.setText("Scanning LAN (8s bounded window)...");
        acquireMulticastLock();

        if (nsdManager != null) {
            try {
                discoveryListener = new NsdManager.DiscoveryListener() {
                    @Override
                    public void onDiscoveryStarted(String regType) {}

                    @Override
                    public void onServiceFound(NsdServiceInfo service) {
                        enqueueResolve(service);
                    }

                    @Override
                    public void onServiceLost(NsdServiceInfo service) {}

                    @Override
                    public void onDiscoveryStopped(String serviceType) {}

                    @Override
                    public void onStartDiscoveryFailed(String serviceType, int errorCode) {
                        uiHandler.post(new Runnable() {
                            @Override
                            public void run() {
                                stopDiscovery();
                            }
                        });
                    }

                    @Override
                    public void onStopDiscoveryFailed(String serviceType, int errorCode) {
                        uiHandler.post(new Runnable() {
                            @Override
                            public void run() {
                                stopDiscovery();
                            }
                        });
                    }
                };
                nsdManager.discoverServices(SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, discoveryListener);
            } catch (Throwable t) {
                discoveryLog.setText("mDNS error: " + t.getMessage());
            }
        }

        // Companion UDP broadcast beacon probe: receive loop until SocketTimeoutException or scan end.
        new Thread(new Runnable() {
            @Override
            public void run() {
                DatagramSocket sock = null;
                try {
                    sock = new DatagramSocket();
                    activeBeaconSocket = sock;
                    sock.setBroadcast(true);
                    sock.setSoTimeout(2500);
                    byte[] msg = "CYBERDECK_DISCOVER".getBytes("UTF-8");
                    DatagramPacket pkt = new DatagramPacket(msg, msg.length,
                            InetAddress.getByName("255.255.255.255"), BEACON_PORT);
                    sock.send(pkt);

                    byte[] buf = new byte[4096];
                    long deadlineMs = System.currentTimeMillis() + (SCAN_WINDOW_MS - 500L);
                    while (scanning && System.currentTimeMillis() < deadlineMs) {
                        DatagramPacket resp = new DatagramPacket(buf, buf.length);
                        try {
                            sock.receive(resp);
                        } catch (SocketTimeoutException timeout) {
                            break;
                        }
                        String body = new String(resp.getData(), 0, resp.getLength(), "UTF-8").trim();
                        if (!body.isEmpty()) {
                            parseBeaconResponse(body, resp.getAddress());
                        }
                    }
                } catch (Throwable ignored) {
                } finally {
                    activeBeaconSocket = null;
                    if (sock != null) {
                        try {
                            sock.close();
                        } catch (Throwable ignored) {}
                    }
                }
            }
        }, "cyberdeck-beacon-scan").start();

        // Strictly release MulticastLock after bounded 8s scan.
        uiHandler.removeCallbacks(stopDiscoveryRunnable);
        uiHandler.postDelayed(stopDiscoveryRunnable, SCAN_WINDOW_MS);
    }

    private void enqueueResolve(NsdServiceInfo service) {
        if (service == null || !scanning) {
            return;
        }
        NsdServiceInfo next = null;
        synchronized (resolveLock) {
            if (!resolvingService) {
                resolvingService = true;
                next = service;
            } else {
                pendingResolves.add(service);
            }
        }
        if (next != null) {
            startResolve(next);
        }
    }

    private void resolveNextService() {
        NsdServiceInfo next = null;
        synchronized (resolveLock) {
            if (scanning && !pendingResolves.isEmpty()) {
                next = pendingResolves.remove(0);
            } else {
                resolvingService = false;
            }
        }
        if (next != null) {
            startResolve(next);
        }
    }

    private void startResolve(NsdServiceInfo service) {
        if (nsdManager == null || !scanning) {
            synchronized (resolveLock) {
                resolvingService = false;
                pendingResolves.clear();
            }
            return;
        }
        try {
            nsdManager.resolveService(service, new NsdManager.ResolveListener() {
                @Override
                public void onResolveFailed(NsdServiceInfo info, int code) {
                    resolveNextService();
                }

                @Override
                public void onServiceResolved(NsdServiceInfo info) {
                    try {
                        InetAddress hostAddr = info != null ? info.getHost() : null;
                        int port = info != null ? info.getPort() : 0;
                        if (hostAddr != null && port > 0) {
                            String ip = hostAddr.getHostAddress();
                            if (ip != null && !ip.isEmpty()) {
                                String hostPart = (ip.indexOf(':') >= 0 && !ip.startsWith("["))
                                        ? ("[" + ip + "]")
                                        : ip;
                                boolean tls = true;
                                if (Build.VERSION.SDK_INT >= 21) {
                                    Map<String, byte[]> attrs = info.getAttributes();
                                    if (attrs != null) {
                                        byte[] tlsBytes = attrs.get("tls");
                                        if (tlsBytes != null) {
                                            String tlsStr = new String(tlsBytes, "UTF-8").trim();
                                            tls = "1".equals(tlsStr) || "true".equalsIgnoreCase(tlsStr);
                                        }
                                        // Never copy truncated mDNS TXT fp= (16 hex chars) into certFp.
                                    }
                                }
                                String scheme = tls ? "https://" : "http://";
                                final String fullUrl = scheme + hostPart + ":" + port;
                                String svcName = info.getServiceName() != null ? info.getServiceName().trim() : "";
                                if (svcName.isEmpty()) {
                                    svcName = "Cyberdeck";
                                }
                                final String label = svcName + " (" + fullUrl + ") [mDNS]";
                                final boolean finalTls = tls;
                                uiHandler.post(new Runnable() {
                                    @Override
                                    public void run() {
                                        addDiscoveredHost(new DiscoveredHost(fullUrl, label, "", finalTls, "mDNS"));
                                    }
                                });
                            }
                        }
                    } catch (Throwable ignored) {
                    } finally {
                        resolveNextService();
                    }
                }
            });
        } catch (Throwable t) {
            resolveNextService();
        }
    }

    private void parseBeaconResponse(String body, InetAddress senderAddr) {
        try {
            JSONObject obj = new JSONObject(body);
            String hostId = obj.optString("hostId", "").trim();
            String hostname = obj.optString("hostname", "").trim();
            int port = obj.optInt("port", 0);
            boolean tls = obj.optBoolean("tls", false);
            String rawFp = obj.optString("certFp", "").trim().toLowerCase(Locale.US);
            final String validFp = isValidSha256Hex(rawFp) ? rawFp : "";
            String scheme = tls ? "https://" : "http://";

            List<String> targets = new ArrayList<String>();
            JSONArray hostsArr = obj.optJSONArray("hosts");
            if (hostsArr != null) {
                for (int i = 0; i < hostsArr.length(); i++) {
                    String entry = hostsArr.optString(i, "").trim();
                    if (!entry.isEmpty()) {
                        targets.add(entry);
                    }
                }
            }
            if (targets.isEmpty() && senderAddr != null && port > 0) {
                String senderIp = senderAddr.getHostAddress();
                if (senderIp != null && !senderIp.isEmpty()) {
                    String hostPart = (senderIp.indexOf(':') >= 0 && !senderIp.startsWith("["))
                            ? ("[" + senderIp + "]")
                            : senderIp;
                    targets.add(hostPart + ":" + port);
                }
            }

            String displayName = !hostname.isEmpty() ? hostname : (!hostId.isEmpty() ? hostId : "Cyberdeck");
            final List<DiscoveredHost> parsed = new ArrayList<DiscoveredHost>();
            for (int i = 0; i < targets.size(); i++) {
                String addr = OriginPin.stripHttpScheme(targets.get(i));
                if (addr.isEmpty()) {
                    continue;
                }
                if (addr.indexOf(':') < 0 && port > 0) {
                    addr = addr + ":" + port;
                }
                String fullUrl = scheme + addr;
                StringBuilder label = new StringBuilder();
                label.append(displayName).append(" (").append(fullUrl).append(") [BEACON]");
                if (!validFp.isEmpty()) {
                    label.append(" [PIN]");
                }
                parsed.add(new DiscoveredHost(fullUrl, label.toString(), validFp, tls, "BEACON"));
            }

            if (!parsed.isEmpty()) {
                uiHandler.post(new Runnable() {
                    @Override
                    public void run() {
                        for (int i = 0; i < parsed.size(); i++) {
                            addDiscoveredHost(parsed.get(i));
                        }
                    }
                });
            }
        } catch (Throwable ignored) {}
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode == REQ_LOCAL_NETWORK) {
            if (grantResults != null && grantResults.length > 0 && grantResults[0] == PackageManager.PERMISSION_GRANTED) {
                startBoundedDiscovery();
            } else if (discoveryLog != null) {
                discoveryLog.setText("ACCESS_LOCAL_NETWORK permission denied; LAN scan unavailable.");
            }
        }
    }

    private void acquireMulticastLock() {
        try {
            if (multicastLock != null && multicastLock.isHeld()) {
                return;
            }
            WifiManager wm = (WifiManager) getApplicationContext().getSystemService(Context.WIFI_SERVICE);
            if (wm != null) {
                if (multicastLock == null) {
                    multicastLock = wm.createMulticastLock("cyberdeck_mdns");
                    multicastLock.setReferenceCounted(false);
                }
                if (!multicastLock.isHeld()) {
                    multicastLock.acquire();
                }
            }
        } catch (Throwable ignored) {}
    }

    private void stopDiscovery() {
        scanning = false;
        uiHandler.removeCallbacks(stopDiscoveryRunnable);
        synchronized (resolveLock) {
            resolvingService = false;
            pendingResolves.clear();
        }
        DatagramSocket sock = activeBeaconSocket;
        activeBeaconSocket = null;
        if (sock != null) {
            try {
                sock.close();
            } catch (Throwable ignored) {}
        }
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

    @SuppressWarnings("deprecation")
    @Override
    public void onBackPressed() {
        if (webView != null && webView.getVisibility() == View.VISIBLE && webView.canGoBack()) {
            webView.goBack();
            return;
        }
        super.onBackPressed();
    }

    @Override
    public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (hasFocus) {
            applyImmersive(true);
        } else {
            volDownHeld = false;
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (webView != null) {
            webView.onResume();
            webView.resumeTimers();
        }
    }

    @Override
    protected void onPause() {
        stopDiscovery();
        volDownHeld = false;
        if (cornerDetector != null) {
            cornerDetector.reset();
        }
        if (webView != null) {
            webView.onPause();
            webView.pauseTimers();
        }
        super.onPause();
    }

    @Override
    protected void onDestroy() {
        stopDiscovery();
        uiHandler.removeCallbacksAndMessages(null);
        lastKnownWebUrl = "";
        if (webView != null) {
            ViewParent parent = webView.getParent();
            if (parent instanceof ViewGroup) {
                ((ViewGroup) parent).removeView(webView);
            }
            webView.stopLoading();
            webView.removeJavascriptInterface("CyberdeckNative");
            webView.loadUrl("about:blank");
            webView.clearHistory();
            webView.destroy();
            webView = null;
        }
        super.onDestroy();
    }

    /**
     * Strictly origin-pinned native bridge exposed as window.CyberdeckNative.
     */
    private final class CyberdeckNativeBridge {
        private boolean checkOrigin() {
            return isPinnedOrigin(lastKnownWebUrl);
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
        public String getAppVersion() {
            if (!checkOrigin()) {
                return "{\"error\":\"origin_denied\"}";
            }
            try {
                PackageInfo pi = getPackageManager().getPackageInfo(getPackageName(), 0);
                String versionName = (pi != null && pi.versionName != null) ? pi.versionName : "0.0.0";
                long versionCode = 0L;
                if (pi != null) {
                    if (Build.VERSION.SDK_INT >= 28) {
                        versionCode = pi.getLongVersionCode();
                    } else {
                        versionCode = pi.versionCode;
                    }
                }
                JSONObject o = new JSONObject();
                o.put("versionName", versionName);
                o.put("versionCode", versionCode);
                o.put("packageName", getPackageName());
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

        @SuppressWarnings("deprecation")
        @JavascriptInterface
        public boolean vibrate(int ms) {
            if (!checkOrigin()) return false;
            if (!hasVibrator || vibrator == null) return false;
            int dur = hapticThrottle.tryAcquire(SystemClock.elapsedRealtime(), ms);
            if (dur < 0) return false;
            try {
                if (Build.VERSION.SDK_INT >= 26) {
                    vibrator.vibrate(VibrationEffect.createOneShot(dur, VibrationEffect.DEFAULT_AMPLITUDE));
                } else {
                    vibrator.vibrate(dur);
                }
                return true;
            } catch (Throwable t) {
                return false;
            }
        }
    }
}
