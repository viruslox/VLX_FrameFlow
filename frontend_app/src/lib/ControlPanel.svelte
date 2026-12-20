<script>
  import { onMount, onDestroy } from "svelte";
  import AnsiToHtml from "ansi-to-html";
  import { parseServiceStatus } from "./utils.js";

  const ansiConvert = new AnsiToHtml({ escapeXML: true });
  let consoleOutput = $state("");

  // In relay mode (frontend fronting a Server/VM) every module call must go
  // through api/v1/relay/... to reach the remote SBC. In direct mode (frontend
  // on the SBC itself) calls hit the local api/... routes. The prefix is chosen
  // at runtime from the backend's /config, so the same build serves both modes.
  let apiBase = $state("api");

  function ep(path) {
    // path is the module path WITHOUT the leading "api/", e.g. "frameflow/client/status"
    return `${apiBase}/${path}`;
  }

  const modules = [
    { id: 'bonding', name: "Network Bonding", paths: { start: "frameflow/client/start", stop: "frameflow/client/stop", status: "frameflow/bonding/status", reset: "frameflow/client/reset" } },
    { id: 'ap', name: "Access Point", paths: { start: "frameflow/ap/start", stop: "frameflow/ap/stop", status: "frameflow/ap/status" } },
    { id: 'gps', name: "GPS Tracking", paths: { start: "gps/start", stop: "gps/stop", status: "gps/status" } },
    { id: 'mediamtx', name: "MediaMTX Core", paths: { start: "mediamtx/start", stop: "mediamtx/stop", status: "mediamtx/status" } },
    { id: 'cameraman', name: "Cameraman", paths: { start: "cameraman/start", stop: "cameraman/stop", status: "cameraman/status", listDev: "cameraman/list-dev" } },
  ];

  let serviceStates = $state({});
  let rawStates = $state({});
  let pollingInterval;

  let videoDevices = $state([]);
  let audioDevices = $state([]);
  let selectedVideo = $state("");      // "" = None (V0)
  let selectedAudio = $state("auto");  // "auto" = bare V<n> sysfs pairing; "" = None (A0)
  let slotHi = $state("");
  let slotLo = $state("");
  let slotHiInput = $state(null);
  let slotLoInput = $state(null);

  // Shorten verbose V4L2/ALSA kernel strings for crisp, compact dropdown menus
  // while keeping the raw description available in the option/select tooltip.
  function formatDeviceDesc(rawDesc) {
    let s = (rawDesc || "").trim();
    // Drop verbose ALSA subdevice suffix (", device 0: fe470000...")
    s = s.replace(/,\s*device\s+\d+:.*$/i, "").trim();
    // Drop trailing USB/platform bus topology "(usb-xhci-hcd...)" / "(platform:...)"
    s = s.replace(/\s*\((?:usb-[^)]+|platform:[^)]+)\)\s*$/i, "").trim();
    // Collapse "Short [Long]" ALSA card syntax: prefer descriptive bracketed name,
    // or deduplicate identical "Analog [Analog]" -> "Analog".
    const bracketMatch = s.match(/^([^\[]+?)\s*\[([^\]]+)\]$/);
    if (bracketMatch) {
      const outer = bracketMatch[1].trim();
      const inner = bracketMatch[2].trim();
      if (outer.toLowerCase() === inner.toLowerCase()) {
        s = outer;
      } else {
        s = inner.length >= outer.length ? inner : outer;
      }
    }
    // Collapse V4L2 duplicated "Model Name: Model ..." prefix
    if (s.includes(":")) {
      const [head, tail] = s.split(":", 2).map(part => part.trim());
      if (head && tail && (head.toLowerCase().startsWith(tail.toLowerCase()) || tail.toLowerCase().startsWith(head.toLowerCase()))) {
        s = head.length >= tail.length ? head : tail;
      }
    }
    if (s.length > 36) {
      s = s.slice(0, 35).trimEnd() + "…";
    }
    return s;
  }

  function makeDeviceEntry(id, hw, rawDesc) {
    const fullLabel = `${id} — ${rawDesc} (${hw})`;
    const shortDesc = formatDeviceDesc(rawDesc);
    const label = shortDesc ? `${id} — ${shortDesc} (${hw})` : `${id} (${hw})`;
    return { id, label, fullLabel };
  }

  // Parse active running slots from rawStates['cameraman'] (e.g. "● 01 (V1) - running")
  let activeSlots = $derived.by(() => {
    const raw = rawStates['cameraman'] || "";
    const slots = [];
    for (const line of raw.split('\n')) {
      const m = line.match(/●\s*(\d{2})\s*\(([^)]+)\)\s*-\s*([^\s,]+)/);
      if (m) {
        slots.push({ slot: m[1], device: m[2], state: m[3] });
      }
    }
    return slots;
  });

  // Build the VxAy hardware selector from the two pickers. Returns null for
  // invalid combinations (nothing real, or Auto audio without a video source).
  function buildCameraId(v, a) {
    if (!v && (!a || a === "auto")) return null;
    if (!v && a) return "V0" + a;      // audio-only + dark-grey placeholder
    if (v && a === "auto") return v;   // video + auto-discovered audio
    if (v && !a) return v + "A0";      // video + silent
    return v + a;                      // explicit V<n>A<m>
  }

  // Each NN box accepts a single numeric digit; support pasting two digits and
  // auto-advancing focus from tens -> units for quick entry.
  function sanitizeDigit(e, which) {
    const digits = (e.target.value.match(/[0-9]/g) || []).join("");
    if (which === "hi" && digits.length >= 2) {
      slotHi = digits[0];
      slotLo = digits[1];
      e.target.value = slotHi;
      slotLoInput?.focus();
      return;
    }
    const d = digits.slice(-1);
    if (which === "hi") {
      slotHi = d;
      e.target.value = d;
      if (d) slotLoInput?.focus();
    } else {
      slotLo = d;
      e.target.value = d;
    }
  }

  function handleSlotKeydown(e, which) {
    if (which === "lo" && e.key === "Backspace" && !slotLo) {
      slotHiInput?.focus();
    } else if (which === "hi" && e.key === "ArrowRight") {
      slotLoInput?.focus();
    } else if (which === "lo" && e.key === "ArrowLeft") {
      slotHiInput?.focus();
    }
  }

  let selectedCameraId = $derived(buildCameraId(selectedVideo, selectedAudio));
  let slotStr = $derived(`${slotHi}${slotLo}`);
  let selectedVideoTitle = $derived(videoDevices.find(v => v.id === selectedVideo)?.fullLabel || "None (V0)");
  let selectedAudioTitle = $derived(
    selectedAudio === "auto"
      ? "Auto (sysfs hardware pairing)"
      : audioDevices.find(a => a.id === selectedAudio)?.fullLabel || "None (A0)"
  );

  const loadMode = async () => {
    // Decide direct vs relay base from the frontend's own /config. In relay
    // mode all module calls are prefixed with v1/relay/ so they reach the
    // remote SBC through the Server's transparent proxy.
    try {
      const res = await fetch("config");
      const data = await res.json();
      apiBase = data.use_relay ? "api/v1/relay" : "api";
    } catch (err) {
      // Fall back to direct mode if /config is unavailable.
      apiBase = "api";
    }
  };

  const fetchDevList = async () => {
    try {
      const res = await fetch(ep("cameraman/list-dev"), { method: "POST" });
      const data = await res.json();
      const output = data.output || "";

      const vDevs = [];
      const aDevs = [];

      const lines = output.split('\n');
      let parsingVideo = false;
      let parsingAudio = false;

      for (const line of lines) {
        if (line.includes('[VIDEO DEVICES]')) {
          parsingVideo = true;
          parsingAudio = false;
          continue;
        }
        if (line.includes('[AUDIO DEVICES]')) {
          parsingVideo = false;
          parsingAudio = true;
          continue;
        }

        if (parsingVideo) {
          const fullMatch = line.match(/^\s*(V\d+)\s*\|\s*([^|]+)\|\s*(.+)$/);
          if (fullMatch) {
            vDevs.push(makeDeviceEntry(fullMatch[1].trim(), fullMatch[2].trim(), fullMatch[3].trim()));
          } else {
            const match = line.match(/^\s*(V\d+)\s*\|/);
            if (match) vDevs.push({ id: match[1], label: match[1], fullLabel: match[1] });
          }
        }
        if (parsingAudio) {
          const fullMatch = line.match(/^\s*(A\d+)\s*\|\s*([^|]+)\|\s*(.+)$/);
          if (fullMatch) {
            aDevs.push(makeDeviceEntry(fullMatch[1].trim(), fullMatch[2].trim(), fullMatch[3].trim()));
          } else {
            const match = line.match(/^\s*(A\d+)\s*\|/);
            if (match) aDevs.push({ id: match[1], label: match[1], fullLabel: match[1] });
          }
        }
      }

      videoDevices = vDevs;
      audioDevices = aDevs;

      // Default video to the first camera (or None when there is no capture
      // device); audio defaults to Auto. For an audio-only box (no video),
      // fall back to the first real audio card so the combo is valid.
      if (!selectedVideo && vDevs.length > 0) selectedVideo = vDevs[0].id;
      if (vDevs.length === 0) selectedVideo = "";
      if (selectedVideo === "" && selectedAudio === "auto" && aDevs.length > 0) {
        selectedAudio = aDevs[0].id;
      }
    } catch (err) {
      console.error("Failed to fetch devlist", err);
      videoDevices = [];
      audioDevices = [];
    }
  };

  const logDevList = async () => {
    try {
      const res = await fetch(ep("cameraman/list-dev"), { method: "POST" });
      const data = await res.json();
      logToConsole(data.output);
      fetchDevList(); // refresh dropdown too
    } catch (err) {
      logToConsole(`[Cameraman] Failed to fetch devlist: ${err.message}`, true);
    }
  };

  const fetchStatuses = async () => {
    try {
      const results = await Promise.all(
        modules.map(m => fetch(ep(m.paths.status), { method: "POST" }).then(res => res.json()).catch(() => ({ status: 'error' })))
      );

      let newStates = {};
      let newRawStates = {};
      results.forEach((res, index) => {
        const modId = modules[index].id;
        newStates[modId] = parseServiceStatus(res.status || 'unknown');
        newRawStates[modId] = res.status || 'unknown';
      });
      serviceStates = newStates;
      rawStates = newRawStates;
    } catch (err) {
      console.error("Polling failed", err);
    }
  };

  const execCommand = async (moduleName, endpoint, actionName, payload = null) => {
    try {
      if (moduleName === "Cameraman") {
        if (actionName === "Start" && payload) {
          logToConsole(`Starting stream ${payload.device} (slot ${payload.slot || "auto"})...`);
        } else if (actionName === "Stop" && payload) {
          logToConsole(`Stopping slot ${payload.slot}...`);
        }
      } else {
        logToConsole(`[${moduleName}] Initiating ${actionName}...`);
      }

      const options = { method: "POST" };
      if (payload) {
        options.headers = { "Content-Type": "application/json" };
        options.body = JSON.stringify(payload);
      }
      const res = await fetch(endpoint, options);
      const data = await res.json();

      if (!res.ok) {
        throw new Error(data.error || 'API request failed');
      }

      if (moduleName === "Cameraman" && (actionName === "Start" || actionName === "Stop" || actionName === "Status")) {
        logToConsole(data.status || 'Done');
      } else {
        logToConsole(`[${moduleName}] Success: ${data.status || 'Done'}`);
      }

      fetchStatuses();
    } catch (err) {
      logToConsole(`[${moduleName}] Failed: ${err.message}`, true);
    }
  };

  function logToConsole(msg, isError = false) {
    const timestamp = new Date().toLocaleTimeString();
    const color = isError ? "red" : "lightgreen";
    consoleOutput += `[${timestamp}] <span style="color:${color}">${ansiConvert.toHtml(msg)}</span><br/>`;
  }

  function clearConsole() {
    consoleOutput = "";
  }

  onMount(async () => {
    await loadMode();
    fetchStatuses();
    fetchDevList();
    pollingInterval = setInterval(fetchStatuses, 5000);
  });

  onDestroy(() => clearInterval(pollingInterval));
