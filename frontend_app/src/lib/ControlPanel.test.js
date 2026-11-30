import { render, fireEvent, screen, waitFor } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import ControlPanel from './ControlPanel.svelte';

describe('ControlPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    global.fetch = vi.fn();
  });

  it('handles fetch errors correctly and displays them', async () => {
    global.fetch.mockResolvedValue({
      ok: true,
      json: async () => ({ output: "Success" }),
    });

    render(ControlPanel);

    await waitFor(() => {
        expect(global.fetch).toHaveBeenCalledWith('api/frameflow/bonding/status', { method: "POST" });
    });

    global.fetch.mockRejectedValue(new Error('Start client network error'));

    const clientHeader = screen.getByRole('heading', { name: 'Network Bonding' });
    const clientGroup = clientHeader.closest('.module-card');
    const startButton = Array.from(clientGroup.querySelectorAll('button')).find(btn => btn.textContent === 'Start');

    await fireEvent.click(startButton);

    await waitFor(() => {
        expect(screen.getByText(/Start client network error/)).toBeTruthy();
    });
  });

  it('displays full hardware descriptions in dropdowns and renders active cameraman slots with Stop buttons', async () => {
    global.fetch.mockImplementation(async (url) => {
      if (url === 'config') {
        return { ok: true, json: async () => ({ use_relay: false }) };
      }
      if (url === 'api/cameraman/list-dev') {
        return {
          ok: true,
          json: async () => ({
            output: `[VIDEO DEVICES] Mapping for Vx
  ID   | HW Path      | Device Description
  -----|--------------|-------------------------------------------------
  V1   | /dev/video0  | rk_hdmirx (platform:rk_hdmirx)
[AUDIO DEVICES] Mapping for Ay
  ID   | HW Idx | Device Description
  -----|--------|---------------------------------------------------------
  A1   | hw:0   | RockchipRK3588 [Rockchip-RK3588]
`
          }),
        };
      }
      if (url === 'api/cameraman/status') {
        return {
          ok: true,
          json: async () => ({ status: '● 01 (V1) - running' }),
        };
      }
      return { ok: true, json: async () => ({ status: 'active' }) };
    });

    render(ControlPanel);

    await waitFor(() => {
      expect(screen.getByText('V1 — rk_hdmirx (platform:rk_hdmirx) (/dev/video0)')).toBeTruthy();
      expect(screen.getByText('A1 — RockchipRK3588 [Rockchip-RK3588] (hw:0)')).toBeTruthy();
      expect(screen.getByText(/01/)).toBeTruthy();
    });
  });
});
