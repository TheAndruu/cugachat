import { describe, expect, it } from 'vitest';
import { fileName, isIOS, priceLabel, siteName, soon, timeAgo } from './util';

describe('isIOS', () => {
  const mac = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15';
  it('is true on iPhones and iPads, including iPads that say they are Macs', () => {
    expect(isIOS({ userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X)', maxTouchPoints: 5 })).toBe(true);
    expect(isIOS({ userAgent: mac, maxTouchPoints: 5 })).toBe(true);
  });
  it('is false on Macs and Android', () => {
    expect(isIOS({ userAgent: mac, maxTouchPoints: 0 })).toBe(false);
    expect(isIOS({ userAgent: 'Mozilla/5.0 (Linux; Android 16)', maxTouchPoints: 5 })).toBe(false);
  });
});

describe('priceLabel', () => {
  it('shows both prices, or nothing when there are none', () => {
    expect(priceLabel({ input_cents_per_mtok: 10, output_cents_per_mtok: 250 })).toBe('$0.1 in · $2.50 out per 1M tokens');
    expect(priceLabel({ input_cents_per_mtok: 0, output_cents_per_mtok: 0 })).toBe('');
  });
});

describe('fileName', () => {
  it('keeps ordinary titles', () => {
    expect(fileName('Crème brûlée for 6')).toBe('Crème brûlée for 6');
  });
  it('drops characters that file systems reject', () => {
    expect(fileName('TCP/IP: what\nis "it"?')).toBe('TCP IP what is it');
    expect(fileName('..hidden..')).toBe('hidden');
  });
  it('fits the 255-byte limit on file names, even when all emoji', () => {
    const name = fileName('🎉'.repeat(100));
    expect(name).toBe('🎉'.repeat(60));
    expect(new TextEncoder().encode(name + '.md').length).toBeLessThanOrEqual(255);
  });
  it('falls back when nothing is left', () => {
    expect(fileName(' ?? ')).toBe('Reply');
    expect(fileName('')).toBe('Reply');
  });
});

describe('timeAgo and soon', () => {
  const now = new Date(2026, 11, 24, 22, 30).getTime();
  const min = 60_000;
  it('says how long ago', () => {
    expect(timeAgo(now + 5 * min, now)).toBe('just now');
    expect(timeAgo(now - 59 * min, now)).toBe('59 min ago');
    expect(timeAgo(now - 60 * min, now)).toBe('1 hour ago');
    expect(timeAgo(now - 23 * 60 * min, now)).toBe('23 hours ago');
    expect(timeAgo(now - 50 * 60 * min, now)).toBe('2 days ago');
  });
  it('names the day when it is not today', () => {
    expect(soon(now + 30 * min, now)).toMatch(/^at 11:00/);
    expect(soon(new Date(2026, 11, 25, 6).getTime(), now)).toMatch(/^tomorrow at 6:00/);
    expect(soon(new Date(2026, 11, 26, 6).getTime(), now)).toMatch(/^Saturday at 6:00/);
  });
});

describe('siteName', () => {
  it('is the host without www, or nothing', () => {
    expect(siteName('https://www.nypost.com/feed/')).toBe('nypost.com');
    expect(siteName('not a url')).toBe('');
  });
});
