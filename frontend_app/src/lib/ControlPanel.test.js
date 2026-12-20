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

  it('displays compact hardware labels in dropdowns with full tooltips, uses wide card, and renders active cameraman slots', async () => {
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
  V2   | /dev/video7  | OBSBOT Tiny 2 Lite: OBSBOT Tiny (usb-xhci-hcd.5.auto-1.3.2)
[AUDIO DEVICES] Mapping for Ay
  ID   | HW Idx | Device Description
  -----|--------|---------------------------------------------------------
  A1   | hw:2   | Analog [Analog], device 0: fe470000.i2s-es8328-hifi-analog es8328-hifi-analog-0 [fe470000.i2s-es8328-hifi-analog es8328-hifi-analog-0]
  A2   | hw:3   | Lite [OBSBOT Tiny 2 Lite], device 0: USB Audio [USB Audio]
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
      const v1Opt = screen.getByText('V1 — rk_hdmirx (/dev/video0)');
      expect(v1Opt).toBeTruthy();
      expect(v1Opt.getAttribute('title')).toBe('V1 — rk_hdmirx (platform:rk_hdmirx) (/dev/video0)');

      expect(screen.getByText('V2 — OBSBOT Tiny 2 Lite (/dev/video7)')).toBeTruthy();

      const a1Opt = screen.getByText('A1 — Analog (hw:2)');
      expect(a1Opt).toBeTruthy();
      expect(a1Opt.getAttribute('title')).toContain('fe470000.i2s-es8328-hifi-analog');

      expect(screen.getByText('A2 — OBSBOT Tiny 2 Lite (hw:3)')).toBeTruthy();
      expect(screen.getByText(/01/)).toBeTruthy();
    });

    const camHeader = screen.getByRole('heading', { name: 'Cameraman' });
    expect(camHeader.closest('.module-card').classList.contains('module-card-wide')).toBe(true);

    const hiInput = screen.getByLabelText('Slot tens digit');
    const loInput = screen.getByLabelText('Slot units digit');
    await fireEvent.input(hiInput, { target: { value: '08' } });
    expect(hiInput.value).toBe('0');
    expect(loInput.value).toBe('8');
  });
});