</script>

<style>
  .module-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
    gap: 1.5rem;
    padding: 1rem 0;
  }
  .module-card {
    background: #1e1e2e;
    border-radius: 8px;
    padding: 1.5rem;
    box-shadow: 0 4px 6px rgba(0,0,0,0.3);
    min-width: 0;
    container-type: inline-size;
  }
  @media (min-width: 700px) {
    .module-card-wide {
      grid-column: span 2;
    }
  }
  .module-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 1rem;
  }
  .module-header h3 {
    margin: 0;
    font-size: 1.2rem;
    color: #fff;
  }
  .status-badge {
    display: inline-block;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    border: 1px solid rgba(255, 255, 255, 0.2);
  }
  .btn-group {
    display: flex;
    gap: 0.5rem;
    flex-wrap: wrap;
  }
  button {
    background: #3a3a5a;
    color: white;
    border: none;
    padding: 0.5rem 1rem;
    border-radius: 4px;
    cursor: pointer;
    transition: background 0.2s, opacity 0.2s;
  }
  button:hover:not(:disabled) { background: #5a5a8a; }
  button:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .cameraman-controls {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 0.75rem;
    margin-bottom: 1rem;
    align-items: end;
  }
  @container (min-width: 480px) {
    .cameraman-controls {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
    }
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    min-width: 0;
    font-size: 0.8rem;
    font-weight: 500;
    color: #cbd5e1;
  }
  .field-hint {
    color: #94a3b8;
    font-weight: 400;
  }
  select {
    color-scheme: dark;
    accent-color: #6366f1;
    background: #2a2a4a;
    color: #f8fafc;
    border: 1px solid #52527a;
    padding: 0 0.65rem;
    height: 2.4rem;
    border-radius: 6px;
    width: 100%;
    max-width: 100%;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.88rem;
  }
  select:focus-visible {
    outline: 2px solid #818cf8;
    outline-offset: 1px;
    border-color: #818cf8;
  }
  .slot-inputs {
    display: flex;
    gap: 0.35rem;
    align-items: center;
  }
  .slot-digit {
    color-scheme: dark;
    width: 2.4rem;
    height: 2.4rem;
    box-sizing: border-box;
    text-align: center;
    background: #141428;
    color: #ffffff;
    border: 1.5px solid #6366f1;
    border-radius: 6px;
    font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
    font-size: 1.15rem;
    font-weight: 700;
    padding: 0;
    transition: border-color 0.15s, box-shadow 0.15s, background 0.15s;
  }
  .slot-digit::placeholder {
    color: #94a3b8;
    font-weight: 500;
    opacity: 0.85;
  }
  .slot-digit:focus-visible {
    outline: none;
    border-color: #a5b4fc;
    background: #1c1c38;
    box-shadow: 0 0 0 3px rgba(99, 102, 241, 0.35);
  }
  .console-box {
    background: #000;
    color: #ddd;
    font-family: monospace;
    padding: 1rem;
    height: 250px;
    overflow-y: auto;
    border-radius: 8px;
    margin-top: 2rem;
    white-space: pre-wrap;
  }
  .lcd-display {
    background: #111;
    color: #0f0;
    font-family: monospace;
    padding: 1rem;
    border-radius: 4px;
    border: 2px solid #333;
    margin-bottom: 1rem;
    white-space: pre-wrap;
    box-shadow: inset 0 0 10px rgba(0,0,0,0.8);
  }
  .logs-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .clear-btn {
    background: transparent;
    color: #888;
    border: 1px solid #555;
    padding: 0.25rem 0.5rem;
    font-size: 0.8rem;
  }
  .active-slots {
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
    margin-bottom: 0.75rem;
    padding: 0.6rem;
    background: #141422;
    border: 1px solid rgba(74, 222, 128, 0.25);
    border-radius: 6px;
  }
  .slot-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    font-size: 0.85rem;
    color: #e2e8f0;
  }
  .slot-stop-btn {
    background: #7f1d1d;
    color: #fecaca;
    padding: 0.2rem 0.6rem;
    font-size: 0.78rem;
    border-radius: 4px;
  }
  .slot-stop-btn:hover {
    background: #991b1b;
  }
