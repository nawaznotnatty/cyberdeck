package io.cyberdeck.kiosk;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/**
 * Dependency-free JVM unit tests for KioskGesture, ProfileList, and OriginPin cleartext policy.
 * Compiled/run outside src/ so d8 never packages test classes into the APK.
 */
public final class KioskHelpersTest {
    private static void check(boolean cond, String msg) {
        if (!cond) {
            throw new AssertionError("FAIL: " + msg);
        }
    }

    private static void testCornerDoubleTapDetector() {
        // 3x/4x density corner threshold = 64dp (e.g. 256px at 4x, 24dp slop = 96px).
        KioskGesture.CornerDoubleTapDetector detector =
                new KioskGesture.CornerDoubleTapDetector(256f, 96f, 450L);

        // 1. Valid double-tap inside corner within 450ms triggers on second UP.
        detector.onDown(20f, 30f, 1000L);
        check(!detector.onUp(22f, 31f, 1040L), "first tap should not trigger");
        detector.onDown(180f, 200f, 1200L);
        check(detector.onUp(185f, 202f, 1250L), "second corner tap within 450ms should trigger");

        // 2. State resets after trigger so a 3rd tap does not immediately re-trigger.
        detector.onDown(20f, 30f, 1300L);
        check(!detector.onUp(20f, 30f, 1320L), "third tap after trigger must start fresh");
        detector.reset();

        // 3. Outside corner does not trigger (even at density > 1x where raw 64px would be inside).
        detector.onDown(300f, 30f, 2000L);
        check(!detector.onUp(300f, 30f, 2020L), "outside corner X must not trigger");
        detector.onDown(20f, 30f, 2100L);
        check(!detector.onUp(20f, 30f, 2120L), "second tap after outside tap must not trigger");
        detector.reset();

        // 4. Corner -> outside -> corner sequence within window does not trigger.
        detector.onDown(20f, 20f, 3000L);
        check(!detector.onUp(20f, 20f, 3020L), "first corner tap");
        detector.onDown(400f, 400f, 3100L);
        check(!detector.onUp(400f, 400f, 3120L), "middle tap outside corner");
        detector.onDown(20f, 20f, 3200L);
        check(!detector.onUp(20f, 20f, 3220L), "outside tap between corner taps resets sequence");
        detector.reset();

        // 5. Window timeout (> 450ms) rejects first pair, accepts subsequent fast pair.
        detector.onDown(10f, 10f, 4000L);
        check(!detector.onUp(10f, 10f, 4030L), "tap 1");
        detector.onDown(10f, 10f, 4500L);
        check(!detector.onUp(10f, 10f, 4550L), "elapsed 520ms > 450ms must not trigger");
        detector.onDown(10f, 10f, 4700L);
        check(detector.onUp(10f, 10f, 4750L), "elapsed 200ms from tap 2 must trigger");
        detector.reset();

        // 6. Drag exceeding touch slop (> 96px) on first tap cancels it.
        detector.onDown(20f, 20f, 5000L);
        detector.onMove(140f, 20f); // 120px > 96px
        check(!detector.onUp(140f, 20f, 5050L), "dragged first tap rejected");
        detector.onDown(20f, 20f, 5150L);
        check(!detector.onUp(20f, 20f, 5180L), "tap after drag must not pair with drag");
        detector.reset();

        // 7. Drag exceeding touch slop on second tap cancels trigger.
        detector.onDown(20f, 20f, 6000L);
        check(!detector.onUp(20f, 20f, 6030L), "first tap ok");
        detector.onDown(20f, 20f, 6100L);
        detector.onMove(20f, 150f); // 130px > 96px
        check(!detector.onUp(20f, 150f, 6140L), "dragged second tap must not trigger");
        detector.reset();

        // 8. Small jitter within touch slop (< 96px) still counts as valid tap.
        detector.onDown(20f, 20f, 7000L);
        detector.onMove(40f, 40f); // ~28.3px <= 96px
        check(!detector.onUp(45f, 45f, 7030L), "first jittered tap");
        detector.onDown(20f, 20f, 7150L);
        detector.onMove(50f, 50f);
        check(detector.onUp(50f, 50f, 7180L), "second jittered tap within slop triggers");

        // 9. Cancel clears pending sequence.
        detector.onDown(10f, 10f, 8000L);
        check(!detector.onUp(10f, 10f, 8020L), "first tap");
        detector.onDown(10f, 10f, 8100L);
        detector.onCancel();
        check(!detector.onUp(10f, 10f, 8120L), "canceled tap must not trigger");
        detector.onDown(10f, 10f, 8200L);
        check(!detector.onUp(10f, 10f, 8220L), "cancel resets prior first tap");
    }

