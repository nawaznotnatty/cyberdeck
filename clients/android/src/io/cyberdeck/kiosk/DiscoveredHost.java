package io.cyberdeck.kiosk;

/**
 * Discovered LAN host record with pure merge policy preferring full 64-hex TOFU pins
 * and authoritative UDP BEACON metadata over truncated mDNS TXT entries.
 */
final class DiscoveredHost {
    final String url;
    final String label;
    final String certFp;
    final boolean tls;
    final String source;

    DiscoveredHost(String url, String label, String certFp, boolean tls, String source) {
        this.url = url;
        this.label = label;
        this.certFp = certFp;
        this.tls = tls;
        this.source = source;
    }

    /** Returns a merged record if candidate upgrades pin or label, or null when no update is needed. */
    DiscoveredHost mergeWith(DiscoveredHost candidate) {
        if (candidate == null) {
            return null;
        }
        boolean upgradeFp = !OriginPin.isValidSha256Hex(this.certFp) && OriginPin.isValidSha256Hex(candidate.certFp);
        boolean upgradeLabel = !"BEACON".equals(this.source) && "BEACON".equals(candidate.source);
        if (!upgradeFp && !upgradeLabel) {
            return null;
        }
        String mergedFp = OriginPin.isValidSha256Hex(candidate.certFp) ? candidate.certFp : this.certFp;
        String mergedLabel = upgradeLabel ? candidate.label : this.label;
        String mergedSource = upgradeLabel ? candidate.source : this.source;
        return new DiscoveredHost(candidate.url, mergedLabel, mergedFp, candidate.tls, mergedSource);
    }
}
