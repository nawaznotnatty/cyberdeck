# Cyberdeck Design System & Figma MCP Integration Rules

> **Authoritative design-system specification** for integrating Figma designs via MCP into the unified Cyberdeck codebase.
> Grounded strictly in the merged repository (`v1.2.0`): `assets/design-tokens.*`, `docs/BRAND.md`, `web/modern/*`, `web/runtime/*`, `web/legacy/*`, `clients/android/*`, and `internal/transport/eink*.go`.
> **V2 HUD Additions (`v1.2.0`):** Single-row 4-pillar bezel topbar with `#deck-drawer` (`DECK // SYSTEM`), 3-tier tile hierarchy (`hero` / `instrument` / `utility`), recessed `--bg-oled` sub-display wells, flip-cover `SAFETY GUARD` slide chamber, 20-segment LED ladders, 24-tick rotary dial, split-flap event ticker, 5s OLED Standby Quick Action Ring, Theme Studio Deck Card passport, and bidirectional satellite status strips.

---

## Core Design Invariants (Non-Negotiable)

Every design token, Figma component mapping, and UI implementation MUST preserve these rules (`AGENTS.md` Rules 7 & 9 + `docs/BRAND.md`):

1. **Industrial Monochrome Palette + Signal Crimson**: `#0A0A0A` / `#141414` / `#2A2A2A` / `#F4F4F4` (or `#000000` OLED canvas in runtime `dark`), reserving `#D71921` strictly for active/live/recording indicators, primary CTAs, `ARMED` interlock, `PLAY` transport, and critical (`>= 85%` load / `<= 20%` battery / `DOWN` probe) alerts.
2. **Zero Visual Bloat**: Zero CSS gradients, zero `backdrop-filter` / glassmorphism, zero drop shadows / neon glow, and zero external font or icon CDNs.
3. **Explicit State Over Color Alone**: Critical states always pair `#D71921` with uppercase monospace text (`HIGH`, `DOWN`, `ALERT`, `ARMED`, `ERROR`, `BLOCKED`).
4. **Touch Target Minimum**: `>= 48×48px` on every interactive control (`button`, `input`, `select`, `input[type="range"]`, `.btn-circle`, `.scroll-strip`, `.tile-qs`).
5. **Contrast Minimum**: `>= 14:1` primary ink-on-surface contrast across all 5 themes; WCAG AA (`>= 4.5:1`) on muted secondary labels.
6. **Dual-Tier Web + E-Ink + Kiosk Parity**: Any new surface or widget designed in Figma must degrade cleanly across Modern (`/app/`), Legacy ES5 (`/legacy/`), Pure-Go E-Ink PNG (`/api/v1/render/frame.png`), and Android Kiosk (`MainActivity.java`).

---

## 1. Token Definitions

### Source-of-Truth Files

| Layer / Role | File | Responsibility |
| :--- | :--- | :--- |
| W3C 3-Layer JSON Spec | `assets/design-tokens.json` | Canonical `primitive` → `semantic.themes.{dark,light,braun,field,eink}` → `component` tokens |
| Portable CSS Variables | `assets/design-tokens.css` | 1:1 CSS custom properties generated from `assets/design-tokens.json` |
| Brand & Contrast Spec | `docs/BRAND.md` | N-Dot C-arc geometry, contrast ratios, voice, motion, offline constraints |
| Modern Runtime CSS | `web/modern/styles.css` | Production CSS variables, OLED overrides, SVG data-URI wallpapers, Bento grid |
| Canvas 2D Palette Helper | `web/runtime/theme.ts` | `ThemePalette` interface and `getThemePalette(theme)` shared by `/app/` and `/legacy/` |
| Legacy ES5 CSS | `web/legacy/styles.css` | Hardcoded hex + `body.theme-*` selectors (zero CSS variables for Chromium 30 / iOS 9) |

### Explicit Token Divergence: `assets/design-tokens.json` vs `web/modern/styles.css`

When importing or exporting Figma variables via MCP, note the intentional divergence between the portable W3C token spec and the Modern OLED runtime stylesheet:

| Token | `assets/design-tokens.json` & `.css` (Portable W3C Spec) | `web/modern/styles.css` (Modern `/app/` Runtime) | Reason for Override |
| :--- | :--- | :--- | :--- |
| `dark.bg` / `--bg` | `#0A0A0A` (`primitive.color.obsidian-900`) | `#000000` | True OLED pitch-black canvas for tablet/phone battery savings & AOD parity |
| `dark.bgInset` / `--bg-inset` | `#050505` (`primitive.color.obsidian-950`) | `#0A0A0A` | Keeps inputs/scroll-strips distinct above `#000000` OLED canvas |
| `dark.surfaceAlt` / `--surface-2` | `#1E1E1E` | `#1F1F1F` | Slightly higher step above `#141414` |
| `dark.border` / `--border` | `#2A2A2A` | `#202020` | Subtler hairline framing on `#000000` |
| `dark.borderStrong` / `--border-strong` | `#4A4A4A` | `#3A3A3A` | Restrained dark-mode rule contrast |
| `dark` & `light` `--radius-card` | `20px` | `26px` | Hardware-bezel Bento card curvature in modern Chromium/Safari |
| `dark` & `light` `--radius-ctrl` | `14px` | `16px` | Proportional control radius inside `26px` Bento cards |
| `dark` & `light` `--divider-style` | `dashed` | `none` (`.tile-head` uses `1px none`, explicit `.dotted-divider` remains `1px dashed`) | Borderless Nothing OS spacing on modern cards |
| `light` `--bg-inset` / `--border` | `#E5E5E0` / `#CFCFC9` | `#E6E6E1` / `#DCDCD6` | Tuned bone-paper inset and hairline contrast |

