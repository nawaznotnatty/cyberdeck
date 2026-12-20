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
