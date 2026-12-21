package io.cyberdeck.kiosk;

import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

/**
 * Pure-Java saved host profile list helper: parse, deduplicate, add/remove, bounded cap (16),
 * and newline serialization (zero android.* imports).
 */
final class ProfileList {
    static final int MAX_PROFILES = 16;

    private ProfileList() {}

    static String normalizeEntry(String raw) {
        if (raw == null) {
            return "";
        }
        String clean = raw.trim();
        if (clean.isEmpty()) {
            return "";
        }
        if (clean.indexOf('\n') >= 0 || clean.indexOf('\r') >= 0) {
            return "";
        }
        return clean;
    }

    static List<String> parse(String raw) {
        List<String> list = new ArrayList<String>();
        if (raw == null || raw.isEmpty()) {
            return list;
        }
        Set<String> seen = new LinkedHashSet<String>();
        String[] lines = raw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String clean = normalizeEntry(lines[i]);
            if (!clean.isEmpty() && seen.add(clean)) {
                list.add(clean);
            }
        }
        while (list.size() > MAX_PROFILES) {
            list.remove(0);
        }
        return list;
    }

    static List<String> deduplicateAndCap(List<String> input) {
        List<String> out = new ArrayList<String>();
        if (input == null) {
            return out;
        }
        Set<String> seen = new LinkedHashSet<String>();
        for (int i = 0; i < input.size(); i++) {
            String clean = normalizeEntry(input.get(i));
            if (!clean.isEmpty() && seen.add(clean)) {
                out.add(clean);
            }
        }
        while (out.size() > MAX_PROFILES) {
            out.remove(0);
        }
        return out;
    }

    static List<String> add(List<String> existing, String target) {
        List<String> out = deduplicateAndCap(existing);
        String clean = normalizeEntry(target);
        if (clean.isEmpty()) {
            return out;
        }
        if (!out.contains(clean)) {
            out.add(clean);
            while (out.size() > MAX_PROFILES) {
                out.remove(0);
            }
        }
        return out;
    }

    static List<String> remove(List<String> existing, String target) {
        List<String> out = deduplicateAndCap(existing);
        String clean = normalizeEntry(target);
        if (!clean.isEmpty()) {
            out.remove(clean);
        }
        return out;
    }

    static String serialize(List<String> profiles) {
        List<String> normalized = deduplicateAndCap(profiles);
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < normalized.size(); i++) {
            if (i > 0) {
                sb.append('\n');
            }
            sb.append(normalized.get(i));
        }
        return sb.toString();
    }
}
