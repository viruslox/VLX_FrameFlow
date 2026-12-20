# VLX FrameFlow

> **Part of the [VLX Stream Flow](#the-vlx-stream-flow-ecosystem) ecosystem — the Edge Acquisition & Transport tier.**
> Rockchip RK3588 SBC-based high-availability bonding router, multi-camera SRT encoder, and GPS/telemetry source, paired with a lightweight VPS relay node.

VLX FrameFlow is a modular Go suite that turns Debian-based **Single Board Computers (SBCs)** — optimized for the **Rockchip RK3588** family (such as **Orange Pi 5 Plus** and **Radxa Rock 5T**) — and VPS instances into:

- **High-availability bonding routers** (dual-protocol: MLVPN for UDP, MPTCP + Shadowsocks for TCP).
- **Multi-camera streaming encoders** (V4L2/HDMI-RX/FFmpeg → SRT).
- **Real-time GPS / telemetry trackers.**

For the full system design, see **[ARCHITECTURE.md](ARCHITECTURE.md)**. For enabling native RK3588 HDMI-RX capture on mainline Debian, see **[rk3588_hdmirx.md](rk3588_hdmirx.md)**.

---

## The VLX Stream Flow ecosystem

VLX FrameFlow is one of four cooperating services in the **VLX Stream Flow** ecosystem — an end-to-end, self-hosted stack for IRL and studio broadcasting that runs from the field camera and GPS tracker all the way to the streaming platform.

| Project | Tier | Responsibility | |
| :--- | :--- | :--- | :--- |
| **[VLX FrameFlow](https://github.com/viruslox/VLX_FrameFlow)** | Edge & Transport | Bonded uplink (MLVPN + MPTCP), RK3588 SBC multi-camera SRT encode, local `gpsd` + OsmAnd telemetry sender, VPS relay | **← this repository** |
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

**FrameFlow's role in the ecosystem:** FrameFlow originates the live A/V feed and the fleet GPS stream. Its SBC client encodes cameras to SRT and pushes them over a bonded MLVPN tunnel to the FrameFlow Server's MediaMTX, where VisionBridge picks them up as a composition layer. In parallel, FrameFlow's GPS module reads local `gpsd` and pushes standard **OsmAnd/Traccar HTTP** telemetry to **VLX PathFlow** (`:8010`), while ChatBridge issues remote-control commands back to the SBC through FrameFlow's Server-side HTTP relay. The canonical inter-service contracts (ports, relay endpoints, OsmAnd telemetry) are specified in **[ARCHITECTURE.md → VLX Stream Flow contracts](ARCHITECTURE.md#vlx-stream-flow-contracts)**.

---

## Architecture at a glance

The suite compiles into a **multi-binary ecosystem** with strict role separation. Process control is handled via **`systemd`**.

| Component | Description |
| :--- | :--- |
| **`VLX_FrameFlow`** | Client binary — SBC tasks (FFmpeg, Access Point, storage, local API). |
| **`VLX_FrameFlow_SRV`** | Server binary — VPS tasks (relay node, firewall, command forwarding). |
| **`vlx_frontend`** | Remote-capable standalone UI server (embedded Svelte SPA). |
| **`config/`** | Configuration templates and maintenance scripts. |
| **`internal/`** | Core logic (network, cameraman, telemetry, security, sysutils, api). |

### Execution privilege & systemd model

FrameFlow enforces a strict operational dichotomy based on the deployed role (`FRAMEFLOW_ROLE`):

- **CLIENT (SBC / Field Unit)** — Runs strictly as an unprivileged user (default `frameflow`). Uses **user-space systemd** (`systemctl --user`, unit files in `~/.config/systemd/user/`, `default.target`). Systemd lingering must be enabled by root at install time. All client CLI modules refuse to run as root.
- **SERVER (VPS / Relay Node)** — Requires **root** (UID 0) to manage routing and firewall rules. Uses **system-space systemd** (`/etc/systemd/system/`, `multi-user.target`) with privilege dropping (`User=`, `Group=`) inside unit templates for exposed services like MediaMTX.

### Bonding

FrameFlow uses a **dual-protocol bonding architecture**: UDP (SRT video) is aggregated over **MLVPN**; TCP (telemetry/API/internet) is aggregated with **MPTCP** using `shadowsocks-libev` + `v2ray-plugin` as a transparent proxy. `SHADOWSOCKS_SERVER_IPS` supports dual-stack (comma-separated IPv4/IPv6) for concurrent tunnels.

### API & Frontend

The backend API is built on **Gin** (`github.com/gin-gonic/gin`) and serves a REST surface under `/api/…` (status endpoints accept both `GET` and `POST`). The **Control Panel Frontend** is a compiled **Svelte** SPA embedded via `//go:embed`; it polls the backend with parallel REST calls (`Promise.all`), renders semantic systemd states, and streams colorized consoles via `ansi-to-html`.

---

## Installation

FrameFlow enforces a **"Build as User, Run as Root"** workflow.

### Prerequisites & Target Hardware

- **Recommended Field Unit Hardware:** **Rockchip RK3588 / RK3588S** boards — specifically **Orange Pi 5 Plus** and **Radxa Rock 5T**. The RK3588 platform provides native hardware HDMI-RX (`synopsys_hdmirx`, see **[rk3588_hdmirx.md](rk3588_hdmirx.md)**), high-speed PCIe/NVMe storage, and 8-core ARM64 throughput for concurrent V4L2/FFmpeg encoding and dual-protocol bonding.
- **Recommended Firmware & Boot Stack:** **[edk2-rk3588](https://github.com/edk2-porting/edk2-rk3588)** UEFI firmware (using `orangepi-5-plus_UEFI` on Orange Pi 5 Plus, and `rock-5bplus_UEFI` on Radxa Rock 5T paired with mainline `rk3588-rock-5t.dtb`) booting **vanilla Debian `arm64`** via **GRUB2** (or U-Boot `extlinux`).

### Step 1 — Clone and build (as a normal user)

```bash
mkdir -p ~/Projects && cd ~/Projects
git clone https://github.com/viruslox/VLX_FrameFlow.git
cd VLX_FrameFlow
./build.sh
```

### Step 2 — Unified Deploy & Doctor (as `root`)

`./build.sh` compiles `build/deploy_amd64`, `build/deploy_arm64`, and copies the matching host architecture binary to `./deploy`. Switch to `root` (e.g. `su -`) and invoke `deploy` directly by its full path (it resolves `build/*_<arch>` and `config/` relative to its own location — no `cd` needed):

```bash
# As root:
# Read-only environment & inconsistency check (Doctor)
/home/<user>/Projects/VLX_FrameFlow/deploy --check

# Interactive install or update (auto-detects role on updates; prompts on fresh hosts)
/home/<user>/Projects/VLX_FrameFlow/deploy

# Explicit role override (optional)
/home/<user>/Projects/VLX_FrameFlow/deploy --role server
/home/<user>/Projects/VLX_FrameFlow/deploy --role client
```

Regardless of role, the generated target configuration file in `/opt/VLX_FrameFlow/etc/` is universally named `frameflow.settings` (`0600`). For post-deploy interactive setup menus (OS-on-storage cloning, bonding reconfigure, PKI management), run the installed role binary (`VLX_FrameFlow_SRV` on Server, `VLX_FrameFlow` on Client).

---

## Runtime commands

All runtime modules run as the dedicated service user (default `frameflow`) via `systemd-run --user`.

```bash
./vlx_frameflow <command>
```

| Command | Description |
| :--- | :--- |
| `VLX_FrameFlow_SRV server start` \| `status` \| `stop` | Manage server components. |
| `VLX_FrameFlow_SRV api start` \| `status` \| `stop` | Manage the local API relay that forwards commands to the remote Client via MLVPN. |
| `VLX_FrameFlow_SRV pki install` \| `bootstrap` \| `issue-peer <name>` \| `menu` | Manage Server Root CA, per-peer `pathlen:0` Intermediate CAs, and `PKI_SwissKnife.sh` in `~/Projects/PKI_SwissKnife` (Server only). |
| `client start` \| `status` \| `stop` \| `reset` | Manage / reset client networking and bonding. |
| `bonding` | Show MPTCP proxy and MLVPN tunnel status. |
| `AP start` \| `stop` \| `status` | Control the Wi-Fi Access Point (hotspot). |
| `cameraman <VxAy> [NN] start` \| `cameraman <NN> stop\|status` | Manage a V4L2/FFmpeg → SRT encoding pipeline on slot `NN` (`01`–`99`). |
| `mediamtx <start\|stop\|status>` | Manage the local MediaMTX service. |
| `gps <start\|stop\|status>` | Manage GPS/telemetry (local `gpsd` + OsmAnd HTTP push to PathFlow). |

### Cameraman

```bash
./vlx_frameflow cameraman <VxAy> [NN] start
./vlx_frameflow cameraman <NN> <stop|status>
```

Captures video/audio dynamically via `v4l2-ctl` and `arecord`, then streams over SRT (redirecting UDP to the server tunnel via MLVPN). `VxAy` selects the 1-based video index (`x`) and audio index (`y`), e.g. `V1A1` for the first video + audio device, `V1A0` for video without audio, or `V0A1` for audio-only with a placeholder video canvas.

### GPS Tracker

```bash
./vlx_frameflow gps <start|stop|status>
```

Controls `gpsd`, auto-detects USB/serial GPS hardware, streams `TPV` reports from `gpsd`, and pushes standard **OsmAnd / Traccar HTTP** telemetry (`speed_unit=ms`, `bearing`, `altitude`, `accuracy`) to `gps_target_url`. In the VLX Stream Flow topology this endpoint is **VLX PathFlow's** `POST /api/v1/ingest/osmand` receiver on port `8010` (see the [GPS telemetry contract](ARCHITECTURE.md#3-gps-telemetry-contract--frameflow--external-trackers--pathflow)).

---

## API Command Relay (Server ↔ Client)

The **Server** acts as a transparent reverse proxy, relaying local API requests to the remote **Client (SBC)** over the MLVPN tunnel. This lets companion apps — notably **VLX ChatBridge** — control the SBC securely.

**Flow:** `ChatBridge → FrameFlow Server relay (127.0.0.1:9090) → MLVPN → FrameFlow Client API (10.1.10.2:9090)`

```bash
# Start the SBC cameraman through the HTTPS relay (default when certs/server.{crt,key} exist):
curl -sk -X POST https://127.0.0.1:9090/api/v1/relay/cameraman/start \
  -H "Content-Type: application/json" \
  -d '{"device": "V1A1"}'

# Check the SBC MediaMTX status through the HTTPS relay:
curl -sk https://127.0.0.1:9090/api/v1/relay/mediamtx/status
```

> **Port & TLS note:** the relay binds `127.0.0.1:9090` (backend API) and serves **HTTPS** automatically whenever `/opt/VLX_FrameFlow/certs/server.{crt,key}` are present (provisioned by `deploy`). Port `8080` is the **frontend UI**, *not* the API — targeting `http://127.0.0.1:8080/api/…` returns 404. ChatBridge webhooks must target the relay on `9090` (see [ARCHITECTURE.md → contract #2](ARCHITECTURE.md#2-command--webhook-contract--chatbridge--frameflow)).

---

## Configuration — `/opt/VLX_FrameFlow/etc/frameflow.settings`

This shell-sourced `KEY="value"` file holds all runtime environment variables (generated during setup). Because services source it at runtime, editing the file and restarting the relevant service applies changes.

### Network & Security (selected)

| Variable | Description |
| :--- | :--- |
| `FRAMEFLOW_ROLE` | Role scoping (`SERVER`, or empty for Client). |
| `FRAMEFLOW_USER` | Dedicated unprivileged service user (default `frameflow`). |
| `MLVPN_SERVER_IP` / `MLVPN_KEY` / `MLVPN_SLOT` | MLVPN endpoint, key, and deterministic slot identity. |
| `SHADOWSOCKS_SERVER_IPS` | Server IP(s) for Shadowsocks/MPTCP bonding (dual-stack supported). |
| `bind_address` / `bind_port` | Backend API bind (default `127.0.0.1:9090`). |
| `ca_crt` | Optional Server Root CA path (`/opt/VLX_FrameFlow/certs/ca.crt`) to enable strict TLS chain + SAN verification for relay/frontend hops (empty = legacy fallback). |
| `relay_client_host` / `relay_client_port` | Remote Client API via MLVPN (default `10.1.10.2:9090`). |
| `use_relay` | Frontend flag: route UI commands through the relay (`true`) or the local Client API (`false`). |
| `DB_DSN` | SQLite DSN for cameraman config (default `/opt/VLX_FrameFlow/var/frameflow.db`). |
| `CAM_PATH_PREFIX` | Remote MediaMTX path prefix (default `cameraman`). |
| `CAM_VIDEO_ENCODER` | Video encoder selection: `auto` (probes RK3588 hardware `h264_rkmpp` / `h264_v4l2m2m`, fallback `libx264`), `h264_rkmpp`, or `libx264`. |
| `CAM_VIDEO_PRESET` | x264 encoding preset when `libx264` is used (`veryfast` default on 8-core RK3588, `faster`, `fast`, `ultrafast`). |
| `GPSPORT` / `gps_target_url` | Local `gpsd` port (default `1198`) and remote OsmAnd HTTP ingest URL (e.g. `http://10.1.10.1:8010/api/v1/ingest/osmand`). |
| `GPS_DEVICE_ID` / `GPS_TOKEN` / `GPS_INTERVAL_SEC` | Fleet device slug sent as OsmAnd `id` (defaults to SBC hostname), optional `X-PathFlow-Token` secret, and push interval in seconds (default `5`). |
| `SRT_URL` | Base SRT URL for bonded ingest; strictly validated before use. |

### Streaming endpoints

`SRT_URL` undergoes **strict URL validation** before it is bound to the ingest pipeline — a malformed URL cleanly aborts the FFmpeg unit with a descriptive log error.

```text
srt://10.1.10.1:8890?streamid=publish:stream_name:user:pass
```

### `/opt/VLX_FrameFlow/etc/peers.yaml` (Server only)

Multi-client MLVPN uses a deterministic slot model: each client's integer `slot` derives its interface (`mlvpn{slot}`), UDP port (`5080+slot`), and subnet (`10.1.{10+slot}.x`). Peer names must be lowercase and DNS-label safe.

When `peers.yaml` is present, it overrides the legacy `relay_client_host` fallback in `frameflow.settings`. The server dynamically resolves API relay endpoints (like `/api/v1/peer/<name>/...`) to the correct client tunnel IP.

> [!WARNING]
> **YAML Syntax:** You must include the `peers:` root element, otherwise the configuration will silently fail to load, resulting in `404 Unknown client` errors in the frontend.

```yaml
peers:
  - slot: 0
    name: "peer01"
    key: "YOUR-SECRET-KEY-0"
    # client_tun_ip: 10.1.10.2 (automatically derived from slot 0)
    # port: 5080             (automatically derived from slot 0)
  
  - slot: 1
    name: "peer02"
    key: "YOUR-SECRET-KEY-1"
    # client_tun_ip: 10.1.11.2 (automatically derived from slot 1)
    # port: 5081             (automatically derived from slot 1)
```

> [!IMPORTANT]
> **Client Firewall Requirement:** The client device (e.g., `peer02`) **must** allow incoming TCP connections on port `9090` from the server's tunnel IP. If this rule is missing, requests from the frontend will hang and return a `502 Bad Gateway` after a 2-minute timeout (because packets are silently dropped by the client's firewall).
> 
> To allow access via UFW on the client device:
> ```bash
> sudo ufw allow from 10.1.<10+slot>.1 to any port 9090 proto tcp
> ```

### Apache reverse proxy (Frontend)

Mount `vlx_frontend` at the VirtualHost root `/` (see `config/apache-frameflow-frontend.conf.example` for the full mTLS VirtualHost template):

```apache
# ===== FrameFlow Server Frontend (:<port>, WebSocket upgrade on /ws and /<peer>/ws) =====
ProxyPreserveHost On
RewriteEngine On
RewriteCond %{HTTP:Upgrade} =websocket [NC]
RewriteRule ^/(.*) ws://127.0.0.1:<port>/$1 [P,L]

ProxyPass        / http://127.0.0.1:<port>/
ProxyPassReverse / http://127.0.0.1:<port>/
```

Per-peer GUIs live at `https://<vhost>/<peer>/` (with the Peer Selector landing page at `/`). Adjust `<port>` (default `8080`) to your `vlx_frontend` bind port.

---

## Testing

```bash
go test ./...
```

Tests cover system utilities, configuration parsing, slot derivation, relay routing, and error handling.

---

## License

**GNU General Public License v3.0** — see [LICENSE](LICENSE).

---

<sub>VLX FrameFlow is part of the **VLX Stream Flow** ecosystem · [FrameFlow](https://github.com/viruslox/VLX_FrameFlow) · [PathFlow](https://github.com/viruslox/VLX_PathFlow) · [VisionBridge](https://github.com/viruslox/VLX_VisionBridge) · [ChatBridge](https://github.com/viruslox/VLX_ChatBridge)</sub>
