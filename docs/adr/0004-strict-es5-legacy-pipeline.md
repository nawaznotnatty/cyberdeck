# ADR 0004: Strict ES5 Legacy Web Pipeline & Industrial Monochrome UI

- **Status:** Accepted
- **Date:** 2026-12-20

## Context
TypeScript 7 removed `target: "es5"`, and `esbuild` stops downleveling at ES2015. Ancient devices (Android 4.4 Chromium 30, iOS 9–12 Safari) fail to parse `let`/`const`, arrow functions, classes, optional chaining, or ES modules, and lack CSS Grid, `aspect-ratio`, and `backdrop-filter`.

## Decision
1. Share a framework-free TypeScript runtime under `web/runtime/` for protocol framing, state management, defensive widget sanitization, chart history capping, and transport fallback.
2. Type-check all TypeScript with `tsc --noEmit`.
3. Build `web/modern/` (`/app/`) targeting ES2020+ using `esbuild` (or plain TypeScript bundling) for modern browsers with drag-and-drop Visual Deck Editor, WebRTC mirror signaling, PTY terminal, and Admin UI.
4. Build `web/legacy/` (`/legacy/`) by bundling to a single classic script and downleveling with `@babel/core` + `@babel/preset-env` (`sourceType: "script"`, excluding `transform-typeof-symbol` on polyfills) or `@swc/core` (`jsc.target: "es5"`), then enforcing `npx es-check es5 web/dist/legacy/*.js` as a hard gate in `scripts/verify.sh` and CI.
5. Legacy CSS strictly forbids CSS Grid, `aspect-ratio`, and `backdrop-filter`, relying on `block`, `table`, and `-webkit-flex` layouts with `>= 48x48px` touch targets.
6. Visual design uses an industrial monochrome palette (`#0A0A0A` canvas, `#141414` elevated surface, `#2A2A2A` 1px hairlines, `#F4F4F4` ink, `#D71921` crimson accent) plus Light and zero-animation Lite/E-Ink themes.

## Consequences
- Zero frontend framework bloat, single embedded static asset bundle via `//go:embed`, and automated CI protection against ES6+ syntax regressions on legacy WebViews.