**Rule for Figma MCP**: Bind Figma variable collections to `assets/design-tokens.json` for portable design documentation, brand SVGs, and Android/E-Ink parity, and apply the `web/modern/styles.css` runtime overrides when generating or inspecting `/app/` CSS.

### Five Switchable Themes

All 5 themes are selectable in `/app/` (`THEME_META` in `web/modern/modals.ts`) and `/legacy/` (`themeList` in `web/legacy/legacy.ts`), persisted in `localStorage` under `cyberdeck_theme`:

| Theme ID | `color-scheme` | `--bg` (Runtime) | `--surface` | `--fg` | `--muted` (WCAG AA) | `--accent` | `--radius-card` / `--radius-ctrl` / `--radius-pill` | `dotShape` | `--divider-style` |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `dark` | `dark` | `#000000` (`#0A0A0A` W3C) | `#141414` | `#F4F4F4` | `#9A9A9A` (`~6.3:1`) | `#D71921` | `26px` (`20px` W3C) / `16px` (`14px` W3C) / `999px` | `circle` | `none` (`dashed` W3C) |
| `light` | `light` | `#EFEFEC` | `#FFFFFF` | `#0A0A0A` | `#525252` (`~7.6:1`) | `#D71921` | `26px` (`20px` W3C) / `16px` (`14px` W3C) / `999px` | `circle` | `none` (`dashed` W3C) |
| `braun` | `light` | `#E3E4DF` | `#F4F4F1` | `#111110` | `#4E4F4A` (`~7.4:1`) | `#D71921` | `2px` / `2px` / `2px` | `square` | `solid` |
| `field` | `dark` | `#161614` | `#22221F` | `#F0EFEA` | `#A5A49B` (`~6.2:1`) | `#D71921` | `6px` / `4px` / `4px` | `square` | `solid` |
| `eink` | `light` | `#FFFFFF` | `#FFFFFF` | `#000000` | `#000000` (`21:1`) | `#D71921` | `12px` / `8px` / `999px` | `square` | `solid` |

### Typography, Spacing & Touch Targets

- **UI Sans (`--sans`)**: `-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", sans-serif` (defined in `assets/design-tokens.css` & `assets/design-tokens.json`; applied on `html, body` in `web/modern/styles.css`).
- **Telemetry & Labels (`--mono`)**: `ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace` paired with `font-variant-numeric: tabular-nums` (`.mono`, `.tile-val`, `.sensor-v`, `.proc-meta`).
- **Display / Clock / Wordmark**: Embedded `5×7` bitmap font (`DOT_FONT` in `web/runtime/dotmatrix.ts`) rendered via Canvas 2D or inline SVG (`createDotWordmark` in `web/modern/icons.ts`).
- **Spacing Scale**: `4px` / `8px` rhythm (`4, 8, 12, 16, 20, 24px` in `assets/design-tokens.json`).
- **Touch Targets**: `min-width: 48px; min-height: 48px` on `.btn`, `.btn-circle`, `.input`, `.select-ctrl`, `.btn-hotkey`, `.fader-row input[type="range"]`, `.scroll-strip`, and `dpToPx(48)` in Android Kiosk.

### Code Snippets: CSS Tokens & TypeScript `ThemePalette`

From `assets/design-tokens.css` (portable W3C spec):
```css
:root,
html[data-theme="dark"] {
  color-scheme: dark;
  --bg: var(--color-obsidian-900);   /* #0A0A0A */
  --bg-inset: var(--color-obsidian-950); /* #050505 */
  --surface: var(--color-charcoal-850);  /* #141414 */
  --surface-2: var(--color-charcoal-800);/* #1E1E1E */
  --border: var(--color-graphite-700);   /* #2A2A2A */
  --border-strong: var(--color-graphite-500); /* #4A4A4A */
  --fg: var(--color-alabaster-50);       /* #F4F4F4 */
  --muted: var(--color-neutral-400);     /* #9A9A9A */
  --accent: var(--color-crimson-600);    /* #D71921 */
  --radius-card: 20px;
  --radius-ctrl: 14px;
  --radius-pill: 999px;
}
```

