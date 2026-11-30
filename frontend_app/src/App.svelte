<script>
  import { onMount } from "svelte";
  import {
    telemetryStore,
    connectionStatus,
    connectWebSocket,
  } from "./lib/ws.js";
  import SystemStatus from "./lib/SystemStatus.svelte";
  import NetworkStatus from "./lib/NetworkStatus.svelte";
  import ControlPanel from "./lib/ControlPanel.svelte";

  onMount(() => {
    connectWebSocket();
  });
</script>

<main>
  <header class="top-header">
    <h1>VLX FrameFlow Dashboard</h1>
    <p class="status">
      <span class="status-dot" class:connected={$connectionStatus === "connected"}></span>
      Connection Status: {$connectionStatus}
    </p>
  </header>

  <div class="vertical-layout">
    <div class="box">
      <SystemStatus usage={$telemetryStore.systemUsage} />
    </div>
    <div class="box">
      <NetworkStatus interfaces={$telemetryStore.networkInterfaces} />
    </div>
    <ControlPanel />
  </div>
</main>

<style>
  :global(body) {
    background-color: #12121c;
    color: #e2e8f0;
    margin: 0;
  }
  main {
    max-width: 1200px;
    margin: 0 auto;
    padding: 2rem;
    font-family: system-ui, -apple-system, sans-serif;
    color: #e2e8f0;
  }
  .top-header {
    text-align: center;
    margin-bottom: 1.5rem;
  }
  h1 {
    text-align: center;
    color: #ffffff;
    margin-bottom: 0.5rem;
  }
  .status {
    display: inline-flex;
    align-items: center;
    gap: 0.5rem;
    text-align: center;
    font-weight: 600;
    margin: 0;
    padding: 0.35rem 0.85rem;
    border-radius: 999px;
    background: #1e1e2e;
    border: 1px solid rgba(255, 255, 255, 0.12);
    font-size: 0.9rem;
  }
  .status-dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: #f59e0b;
  }
  .status-dot.connected {
    background: #22c55e;
  }
  .vertical-layout {
    display: flex;
    flex-direction: column;
    gap: 1rem;
    align-items: stretch;
  }
  .box {
    width: 100%;
  }
</style>
