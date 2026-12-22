## Conflict Detection Report

### BLOCKERS (0)

None.

### WARNINGS (0)

None.

### INFO (10)

[INFO] Auto-resolved: SPEC > DOC on WebRTC mirroring status
  Found: source: docs/RESEARCH_AND_ROADMAP.md Section 3 (#1) lists WebRTC mirroring (`POST /api/v1/mirror/webrtc/offer`) as a post-M6 backlog item; source: docs/PROTOCOL.md Sections 6 and 6.3 specify `POST /api/v1/mirror/webrtc/offer`, pure-Go `pion/webrtc/v4`, `"cyberdeck-mirror"` DataChannel, and `"CM"` binary framing as an active v1 contract.
  Note: Precedence rule SPEC (1) > DOC (2) applies — `docs/PROTOCOL.md` wins in synthesized intel; `docs/RESEARCH_AND_ROADMAP.md` Section 3 entry #1 is marked superseded in `context.md`.

[INFO] Auto-resolved: SPEC > DOC on E-Ink regional partial-refresh hints (`dirty_rects`)
  Found: source: docs/RESEARCH_AND_ROADMAP.md Section 3 (#2) lists E-Ink regional partial-refresh bounding-box hints as a post-M6 backlog item; source: docs/PROTOCOL.md Section 10 specifies `dirty_rects` bounding boxes inside `GET /api/v1/display` as an active v1 contract.
  Note: Precedence rule SPEC (1) > DOC (2) applies — `docs/PROTOCOL.md` wins in synthesized intel; `docs/RESEARCH_AND_ROADMAP.md` Section 3 entry #2 is marked superseded in `context.md`.

[INFO] Auto-resolved: SPEC > DOC on starter deck templates and deck import/export
  Found: source: docs/RESEARCH_AND_ROADMAP.md Section 3 (#3) lists curated starter templates (`OBS Broadcast`, `Kubernetes Ops`, `AI Coding Fleet`, `Sim Racing Telemetry`) as a post-M6 backlog item; source: docs/PROTOCOL.md Sections 6, 6.4, and 6.6 specify `GET /api/v1/templates`, `POST /api/v1/deck/templates/apply` (all 4 bundled templates), and `POST /api/v1/deck/import/streamdeck` as active v1 contracts.
  Note: Precedence rule SPEC (1) > DOC (2) applies — `docs/PROTOCOL.md` wins in synthesized intel; `docs/RESEARCH_AND_ROADMAP.md` Section 3 entry #3 is marked superseded in `context.md`.

[INFO] Auto-resolved: SPEC > DOC on Ed25519 signed plugin manifest verification
  Found: source: docs/RESEARCH_AND_ROADMAP.md Section 3 (#5) lists optional Ed25519 signature verification for `/plugin/v1` manifests as a post-M6 backlog item; source: docs/PROTOCOL.md Sections 7 and 8 specify canonical `cyberdeck-plugin-manifest-v1` Ed25519 verification, `<stateDir>/trusted_plugin_keys.json`, `/admin/v1/plugins/keys`, and `trustedMacrosExec` as active v1 contracts.
  Note: Precedence rule SPEC (1) > DOC (2) applies — `docs/PROTOCOL.md` wins in synthesized intel; `docs/RESEARCH_AND_ROADMAP.md` Section 3 entry #5 is marked superseded in `context.md`.

[INFO] Auto-resolved: SPEC > DOC on per-client audio routing profiles
  Found: source: docs/RESEARCH_AND_ROADMAP.md Section 3 (#6) lists named master/per-app audio routing profiles (`Focus`, `Call`, `Stream`) as a post-M6 backlog item; source: docs/PROTOCOL.md Sections 6, 6.1, and 6.5 specify `AudioRoutingProfile`, `/api/v1/audio/profiles*`, `audio.profile.*` commands, and `MacroStep` audio profile invocation as active v1 contracts.
  Note: Precedence rule SPEC (1) > DOC (2) applies — `docs/PROTOCOL.md` wins in synthesized intel; `docs/RESEARCH_AND_ROADMAP.md` Section 3 entry #6 is marked superseded in `context.md`.

[INFO] Auto-resolved: ADR > SPEC on Loopback Admin auth exemptions wording
  Found: source: docs/EVALUATION_GUIDELINES.md Section 3 states Loopback Admin (`127.0.0.1:9444`) rejects requests missing `X-Cyberdeck-Launch-Secret` with `401` without mentioning exemptions; source: docs/adr/0002-dual-listener-security-tofu.md (Accepted, locked), docs/PROTOCOL.md Section 1, and docs/SECURITY.md Section 1 explicitly exempt the secret-free `GET`/`HEAD /admin/v1/ui` HTML shell and `/admin/v1/onboard*` bootstrap/session flow.
  Note: Precedence rule locked ADR (0) > SPEC (1) applies — `docs/adr/0002-dual-listener-security-tofu.md` governs, preserving the `GET`/`HEAD /admin/v1/ui` and `/admin/v1/onboard*` exemptions in synthesized intel.

[INFO] Auto-resolved: ADR > SPEC on `/plugin/v1/*` Loopback Admin exposure and auth
  Found: source: docs/PROTOCOL.md Section 8 places `/plugin/v1/*` on the Loopback Admin Listener, while docs/PROTOCOL.md Section 1 lists only `/admin/v1/*` and `/mcp` as Exposed Surfaces and docs/SECURITY.md Section 1 does not state `/plugin/v1/*` auth explicitly; source: docs/adr/0002-dual-listener-security-tofu.md (Accepted, locked) mandates `X-Cyberdeck-Launch-Secret` on every Loopback Admin request except `GET`/`HEAD /admin/v1/ui` and `/admin/v1/onboard*`.
  Note: Precedence rule locked ADR (0) > SPEC (1) applies — `docs/adr/0002-dual-listener-security-tofu.md` governs without inventing separate plugin transport credentials.

[INFO] Transparency note: `page.select` `ops:admin` scope without server-side `ARMED` interlock
  Found: source: docs/adr/0002-dual-listener-security-tofu.md requires `ARMED` interlock for shell (`terminal:pty`), destructive (`ops:admin`), and `HighRisk` macro actions, and docs/PROTOCOL.md Section 2 summarizes `ops:admin` as "(requires ARMED interlock)"; source: docs/PROTOCOL.md Section 6.1, docs/SECURITY.md Section 2, and docs/EVALUATION_GUIDELINES.md Section 3 all explicitly specify that `page.select` enforces `ops:admin` server-side without requiring or consuming `X-Cyberdeck-Arm-Token` (while `web/modern/` gates `SYNC HOST`/`params.syncHost: true` behind local `armToken` state).
  Note: Consistent across all three SPECs and compatible with `ADR 0002` scoping `ARMED` to destructive `ops:admin` operations; recorded so downstream planners do not assume every `ops:admin` command consumes an `ARMED` token server-side.

[INFO] Transparency note: `EVALUATION_GUIDELINES.md` checklist coverage lags `PROTOCOL.md` v1 R1–R7 endpoints
  Found: source: docs/PROTOCOL.md Sections 6.2–6.6, 7–8, and 10 specify WebRTC mirroring (`/api/v1/mirror/webrtc/offer`), `dirty_rects`, starter templates (`/api/v1/templates`, `/api/v1/deck/templates/apply`), Ed25519 plugin signing (`/admin/v1/plugins/keys*`), audio routing profiles (`/api/v1/audio/profiles*`), Stream Deck HID/import (`/api/v1/streamdeck/*`, `/api/v1/deck/import/streamdeck`, `/api/v1/icons/:pack/:name`), local TRMNL OTA firmware (`/admin/v1/firmware*`, `/api/v1/display/firmware/:name`), and `If-Match`/`Idempotency-Key` semantics; source: docs/EVALUATION_GUIDELINES.md does not yet include checklist items for those endpoints.
  Note: Non-contradictory coverage gap between two precedence-1 SPECs; both documents retained intact in `constraints.md` for downstream planning.

[INFO] Transparency note: `PROTOCOL.md` references `POST /api/v1/notes` outside Section 6 table
  Found: source: docs/PROTOCOL.md Section 6.2 specifies `Idempotency-Key` handling on `POST /api/v1/notes` and `POST /admin/v1/backups/create`, whereas Section 6 table lists `note.create` via `POST /api/v1/command` without a `POST /api/v1/notes` row.
  Note: Intra-document omission inside `docs/PROTOCOL.md`; preserved verbatim in `constraints.md` without fabricating an undocumented endpoint schema.