From `web/modern/styles.css` (runtime OLED `dark` override):
```css
:root {
  color-scheme: dark;
  --bg: #000000;
  --bg-inset: #0A0A0A;
  --surface: #141414;
  --surface-2: #1F1F1F;
  --border: #202020;
  --border-strong: #3A3A3A;
  --fg: #F4F4F4;
  --muted: #9A9A9A;
  --accent: #D71921;
  --accent-hover: #B8141B;
  --dim-dot: #262626;
  --radius-card: 26px;
  --radius-ctrl: 16px;
  --radius-pill: 999px;
  --divider-style: none;
  --mono: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
}
```

From `web/runtime/theme.ts`:
```ts
export interface ThemePalette {
  fg: string;
  dim: string;
  grid: string;
  accent: string;
  clockDim: string;
  shape: DotShape;
}

export function getThemePalette(theme: string): ThemePalette {
  if (theme === "light") {
    return { fg: "#0A0A0A", dim: "#C8C8C0", grid: "#B8B8B0", accent: "#D71921", clockDim: "#E2E2DC", shape: "circle" };
  }
  if (theme === "braun") {
    return { fg: "#111110", dim: "#D0D1CA", grid: "#B8B9B2", accent: "#D71921", clockDim: "#E5E6E0", shape: "square" };
  }
  if (theme === "field") {
    return { fg: "#F0EFEA", dim: "#34342E", grid: "#3D3D37", accent: "#D71921", clockDim: "#282824", shape: "square" };
  }
  if (theme === "eink") {
    return { fg: "#000000", dim: "#CFCFCF", grid: "#888888", accent: "#D71921", clockDim: "#EFEFEF", shape: "square" };
  }
  return { fg: "#F4F4F4", dim: "#262626", grid: "#2E2E2E", accent: "#D71921", clockDim: "#1D1D1D", shape: "circle" };
}
```

---

## 2. Component Library

### Modular Tile Registry & Context (`web/modern/tiles/`)

Tiles are built and incrementally patched via `TileRenderer` implementations registered in `web/modern/tiles/registry.ts` using the typed dependency contract in `web/modern/tiles/context.ts`:

```ts
// web/modern/tiles/context.ts
export interface TileRenderer {
  readonly types: readonly string[];
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement;
  patch?(el: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean;
}

export function applyProfilePlacementAttrs(
  elTile: HTMLElement,
  w: MultiSpanWidget,
  profile: ViewportProfile
): void {
  elTile.style.gridColumn = `${w.col + 1} / span ${w.colSpan}`;
  elTile.style.gridRow = `${w.row + 1} / span ${w.rowSpan}`;
  if (w.profileOverrides && w.profileOverrides[profile] && !w.profileOverrides[profile].hidden) {
    elTile.dataset.profileOverride = "1";
  } else {
    delete elTile.dataset.profileOverride;
  }
}
```

```ts
// web/modern/tiles/registry.ts
registerRenderer(actionTileRenderer);
registerRenderer(telemetryTilesRenderer);
registerRenderer(agentTileRenderer);
registerRenderer(mediaAudioTilesRenderer);
registerRenderer(inputTilesRenderer);
registerRenderer(contentTilesRenderer);
```

- `buildTile(w, ctx)` creates `<button class="tile-qs">` directly for `button`/`toggle` (single-surface, zero double-box nesting), or `<section class="tile">` with `.tile-head` (omitted on `gauge` where the label sits inside the 270° radial opening) and feedback classes (`alert`, `fb-active`, `fb-ok`, `fb-muted`).
- `patchTileNode(node, w, ctx, vinylAngle)` calls `renderer.patch()` when supported (`action-tile`, `processes`, `sensors`, `fader`, `terminal`) and calls `syncTileShellFeedback()` without tearing down active DOM controls.

### 33 Canonical Widget Types (`web/runtime/types.ts`)

`KNOWN_WIDGET_TYPES` and `sanitizeWidget(raw)` in `web/runtime/types.ts` validate all 33 widget types across both `/app/` and `/legacy/` (`unknown` fallback renders safely without crashing the grid):

