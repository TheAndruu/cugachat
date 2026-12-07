import { describe, expect, it } from 'vitest';
import { filenameFor, formatSeconds, micBlockedMessage, pickMimeType } from './recorder';

describe('pickMimeType', () => {
  it('prefers WebM/Opus', () => {
    expect(pickMimeType(() => true)).toBe('audio/webm;codecs=opus');
  });
  it('falls back to MP4 on Safari', () => {
    expect(pickMimeType((t) => t === 'audio/mp4')).toBe('audio/mp4');
  });
  it('returns empty when nothing is supported (browser default)', () => {
    expect(pickMimeType(() => false)).toBe('');
  });
});

describe('filenameFor', () => {
  it('maps mime types to extensions', () => {
    expect(filenameFor('audio/webm;codecs=opus')).toBe('recording.webm');
    expect(filenameFor('audio/mp4')).toBe('recording.m4a');
    expect(filenameFor('audio/ogg; codecs=opus')).toBe('recording.ogg');
    expect(filenameFor('')).toBe('recording.webm');
  });
});

describe('formatSeconds', () => {
  it('formats m:ss', () => {
    expect(formatSeconds(0)).toBe('0:00');
    expect(formatSeconds(65.4)).toBe('1:05');
  });
});

describe('micBlockedMessage', () => {
  it('tells an installed app to reopen, a browser tab to check settings', () => {
    expect(micBlockedMessage(true)).toMatch(/reopen the app/);
    expect(micBlockedMessage(false)).toMatch(/browser settings/);
  });
});