</style>

<div>
  <h2>Control Panel</h2>
  <div class="module-grid">
    {#each modules as mod}
      <article class="module-card" class:module-card-wide={mod.id === 'cameraman'}>
        <div class="module-header">
          <h3>{mod.name}</h3>
          <div style="display: flex; align-items: center; gap: 0.5rem;">
            {#if mod.id === 'cameraman'}
              <button style="padding: 0.25rem 0.5rem; font-size: 0.8rem;" onclick={logDevList}>Devlist</button>
            {/if}
            {#if serviceStates[mod.id]}
              <div class="status-badge" style="background-color: {serviceStates[mod.id].color === 'gray' ? '#555' : serviceStates[mod.id].color};" title="{serviceStates[mod.id].label}"></div>
            {/if}
          </div>
        </div>

        {#if mod.id === 'bonding' && rawStates[mod.id]}
          <div class="lcd-display">
            {@html ansiConvert.toHtml(rawStates[mod.id].split('\n').filter(line => line.includes('MPTCP Proxy') || line.includes('MLVPN Tunnel') || line.includes('MLVPN Peer')).join('\n'))}
          </div>
        {/if}

        {#if mod.id === 'cameraman' && activeSlots.length > 0}
          <div class="active-slots">
            {#each activeSlots as s (s.slot)}
              <div class="slot-row">
                <span>● Slot <strong>{s.slot}</strong> ({s.device})</span>
                <button class="slot-stop-btn" onclick={() => execCommand(mod.name, ep(mod.paths.stop), 'Stop', { slot: s.slot })}>Stop</button>
              </div>
            {/each}
          </div>
        {/if}

        {#if mod.id === 'cameraman'}
          <div class="cameraman-controls">
            <label class="field">
              <span>Video</span>
              <select bind:value={selectedVideo} title={selectedVideoTitle}>
                <option value="">None (V0)</option>
                {#each videoDevices as v (v.id)}
                  <option value={v.id} title={v.fullLabel}>{v.label}</option>
                {/each}
              </select>
            </label>
            <label class="field">
              <span>Audio</span>
              <select bind:value={selectedAudio} title={selectedAudioTitle}>
                <option value="auto">Auto</option>
                <option value="">None (A0)</option>
                {#each audioDevices as a (a.id)}
                  <option value={a.id} title={a.fullLabel}>{a.label}</option>
                {/each}
              </select>
            </label>
            <div class="field">
              <span>Slot NN <span class="field-hint">{slotStr ? `(#${slotStr})` : "(auto)"}</span></span>
              <div class="slot-inputs" role="group" aria-label="Path slot number">
                <input
                  bind:this={slotHiInput}
                  class="slot-digit"
                  type="text"
                  inputmode="numeric"
                  maxlength="2"
                  pattern="[0-9]"
                  placeholder="0"
                  aria-label="Slot tens digit"
                  value={slotHi}
                  oninput={(e) => sanitizeDigit(e, 'hi')}
                  onkeydown={(e) => handleSlotKeydown(e, 'hi')}
                />
                <input
                  bind:this={slotLoInput}
                  class="slot-digit"
                  type="text"
                  inputmode="numeric"
                  maxlength="1"
                  pattern="[0-9]"
                  placeholder="1"
                  aria-label="Slot units digit"
                  value={slotLo}
                  oninput={(e) => sanitizeDigit(e, 'lo')}
                  onkeydown={(e) => handleSlotKeydown(e, 'lo')}
                />
              </div>
            </div>
          </div>
        {/if}

        <div class="btn-group">
          {#if mod.id === 'cameraman'}
            <button disabled={!selectedCameraId} title={selectedCameraId ? '' : 'Pick a video and/or audio source'}
              onclick={() => execCommand(mod.name, ep(mod.paths.start), 'Start', { device: selectedCameraId, slot: slotStr })}>Start</button>
            <button disabled={!slotStr} title={slotStr ? '' : 'Enter the NN of the slot to stop'} onclick={() => execCommand(mod.name, ep(mod.paths.stop), 'Stop', { slot: slotStr })}>Stop</button>
            <button onclick={() => execCommand(mod.name, ep(mod.paths.status), 'Status', slotStr ? { slot: slotStr } : null)}>Status</button>
          {:else}
            <button onclick={() => execCommand(mod.name, ep(mod.paths.start), 'Start', null)}>Start</button>
            <button onclick={() => execCommand(mod.name, ep(mod.paths.stop), 'Stop', null)}>Stop</button>
            <button onclick={() => execCommand(mod.name, ep(mod.paths.status), 'Status', null)}>Status</button>
          {/if}
          {#if mod.paths.reset}
            <button onclick={() => execCommand(mod.name, ep(mod.paths.reset), 'Reset')}>Reset</button>
          {/if}
        </div>
      </article>
    {/each}
  </div>

  <div class="logs-header">
    <h2>System Logs</h2>
    <button class="clear-btn" onclick={clearConsole}>Clear</button>
  </div>
  <div class="console-box">
    {@html consoleOutput}
  </div>
</div>