| Renderer Module | Widget `type`s | Key UI Elements & Behavior |
| :--- | :--- | :--- |
| `web/modern/tiles/action-tile.ts` | `button`, `toggle` | Single-surface `.tile-qs` quick-setting button with top-right `.tile-qs-dot`, `26px` SVG icon, `[data-role="qs-label"]`, `aria-pressed` on toggles, `.qs-active` / `.qs-danger` states |
| `web/modern/tiles/telemetry-tiles.ts` | `clock`, `sparkline`, `gauge`, `processes`, `sensors` | `clock` (`drawDotClock` 24H N-Dot), `sparkline` (`drawSparkline` + `PEAK` + tabular `.tile-val`), `gauge` (`drawRadialGauge` 24-tick 270° ring, `role="meter"`), `processes` (`WeakMap` cached `.list-row` top 6 procs), `sensors` (`WeakMap` cached `.sensors-grid` + `.cores-strip` up to 32 cores) |
| `web/modern/tiles/agent-tile.ts` | `agent_status` | Live dot + state (`IDLE` / `RUNNING` / `BLOCKED` / `ERROR` / `DONE`), `// badge`, `agentName · model · repo@branch · TOOL:...`, token/cost summary, 20-segment `drawSegmentedBar`, bounded 5-step milestone ring (`.agent-steps`) |
| `web/modern/tiles/media-audio-tiles.ts` | `media`, `fader`, `mixer` | `media` (`drawDotVinyl` 66×66px canvas + `syncVinylAnimation` RAF loop halted on pause/`eink`/reduced-motion + circular 48px `prev`/`play`/`next` buttons), `fader` (hardware `--ruler` slider + `MUTE` toggle), `mixer` (per-app volume sliders) |
| `web/modern/tiles/input-tiles.ts` | `touchpad`, `terminal` | `touchpad` (`.touchpad-box` `--pad-dots` pointer surface + `48px` `.scroll-strip` + `LEFT`/`MID`/`RIGHT`/`1X–2.5X` + hotkey buttons + keyboard draft + `PULL CLIP`/`PUSH CLIP`), `terminal` (`.pty-shell-wrap` `#050505` chamber, `#FFFFFF` in `eink`, `CONNECT PTY` requiring `ARMED`) |
| `web/modern/tiles/content-tiles.ts` | `mirror`, `feed`, `notes`, `files` | `mirror` (MJPEG/WebRTC mirror, display selector, width/FPS/quality selects, `SNAP`, `FLIP-H` `.is-flipped`), `feed` (Service Radar `UP`/`DOWN <ms>` + HN titles), `notes` (quick note form + list), `files` (sandboxed upload overlay + download links) |
| `web/modern/tiles/dial-tile.ts`, `safety-switch-tile.ts`, `tally-vu-tile.ts`, `control-strip-tile.ts` | `dial`, `safety_switch`, `tally_vu`, `control_strip` | Tactile rotary dial, guarded safety toggle, audio peak VU/tally meter, compact action strip |
| `web/modern/tiles/fleet-hud-tile.ts`, `meeting-tile.ts`, `snippet-tile.ts`, `beacon-tile.ts` | `fleet_swimlane`, `git_status`, `meeting_bar`, `snippet_vault`, `beacon` | Multi-agent swimlane, git working-tree summary, Pomodoro/meeting bar, snippet clipboard vault, build/test traffic-light beacon |
| `web/modern/tiles/visual-matrix-tiles.ts`, `integration-tiles.ts` | `mirror_watch`, `split_flap`, `glyph_matrix`, `core_matrix`, `obs_scene`, `scene_bridge`, `wol` | Mirror preview, split-flap status board, 16×16 glyph matrix, per-core thermal/load matrix, OBS scene switcher, MQTT/scene bridge, Wake-on-LAN |

### Shell, Overlays, Legacy Parity & Android Kiosk

- **Modern Shell (`web/modern/index.html`, `modals.ts`, `editor.ts`, `ui.ts`)**:
  - **Pairing Screen (`#pair-screen` / `.pair-card`)**: `SETUP // 01`, dot-matrix wordmark (`#pair-wordmark`), host fingerprint (`#pair-host-fp`), 6-digit PIN (`inputmode="numeric"`), QR pair token, `PAIR DEVICE` crimson CTA.
  - **Approval Banner (`#approval-banner`)**: Sticky top crimson-bordered bar with `#approval-count`, `#approval-countdown`, optional `#approval-reason`, `APPROVE` (`.btn-crimson`) and `DENY`.
  - **Topbar (`.topbar`)**: Connection dot + wordmark + `#conn-badge` + `#kiosk-bat-badge`, `#page-tabs` pill tablist + `SYNC HOST`, `#btn-arm` (`LOCKED` / `ARMED`), `#btn-theme` + `#theme-menu` (`menuitemradio` keyboard navigation), circular `#btn-oled`, `#btn-edit`, `#btn-legacy`.
  - **Visual Deck Editor (`#editor-panel` in `editor.ts`)**: Edits unprojected `canonicalDeck` (`GET /api/v1/deck?profile=default`), widget `title`/`type`/`metric`/`action`/`target`/`col`/`row`/`colSpan`/`rowSpan`, Service Radar probes, trigger collection toggles, and atomic `PUT /api/v1/deck` with single-use `X-Cyberdeck-Arm-Token`.
  - **AOD Clock Overlay (`#oled-screen` / `.oled-screen` in `modals.ts`)**: Fullscreen `#000000` dialog rendering `drawGlyphDialClock` (`#oled-clock`, 60-dot outer seconds ring + inner `HH:MM:SS` N-Dot readout) and wake-on-tap/Escape.
  - **Status Toast (`#hud-toast` / `.hud-toast` in `ui.ts`)**: Fixed bottom pill (`role="status"` / `role="alert"`), `is-error` crimson border (`4200ms` vs `2400ms`).
