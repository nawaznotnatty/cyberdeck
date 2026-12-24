package io.cyberdeck.kiosk;

import java.security.MessageDigest;

/**
 * Dependency-free JVM unit test for OriginPin and DiscoveredHost merge policy.
 * Compiled/run outside src/ so d8 never packages test classes into the APK.
 */
public final class OriginPinTest {
    private static void check(boolean cond, String msg) {
        if (!cond) {
            throw new AssertionError("FAIL: " + msg);
        }
    }

    private static String toHex(byte[] bytes) {
        StringBuilder sb = new StringBuilder(bytes.length * 2);
        char[] digits = "0123456789abcdef".toCharArray();
        for (int i = 0; i < bytes.length; i++) {
            int b = bytes[i] & 0xff;
            sb.append(digits[b >>> 4]).append(digits[b & 0x0f]);
        }
        return sb.toString();
    }

    public static void main(String[] args) throws Exception {
        check(OriginPin.effectivePort("https", -1) == 443, "https default port");
        check(OriginPin.effectivePort("http", -1) == 80, "http default port");
        check(OriginPin.effectivePort("https", 9443) == 9443, "explicit port");
        check(OriginPin.effectivePort("ftp", -1) == -1, "unknown scheme");

        check(OriginPin.isAllowedCleartextHost("127.0.0.1"), "loopback ip");
        check(OriginPin.isAllowedCleartextHost("LOCALHOST"), "localhost case");
        check(OriginPin.isAllowedCleartextHost("10.0.2.2"), "emulator loopback");
        check(!OriginPin.isAllowedCleartextHost("192.168.1.50"), "lan rejected");

        check("https://192.168.1.10:9443".equals(OriginPin.normalizeHostUrl("192.168.1.10:9443")), "default https");
        check("http://127.0.0.1:9443".equals(OriginPin.normalizeHostUrl("HTTP://127.0.0.1:9443")), "lowercase http");
        check("192.168.1.10:9443".equals(OriginPin.stripHttpScheme("https://192.168.1.10:9443")), "strip https");

        check(OriginPin.isSameOrigin("https", "deck.local", 9443, "HTTPS", "DECK.LOCAL", 9443, null), "origin match");
        check(!OriginPin.isSameOrigin("https", "deck.local", 9443, "https", "deck.local", 9443, "user:pass"), "reject userinfo");
        check(!OriginPin.isSameOrigin("https", "deck.local", 9443, "http", "deck.local", 9443, null), "reject scheme mismatch");
        check(!OriginPin.isSameOrigin("https", "deck.local", 443, "https", "deck.local", 9444, null), "reject port mismatch");

        byte[] sampleDer = "cyberdeck-leaf-cert".getBytes("UTF-8");
        String fp = toHex(MessageDigest.getInstance("SHA-256").digest(sampleDer));
        check(OriginPin.isValidSha256Hex(fp), "valid 64-hex");
        check(!OriginPin.isValidSha256Hex(fp.substring(0, 16)), "reject truncated 16-hex");
        check(!OriginPin.isValidSha256Hex("z" + fp.substring(1)), "reject non-hex");
        check(OriginPin.matchesDerSha256(fp, sampleDer), "matching DER sha256");
        check(!OriginPin.matchesDerSha256(fp, "tampered".getBytes("UTF-8")), "reject tampered DER");

        DiscoveredHost mdns = new DiscoveredHost("https://192.168.1.5:9443", "mDNS", "", true, "MDNS");
        DiscoveredHost beacon = new DiscoveredHost("https://192.168.1.5:9443", "Deck [BEACON] [PIN]", fp, true, "BEACON");
        DiscoveredHost merged = mdns.mergeWith(beacon);
        check(merged != null && fp.equals(merged.certFp) && "BEACON".equals(merged.source), "beacon upgrades mdns");
        check(merged.mergeWith(mdns) == null, "mdns does not downgrade pinned beacon");

        System.out.println("PASS: OriginPinTest (all assertions passed)");
    }
}
