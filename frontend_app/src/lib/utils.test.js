import { describe, it, expect } from 'vitest';
import { formatBytes, formatBitrate, parseServiceStatus } from './utils';

describe('formatBytes', () => {
  it('returns "0 B" for 0 bytes', () => {
    expect(formatBytes(0)).toBe('0 B');
  });

  it('formats bytes correctly', () => {
    expect(formatBytes(500)).toBe('500 B');
    expect(formatBytes(1023)).toBe('1023 B');
  });

  it('formats kilobytes correctly', () => {
    expect(formatBytes(1024)).toBe('1 KB');
    expect(formatBytes(1536)).toBe('1.5 KB');
    expect(formatBytes(1024 * 1024 - 1)).toBe('1024 KB');
  });

  it('formats megabytes correctly', () => {
    expect(formatBytes(1024 * 1024)).toBe('1 MB');
    expect(formatBytes(1024 * 1024 * 2.5)).toBe('2.5 MB');
  });

  it('formats gigabytes correctly', () => {
    expect(formatBytes(1024 * 1024 * 1024)).toBe('1 GB');
    expect(formatBytes(1024 * 1024 * 1024 * 5.123)).toBe('5.12 GB');
  });

  it('formats terabytes correctly', () => {
    expect(formatBytes(1024 * 1024 * 1024 * 1024)).toBe('1 TB');
    expect(formatBytes(1024 * 1024 * 1024 * 1024 * 3.14159)).toBe('3.14 TB');
  });

  it('handles negative bytes by returning "0 B"', () => {
     expect(formatBytes(-1)).toBe('0 B');
     expect(formatBytes(-1024)).toBe('0 B');
  });

  it('handles fractional bytes correctly', () => {
     expect(formatBytes(0.5)).toBe('0.5 B');
     expect(formatBytes(0.99)).toBe('0.99 B');
  });

  it('handles invalid inputs gracefully by returning "0 B"', () => {
     expect(formatBytes(NaN)).toBe('0 B');
     expect(formatBytes(null)).toBe('0 B');
     expect(formatBytes(undefined)).toBe('0 B');
     expect(formatBytes("1024")).toBe('0 B');
     expect(formatBytes({})).toBe('0 B');
  });

  it('formats very large values correctly (PB, EB, etc.)', () => {
     expect(formatBytes(1024 * 1024 * 1024 * 1024 * 1024)).toBe('1 PB');
     expect(formatBytes(1024 * 1024 * 1024 * 1024 * 1024 * 1024)).toBe('1 EB');
     expect(formatBytes(1024 * 1024 * 1024 * 1024 * 1024 * 1024 * 1024)).toBe('1 ZB');
     expect(formatBytes(1024 * 1024 * 1024 * 1024 * 1024 * 1024 * 1024 * 1024)).toBe('1 YB');
     expect(formatBytes(1024 * 1024 * 1024 * 1024 * 1024 * 1024 * 1024 * 1024 * 1024)).toBe('1024 YB');
  });
});

describe('parseServiceStatus', () => {
  it('returns correct state for inactive/failed statuses', () => {
    expect(parseServiceStatus('inactive')).toEqual({ state: 'inactive', color: 'gray', label: 'Offline' });
    expect(parseServiceStatus('failed')).toEqual({ state: 'failed', color: 'orange', label: 'Error' });
  });

  it('returns correct state for active status', () => {
    expect(parseServiceStatus('active')).toEqual({ state: 'active', color: 'green', label: 'Online' });
  });

  it('returns correct state for transitioning statuses', () => {
    expect(parseServiceStatus('activating')).toEqual({ state: 'transitioning', color: 'yellow', label: 'Working...' });
    expect(parseServiceStatus('deactivating')).toEqual({ state: 'transitioning', color: 'yellow', label: 'Working...' });
    expect(parseServiceStatus('reloading')).toEqual({ state: 'transitioning', color: 'yellow', label: 'Working...' });
  });

  it('returns correct state for gps status', () => {
    expect(parseServiceStatus('gps: stopped')).toEqual({ state: 'stopped', color: 'gray', label: 'Offline' });
    expect(parseServiceStatus('gps: active')).toEqual({ state: 'active', color: 'green', label: 'Online' });
    expect(parseServiceStatus('gps: inactive')).toEqual({ state: 'inactive', color: 'yellow', label: 'Inactive' });
    expect(parseServiceStatus('gps: failed')).toEqual({ state: 'inactive', color: 'yellow', label: 'Inactive' });
    expect(parseServiceStatus('gps: activating')).toEqual({ state: 'transitioning', color: 'yellow', label: 'Working...' });
  });

  it('returns unknown state for unknown string formats', () => {
    expect(parseServiceStatus('Started successfully')).toEqual({ state: 'unknown', color: 'orange', label: 'started successfully' });
    expect(parseServiceStatus('Some random output')).toEqual({ state: 'unknown', color: 'orange', label: 'some random output' });
  });

  it('returns unknown state for empty/non-string inputs', () => {
    expect(parseServiceStatus('')).toEqual({ state: 'unknown', color: 'orange', label: 'Unknown' });
    expect(parseServiceStatus(null)).toEqual({ state: 'unknown', color: 'orange', label: 'Unknown' });
    expect(parseServiceStatus(undefined)).toEqual({ state: 'unknown', color: 'orange', label: 'Unknown' });
  });
});

describe('formatBitrate', () => {
  it('returns "0 bps" for 0 or invalid inputs', () => {
    expect(formatBitrate(0)).toBe('0 bps');
    expect(formatBitrate(-10)).toBe('0 bps');
    expect(formatBitrate(null)).toBe('0 bps');
  });

  it('formats Kbps and Mbps correctly from bytes/sec', () => {
    expect(formatBitrate(12500)).toBe('100.0 Kbps'); // 12500 * 8 = 100,000 bps
    expect(formatBitrate(625000)).toBe('5.00 Mbps'); // 625000 * 8 = 5,000,000 bps
  });
});