- **Legacy Parity (`web/legacy/index.html`, `web/legacy/legacy.ts`, `web/legacy/styles.css`)**:
  - Fixed-card parity dashboard for Android 4.4 / iOS 9–12: pairing card, approval queue banner, notification banner (`#l-notify`), topbar (`LOCKED`/`ARMED`, theme cycle button, `MOD` switcher), N-Dot clock, CPU sparkline, 3 radial gauges (`MEM`, `DSK`, `GPU`), `agent_status` + 5-step ring, media & mute controls, sensors + top procs, remote input/hotkeys/clipboard, and MJPEG mirror (`FLIP H`, width/FPS).
- **Android Kiosk (`clients/android/src/io/cyberdeck/kiosk/MainActivity.java`)**:
  - Programmatic Android `Activity` (`minSdk 19`, `targetSdk 35`, zero AndroidX) matching `#0A0A0A` background, `#141414` input/button surface, `#2A2A2A` 1dp stroke (`makeSurfaceDrawable`), `#F4F4F4` monospace text, `#D71921` `CONNECT HOST` CTA, `dpToPx(48)` min-height touch targets, NSD + UDP beacon discovery, 64-hex TOFU cert pinning, `IMMERSIVE_STICKY`, and origin-pinned `window.CyberdeckNative`.

---

## 3. Frameworks & Libraries

### Frontend Toolchain (`web/package.json` & `web/tsconfig.json`)

- **Runtime Frameworks**: **None** — zero React, Vue, Svelte, Tailwind, or runtime CSS-in-JS. Pure TypeScript + native DOM APIs + HTML5 Canvas 2D + inline SVG.
- **Dev/Build Dependencies (`web/package.json`)**:
  - `typescript`: `^5.8.3` (`npm run typecheck` → `tsc --noEmit`, `strict: true`, `target: ES2020`, `moduleResolution: bundler`)
  - `esbuild`: `^0.25.0` (IIFE bundling + CSS minification)
  - `@babel/core` & `@babel/preset-env`: `^7.28.0` (downlevels `legacy.js` to strict ES5 with `sourceType: "script"`, `targets: { chrome: "30", ios: "9", safari: "9" }`, `exclude: ["transform-typeof-symbol"]`)
  - `es-check`: `^8.0.0` (`npm run check:es5` → `es-check es5 dist/legacy/*.js`)

### Backend & E-Ink Renderer (`go.mod`, `internal/transport/eink*.go`, `static.go`)

- **Go Toolchain**: `go 1.27.5` (`CGO_ENABLED=0`, `-tags osusergo,netgo` on Linux; zero `gorilla/websocket`, uses `github.com/coder/websocket v1.8.17`).
- **E-Ink Renderer (`internal/transport/eink.go`, `internal/transport/eink_service.go`)**:
  - Uses Go standard library `image`, `image/color`, and `image/png` (`png.BestCompression`) — zero headless browser.
  - Emits paletted PNGs (`<= 90 KB`, strictly 6-color palette: `#F4F4F4`, `#0A0A0A`, `#141414`, `#787878`, `#C8C8C8`, `#D71921`, plus `#2A2A2A` in `dark` mode).
  - Supports 4 layouts (`NormalizeEInkLayout`: `hud` | `focus` | `agent` | `radar`), deterministic SHA-256 `ETag` + `If-None-Match` → `304 Not Modified`, and TRMNL `/api/v1/display` `ComputeRefreshRate` + `full_refresh` anti-ghosting hints.
- **Static Asset Embedding (`internal/transport/static.go`)**:
  - `//go:embed all:static` embeds `internal/transport/static/` (`app/` and `legacy/`).
  - `IsLegacyUserAgent(ua)` auto-redirects `/` to `/legacy/` for Android `1–5.0`, iOS `1–12`, Chrome `< 50`, `MSIE`/`Trident`, or `?legacy=1`, and to `/app/` otherwise.

### Android Kiosk (`clients/android/AndroidManifest.xml`)

- Pure Android Framework Java (`minSdkVersion="19"`, `targetSdkVersion="35"`, zero AndroidX, zero external Gradle/Maven dependencies). Built deterministically via `clients/android/Dockerfile`.

---

## 4. Asset Management

### Brand SVG Generation (`scripts/gen_brand_assets.py`)

Deterministic zero-dependency Python generator producing all 8 SVGs in `assets/brand/`:

- `assets/brand/cyberdeck-mark.svg` (`512×512`, 13-dot C-arc on `#0A0A0A`, `#D71921` core dot)
- `assets/brand/cyberdeck-mark-light.svg` (`512×512`, `#FFFFFF` background, `#0A0A0A` dots)
- `assets/brand/cyberdeck-mark-mono.svg` (`512×512`, `currentColor` cutout)
- `assets/brand/favicon.svg` (`32×32`, optical 9-dot C-arc — copied to both `/app/` and `/legacy/`)
- `assets/brand/cyberdeck-lockup-dark.svg` & `cyberdeck-lockup-light.svg` (`760×160`)
- `assets/brand/github-banner.svg` (`1280×360`) & `assets/brand/social-og.svg` (`1200×630`)

### Docs-Only Assets (Never Embedded in Go Binary)

