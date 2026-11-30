<script>
  import { formatBytes, formatBitrate } from "./utils.js";

  let { interfaces = {} } = $props();

  let prevSample = { ts: 0, bytes: {} };
  let rates = $state({});

  $effect(() => {
    const now = Date.now();
    const dt = prevSample.ts > 0 ? Math.max((now - prevSample.ts) / 1000, 0.2) : 0;
    const nextRates = {};
    const nextBytes = {};

    for (const [iface, stats] of Object.entries(interfaces || {})) {
      const rx = typeof stats?.rx_bytes === "number" ? stats.rx_bytes : 0;
      const tx = typeof stats?.tx_bytes === "number" ? stats.tx_bytes : 0;
      nextBytes[iface] = { rx, tx };

      const prev = prevSample.bytes[iface];
      if (prev && dt > 0) {
        nextRates[iface] = {
          rx: rx >= prev.rx ? (rx - prev.rx) / dt : 0,
          tx: tx >= prev.tx ? (tx - prev.tx) / dt : 0,
        };
      } else {
        nextRates[iface] = { rx: 0, tx: 0 };
      }
    }

    prevSample = { ts: now, bytes: nextBytes };
    rates = nextRates;
  });

  let sortedInterfaces = $derived(
    Object.entries(interfaces).sort(([a], [b]) => {
      if (a === "lo") return -1;
      if (b === "lo") return 1;
      return a.localeCompare(b);
    })
  );
</script>

<div class="card">
  <h2 style="text-align: center;">Network Interfaces</h2>
  {#if sortedInterfaces.length > 0}
    <table>
      <thead>
        <tr>
          <th>Interface</th>
          <th>IPv4 + gateway</th>
          <th>IPv6 + gateway</th>
          <th>Link</th>
          <th>Rx (Live / Total)</th>
          <th>Tx (Live / Total)</th>
        </tr>
      </thead>
      <tbody>
        {#each sortedInterfaces as [iface, stats] (iface)}
          <tr>
            <td class="iface-name">{iface}</td>
            <td>
              {stats.ipv4 || "-"}
              {#if stats.ipv4_gw}<br /><span class="gw"
                  >gw: {stats.ipv4_gw}</span
                >{/if}
            </td>
            <td>
              {stats.ipv6 || "-"}
              {#if stats.ipv6_gw}<br /><span class="gw"
                  >gw: {stats.ipv6_gw}</span
                >{/if}
            </td>
            <td
              class={stats.operstate === "UP"
                ? "link-up"
                : stats.operstate === "DOWN"
                  ? "link-down"
                  : ""}
            >
              {stats.operstate || "UNKNOWN"}
            </td>
            <td>
              <span class="rate">{formatBitrate(rates[iface]?.rx ?? stats.rx_rate ?? 0)}</span>
              <br /><span class="total">{formatBytes(stats.rx_bytes)}</span>
            </td>
            <td>
              <span class="rate">{formatBitrate(rates[iface]?.tx ?? stats.tx_rate ?? 0)}</span>
              <br /><span class="total">{formatBytes(stats.tx_bytes)}</span>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  {:else}
    <p>Loading...</p>
  {/if}
</div>

<style>
  .card {
    background: #1e1e2e;
    color: #e2e8f0;
    padding: 1.25rem;
    border-radius: 8px;
    margin-bottom: 1rem;
    text-align: center;
    box-shadow: 0 4px 6px rgba(0, 0, 0, 0.3);
    border: 1px solid rgba(255, 255, 255, 0.08);
  }
  h2 {
    margin-top: 0;
    color: #ffffff;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    margin-top: 1rem;
  }
  th,
  td {
    text-align: left;
    padding: 0.75rem 0.5rem;
    border-bottom: 1px solid rgba(255, 255, 255, 0.1);
    vertical-align: top;
  }
  th {
    color: #94a3b8;
    font-size: 0.9rem;
  }
  .iface-name {
    font-weight: 600;
    color: #f8fafc;
  }
  .gw {
    font-size: 0.85em;
    color: #94a3b8;
  }
  .rate {
    font-weight: 600;
    color: #38bdf8;
    font-family: ui-monospace, monospace;
  }
  .total {
    font-size: 0.82em;
    color: #94a3b8;
  }
  .link-up {
    color: #4ade80;
    font-weight: bold;
  }
  .link-down {
    color: #f87171;
    font-weight: bold;
  }
</style>
