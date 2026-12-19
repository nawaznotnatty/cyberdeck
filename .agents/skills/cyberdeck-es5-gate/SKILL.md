---
name: cyberdeck-es5-gate
description: Enforces strict ES5 and legacy CSS compatibility for web/legacy/ targeting Android 4.4 (Chromium 30) and iOS 9-12 Safari. Use whenever editing, configuring, or building files under web/.
---
# Cyberdeck Legacy ES5 Gate
1. Never rely on tsc (TS 7 removed ES5 target) or esbuild (stops at ES2015) to emit web/dist/legacy/.
2. Type-check with tsc --noEmit, then downlevel legacy output via @swc/core (jsc.target: es5) or @babel/core (@babel/preset-env, sourceType: script, excluding transform-typeof-symbol on polyfills).
3. Legacy CSS must contain zero CSS Grid, zero aspect-ratio, and zero backdrop-filter; use block, table, or -webkit-flex layouts with >=48px touch targets.
4. Always run npx es-check es5 web/dist/legacy/*.js after every build; any non-zero exit is a hard failure.