- `assets/mockups/*.jpg` (`hero-desk-setup.jpg`, `tablet-hud-closeup.jpg`, `eink-panel-mockup.jpg`, `theme-showcase-flatlay.jpg`) — referenced in `README.md` only.
- `docs/deck/index.html` — standalone offline launch presentation with 5-theme switcher.

### Build & Embed Sync (`web/scripts/build.mjs`)

`npm --prefix web run build` executes:
1. Bundles `web/modern/app.ts` (`esbuild`, `target: ["es2020"]`, `format: "iife"`) → `web/dist/app/app.js`, minifies `web/modern/styles.css`, copies `web/modern/index.html` and `assets/brand/favicon.svg`.
2. Bundles `web/legacy/legacy.ts` (`esbuild` → `@babel/core` `sourceType: "script"` ES5) → `web/dist/legacy/legacy.js`, minifies `web/legacy/styles.css`, copies `web/legacy/index.html` and `assets/brand/favicon.svg`.
3. Cleans **only** `internal/transport/static/app` and `internal/transport/static/legacy` (preserving `internal/transport/static/.gitkeep` to avoid `ENOTEMPTY` races) and copies `web/dist/{app,legacy}` for `//go:embed`.

---

## 5. Icon System

### Inline Monochrome SVG Registry (`web/modern/icons.ts`)

Zero external icon fonts and zero emoji UI chrome. All UI icons are inline `<svg viewBox="0 0 24 24">` elements inheriting `currentColor` with uniform `stroke-width="1.8"`, `stroke-linecap="round"`, `stroke-linejoin="round"`:

- **`SVG_PATHS` (25 icons)**: `play`, `pause`, `prev`, `next`, `volume`, `mute`, `lock`, `unlock`, `moon`, `sun`, `eink`, `clock`, `edit`, `plus`, `trash`, `close`, `save`, `upload`, `file`, `mirror`, `terminal`, `legacy`, `flip`, `camera`, `sync`.
- **Factory helpers**:
  - `createIcon(name, size = 18): SVGSVGElement` — sets `aria-hidden="true"` and `.n-icon`.
  - `setBtnContent(btn, iconName, label)` — replaces button content with `createIcon(iconName, 16)` + `<span>label</span>`.
  - `createDotWordmark(text, dotRadius = 1.4, pitch = 3.6)` — renders crisp inline `<circle>` SVG wordmarks from `DOT_FONT` inheriting `currentColor`.
  - `createBrandMark(size = 20)` — renders the 9-dot `276°` C-arc + `#D71921` core dot (`viewBox="0 0 32 32"`).

```ts
// web/modern/icons.ts
export function createIcon(name: string, size = 18): SVGSVGElement {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("width", String(size));
  svg.setAttribute("height", String(size));
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.8");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  svg.classList.add("n-icon");
  svg.innerHTML = SVG_PATHS[name] || "";
  return svg;
}
```

### Canvas 2D Dot-Matrix Engine (`web/runtime/dotmatrix.ts`)

Shared by both `/app/` and `/legacy/` using Canvas 2D primitives supported since Chromium 30 / iOS 9:
- `DOT_FONT`: `5×7` bitmap glyphs for `A–Z`, `0–9`, `:`, `%`, `/`, `.`, `-`, `+`, and space.
- `drawDotClock`, `drawGlyphDialClock`, `drawRadialGauge` (24 ticks over `270°`), `drawSegmentedBar` (20 dots), `drawSparkline` (dotted 25/50/75% rails + terminal beacon), and `drawDotVinyl` (3 concentric dot rings).
- Respects `DotShape = "circle" | "square"` (`circle` for `dark`/`light`, `square` LED dots for `braun`/`field`/`eink`).

---

## 6. Styling Approach

### Modern UI (`/app/` — `web/modern/styles.css` & `view-transition.ts`)

- **Theme Scoping**: `html[data-theme="<id>"]` sets semantic custom properties (`--bg`, `--surface`, `--border`, `--fg`, `--muted`, `--accent`, `--radius-card`, `--radius-ctrl`, `--radius-pill`, `--divider-style`, `--wallpaper`, `--ruler`, `--pad-dots`).
- **Bento Grid & Containment**:
  - Desktop (`> 1024px`): `.deck-grid` uses `grid-template-columns: repeat(6, minmax(0, 1fr))` and `grid-auto-rows: minmax(154px, auto)` with `gap: 12px` and `max-width: 1600px`.
  - Tablet (`<= 1024px`): 4-column `row dense` grid; tiles span 2 cols (`terminal`, `mirror`, `mixer` span `1 / -1`).
  - Phone (`<= 640px`): 2-column `row dense` grid; `gauge`, `files`, `button`, `toggle` span 1 col, others span 2 cols.
  - Tiles declare `contain: layout style;` to isolate telemetry repaints.
