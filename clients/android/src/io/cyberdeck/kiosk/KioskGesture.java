package io.cyberdeck.kiosk;

/**
 * Pure-Java gesture and haptic helpers for Android Kiosk UX (API 19+ safe, zero android.* imports).
 */
final class KioskGesture {
    private KioskGesture() {}

    /**
     * Detects a double-tap inside the top-left corner hotspot using density-scaled thresholds,
     * touch-slop filtering (so drags never false-trigger), and caller-supplied monotonic timestamps.
     */
    static final class CornerDoubleTapDetector {
        static final long DEFAULT_WINDOW_MS = 450L;

        private final float cornerSizePx;
        private final float touchSlopPx;
        private final long windowMs;

        private float downX;
        private float downY;
        private boolean activeTapValid;
        private boolean hasFirstTap;
        private long firstTapMs;

        CornerDoubleTapDetector(float cornerSizePx, float touchSlopPx) {
            this(cornerSizePx, touchSlopPx, DEFAULT_WINDOW_MS);
        }

        CornerDoubleTapDetector(float cornerSizePx, float touchSlopPx, long windowMs) {
            this.cornerSizePx = Math.max(1f, cornerSizePx);
            this.touchSlopPx = Math.max(0f, touchSlopPx);
            this.windowMs = Math.max(1L, windowMs);
        }

        boolean isInCorner(float x, float y) {
            return x >= 0f && x < cornerSizePx && y >= 0f && y < cornerSizePx;
        }

        private boolean withinSlop(float x, float y) {
            float dx = x - downX;
            float dy = y - downY;
            return (dx * dx + dy * dy) <= (touchSlopPx * touchSlopPx);
        }

        void onDown(float x, float y, long nowMs) {
            if (!isInCorner(x, y)) {
                reset();
                return;
            }
            if (hasFirstTap) {
                long elapsed = nowMs - firstTapMs;
                if (elapsed < 0L || elapsed > windowMs) {
                    hasFirstTap = false;
                }
            }
            downX = x;
            downY = y;
            activeTapValid = true;
        }

        void onMove(float x, float y) {
            if (!activeTapValid) {
                return;
            }
            if (!withinSlop(x, y)) {
                activeTapValid = false;
                hasFirstTap = false;
            }
        }

        /**
         * Call on ACTION_UP. Returns true when a valid second corner tap completes within windowMs.
         */
        boolean onUp(float x, float y, long nowMs) {
            if (!activeTapValid) {
                return false;
            }
            activeTapValid = false;
            if (!withinSlop(x, y)) {
                hasFirstTap = false;
                return false;
            }
            if (hasFirstTap) {
                long elapsed = nowMs - firstTapMs;
                if (elapsed >= 0L && elapsed <= windowMs) {
                    reset();
                    return true;
                }
            }
            hasFirstTap = true;
            firstTapMs = nowMs;
            return false;
        }

        void onCancel() {
            activeTapValid = false;
            hasFirstTap = false;
        }

        void reset() {
            activeTapValid = false;
            hasFirstTap = false;
            firstTapMs = 0L;
            downX = 0f;
            downY = 0f;
        }
    }

    /**
     * Thread-safe haptic burst throttle: clamps duration to [10, 500] ms and enforces
     * a minimum interval (>= 20 ms default) via caller-supplied monotonic timestamps.
     */
    static final class HapticThrottle {
        static final int MIN_DURATION_MS = 10;
        static final int MAX_DURATION_MS = 500;
        static final long DEFAULT_MIN_INTERVAL_MS = 20L;

        private final long minIntervalMs;
        private boolean hasLast;
        private long lastTriggerMs;

        HapticThrottle() {
            this(DEFAULT_MIN_INTERVAL_MS);
        }

        HapticThrottle(long minIntervalMs) {
            this.minIntervalMs = Math.max(0L, minIntervalMs);
        }

        static int clampDuration(int requestedMs) {
            return Math.max(MIN_DURATION_MS, Math.min(MAX_DURATION_MS, requestedMs));
        }

        /**
         * Returns clamped duration [10, 500] if allowed, or -1 if dropped due to burst throttling.
         */
        synchronized int tryAcquire(long nowMs, int requestedMs) {
            if (hasLast) {
                long elapsed = nowMs - lastTriggerMs;
                if (elapsed >= 0L && elapsed < minIntervalMs) {
                    return -1;
                }
            }
            hasLast = true;
            lastTriggerMs = nowMs;
            return clampDuration(requestedMs);
        }

        synchronized void reset() {
            hasLast = false;
            lastTriggerMs = 0L;
        }
    }
}
