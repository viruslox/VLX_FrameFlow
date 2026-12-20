# VLX FrameFlow API Reference

> **Part of the VLX Stream Flow ecosystem — Edge Acquisition & Transport tier.**

VLX FrameFlow manages the edge SBC operations (cameras, bonding, telemetry) and relays commands through the remote VPS server. In the ecosystem, it receives HTTP requests from **ChatBridge** via the `webhook` transport.

---

## 1. FrameFlow Server Relay

The FrameFlow Server (running on the VPS) exposes a relay API that securely forwards requests over the MLVPN tunnel to the Client (SBC). ChatBridge uses this to trigger commands without needing direct access to the SBC.

**Base Relay URL:** `https://127.0.0.1:9090/api/v1/relay/` (falls back to `http://` only if `certs/server.{crt,key}` are absent)

The URL pattern is `/api/v1/relay/<module>/<action>`.

### Modules and Actions

| Module | Action | Purpose |
| :--- | :--- | :--- |
| `cameraman` | `/start` | Starts the camera capture and SRT encoding loop. Accepts JSON payload `{"device":"V1A1"}` (1-based video/audio index; `V0A1` is audio-only with placeholder video). |
| `cameraman` | `/stop` | Stops camera capture. Accepts JSON payload `{"slot":"01"}` (`01`–`99`; slot `"00"` is reserved). |
| `cameraman` | `/status` | Returns the status of the cameraman service. |
| `cameraman` | `/list-dev` | Returns available V4L2 video devices on the SBC. |
| `mediamtx` | `/start` | Starts the internal MediaMTX instance (wificam RTMP ingest). |
| `mediamtx` | `/stop` | Stops the internal MediaMTX instance. |
| `mediamtx` | `/status` | Returns the MediaMTX status. |
| `gps` | `/start` | Starts the GPS telemetry transmitter (local `gpsd` → `VLX_PathFlow` OsmAnd HTTP). |
| `gps` | `/stop` | Stops the GPS transmitter. |
| `gps` | `/status` | Returns GPS transmitter status. |
| `frameflow/client` | `/start` | Starts the core FrameFlow client services. |
| `frameflow/client` | `/stop` | Stops the core FrameFlow client services. |
| `frameflow/client` | `/reset` | Soft resets the services. |
| `frameflow/bonding` | `/start` | Enables MLVPN/MPTCP bonded interfaces. |
| `frameflow/bonding` | `/stop` | Disables bonded interfaces. |
| `frameflow/ap` | `/start` | Starts the local Wi-Fi Hotspot on the SBC. |
| `frameflow/ap` | `/stop` | Stops the Wi-Fi Hotspot. |

---

## 2. Examples for ChatBridge

You can trigger any of these endpoints using ChatBridge's `webhook` transport inside a `static/chat/owner_<command>.json` file.

### Example: Start Cameraman (Camera 1)
```json
{
  "description": "Start field unit camera",
  "auto_delete": true,
  "actions": [
    {
      "transport": "webhook",
      "method": "POST",
      "url": "https://127.0.0.1:9090/api/v1/relay/cameraman/start",
      "payload": {
        "device": "V1A1"
      }
    }
  ]
}
```

### Example: Enable Hotspot
```json
{
  "description": "Start SBC Wi-Fi AP",
  "actions": [
    {
      "transport": "webhook",
      "method": "POST",
      "url": "https://127.0.0.1:9090/api/v1/relay/frameflow/ap/start"
    }
  ]
}
```

### Example: Stop GPS Telemetry
```json
{
  "description": "Stop GPS tracking",
  "actions": [
    {
      "transport": "webhook",
      "method": "POST",
      "url": "https://127.0.0.1:9090/api/v1/relay/gps/stop"
    }
  ]
}
```

## 3. GPS Telemetry Egress (SBC to VLX PathFlow)

While ChatBridge controls FrameFlow via the VPS HTTP relay, FrameFlow's GPS module reads local `gpsd` (`TPV` reports) and pushes standard **OsmAnd / Traccar HTTP** telemetry to **VLX PathFlow** over MLVPN (`POST http://10.1.10.1:8010/api/v1/ingest/osmand`, default interval `5s`):

```text
POST http://10.1.10.1:8010/api/v1/ingest/osmand?id=backpack-01&lat=45.464200&lon=9.190000&altitude=120.50&speed=12.300&speed_unit=ms&bearing=84.20&accuracy=5.20&timestamp=2026-12-10T12:00:00Z
```

- `id`: configured via `GPS_DEVICE_ID` (matching the fleet peer slug in `peers.yaml`; defaults to the SBC hostname).
- `speed_unit=ms`: explicitly preserves `gpsd`'s native meters-per-second output.
- Optional `X-PathFlow-Token` header: sent automatically when `GPS_TOKEN` is configured in `frameflow.settings` (not required on trusted MLVPN CIDRs when PathFlow's fleet fast-lane is enabled).
- Reports with `mode=1` (no GPS fix) or missing coordinates are skipped automatically.

---

<sub>VLX FrameFlow is part of the **VLX Stream Flow** ecosystem · [FrameFlow](https://github.com/viruslox/VLX_FrameFlow) · [PathFlow](https://github.com/viruslox/VLX_PathFlow) · [VisionBridge](https://github.com/viruslox/VLX_VisionBridge) · [ChatBridge](https://github.com/viruslox/VLX_ChatBridge)</sub>