- **SVG Data-URI Wallpapers & Textures**: Inline SVG `data:image/svg+xml` backgrounds for dot-grid `--wallpaper` (`dark`/`light`), cross-grid `--wallpaper` (`field`), flat `--wallpaper: none` (`braun`/`eink`), slider `--ruler`, and touchpad `--pad-dots`.
- **Zero-Motion & Gated View Transitions (`web/modern/view-transition.ts`)**:
  - `html[data-theme="eink"] *` and `@media (prefers-reduced-motion: reduce)` force `transition: none !important; animation: none !important;`.
  - `canUseViewTransitions(nextTheme)` skips `document.startViewTransition` when unavailable, in or transitioning to `eink`, under `prefers-reduced-motion: reduce`, or when `document.hidden === true`.
  - `runViewTransition(mutateDom, { type })` scopes `html[data-vt="<type>"]` (`page-switch`, `editor-toggle`, `theme-menu`, `theme-switch`, `aod-toggle`, `approval-toggle`, `shell-switch`) with `110–140ms cubic-bezier(0.2, 0, 0, 1)` fades/slides and zero blur/bounce.

### Legacy UI (`/legacy/` — `web/legacy/styles.css`, `check-legacy-css.mjs`, `es5gate.go`)

- **Theme Scoping**: `html.theme-<id>, body.theme-<id>` classes cycled via `#l-theme-btn` (`theme-dark` default, plus `theme-light`, `theme-braun`, `theme-field`, `theme-eink`) with hardcoded hex values.
- **Layout Primitives**: Strictly `.l-bar-table` (`display: table`), `.l-row` (`display: -webkit-flex; display: flex; flex-wrap: wrap`), and percentage columns (`.l-col-half` `50%`, `.l-col-third` `33.333%`, `.l-col-full` `100%`, collapsing to `100%` at `max-width: 640px`).
- **Automated Gates**:
  - `web/scripts/check-legacy-css.mjs` fails on `display: grid`, `grid-template`, `aspect-ratio:`, or `backdrop-filter:`.
  - `npx es-check es5 dist/legacy/*.js` + Go `CheckES5` (`internal/transport/es5gate.go`, token-aware regex-literal scanner) enforce strict ES5 syntax on emitted `/legacy/` scripts.

### Figma MCP Mapping Rules

When translating a Figma frame, variable collection, or component from Figma MCP (`get_design_context`, `get_variable_defs`) into Cyberdeck:

1. **Map Figma Variables → `assets/design-tokens.json` first**:
   - Match Figma color tokens to `primitive.color.*` and `semantic.themes.{dark,light,braun,field,eink}`.
   - Reject any new accent hue other than `#D71921` (`crimson-600`) / `#B01219` (`crimson-700`) / `#B8141B` hover.
   - Respect the documented OLED override (`#000000` bg, `26px` card / `16px` ctrl radius in `web/modern/styles.css` vs `#0A0A0A` / `20px` / `14px` in `assets/design-tokens.json`).
2. **Strip Forbidden Figma Effects Immediately**:
   - Drop shadows, layer blurs, background blurs (`backdrop-filter`), linear/radial gradients, and multi-stop glass fills MUST be flattened to solid `--surface` / `--bg-inset` fills with `1px solid var(--border)` (or `1.5px` in `eink` / `.alert`).
3. **Map Frames & Auto-Layout → Bento Grid or Tile Renderer**:
   - Full-screen flows map into `#pair-screen`, `.topbar`, `#deck-grid`, `#editor-panel`, `#approval-banner`, or `#oled-screen` in `web/modern/index.html`.
   - New dashboard cards map to a `WidgetType` in `web/runtime/types.ts` and a `TileRenderer` in `web/modern/tiles/` using `.tile` + `.tile-head` + `.tile-body` (or `.tile-qs` for single-tap action tiles), with `contain: layout style` and `min-width: 48px; min-height: 48px` on every interactive child.
4. **Map Figma Icons & Charts → `icons.ts` & `dotmatrix.ts`**:
   - Convert vector icons to `24×24` monochrome path strings (`stroke-width="1.8"`, `currentColor`) in `SVG_PATHS` (`web/modern/icons.ts`); never import icon fonts or raster PNGs for UI chrome.
   - Convert gauges, progress bars, clocks, and sparklines to `drawRadialGauge`, `drawSegmentedBar`, `drawDotClock`, and `drawSparkline` in `web/runtime/dotmatrix.ts` so `circle` vs `square` dot shapes switch automatically per theme.
5. **Preserve Dual-Tier & E-Ink Compatibility**:
   - If adding a control to `/app/`, mirror core control parity in `web/legacy/` using `var`, ES5-safe `web/runtime/` helpers, and table/`-webkit-flex` CSS (no Grid, `aspect-ratio`, `backdrop-filter`, or CSS custom properties in `web/legacy/styles.css`).
   - Run `npm --prefix web run verify` and `./scripts/verify.sh` after every UI or token change.

---

## 7. Project Structure

