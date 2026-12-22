# ADR 0006: Plugin Host (`/plugin/v1`), Loopback MCP Server & Zero-AndroidX Kiosk APK

- **Status:** Accepted
- **Date:** 2026-12-20

## Context
Cyberdeck needs safe extensibility for community integrations, first-class AI coding agent status/approval integration, a native kiosk shell for Android 4.4–15+ devices, and optional rooted/SBC hardware hooks without compromising the zero-CGO desktop host.

## Decision
1. **Out-of-Process Plugins (`/plugin/v1`):** Plugins run over local HTTP/WS with per-plugin goroutine workers, bounded `PLUGIN_QUEUES` startup message buffering, and `Context { device, page, widgetId }` authorization. Passing `--safe` completely bypasses plugin loading.
2. **Loopback MCP Server:** Mounted exclusively on the Loopback Admin Listener (`POST /mcp` JSON-RPC 2.0 + `GET /mcp` JSON metadata probe reporting `"protocolVersion": "2025-03-26"` and `"transport": "jsonrpc-http"`; no SSE transport on `/mcp`) behind `LaunchSecret.Middleware`, requiring `X-Cyberdeck-Launch-Secret` exclusively (no scoped MCP policy tokens are implemented at runtime). Exposes 13 tools: `cyberdeck_set_tile_status`, `cyberdeck_report_step`, `cyberdeck_list_tiles`, `cyberdeck_clear_tile`, `cyberdeck_send_notification`, `cyberdeck_request_approval`, `cyberdeck_get_telemetry`, `cyberdeck_list_pages`, `cyberdeck_trigger_action` (strictly allowlisted macro/action IDs), `cyberdeck_set_glyph`, `cyberdeck_set_beacon`, `cyberdeck_get_budget`, and `cyberdeck_set_focus`.
3. **Android Kiosk APK (`clients/android/`):** Pure Android Framework Java with zero AndroidX dependencies, `minSdkVersion="19"`, `targetSdkVersion="35"`, controlled `network_security_config.xml`, bounded `MulticastLock` acquisition, API 36+ `ACCESS_LOCAL_NETWORK` awareness, and an origin-pinned `@JavascriptInterface` (`window.CyberdeckNative`) exposing battery telemetry, brightness, wake-lock, immersive mode, and vibration. Reproducibly built via Docker.
4. **Edge Satellite (`cmd/cyberdeck-satellite/`):** Separate pure-Go binary for `linux/arm` (`GOARM=7`) and `linux/arm64` providing `/dev/input` hardware buttons, sysfs battery/thermal/charge-guard hooks, and an optional local UDP DNS sinkhole over authenticated pairing.

## Consequences
- Desktop host remains unprivileged and small; Android APK supports 2013 KitKat tablets up through modern Android 15/16 devices with zero proprietary blobs.
