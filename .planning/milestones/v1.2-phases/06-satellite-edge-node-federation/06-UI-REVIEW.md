# Phase 06 — UI Review

**Audited:** 2026-12-23
**Baseline:** `docs/BRAND.md`, `AGENTS.md` (Rules 7 & 9), `06-CONTEXT.md`, and abstract 6-pillar standards (no `06-UI-SPEC.md` exists)
**Mode:** Code-only audit (`interaction_capture: false`)
**Screenshots:** not captured (code-only audit mode; no browser/server launched)
**Verified Source Commit:** `fc5124d` (`06-VERIFICATION.md` used in place of missing `06-SUMMARY.md`)

---

## Pillar Scores

| Pillar | Score | Key Finding |
|--------|-------|-------------|
| 1. Copywriting | 2/4 | Leaks raw evdev strings (`BUTTON:key:1`, trailing `HEARTBEAT:`), ambiguous `DNS 9`, bare `41C`, missing `chargeGuard`/`lastSeenAt`/low-battery alert text, and mislabeled `aria-label` when offline nodes render. |
| 2. Visuals | 2/4 | Legacy `.l-sat-row` has zero CSS rules (online rows inherit `.l-muted`, erasing online/offline distinction) and `#l-satellites-card` omits `.l-row > .l-col-full` (10px wider); modern chips flatten all metadata into one uniform weight and miss `braun`/`field` square-dot overrides. |
| 3. Color | 3/4 | Modern satellite CSS uses 100% theme custom properties with zero hardcoded hex/gradients and AA/AAA text contrast, but legacy online rows drop to muted gray (`6.55:1` vs `16.75:1`), `dark` border/surface separation is `1.07:1–1.22:1`, `field` global `fg/surface` is `13.85:1` (<`14:1`), and `<=20%` battery misses crimson alert escalation. |
| 4. Typography | 2/4 | Modern chips and `SATELLITES //` inherit weight `400` with zero `letter-spacing` (flat beside topbar's `10px/700/0.12em` pills), mix casing (`BUTTON:key:1`), and sit inside stylesheets with 11 modern / 7 legacy distinct font sizes. |
| 5. Spacing | 2/4 | Modern `.satellite-strip` omits `max-width: 1600px; margin: 0 auto;` alignment, lacks a `<=640px` padding rule, and wraps unboundedly up to 64 nodes with no `max-height`/`overflow-wrap`; legacy omits `.l-col-full` gutter and has `0px` row spacing/dividers. |
| 6. Experience Design | 2/4 | Legacy never clears stale satellites on empty `GET /api/v1/satellites`; neither tier clears state on `401`/re-pair or re-syncs on WS reconnect; fetch errors are swallowed silently; HTTP-poll nodes show no staleness (`lastSeenAt`); full DOM rebuild lacks `aria-live="polite"`; both tiers sort by `deviceId` instead of `Name`. |

**Overall: 13/24**

> **Baseline gates that PASS:** Strict ES5 gate (`npx --prefix web es-check es5 web/dist/legacy/*.js` exited 0 with zero errors), legacy CSS banned-property gate (zero CSS Grid, `aspect-ratio`, `backdrop-filter`, gradients in `web/legacy/`), XSS escaping hygiene (`createElement` + `textContent` throughout both tiers), zero motion/animation (clean `eink` and `prefers-reduced-motion: reduce` behavior), and offline self-contained fonts.

---

## Top 5 Priority Fixes

1. **[WARNING — High] Legacy `.l-sat-row` missing CSS + `#l-satellites-card` missing `.l-row > .l-col-full` wrapper** — Every ONLINE satellite in `/legacy/` inherits `.l-muted` from `#l-sat-list` (`web/legacy/index.html:344`), rendering ONLINE and OFFLINE rows in identical muted gray with zero row padding, zero dashed dividers, and no status dot; the card itself juts 5px wider on both sides than every other card in `.l-container`. — **Fix:** Wrap `#l-satellites-card` in `<div class="l-row"><div class="l-col-full">...</div></div>`, remove `class="l-muted"` from `#l-sat-list` (put it only on the fallback text or empty state), and add `.l-sat-row` + theme overrides + `.l-dot` indicators in `web/legacy/styles.css` matching `.l-proc-row` (`line 368`).
2. **[WARNING — High] Satellite state leaks & stale ghost nodes (empty array, `401`/re-pair, WS reconnect, HTTP-poll staleness)** — `web/legacy/legacy.ts:901` skips clearing `legacySatellites` when the host returns `{ satellites: [] }`; neither `web/modern/pairing.ts:21` nor `web/legacy/legacy.ts:365` clears satellite state on `onUnauthorized`; neither tier re-fetches `/api/v1/satellites` after WS/SSE reconnect; HTTP-poll satellites stay `ONLINE` permanently with no `lastSeenAt` age indicator; and `satErr` is silently swallowed. — **Fix:** Always replace state when `Array.isArray(sData.satellites)`, expose `clearSatellites()` invoked inside `showPairScreen()`/`showPair()`, re-fetch on reconnect transition (`offline` -> live) in `handleTransport`, surface fetch failure copy, and display relative `lastSeenAt` / `STALE` state.
3. **[WARNING — Medium] Unbounded wrapping, ultrawide misalignment, and mobile overflow in `.satellite-strip`** — Up to `maxSatelliteNodes = 64` (`internal/transport/satellite_hub.go:18`) wrap without `max-height`/`overflow-y`, pushing `#deck-grid` off-screen on phone/tablet; missing inner `max-width: 1600px; margin: 0 auto;` misaligns strip content against `.topbar-inner` and `.deck-grid` above `1628px`; missing `<=640px` padding and `overflow-wrap: anywhere` / `max-width: 100%` risk awkward tall pills or clipped 80-char names on `375px` viewports. — **Fix:** Add an inner `.satellite-strip-inner` (`max-width: 1600px; margin: 0 auto;`), cap vertical growth (`max-height: 92px; overflow-y: auto;`), add `max-width: 100%; overflow-wrap: anywhere;` on `.satellite-chip`, and match `@media (max-width: 640px) { .satellite-strip { padding: 6px 8px; } }`.
4. **[WARNING — Medium] Telemetry copy, raw evdev leakage, critical-battery alerts, and sort order mismatch** — `BUTTON:key:1`, `HEARTBEAT:`, `DNS 9`, and bare `41C` obscure meaning; `chargeGuard`, `arch`, `buttons`, `encoders`, encoder `value`, `macroId`, and `timestamp` are dropped; `batteryPct <= 20` lacks `LOW`/`CRIT` text + `--accent` escalation required by `docs/BRAND.md:61`; and both UIs sort by opaque `deviceId` (`satellites.ts:69`, `legacy.ts:245`) instead of `Name` ascending like the backend (`satellite_hub.go:157-162`). — **Fix:** Introduce structured chip spans (bold name, status token, vitals, formatted event), label `TEMP 41C` / `DNS BLK 9`, suppress empty `:control`, include `LOW` + crimson class at `<=20%` battery, format `lastSeenAt` + `chargeGuard`, and sort by `(a.name || a.deviceId).localeCompare(b.name || b.deviceId)` (ES5 string comparison in legacy).
5. **[WARNING — Medium] Theme parity, visual hierarchy, and live-region accessibility in `/app/`** — `.satellite-dot` stays round (`border-radius: 50%`) in `braun` and `field` (`styles.css:2840-2845`), `eink` keeps `1px` border instead of `1.5px`, `dark` offline border `#202020` on `#0A0A0A` is only `1.22:1`, `#satellite-strip` has inaccurate `aria-label="Connected satellite edge nodes"` and no `aria-live="polite"`, and `host.textContent = ""` thrashes the full DOM on every 15s report. — **Fix:** Add `html[data-theme="braun"] .satellite-dot, html[data-theme="field"] .satellite-dot { border-radius: 2px; }`, add `html[data-theme="eink"] .satellite-chip { border-width: 1.5px; }`, lift `.satellite-chip.is-offline` border to `var(--border-strong)` (dashed) or higher contrast, rename `aria-label="Satellite edge nodes"` + add a visually-hidden `aria-live="polite"` status announcer, and diff/patch chips by `deviceId` instead of clearing the container.

---

## Detailed Findings

### Pillar 1: Copywriting (2/4)

Generic-copy grep across `web/modern/satellites.ts`, `web/legacy/index.html`, and `web/legacy/legacy.ts` returned **zero** generic button/error strings (`Submit`, `Click Here`, `OK`, `Cancel`, `Save`, `went wrong`, `try again`) and **zero** emojis — good alignment with `docs/BRAND.md:11-15`.

**Findings:**
- **[WARNING] Trailing empty separator in modern header** — `web/modern/satellites.ts:66` renders `"SATELLITES //"`, leaving an orphan delimiter compared with `"SATELLITES // EDGE NODES"` (`web/legacy/index.html:343`), `"SETUP // 01"` (`web/modern/index.html:41`), and `"CLOCK // N-DOT"` (`web/legacy/index.html:60`).
- **[WARNING] Ambiguous telemetry labels** — `web/modern/satellites.ts:40-45` and `web/legacy/legacy.ts:264-269`:
  - `DNS 9` omits what `9` counts (backend field is `dnsBlockedCount` in `internal/domain/satellite.go:15`). Should read `DNS BLK 9`.
  - Bare `41C` omits a label (`TMP 41C` or `TEMP 41C` / `41°C`), standing abruptly beside `BAT 77%` and `DNS 9` (note: legacy `legacy.ts:448` similarly omits `°` in `CPU 41C`, so keeping ASCII `TEMP 41C` preserves e-ink/legacy font safety).
- **[WARNING] Raw evdev strings, double-colon collision, and empty trailing colon** — `web/modern/satellites.ts:46-49` and `web/legacy/legacy.ts:270-273`:
  ```ts
  parts.push(String(last.kind || "ev").toUpperCase() + ":" + String(last.control || ""));
  ```
  Produces `BUTTON:key:1` (double colon, mixed case despite uppercase monospace rule), `ENCODER:rel:8` (no delta `value`, no triggered `macroId`, no `timestamp`), and `HEARTBEAT:` (dangling colon when `control` is empty).
- **[WARNING] Missing critical-state text (`BRAND.md:61`)** — `docs/BRAND.md:61` requires critical thresholds (`<= 20%` battery) to pair crimson color with explicit text (`LOW`, `ALERT`, etc.). Neither `satellites.ts:37-39` nor `legacy.ts:261-263` escalates low battery (e.g., `BAT 12% LOW`) or elevated temperature (e.g., `TEMP 82C HOT`).
- **[WARNING] Advertised backend fields dropped** — `cmd/cyberdeck-satellite/main.go:616-627` and `internal/domain/satellite.go:7-40` transmit `arch`, `chargeGuard`, `buttons`, `encoders`, `recentEvents` (up to 12 entries), `lastSeenAt`, plus event `value`/`macroId`/`timestamp`. None are surfaced even in a `title` tooltip.
- **[WARNING] Inaccurate ARIA label** — `web/modern/index.html:101` sets `aria-label="Connected satellite edge nodes"`, even though disconnected nodes remain visible with `OFFLINE` (`satellites.ts:36, 74`). Rename to `"Satellite edge nodes"`.
- **[WARNING] Unreachable legacy empty copy** — `web/legacy/index.html:344` and `web/legacy/legacy.ts:249` set `"No paired satellites connected."`, which is never visible because `legacy.ts:248` immediately hides `#l-satellites-card` (`className = "l-card hidden"`).

### Pillar 2: Visuals (2/4)

Both tiers honor `AGENTS.md` Rule 9's flat monochrome aesthetic — zero gradients, zero glassmorphism, zero backdrop-filter, zero box-shadow glow.

**Findings:**
- **[WARNING] Legacy `.l-sat-row` has zero CSS rules — ONLINE and OFFLINE look identical** — `grep -rn "l-sat-row" web/legacy/styles.css` returns **0 matches**. In `web/legacy/index.html:344`, `#l-sat-list` carries `class="l-muted"`. In `web/legacy/legacy.ts:275`:
  ```ts
  row.className = n.connected ? "l-sat-row" : "l-sat-row l-muted";
  ```
  Because `.l-sat-row` has no `color` rule, **ONLINE rows inherit `.l-muted` from `#l-sat-list`**, rendering identically gray to OFFLINE rows in `dark`, `light`, `braun`, and `field` (and identical black in `eink`). Rows also lack vertical padding, `border-top: 1px dashed` separators (unlike `.l-proc-row` at `web/legacy/styles.css:368` and `.l-step-row` at `line 366`), and any `.l-dot` status indicator (unlike topbar `index.html:40` and agent status `index.html:94`).
- **[WARNING] Legacy card alignment break** — `web/legacy/index.html:342` mounts `<div id="l-satellites-card" class="l-card hidden">` directly inside `.l-container` (`padding: 10px`), omitting the `<div class="l-row"><div class="l-col-full">` wrapper (`padding: 5px`, `web/legacy/styles.css:239`) used by every other card. Result: `#l-satellites-card` extends `5px` farther left and `5px` farther right (`10px` wider total) than sibling cards.
- **[WARNING] Flat visual hierarchy inside modern chips** — `web/modern/satellites.ts:79-81` places all data in one `<span>` joined by `" · "`. Node name, `ONLINE`/`OFFLINE`, battery, temperature, DNS blocks, and last hardware event all share identical size (`11px`), weight (`400`), and color.
- **[WARNING] Missing square-dot theme parity (`braun`, `field`)** — `docs/BRAND.md:49-50` specifies square dots in `braun` and `field`. `web/modern/styles.css:571-578` overrides `.swatch`, `.tile-pin::before`, `.live-dot`, and `.list-dot` to `border-radius: 2px;`, and `lines 668-669` override `.tile-qs-dot`. `.satellite-dot` (`styles.css:2840-2845`) stays `border-radius: 50%` in every theme.
- **[WARNING] Missing `eink` `1.5px` rule weight** — `docs/BRAND.md:51` specifies `1.5px solid` rules for `eink` (matching `.tile { border-width: 1.5px; }` at `styles.css:614`). `.satellite-chip` stays `1px solid var(--border-strong)` (`styles.css:2831`).
- **[WARNING] Legacy `.l-head-right` un-cleared float** — `web/legacy/index.html:343` uses `.l-head-right { float: right; }` (`web/legacy/styles.css:268`) with no clearfix on `.l-card-head` (consistent with sibling legacy cards, low risk while count stays 1–2 digits, worth noting on very narrow screens).
- **Non-interactive chip note:** Chips are read-only `<span>` elements (`satellites.ts:73`), so their ~25px rendered height does not violate `BRAND.md:71` (`>=48×48px` on buttons/tabs/inputs/controls). If future phases make chips clickable to expand event history or trigger actions, they must grow to `min-height: 48px`.

### Pillar 3: Color (3/4)

**Audit counts:**
- `bg-primary|text-primary|border-primary` across `web/`: `0`
- `accent` references in `web/modern/styles.css`: `69` (1 inside Phase 06 satellite rules: line 2847)
- Hardcoded `#hex`/`rgb(` in Phase 06 modern satellite CSS (`styles.css:2817-2848`): **`0`** (100% CSS custom properties)
- Hardcoded `#hex`/`rgb(` repo-wide: `102` in `web/modern/styles.css`, `166` in `web/legacy/styles.css` (expected in ES5 CSS with zero CSS custom properties)

**Computed WCAG Contrast Ratios (verified mathematically against `styles.css:4-113`):**

| Pair | `dark` | `light` | `braun` | `field` | `eink` |
|------|--------|---------|---------|---------|--------|
| Online chip text (`--fg` on `--surface`) | **16.75:1** | **19.80:1** | **17.15:1** | 13.85:1* | **21.00:1** |
| Offline chip text (`--muted` on `--surface`) | 6.55:1 | 7.81:1 | 7.50:1 | 6.37:1 | 21.00:1 |
| Strip label (`--muted` on `--bg-inset`) | 7.04:1 | 6.24:1 | 5.65:1 | 7.71:1 | 21.00:1 |
| Online dot (`#D71921` on `--surface`) | 3.55:1 | 5.18:1 | 4.70:1 | 3.08:1 | 5.18:1 |
| Dot differentiation (`--accent` vs `--muted`) | **1.84:1** | **1.51:1** | **1.59:1** | **2.07:1** | 4.05:1 |
| Chip vs strip surface (`--surface` vs `--bg-inset`) | **1.07:1** | 1.25:1 | 1.33:1 | 1.21:1 | **1.00:1** |
| Offline chip border (`--border` on `--bg-inset`) | **1.22:1** | **1.10:1** | **1.35:1** | **1.77:1** | 21.00:1 |
| Online chip border (`--border-strong` on `--surface`) | **1.62:1** | 2.80:1 | 4.54:1 | 3.10:1 | 21.00:1 |

*\*Global `field` theme `--fg` (`#F0EFEA`) on `--surface` (`#22221F`) is `0.15` below `BRAND.md:54`'s `>= 14:1` target (inherited token, not introduced by Phase 06).*

**Findings:**
- **[WARNING] Legacy ONLINE rows suffer muted foreground contrast** — Inheriting `.l-muted` drops dark ONLINE rows from `16.75:1` (`#F4F4F4` on `#141414`) to `6.55:1` (`#9A9A9A` on `#141414`) and removes all semantic color distinction from OFFLINE rows.
- **[WARNING] Low non-text boundary contrast on chips** — `dark` `#141414` on `#0A0A0A` (`1.07:1`) and offline border `#202020` on `#0A0A0A` (`1.22:1`) make chips visually blend into the strip; `light` border `#DCDCD6` on `#E6E6E1` is `1.10:1`; `eink` relies solely on a `1px` border (`1.00:1` surface match).
- **[WARNING] Online vs offline dot luminance delta is weak** — `1.51:1–2.07:1` across 4 themes (mitigated because `ONLINE`/`OFFLINE` text is paired). Additionally, if a user applies Theme Studio's bright accents (`amber_crt` `#FFB000` or `phosphor_green` `#33FF66`, `theme-studio.ts:53`) on `light` (`#FFFFFF`), dot contrast drops to `1.83:1` and `1.34:1` respectively.
- **[WARNING] Crimson accent usage gap on low battery** — `#D71921` on `.satellite-chip.is-online .satellite-dot` is permitted by `BRAND.md:61` ("active/live/recording dots"), but `batteryPct <= 20` is *not* elevated to `--accent` as `BRAND.md:61` requires.

### Pillar 4: Typography (2/4)

**Global stylesheet distribution:**
- `web/modern/styles.css`: **11 distinct `font-size` values** (`9px`, `10px`, `11px`, `12px`, `13px`, `14px`, `16px`, `20px`, `22px`, `36px`, `0.92em`) and **2 explicit weights** (`600`, `700`) plus inherited `400`.
- `web/legacy/styles.css`: **7 distinct `font-size` values** (`10px`, `11px`, `12px`, `13px`, `14px`, `18px`, `20px`) and **1 explicit weight** (`bold`).

**Findings:**
- **[WARNING] Uncalibrated weight and tracking in modern strip** — `web/modern/satellites.ts:65, 74` uses `.mono.tiny` (`11px`, weight `400`, `letter-spacing: normal`), whereas adjacent topbar chrome uses `font-size: 10px; font-weight: 700; letter-spacing: 0.12em–0.16em;` (`.tag` `styles.css:493-495`, `.conn-text` `481-483`, `.tile-head` `677-679`, `.btn` `284-286`). The strip reads flatter and 1px heavier-height than `.tag` pills directly above it.
- **[WARNING] Zero intra-chip typographic hierarchy** — Single text node prevents distinguishing node name (`font-weight: 700`), status token, and tabular telemetry metrics. (`font-variant-numeric: tabular-nums` *is* properly applied via `.mono` at `styles.css:156`.)
- **[WARNING] Mixed casing in event text** — `BUTTON:key:1` / `ENCODER:rel:8` (`satellites.ts:48`, `legacy.ts:272`) mixes uppercase `kind` with lowercase raw `control`.
- **[WARNING] Legacy satellite list inherits `12px` regular** — `#l-sat-list` inherits `font-size: 12px` from `.l-muted` (`web/legacy/styles.css:280`) with no bold node name or `letter-spacing`.

### Pillar 5: Spacing (2/4)

**Audit against `docs/BRAND.md:70` (`4px / 8px` rhythm: `8, 10, 12, 14, 16, 20, 24px`):**
- Modern `.satellite-strip` (`web/modern/styles.css:2817-2825`): `gap: 8px; padding: 8px 14px;` — matches base rhythm and desktop `.topbar`/`.deck-grid` side gutters up to `1628px`.
- Modern `.satellite-chip` (`styles.css:2826-2835`): `gap: 6px; padding: 4px 10px;` — compact pill sub-spacing (consistent with `.tag`'s `3px 9px; gap: 4px`, slightly off the listed `8..24px` values).
- Modern `.satellite-dot` (`styles.css:2840-2845`): `6×6px` (matches `.tile-pin::before`).

**Findings:**
- **[WARNING] Missing ultrawide `max-width: 1600px` alignment** — `.topbar-inner` (`styles.css:476-477`) and `.deck-grid` (`styles.css:594-595`) center inside `max-width: 1600px; margin: 0 auto;`. `.satellite-strip` (`styles.css:2817`) renders full-bleed with left-pinned children, breaking vertical grid alignment on displays wider than `1628px`.
- **[WARNING] Missing mobile breakpoint rule** — `@media (max-width: 640px)` tightens `.topbar` to `padding: 6px 8px` (`styles.css:1355`) and `.deck-grid` to `padding: 8px; gap: 8px;` (`styles.css:1342-1343`), but `.satellite-strip` remains `padding: 8px 14px`.
- **[WARNING] Unbounded wrap height for up to 64 nodes** — Backend tracks up to `maxSatelliteNodes = 64` (`internal/transport/satellite_hub.go:18`). With `flex-wrap: wrap` and no `max-height`, `overflow-y`, or collapse control, 8–64 chips push `#deck-grid` completely below the fold on `375px` mobile and `768px` tablet viewports.
- **[WARNING] Missing chip wrap guards** — `.satellite-chip` has no `max-width: 100%` or `overflow-wrap: anywhere` / `word-break: break-word` despite `80`-char names (`satellite_hub.go:64`) and `64`-char controls (`satellite_hub.go:100`). Long unbroken tokens on `375px` viewports risk clipping under `html, body { overflow-x: hidden; }` (`styles.css:127`).
- **[WARNING] Legacy outer gutter mismatch & zero inter-row spacing** — `#l-satellites-card` (`web/legacy/index.html:342`) omits `.l-row > .l-col-full` (`padding: 5px`), adding `10px` extra width vs sibling cards; missing `.l-sat-row` CSS yields `0px` vertical padding/margin and no divider between nodes.

### Pillar 6: Experience Design (2/4)

**State coverage matrix:**

| State / Capability | `/app/` (modern) | `/legacy/` (ES5) |
|---|---|---|
| Initial load (`GET /api/v1/satellites`) | Once in `loadInitialState()` (`transport.ts:877`) | Once in `bootSession()` (`legacy.ts:900`) |
| Loading indicator | None | None |
| Empty state (`0` nodes) | Hidden (`06-CONTEXT.md` decision; zero pairing hint) | Hidden; HTML copy unreachable (`legacy.ts:248`) |
| Error state (`satErr`) | Silently swallowed (`transport.ts:878`) | Silently swallowed (`legacy.ts:901`) |
| Empty response clears stale nodes | Yes (`setSatellitesSnapshot` deletes keys) | **No** (`legacy.ts:901` checks `.length`) |
| Cleared on `401` / logout / re-pair | **No** (`pairing.ts:21` never clears) | **No** (`legacy.ts:365` never clears) |
| Re-sync on WS/SSE reconnect | **No** | **No** |
| Offline / staleness tracking | `connected` flag only; no `lastSeenAt` age | `connected` flag only; no `lastSeenAt` age |
| Live update (`satellite.updated`) | Full container wipe (`host.textContent = ""`) | Full container wipe (`listEl.innerHTML = ""`) |
| Screen reader announcements | None (no `aria-live="polite"`) | None |
| Node detail / 12-event history | Last 1 event only; no click/tooltip | Last 1 event only; no click/tooltip |
| Host-side macro event toast | None | None |
| XSS / escaping safety | **PASS** (`createElement` + `textContent`) | **PASS** (`createElement` + `textContent`) |

**Findings:**
- **[WARNING] Legacy stale-satellite bug on empty response** — `web/legacy/legacy.ts:901`:
  ```ts
  if (!sErr && sData && sData.satellites && sData.satellites.length)
  ```
  If all satellites are removed/cleared and `bootSession()` runs again, `{ satellites: [] }` fails the `.length` guard and leaves stale nodes displayed permanently.
- **[WARNING] Session-leak bug on `401` / re-pair** — Neither `web/modern/pairing.ts:21-48` (`showPairScreen`) nor `web/legacy/legacy.ts:365-378` (`showPair`) clears `nodesById` / `legacySatellites`. Switching hosts or re-pairing leaves the prior host's satellites visible until overwritten.
- **[WARNING] No re-sync on reconnect & silent fetch failures** — Both tiers fetch `/api/v1/satellites` exactly once (`transport.ts:877`, `legacy.ts:900`). Dropped envelopes during disconnect leave stale online/offline indicators indefinitely. Any HTTP 403/500/network error is silently ignored with no toast or retry.
- **[WARNING] HTTP-poll staleness blind spot** — `stream_handlers.go:64, 247` marks nodes disconnected on WS/SSE close, but satellites using HTTP poll fallback (`POST /api/v1/satellites/report` without a persistent stream) never trigger a disconnect callback and stay `ONLINE` forever after losing power because the UI never displays or evaluates `lastSeenAt`.
- **[WARNING] Sort order divergence from API** — `internal/transport/satellite_hub.go:157-162` sorts snapshots by `Name` ascending (then `DeviceID`). Both `web/modern/satellites.ts:69` (`ids.sort()`) and `web/legacy/legacy.ts:245` (`keys.sort()`) re-sort by opaque `deviceId`, scrambling node order relative to `/admin/v1/satellites`.
- **[WARNING] DOM thrashing & missing `aria-live`** — Every 15s `satellite.report` from any node triggers `host.textContent = ""` (`satellites.ts:63`) / `listEl.innerHTML = ""` (`legacy.ts:253`), wiping text selection and forcing full re-layout across up to 64 chips. Adding `aria-live="polite"` directly to a frequently-updating strip would spam announcements, so pair keyed DOM patching with a separate visually-hidden `role="status" aria-live="polite"` announcer that fires only on connect/disconnect transitions and hardware events.
- **[WARNING] Zero progressive disclosure or macro feedback** — Backend retains `12` recent events (`satellite_hub.go:19`), `buttons`, `encoders`, `chargeGuard`, and `arch`, yet users can see only the last single event with no hover `title`, expandable detail panel, or toast confirmation when a satellite button fires a macro.

---

## Files Audited

- [web/modern/satellites.ts](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/modern/satellites.ts) (lines 1–103)
- [web/modern/index.html](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/modern/index.html) (lines 1–330; satellite strip line 101)
- [web/modern/styles.css](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/modern/styles.css) (lines 1–800, 1320–1360, 1700–1735, 2550–2848; satellite rules lines 2817–2848)
- [web/modern/transport.ts](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/modern/transport.ts) (lines 1–1208; satellites lines 14, 683, 877–881, 1031–1035)
- [web/modern/pairing.ts](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/modern/pairing.ts) (lines 1–120; `showPairScreen` lines 21–48)
- [web/legacy/index.html](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/legacy/index.html) (lines 1–364; satellite card lines 342–345)
- [web/legacy/legacy.ts](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/legacy/legacy.ts) (lines 1–913; satellites lines 232–279, 287–289, 352–378, 900–909)
- [web/legacy/styles.css](file:///home/nawaznotnatty/Dev/active/cyberdeck/web/legacy/styles.css) (lines 1–587; verified zero `.l-sat-row` definitions and zero banned CSS properties)
- Cross-referenced backend & baseline contracts:
  - [internal/domain/satellite.go](file:///home/nawaznotnatty/Dev/active/cyberdeck/internal/domain/satellite.go)
  - [internal/transport/satellite_hub.go](file:///home/nawaznotnatty/Dev/active/cyberdeck/internal/transport/satellite_hub.go)
  - [internal/transport/stream_handlers.go](file:///home/nawaznotnatty/Dev/active/cyberdeck/internal/transport/stream_handlers.go) (lines 45–100, 225–265)
  - [cmd/cyberdeck-satellite/main.go](file:///home/nawaznotnatty/Dev/active/cyberdeck/cmd/cyberdeck-satellite/main.go) (lines 612–632)
  - [docs/BRAND.md](file:///home/nawaznotnatty/Dev/active/cyberdeck/docs/BRAND.md)
  - [AGENTS.md](file:///home/nawaznotnatty/Dev/active/cyberdeck/AGENTS.md)
  - [06-CONTEXT.md](file:///home/nawaznotnatty/Dev/active/cyberdeck/.planning/phases/06-satellite-edge-node-federation/06-CONTEXT.md)
  - [06-PLAN.md](file:///home/nawaznotnatty/Dev/active/cyberdeck/.planning/phases/06-satellite-edge-node-federation/06-PLAN.md)
  - [06-VERIFICATION.md](file:///home/nawaznotnatty/Dev/active/cyberdeck/.planning/phases/06-satellite-edge-node-federation/06-VERIFICATION.md)

---

## Suggested Fix Snippets

### 1. Legacy HTML wrapper & CSS (`web/legacy/index.html:342-345` + `web/legacy/styles.css`)

```html
<div id="l-satellites-row" class="l-row hidden">
  <div class="l-col-full">
    <div id="l-satellites-card" class="l-card">
      <div class="l-card-head">SATELLITES // EDGE NODES <span id="l-sat-count" class="l-head-right">0</span></div>
      <div id="l-sat-list"></div>
    </div>
  </div>
</div>
```

```css
.l-sat-row {
  border-top: 1px dashed #2A2A2A;
  padding: 6px 0;
  color: #F4F4F4;
  font-size: 11px;
  font-weight: bold;
  letter-spacing: 0.8px;
  word-wrap: break-word;
}
.l-sat-row:first-child { border-top: 0; }
.l-sat-row.l-muted { color: #9A9A9A; font-weight: normal; }
body.theme-light .l-sat-row { border-top-color: #CFCFC9; color: #0A0A0A; }
body.theme-light .l-sat-row.l-muted { color: #525252; }
body.theme-braun .l-sat-row { border-top-color: #B8B9B2; color: #111110; }
body.theme-braun .l-sat-row.l-muted { color: #4E4F4A; }
body.theme-field .l-sat-row { border-top-color: #3D3D37; color: #F0EFEA; }
body.theme-field .l-sat-row.l-muted { color: #A5A49B; }
body.theme-eink .l-sat-row { border-top-color: #000000; color: #000000; }
```

### 2. Modern theme parity, alignment, wrapping & mobile rule (`web/modern/styles.css:2817-2848`)

```css
.satellite-strip {
  padding: 8px 14px;
  background: var(--bg-inset);
  border-bottom: 1px solid var(--border);
  max-height: 92px;
  overflow-y: auto;
}
.satellite-strip-inner {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  max-width: 1600px;
  margin: 0 auto;
}
.satellite-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 4px 10px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-pill);
  background: var(--surface);
  color: var(--fg);
  font-size: 10px;
  letter-spacing: 0.1em;
  overflow-wrap: anywhere;
}
.satellite-chip.is-offline {
  color: var(--muted);
  border-style: dashed;
}
.satellite-chip.is-alert {
  border-color: var(--accent);
}
html[data-theme="braun"] .satellite-dot,
html[data-theme="field"] .satellite-dot {
  border-radius: 2px;
}
html[data-theme="eink"] .satellite-chip {
  border-width: 1.5px;
}
@media (max-width: 640px) {
  .satellite-strip { padding: 6px 8px; }
}
```