    private static void testHapticThrottle() {
        check(KioskGesture.HapticThrottle.clampDuration(-50) == 10, "clamp negative to 10");
        check(KioskGesture.HapticThrottle.clampDuration(0) == 10, "clamp zero to 10");
        check(KioskGesture.HapticThrottle.clampDuration(9) == 10, "clamp below 10");
        check(KioskGesture.HapticThrottle.clampDuration(10) == 10, "keep 10");
        check(KioskGesture.HapticThrottle.clampDuration(42) == 42, "keep 42");
        check(KioskGesture.HapticThrottle.clampDuration(500) == 500, "keep 500");
        check(KioskGesture.HapticThrottle.clampDuration(9999) == 500, "clamp above 500");

        KioskGesture.HapticThrottle throttle = new KioskGesture.HapticThrottle();
        // Even at t = 0L, first vibration must be allowed.
        check(throttle.tryAcquire(0L, 5) == 10, "first trigger at t=0 allowed and clamped");
        check(throttle.tryAcquire(5L, 25) == -1, "burst at t=5 (<20ms) dropped");
        check(throttle.tryAcquire(19L, 25) == -1, "burst at t=19 (<20ms) dropped");
        check(throttle.tryAcquire(20L, 35) == 35, "trigger at t=20 (>=20ms) allowed");
        check(throttle.tryAcquire(39L, 800) == -1, "burst at t=39 (<20ms since 20) dropped");
        check(throttle.tryAcquire(40L, 800) == 500, "trigger at t=40 allowed and clamped to 500");

        throttle.reset();
        check(throttle.tryAcquire(41L, 30) == 30, "reset clears throttle window");
    }

    private static void testProfileList() {
        check(ProfileList.parse(null).isEmpty(), "parse null");
        check(ProfileList.parse("").isEmpty(), "parse empty");
        check(ProfileList.parse(" \n \r\n ").isEmpty(), "parse whitespace");

        List<String> parsed = ProfileList.parse(
                "  http://127.0.0.1:9443 \r\n\nhttps://192.168.1.10:9443\nhttp://127.0.0.1:9443\n");
        check(parsed.size() == 2, "deduplicate parsed lines");
        check("http://127.0.0.1:9443".equals(parsed.get(0)), "preserve order 0");
        check("https://192.168.1.10:9443".equals(parsed.get(1)), "preserve order 1");

        // Add ignores blank, deduplicates, and caps at 16.
        List<String> list = ProfileList.add(parsed, "   ");
        check(list.size() == 2, "ignore blank add");
        list = ProfileList.add(list, " https://192.168.1.10:9443 ");
        check(list.size() == 2, "ignore duplicate add");

        for (int i = 3; i <= 18; i++) {
            list = ProfileList.add(list, "https://host-" + i + ":9443");
        }
        check(list.size() == ProfileList.MAX_PROFILES, "cap at 16 profiles");
        check("https://host-3:9443".equals(list.get(0)), "oldest evicted when exceeding 16");
        check("https://host-18:9443".equals(list.get(15)), "newest retained at tail");

        // Remove works and preserves order.
        list = ProfileList.remove(list, " https://host-10:9443 ");
        check(list.size() == 15, "remove existing profile");
        check(!list.contains("https://host-10:9443"), "removed profile absent");
        list = ProfileList.remove(list, "https://nonexistent:9443");
        check(list.size() == 15, "remove missing is no-op");

        // Serialize + parse roundtrip.
        String serialized = ProfileList.serialize(list);
        List<String> roundtrip = ProfileList.parse(serialized);
        check(roundtrip.equals(list), "serialize/parse roundtrip");

        // Embedded CR/LF in add/deduplicateAndCap/serialize must be rejected so roundtrip size never inflates.
        List<String> base = Arrays.asList("https://a:9443", "https://b:9443");
        List<String> afterLf = ProfileList.add(base, "https://c:9443\nhttps://d:9443");
        check(afterLf.size() == 2 && afterLf.equals(base), "add rejects embedded LF");
        List<String> afterCr = ProfileList.add(base, "https://c:9443\rhttps://d:9443");
        check(afterCr.size() == 2 && afterCr.equals(base), "add rejects embedded CR");
        List<String> afterCrLf = ProfileList.add(base, "https://c:9443\r\nhttps://d:9443");
        check(afterCrLf.size() == 2 && afterCrLf.equals(base), "add rejects embedded CRLF");
        List<String> trailingNewline = ProfileList.add(base, "  https://c:9443\r\n");
        check(trailingNewline.size() == 3 && "https://c:9443".equals(trailingNewline.get(2)),
                "add trims trailing CRLF cleanly");

        List<String> dirtyInput = Arrays.asList(
                "https://one:9443",
                "https://injected:9443\nhttps://evil:9443",
                "https://two:9443\rhttps://evil2:9443",
                "https://three:9443"
        );
        List<String> sanitized = ProfileList.deduplicateAndCap(dirtyInput);
        check(sanitized.size() == 2, "deduplicateAndCap rejects embedded CR/LF");
        List<String> reparsed = ProfileList.parse(ProfileList.serialize(dirtyInput));
        check(reparsed.size() == 2 && reparsed.equals(sanitized),
                "parse(serialize(list)) preserves exact size and entries");

        // Parse also caps > 16 inputs.
        List<String> twenty = new ArrayList<String>();
        for (int i = 1; i <= 20; i++) {
            twenty.add("https://p" + i + ":9443");
        }
        StringBuilder raw20 = new StringBuilder();
        for (int i = 0; i < twenty.size(); i++) {
            if (i > 0) raw20.append('\n');
            raw20.append(twenty.get(i));
        }
        List<String> capped = ProfileList.parse(raw20.toString());
        check(capped.size() == 16, "parse caps at 16");
        check("https://p5:9443".equals(capped.get(0)) && "https://p20:9443".equals(capped.get(15)),
                "parse retains newest 16 entries");
    }

