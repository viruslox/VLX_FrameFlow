# Architecture — VLX FrameFlow

> **Part of the VLX Stream Flow ecosystem — Edge Acquisition & Transport tier.**
> This document details FrameFlow's internal design and its contracts with the sibling services **VLX PathFlow**, **VLX VisionBridge**, and **VLX ChatBridge**.

FrameFlow operates as a **multi-binary architecture** that segments the responsibilities of field edge devices (SBCs) and remote relay nodes (VPS). It originates the ecosystem's live A/V feed and telemetry stream.

---

## The VLX Stream Flow ecosystem

VLX Stream Flow is a self-hosted, end-to-end broadcasting stack composed of four cooperating services:

| Project | Tier | Responsibility | |
| :--- | :--- | :--- | :--- |
| **VLX FrameFlow** | Edge & Transport | Bonded uplink (MLVPN + MPTCP), RK3588 SBC multi-camera SRT encode, local `gpsd` + OsmAnd telemetry sender, VPS relay | **← this repository** |
| **[VLX PathFlow](https://github.com/viruslox/VLX_PathFlow)** | Geospatial & Telemetry | OsmAnd/Traccar HTTP ingest, fleet & external trackers, teams, server-side exclusion zones, private ops map, modular HUD & map overlays | |
| **[VLX VisionBridge](https://github.com/viruslox/VLX_VisionBridge)** | Composition | Headless Chromium-DOM scene compositor + GStreamer capture → MediaMTX restream | |
| **[VLX ChatBridge](https://github.com/viruslox/VLX_ChatBridge)** | Control & Engagement | Twitch/YouTube events, Discord audio gateway, chat/alert overlays, and the ecosystem command router | |

```mermaid
%%{init: {'theme':'base','themeVariables':{'fontFamily':'ui-monospace, monospace'}}}%%
flowchart LR
    classDef ff  fill:#1f6f5c,stroke:#0b3b30,color:#fff;
    classDef pf  fill:#c2410c,stroke:#7c2d12,color:#fff;
    classDef vb  fill:#3b5bdb,stroke:#1e3a8a,color:#fff;
    classDef cb  fill:#7048e8,stroke:#3b2a86,color:#fff;
    classDef mtx fill:#b08900,stroke:#6b5300,color:#fff;
    classDef ext fill:#495057,stroke:#212529,color:#fff;

    subgraph EDGE["FIELD UNITS & TRACKERS"]
        FFC["FrameFlow Client (Fleet)<br/>cameraman · FFmpeg · gpsd"]:::ff
        EXT["External Trackers (Send-Only)<br/>Android / iOS · OsmAnd / Traccar"]:::ext
    end
    subgraph VPS["REFERENCE VPS · relay + geo + control + composite"]
        FFS["FrameFlow Server<br/>relay · firewall · peers.yaml"]:::ff
        RMTX(("MediaMTX ingest<br/>zero-drop fallback")):::mtx
        PF["PathFlow<br/>OsmAnd ingest · privacy zones<br/>teams · HUD & map overlays"]:::pf
        CB["ChatBridge<br/>events · audio · chat overlays · router"]:::cb
        VB["VisionBridge<br/>Chromium DOM · GStreamer"]:::vb
        VMTX(("MediaMTX egress<br/>RTMPS / TLS")):::mtx
    end
    subgraph PLAT["PLATFORMS"]
        TW["Twitch / YouTube"]:::ext
        DC["Discord"]:::ext
    end

    FFC  -- "SRT · bonded (MLVPN)" --> RMTX
    FFC  -- "OsmAnd HTTP (MLVPN :8010)" --> PF
    EXT  -- "OsmAnd HTTP (HTTPS + token)" --> PF
    FFC  -. "MLVPN tunnel 10.1.10.x" .- FFS
    FFS  -. "peers.yaml (fleet sync)" .- PF
    CB   -- "HTTP relay /api/v1/relay/*" --> FFS
    CB   -- "HTTP Control API :8780" --> PF
    PF   -- "HUD & Map overlays → Z-layer" --> VB
    RMTX -- "WebRTC/WHEP → Z-layer" --> VB
    CB   -- "IPC /opt/sockets/vlx_control.sock" --> VB
    VB   -- "RTMP 127.0.0.1:1999/streamout" --> VMTX
    VMTX -- "RTMPS" --> TW
    CB   -- "EventSub · Helix · API" --> TW
    CB   <-- "voice + chat" --> DC
```

### Reference topology

The reference deployment is a **single VPS** that co-hosts the FrameFlow Server, PathFlow, ChatBridge, and VisionBridge (each with its MediaMTX role), reachable from the SBC over the MLVPN tunnel (`10.1.<10+slot>.x`). Components may be split across hosts; the contracts below are host-agnostic.

---

## VLX Stream Flow contracts

> These five contracts are **normative for the whole ecosystem** and are reproduced verbatim in each project's `ARCHITECTURE.md`. Change them in lockstep across all four repositories.

### Canonical port & endpoint map

| Service | Component | Bind (default) | Purpose |
| :--- | :--- | :--- | :--- |
| FrameFlow | Client API (Gin) | `9090` | `/api/<module>/…` on the SBC |
| FrameFlow | Server relay | `127.0.0.1:9090` | `/api/v1/relay/*`, `/api/v1/peer/:id/*` |
| FrameFlow | Frontend (Svelte) | `127.0.0.1:8080` (Server) · `8080` (SBC) | Control panel + telemetry WS `/ws` |
| FrameFlow | MediaMTX ingest | SRT `8890` · RTMP `1935` · RTMPS `1936` · WebRTC `8889` · API `127.0.0.1:9997` | `cameraman` / `wificam` paths |
| FrameFlow | gpsd | `1198` | local SBC GPS daemon |
| PathFlow | Ingest & Overlay Server | `8010` | OsmAnd/Traccar HTTP ingest, WS `/ws`, `/overlay/hud`, `/overlay/map` |
| PathFlow | Control API | `127.0.0.1:8780` | management REST (Basic Auth) |
| PathFlow | Frontend (Svelte) | `127.0.0.1:8092` | Private ops map & admin GUI → Control API |
| ChatBridge | Server (chat/alert overlays) | `127.0.0.1:8000` | alerts, chat, emotes, scenes overlays |
| ChatBridge | Control API | `127.0.0.1:8760` | management REST |
| ChatBridge | Frontend (Svelte) | `127.0.0.1:8090` | GUI → control API |
| ChatBridge | Connector | `/opt/sockets/vlx_control.sock` | IPC **writer** → VisionBridge |
| VisionBridge | Control API | `127.0.0.1:8770` | management REST |
| VisionBridge | Frontend (Svelte) | `127.0.0.1:8091` | GUI → control API |
| VisionBridge | Overlay/WS server | `50051` | Chromium DOM sync + `webrtc.html` WHEP player |
| VisionBridge | Connector | `/opt/sockets/vlx_control.sock` | IPC **listener** ← ChatBridge |
| VisionBridge | MediaMTX egress | RTMP `127.0.0.1:1999` · RTMPS `1937` · SRT `8891` · API `127.0.0.1:9999` | `streamout` restream |

> ⚠️ **Co-location deconfliction:** on the single-VPS reference topology the FrameFlow ingest MediaMTX (`1936` / `8890`) and the VisionBridge egress MediaMTX (`1937` / `8891`) use distinct default RTMPS and SRT ports, and all four services use non-overlapping HTTP/API/GUI ports (`8000`/`8010`, `8760`/`8770`/`8780`, `8080`/`8090`/`8091`/`8092`).

### 1. Connector (IPC) contract — ChatBridge → VisionBridge

Transport: **newline-delimited JSON over a Unix domain socket** (`/opt/sockets/vlx_control.sock`, `0770`, group `frameflow`). ChatBridge is the writer (`connector.ipc_control_out`); VisionBridge is the listener (`connector.ipc_control_in`).

Envelope:

```json
{ "event_id": "uuid", "timestamp": 1700000000, "action": "…", "target": "…", "payload": { "enabled": true, "text": "…" } }
```

| `action` | `target` | `payload` | Effect on VisionBridge |
| :--- | :--- | :--- | :--- |
| `set_input_state` | `stream` | `{enabled}` | Enable/disable output; disabling SIGKILLs GStreamer. |
| `set_input_state` | `overlay@layerN` | `{enabled, text=path}` | Toggle Z-layer *N*; set its path when enabling (if `text` is non-empty). |
| `set_input_state` | `volume@layerN` | `{text="0..100"}` | Set Z-layer *N* volume (live, no restart). |
| `set_egress_state` | `<target>` (e.g. `twitch`) | `{enabled}` | Switch MediaMTX egress path Live/Offline via v3 REST API (`127.0.0.1:9999`) and persist to `visionbridge.settings`. |
| `reload` | `chromium` | `{}` | Restart the Chromium DOM engine. |
| `apply_template` | — | `{text=template_filename}` | Apply a stored Z-layout template. |

### 2. Command / webhook contract — ChatBridge → FrameFlow

ChatBridge reaches the SBC through the FrameFlow **Server relay**, never the SBC API directly:

```text
POST http://127.0.0.1:9090/api/v1/relay/<path>      →  MLVPN  →  SBC /api/<path>
POST http://127.0.0.1:9090/api/v1/peer/<id>/<path>  →  MLVPN  →  peer SBC /api/<path>
```

Valid `<path>` verbs (Client API): `frameflow/client/{start,stop,status,reset}`, `frameflow/ap/{start,stop,status}`, `frameflow/bonding/{start,stop,status}`, `cameraman/{start,stop,status,list-dev}`, `mediamtx/{start,stop,status}`, `gps/{start,stop,status}`. Example: `POST /api/v1/relay/cameraman/start` with `{"device":"V1A1"}` (1-based video/audio index; `V0A1` is audio-only with placeholder video).

### 3. GPS telemetry contract — FrameFlow & External Trackers → PathFlow

The SBC GPS sender reads local `gpsd` (`TPV` reports on port `1198`) and pushes standard **OsmAnd / Traccar HTTP** telemetry (default every `GPS_INTERVAL_SEC=5` s) to `gps_target_url` (typically `http://10.1.10.1:8010/api/v1/ingest/osmand` over MLVPN):

```text
POST http://10.1.10.1:8010/api/v1/ingest/osmand?id=backpack-01&lat=45.464200&lon=9.190000&altitude=120.50&speed=12.300&speed_unit=ms&bearing=84.20&accuracy=5.20&timestamp=2026-12-10T12:00:00Z
```

- `id` is `GPS_DEVICE_ID` (matching the fleet peer slug in `peers.yaml`; defaults to the SBC hostname).
- Optional `GPS_TOKEN` is sent via `X-PathFlow-Token`; on trusted MLVPN CIDRs (`10.1.0.0/16`), PathFlow authenticates registered FrameFlow fleet units directly.
- PathFlow enforces per-device server-side exclusion zones before storing history or broadcasting to overlays.

### 4. Media-path contract — FrameFlow → VisionBridge

SBC cameras → FrameFlow Client FFmpeg **SRT (bonded, MLVPN)** → FrameFlow Server **MediaMTX** (`cameraman`/`wificam`, SRT `8890`, zero-drop `/offline` fallback) → VisionBridge consumes the feed as a **Chromium Z-layer** (a WebRTC/WHEP or iframe URL pointing at the ingest MediaMTX) → VisionBridge composites and restreams onward (contract handled inside VisionBridge).

### 5. Geospatial overlay & control contract — PathFlow ↔ VisionBridge / ChatBridge

- **PathFlow → VisionBridge:** VisionBridge loads PathFlow's independently toggleable Telemetry HUD (`/overlay/hud`) and Live Map (`/overlay/map`) as Chromium Z-layers on `127.0.0.1:8010` under the secret `path_prefix`.
- **ChatBridge → PathFlow:** ChatBridge can trigger stealth mode or toggle PathFlow overlay modules via authenticated HTTP webhooks to `http://127.0.0.1:8780/api/…`.

---

## Binary components

1. **`VLX_FrameFlow` (Client)** — SBC-only, optimized for the **Rockchip RK3588** family (**Orange Pi 5 Plus**, **Radxa Rock 5T**) running standard mainline Debian (UEFI+GRUB2 or U-Boot `extlinux`). Captures video via V4L2 / native RK3588 HDMI-RX (see [`rk3588_hdmirx.md`](rk3588_hdmirx.md)), manages `hostapd`/`networkd`, gathers GPS, and serves the mTLS-protected API.
2. **`VLX_FrameFlow_SRV` (Server)** — VPS-only. Relays traffic, receives bonded connections, enforces UFW rules, and exposes the command relay.
3. **`vlx_frontend` (UI)** — Standalone web server embedding a pre-built Svelte SPA (`//go:embed`). Uses parallel REST polling, semantic systemd-state parsing, CSS-grid layout, and `ansi-to-html` consoles.

## API framework & routing

The API uses **Gin** with native handler signatures and global CORS middleware. `RegisterRoutes` strictly separates duties via an `isServer` flag: the **Server** exposes *only* the relay (`/api/v1/relay/*path`, `/api/v1/peer/:id/*path`); the **Client** exposes *only* local handlers (`/api/frameflow/…`, `/api/cameraman/…`, `/api/mediamtx/…`, `/api/gps/…`, plus `/api/ws/ticket`).

## Configuration paradigm

All Go daemons expect a single universally named `/opt/VLX_FrameFlow/etc/frameflow.settings`. Installation safely maps the divergent role templates (`frameflow.settings.template`, `frameflow_srv.settings.template`) into that one filename, preventing logic fragmentation between roles. The file is **shell-sourced** `KEY="value"` (env-style) — distinct from the YAML settings used by PathFlow, ChatBridge, and VisionBridge, because FrameFlow's units source it directly as environment.

## Network bonding architecture

- **UDP (streaming):** handled by **MLVPN**, aggregating multiple physical interfaces (Ethernet + cellular modems) for SRT video.
- **TCP (telemetry/API/internet):** handled by **MPTCP** with `shadowsocks-libev` + `v2ray-plugin`. The Go parser converts comma-separated IPs into a JSON array, enabling concurrent IPv4/IPv6 tunnels so the MPTCP kernel module balances over the lowest-latency path.

### Zero-drop fallback & hysteresis

The Server's MediaMTX maintains a background `ffmpeg -stream_loop` on an `/offline` path; on connectivity loss it swaps the live path to `/offline` without terminating downstream consumers (VisionBridge / OBS), preventing buffering or crashes on the final output. To avoid flapping, the Client applies a **state latch** with **network hysteresis**: it drops the bonded route only after 3 consecutive failed pings to the server tunnel (`10.1.10.1`).

## Security & execution flow

### Hierarchical PKI & mTLS (`PKI_SwissKnife`)

The **Server (VPS)** is the sole trust anchor and runs **[PKI_SwissKnife](https://github.com/viruslox/PKI_SwissKnife)** as the unprivileged `frameflow` user (`~/Projects/PKI_SwissKnife`, workspace `/opt/VLX_FrameFlow/pki`):

- **Root CA (`VLX_StreamFlow_Root_CA`, ECDSA P-384):** lives exclusively on the Server (`/opt/VLX_FrameFlow/pki/private/`, mode `0700`/`0600`). Only the public certificate (`/opt/VLX_FrameFlow/certs/ca.crt`, `0644`) is published so Apache (`www-data`) and services can verify chains.
- **Server & Frontend leaf certificates (`frameflow-server`, `frontend01`):** issued directly under the Root CA (depth 1, compatible with Apache `SSLVerifyDepth 1`) with real DNS+IP SANs (`localhost`, `127.0.0.1`, `::1`, and server tunnel IPs).
- **Per-Peer Intermediate CAs (`<peer>-ca`, `pathlen:0`):** provisioned via `VLX_FrameFlow_SRV pki issue-peer <peer>` for each field SBC (Orange Pi 5 Plus / Radxa Rock 5T). The exported bundle (`/opt/VLX_FrameFlow/pki/bundles/<peer>/`) contains the peer Intermediate CA key/chain and an RFC 8446 fullchain `server.crt` (`leaf + intermediate`), **never** the Server Root CA private key. A lost or compromised SBC can be revoked individually via CRL in `VLX_FrameFlow_SRV pki menu` without re-keying other units.
- **Zero-breakage TLS verification opt-in:** setting `ca_crt="/opt/VLX_FrameFlow/certs/ca.crt"` in `frameflow.settings` (Server relay → SBC) and `frontend.settings` (Frontend → Backend) switches outbound TLS from legacy `InsecureSkipVerify: true` to strict Root CA + SAN verification.
- **Apache mTLS note:** browser client certificates signed directly by the Root CA work with `SSLVerifyDepth 1`; if browser certificates are signed by an Intermediate CA, set `SSLVerifyDepth 2` in the Apache VirtualHost.

### "Build as User, Run as Root"

Unprivileged build (`build.sh`) → root deploy (`./deploy`, `cmd/deploy` + `internal/deploy` + `internal/sysutils.InstallFromDir()`) performs pre-flight doctor checks, stops active services on updates, places arch-matched binaries in `/opt/VLX_FrameFlow/bin/` (`root:root 0755`) and merged settings in `/opt/VLX_FrameFlow/etc/` (`0600`, `peers.yaml` `0640`), syncs hardened systemd units, and restarts services. **Client** services run as `$FRAMEFLOW_USER` under user-space systemd (lingering required); all client CLI modules refuse root. **Server** orchestration requires root and drops privileges for exposed services.

### AP privilege-escalation pattern

Unprivileged Client CLI commands wrap themselves in `sudo` to invoke hidden internal ops (e.g. `_ap_system_ops`) guarded by absolute root checks; once in the root context, system commands run without redundant `sudo`.

### Server command forwarding

`VLX_FrameFlow_SRV api start` spins up the relay (`<bind_address>:<bind_port>`, default `127.0.0.1:9090`; HTTPS when server certs exist). 

**Single-Client (Legacy):** Requests to `/api/v1/relay/*path` are reconstructed (body, query, headers) and forwarded to the Client API over MLVPN (`https://<relay_client_host>:<relay_client_port>/api<path>`, default `https://10.1.10.2:9090`).

**Multi-Client:** When a peer registry (`peers.yaml`) is present, requests should use `/api/v1/peer/<id>/*path` (where `<id>` is a peer name or slot). The Server intercepts this, looks up the peer's derived `client_tun_ip`, and dynamically forwards the request to `https://<client_tun_ip>:9090/api<path>`.

When `ca_crt` is set in `frameflow.settings`, both the HTTP relay and WebSocket proxy verify each remote SBC's fullchain (`leaf + peer Intermediate CA`) against the Server Root CA (`InsecureSkipVerify: false`). When `ca_crt` is left empty (legacy upgrades), they fall back to `InsecureSkipVerify: true` over the encrypted MLVPN tunnel.

> [!NOTE]
> **Firewall Dropping Symptom:** If the Server successfully routes a request to the correct tunnel IP, but the request hangs for ~2 minutes before returning a `502 Bad Gateway`, this indicates a TCP blackhole. It means the client device's firewall (e.g., `ufw`) is silently dropping incoming connections on port `9090` from the MLVPN interface. The client must explicitly allow TCP port 9090 traffic from the server's tunnel IP.

## Module-specific behaviours

- **Cameraman** — strict `net/url` SRT validation; explicit boot auto-resume via `cameraman.InitAndResume()` invoked by `api start`; hardware H.264 encoder probing on Rockchip RK3588 (`h264_rkmpp` / `h264_v4l2m2m`) with configurable `CAM_VIDEO_ENCODER` (`auto`, `h264_rkmpp`, `libx264`) and `CAM_VIDEO_PRESET` (`veryfast` default); fallback format selection by linear absolute-difference against `CAM_MAX_RESOLUTION`/`CAM_MAX_FPS` (H.264 copy → MJPEG → YUYV); SQLite DSN with `journal_mode(WAL)` + `busy_timeout(5000)` to avoid boot-time lock races.
- **GPS telemetry** — non-blocking `gpsd` socket drain; configurable `GPS_INTERVAL_SEC` (default 5s) OsmAnd/Traccar HTTP POST rate limit (`speed_unit=ms`, `bearing`, `accuracy`, `altitude`, optional `X-PathFlow-Token`); skips `mode=1` (no-fix) reports; transient-unit cleanup via `systemctl --user reset-failed`.
- **MediaMTX & bonding** — dynamic `runtime.GOARCH` asset resolution; read-only `mediamtx.Status()` check; `ExecStopPost` cleanup of `table 100` UDP:8890 policy routing rule on MLVPN stop; static systemd service with `mediamtx.settings`; WebRTC/SRT/RTMP + internal API enabled, RTSP/HLS/WebTransport disabled; `wificam` uses an RTMP→SRT `runOnReady` forwarder while `cameraman` uses direct V4L2→SRT `runOnInit`.

## Filesystem structure

```text
/opt/VLX_FrameFlow/
├── bin/   ├── VLX_FrameFlow  ├── VLX_FrameFlow_SRV  └── vlx_frontend
├── etc/   ├── frameflow.settings  ├── frontend.settings  ├── mediamtx.settings  └── peers.yaml
├── certs/ ├── ca.crt (0644, Apache-readable)  ├── server.{crt,key}  └── frontend01.{crt,key}
└── pki/   ├── certs/  ├── private/ (0700)  ├── config/  ├── keystores/ (0700)  └── bundles/<peer>/ (0700)

~frameflow/Projects/
└── PKI_SwissKnife/        # Cloned & updated via 'VLX_FrameFlow_SRV pki install'
```

---

<sub>VLX FrameFlow is part of the **VLX Stream Flow** ecosystem · [FrameFlow](https://github.com/viruslox/VLX_FrameFlow) · [PathFlow](https://github.com/viruslox/VLX_PathFlow) · [VisionBridge](https://github.com/viruslox/VLX_VisionBridge) · [ChatBridge](https://github.com/viruslox/VLX_ChatBridge)</sub>
