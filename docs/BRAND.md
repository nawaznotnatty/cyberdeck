# Cyberdeck Brand Guidelines

> **Source of truth** for Cyberdeck's visual identity, logo system, multi-theme token architecture, and voice. Synced with [design-tokens.json](../assets/design-tokens.json) and [design-tokens.css](../assets/design-tokens.css).

---

## 1. Brand Identity & Voice

- **Product:** Cyberdeck — a zero-bloat, local-first, cross-platform desktop companion deck, telemetry HUD, remote controller, AI-agent status deck, and e-ink host powered by one static Pure-Go (`CGO_ENABLED=0`) binary.
- **Personality:** Engineered, tactile, restrained, honest, calm. Speaks like precision hardware documentation — never hype, never marketing fluff.
- **Voice rules:**
  - Short imperative labels (`PAIR DEVICE`, `CONNECT PTY`, `SAVE DECK`).
  - Explicit state over color alone (`HIGH // 86%`, `DOWN 0ms`, `LOCKED` / `ARMED`).
  - Uppercase monospace telemetry tags (`CPU LOAD`, `SETUP // 01`, `24H // N-DOT`).
  - Never use emoji as UI chrome or decorative status icons.

---

## 2. Logo System (N-Dot C-Arc Mark)

Generated deterministically by [gen_brand_assets.py](../scripts/gen_brand_assets.py) (zero external dependencies):

| Asset | File | Purpose |
|---|---|---|
| Primary Mark (Dark) | `assets/brand/cyberdeck-mark.svg` | Default obsidian rounded app icon (`512×512`). |
| Primary Mark (Light) | `assets/brand/cyberdeck-mark-light.svg` | Light/paper contexts (`512×512`). |
| Monochrome Mark | `assets/brand/cyberdeck-mark-mono.svg` | Single-color `currentColor` cutout (e-ink, stamps, docs). |
| Favicon | `assets/brand/favicon.svg` | Optical 9-dot C-arc tuned for `16px–32px` tabs. |
| Lockup (Dark) | `assets/brand/cyberdeck-lockup-dark.svg` | Horizontal mark + N-Dot `CYBERDECK` wordmark. |
| Lockup (Light) | `assets/brand/cyberdeck-lockup-light.svg` | Bone-paper horizontal lockup. |
| GitHub Banner (Dark) | `assets/brand/github-banner.svg` | `1280×360` dark README hero banner (`prefers-color-scheme: dark`). |
| GitHub Banner (Light) | `assets/brand/github-banner-light.svg` | `1280×360` bone-paper README hero banner (`prefers-color-scheme: light`). |
| Theme Strip | `assets/brand/theme-strip.svg` | `1280×300` deterministic 5-theme swatch & contrast showcase. |
| Architecture Schematic (Dark / Light) | `assets/brand/architecture-{dark,light}.svg` | `1280×440` dual-listener & satellite federation diagrams. |
| Open Graph Card | `assets/brand/social-og.svg` · `social-og.png` | `1200×630` social share preview card (PNG ready for GitHub upload). |

### Construction & Clear Space
- **Geometry:** 13 circular dots arranged along a `276°` arc (`42° → 318°`) opening right, paired with one solid `#D71921` crimson live dot offset `+0.22 × R` toward the opening mouth. At `<= 32px` (favicon, `24×24` system tray icon), dot count drops to 9 for optical clarity. The Android Kiosk launcher icon (`clients/android/build.sh`) renders the same N-Dot C-arc at `96×96` PNG.
- **Clear space:** Maintain at least `0.25 × mark width` on all four sides.
- **Do not:** Rotate the mark, recolor the crimson dot to blue/purple/green, add drop shadows or gradients, or outline the dots.

---

## 3. Five Switchable Theme Systems

Every theme is user-selectable inside the Cyberdeck UI (`/app/` theme menu and `/legacy/` cycle button) and persists in `localStorage` (`cyberdeck_theme`). All five strictly honor **zero CSS gradients, zero glassmorphism/`backdrop-filter`, zero neon glow shadows, `#D71921` signal crimson accent, and `>= 48×48px` touch targets**.

| Theme ID | Name | Inspired By | Canvas | Surface | Ink | Corner Radius | Dot Shape | Rule Style |
|---|---|---|---|---|---|---|---|---|
| `dark` | Nothing OS Dark | Nothing OS 2.x/3.x | `#000000` OLED (dot grid, `#0A0A0A` inset) | `#141414` | `#F4F4F4` | `26px` / pill | Circle | Borderless / spacing |
| `light` | Nothing OS Light | Nothing OS Bone Paper | `#EFEFEC` (dot grid, `#E6E6E1` inset) | `#FFFFFF` | `#0A0A0A` | `26px` / pill | Circle | Borderless / spacing |
| `braun` | Braun Brutalism | Dieter Rams / T3 / ET66 | `#E3E4DF` (flat) | `#F4F4F1` | `#111110` | `2px` sharp | Square | `1px solid` |
| `field` | Field Instrument | Teenage Engineering | `#161614` (cross dots) | `#22221F` | `#F0EFEA` | `6px` chamfer | Square | `1px solid` |
| `eink` | E-Ink Paper | High-contrast e-paper | `#FFFFFF` (flat) | `#FFFFFF` | `#000000` | `12px` / crisp | Square | `1.5px solid` |

### WCAG AA Contrast Targets
- Primary ink vs surface: **>= 14:1** across all 5 themes.
- Muted labels vs surface:
  - `dark`: `#9A9A9A` on `#141414` (`~6.3:1`)
  - `light`: `#525252` on `#FFFFFF` (`~7.6:1`)
  - `braun`: `#4E4F4A` on `#F4F4F1` (`~7.4:1`)
  - `field`: `#A5A49B` on `#22221F` (`~6.2:1`)
  - `eink`: `#000000` on `#FFFFFF` (`21:1`)
- Accent `#D71921` is reserved for active/live/recording dots, primary CTAs, `ARMED` interlock, `PLAY` transport button, and critical (`>= 85%` load / `<= 20%` battery) alerts. Every critical state pairs color with text (`HIGH`, `DOWN`, `ALERT`, `ARMED`).

---

## 4. Typography, Spacing & Motion

- **Display / Clock / Wordmark:** Embedded offline `5×7` dot-matrix bitmap engine (`web/runtime/dotmatrix.ts` + SVG N-Dot wordmark + `internal/transport/eink.go`). Circular dots in `dark`/`light`; crisp square LED dots in `braun`/`field`/`eink`.
- **UI Body:** System sans stack (`-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif`) for compact readability.
- **Telemetry & Labels:** Monospace stack (`ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace`) with `font-variant-numeric: tabular-nums`.
- **Spacing scale:** 4px / 8px base rhythm (`8, 10, 12, 14, 16, 20, 24px`).
- **Touch target minimum:** `48×48px` on every button, tab, input, slider hit area, and circular media control.
- **Motion:** Tactile `120ms ease` state shifts only; zero motion in `eink` and under `prefers-reduced-motion: reduce`. Vinyl disc spins only while playing and halts automatically when paused, hidden, or in `eink`.

---

## 5. Offline & Legacy Constraints

- Zero external font CDN or runtime network calls inside the single Go binary.
- `web/legacy/` uses strictly block / table / `-webkit-flex` layouts (zero CSS Grid, zero `aspect-ratio`, zero `backdrop-filter`, zero CSS gradients) and passes `npx es-check es5`.
- Mockup photography lives under `assets/mockups/` for README/docs/social only and is never bundled into the Go binary (`//go:embed` only embeds `internal/transport/static/`).