    private static void testCleartextPolicy() {
        // Pre-API 28 never warns.
        check(OriginPin.cleartextWarningIfBlocked(19, "http://192.168.1.10:9443") == null, "api 19 allows http");
        check(OriginPin.cleartextWarningIfBlocked(27, "http://192.168.1.10:9443") == null, "api 27 allows http");

        // API 28+ allows HTTPS and loopback hosts.
        check(OriginPin.cleartextWarningIfBlocked(28, "https://192.168.1.10:9443") == null, "https allowed");
        check(OriginPin.cleartextWarningIfBlocked(35, "http://127.0.0.1:9443") == null, "127.0.0.1 allowed");
        check(OriginPin.cleartextWarningIfBlocked(35, "HTTP://LOCALHOST:9443/app") == null, "localhost allowed");
        check(OriginPin.cleartextWarningIfBlocked(35, "http://10.0.2.2:9443") == null, "10.0.2.2 allowed");
        check(OriginPin.cleartextWarningIfBlocked(35, "192.168.1.10:9443") == null, "schemeless defaults to https");

        // API 28+ warns on non-loopback http://.
        String lanWarn = OriginPin.cleartextWarningIfBlocked(28, "http://192.168.1.10:9443/app?a=1#b");
        check(lanWarn != null && lanWarn.contains("192.168.1.10"), "warns on lan http");
        String userinfoWarn = OriginPin.cleartextWarningIfBlocked(35, "http://user:pass@deck.local:9443");
        check(userinfoWarn != null && userinfoWarn.contains("deck.local"), "warns on userinfo http");
        String ipv6Warn = OriginPin.cleartextWarningIfBlocked(35, "http://[::1]:9443");
        check(ipv6Warn != null && ipv6Warn.contains("[::1]"), "warns on ipv6 literal");

        // Malformed / partial TextWatcher inputs must NEVER throw.
        List<String> malformed = Arrays.asList(
                null,
                "",
                "   ",
                "h",
                "ht",
                "http:/",
                "http://",
                "http://   ",
                "http://[::1",
                "http://[::1]:",
                "http://[]:80",
                "http://@",
                "http://192.168.1.10 :9443",
                "http://bad host/path?q=1#frag"
        );
        for (int i = 0; i < malformed.size(); i++) {
            String sample = malformed.get(i);
            OriginPin.cleartextWarningIfBlocked(35, sample);
        }
        check(OriginPin.cleartextWarningIfBlocked(35, "http://") == null, "incomplete http:// returns null");
        check(OriginPin.cleartextWarningIfBlocked(35, "http://[::1") == null, "incomplete ipv6 returns null");
    }

    public static void main(String[] args) {
        testCornerDoubleTapDetector();
        testHapticThrottle();
        testProfileList();
        testCleartextPolicy();
        System.out.println("PASS: KioskHelpersTest (all assertions passed)");
    }
}
