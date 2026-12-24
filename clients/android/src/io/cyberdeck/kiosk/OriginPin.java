package io.cyberdeck.kiosk;

import java.security.MessageDigest;
import java.util.Locale;

/**
 * Pure-Java URL normalization, origin-pinning, cleartext-host policy, and
 * constant-time SHA-256 certificate digest helpers (API 19+ safe, zero Android imports).
 */
final class OriginPin {
    private OriginPin() {}

    static int effectivePort(String scheme, int port) {
        if (port > 0) return port;
        if ("https".equals(scheme)) return 443;
        if ("http".equals(scheme)) return 80;
        return -1;
    }

    static boolean isAllowedCleartextHost(String host) {
        if (host == null) {
            return false;
        }
        String h = host.trim().toLowerCase(Locale.US);
        return "127.0.0.1".equals(h) || "localhost".equals(h) || "10.0.2.2".equals(h);
    }

    /**
     * Extracts the host component from a raw http/https URL using pure string operations
     * so partial or malformed TextWatcher inputs (spaces, incomplete IPv6 like "[::1") never throw.
     */
    static String extractHostSafe(String rawUrl) {
        if (rawUrl == null) {
            return "";
        }
        String trimmed = rawUrl.trim();
        String lower = trimmed.toLowerCase(Locale.US);
        int start;
        if (lower.startsWith("http://")) {
            start = 7;
        } else if (lower.startsWith("https://")) {
            start = 8;
        } else {
            return "";
        }
        int len = trimmed.length();
        int end = len;
        for (int i = start; i < len; i++) {
            char c = trimmed.charAt(i);
            if (c == '/' || c == '?' || c == '#') {
                end = i;
                break;
            }
        }
        if (end <= start) {
            return "";
        }
        String authority = trimmed.substring(start, end);
        int at = authority.lastIndexOf('@');
        if (at >= 0) {
            authority = authority.substring(at + 1);
        }
        authority = authority.trim();
        if (authority.isEmpty()) {
            return "";
        }
        if (authority.charAt(0) == '[') {
            int closeBracket = authority.indexOf(']');
            if (closeBracket <= 1) {
                return "";
            }
            return authority.substring(0, closeBracket + 1).toLowerCase(Locale.US);
        }
        int colon = authority.indexOf(':');
        String host = colon >= 0 ? authority.substring(0, colon) : authority;
        return host.trim().toLowerCase(Locale.US);
    }

    /**
     * Returns an Android 9+ (API 28+) cleartext warning when rawUrl uses http:// to a
     * non-loopback host, or null when allowed/incomplete/HTTPS. Never throws on partial input.
     */
    static String cleartextWarningIfBlocked(int sdkInt, String rawUrl) {
        if (sdkInt < 28 || rawUrl == null) {
            return null;
        }
        String trimmed = rawUrl.trim();
        if (trimmed.isEmpty()) {
            return null;
        }
        String lower = trimmed.toLowerCase(Locale.US);
        if (!lower.startsWith("http://")) {
            return null;
        }
        String host = extractHostSafe(trimmed);
        if (host.isEmpty() || isAllowedCleartextHost(host)) {
            return null;
        }
        return "WARNING (Android 9+ / API 28+): Cleartext http:// to non-loopback host '"
                + host
                + "' is blocked by network_security_config.xml. Use https:// with a TOFU SHA-256 pin or http://127.0.0.1:9443 via adb reverse.";
    }

    static String stripHttpScheme(String raw) {
        if (raw == null) return "";
        String trimmed = raw.trim();
        String lower = trimmed.toLowerCase(Locale.US);
        if (lower.startsWith("http://")) return trimmed.substring(7);
        if (lower.startsWith("https://")) return trimmed.substring(8);
        return trimmed;
    }

    static String normalizeHostUrl(String rawUrl) {
        if (rawUrl == null) return "";
        String trimmed = rawUrl.trim();
        String lower = trimmed.toLowerCase(Locale.US);
        if (lower.startsWith("http://")) {
            return "http://" + trimmed.substring(7);
        }
        if (lower.startsWith("https://")) {
            return "https://" + trimmed.substring(8);
        }
        return "https://" + trimmed;
    }

    static boolean isSameOrigin(
            String pinnedScheme,
            String pinnedHost,
            int pinnedPort,
            String scheme,
            String host,
            int port,
            String userInfo
    ) {
        if (pinnedScheme == null || pinnedHost == null || pinnedScheme.isEmpty() || pinnedHost.isEmpty()) {
            return false;
        }
        if (userInfo != null) {
            return false;
        }
        String s = scheme != null ? scheme.toLowerCase(Locale.US) : "";
        String h = host != null ? host.toLowerCase(Locale.US) : "";
        int p = effectivePort(s, port);
        return pinnedScheme.equals(s) && pinnedHost.equals(h) && pinnedPort == p;
    }

    static boolean isValidSha256Hex(String hex) {
        return hex != null && hex.length() == 64 && hexToBytes(hex) != null;
    }

    static byte[] hexToBytes(String hex) {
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

    static boolean matchesDerSha256(String expectedHex, byte[] der) {
        if (der == null || !isValidSha256Hex(expectedHex)) {
            return false;
        }
        byte[] expected = hexToBytes(expectedHex);
        if (expected == null || expected.length != 32) {
            return false;
        }
        try {
            byte[] actual = MessageDigest.getInstance("SHA-256").digest(der);
            return MessageDigest.isEqual(expected, actual);
        } catch (Throwable ignored) {
            return false;
        }
    }
}