```text
cyberdeck/
├── AGENTS.md                        # 9 non-negotiable workspace invariants
├── CLAUDE.md                        # Design system & Figma MCP rules (this file)
├── README.md                        # Project overview, compatibility matrix & CLI reference
├── go.mod                           # Go 1.27.5 Pure-Go module (coder/websocket, gopsutil, modernc sqlite)
├── assets/
│   ├── design-tokens.json           # Canonical W3C 3-layer tokens (primitive -> semantic -> component)
│   ├── design-tokens.css            # Generated CSS custom properties for all 5 themes
│   ├── brand/                       # Deterministic SVGs generated by scripts/gen_brand_assets.py
│   └── mockups/                     # Docs-only photography (never embedded in Go binary)
├── clients/android/                 # Pure Android Framework Kiosk APK (minSdk 19, targetSdk 35, zero AndroidX)
│   ├── AndroidManifest.xml
│   ├── Dockerfile
│   ├── src/io/cyberdeck/kiosk/      # MainActivity.java, OriginPin.java, DiscoveredHost.java, KioskGesture.java, ProfileList.java
│   └── tests/                       # OriginPinTest.java, KioskHelpersTest.java
├── cmd/
│   ├── cyberdeck/                   # Desktop host daemon (main.go, root_unix.go, root_windows.go, winres/)
│   └── cyberdeck-satellite/         # Edge satellite daemon (main.go, root_unix.go, root_windows.go)
├── docs/                            # BRAND.md, PROTOCOL.md, SECURITY.md, RELEASING.md, RESEARCH_AND_ROADMAP.md, adr/, deck/
├── internal/
│   ├── app/                         # Authoritative Engine & expression runtime
│   │   ├── engine.go                # Engine state, telemetry, RecomputeCachedState, ResolvePageWidgets
│   │   ├── engine_agent.go          # Agent tiles, 5-step milestone ring, notifications, approval queue
│   │   ├── engine_commands.go       # Command dispatch, allowlisted actions, macros, trigger steps
│   │   ├── expr.go                  # Cycle-guarded expression evaluator & rate limiter
│   │   ├── expr_cache.go            # Thread-safe bounded (512) compiled-token ExprCache
│   │   └── feedback.go              # Cached widget feedback evaluator
│   ├── domain/models.go             # 9 canonical scopes, DeckDef, MultiSpanWidget, AgentTileStatus, TelemetrySnapshot
│   ├── infra/
│   │   ├── discovery/               # mDNS, netif.go (dedup/sort LAN + Tailscale), qr.go (PNG + terminal quiet-zone)
│   │   ├── fsutil/                  # Atomic file writes (temp -> chmod -> fsync -> rename -> dir fsync)
│   │   ├── security/                # auth.go (Ed25519 HostID + ECDSA P-256 TLS), pairing.go, redactor.go
│   │   └── store/                   # Atomic JSON store + AES-256-GCM escrow + SQLite WAL metrics
│   ├── mcp/server.go                # Loopback-only JSON-RPC 2.0 MCP server (13 tools)
│   ├── plugins/host.go              # /plugin/v1/* plugin host (--safe bypass)
│   ├── providers/                   # Pure-Go OS providers (audio, feeds, input, media, mirror, pty, telemetry + ring0_guard.go, tray, window)
│   ├── satellite/                   # Edge satellite client (identity.go, hardware.go, client.go)
│   └── transport/                   # Dual-listener HTTP/WS/SSE/Poll, E-Ink & embedded static assets
│       ├── server.go                # Server lifecycle, Dual-Listener config, IdleReadDeadline
│       ├── routes_admin.go          # Loopback-only /admin/v1/* routes (secret-protected)
│       ├── routes_public.go         # Public /api/v1/* routes (404 on /admin/* & /mcp*)
│       ├── auth_middleware.go       # Pairing, session auth, scope checks, LOCKED -> ARMED interlock
│       ├── stream_handlers.go       # coder/websocket, SSE, /api/v1/poll, /api/v1/command
│       ├── eink.go & eink_service.go# Pure-Go 6-color paletted PNG E-Ink renderer (4 layouts, ETag/304, TRMNL /display)
│       ├── es5gate.go               # Go-native regex-aware ES5 syntax gate
│       ├── static.go & static/      # //go:embed all:static (app/ + legacy/ + .gitkeep)
│       └── admin_ui.go, filedrop_handler.go, hub.go, idempotency.go, pty_handler.go
├── scripts/                         # verify.sh, verify_features.sh, smoke_e2e.sh, gen_brand_assets.py, cyberdeck-mcp-bridge.sh, check-version.sh
└── web/
    ├── package.json & tsconfig.json # TypeScript 5.8, esbuild 0.25, Babel 7.28 ES5, es-check 8.0
    ├── runtime/                     # Shared client.ts, dotmatrix.ts, format.ts, theme.ts, types.ts
    ├── modern/                      # /app/ ES2020+ UI (app.ts, editor.ts, icons.ts, modals.ts, store.ts, styles.css, ui.ts, view-transition.ts, tiles/*)
    ├── legacy/                      # /legacy/ Strict ES5 UI (index.html, legacy.ts, styles.css)
    └── scripts/                     # build.mjs (syncs into internal/transport/static/), check-legacy-css.mjs
