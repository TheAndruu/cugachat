import { describe, expect, it } from 'vitest';
import { fileName } from './util';

describe('fileName', () => {
  it('keeps ordinary titles', () => {
    expect(fileName('Crème brûlée for 6')).toBe('Crème brûlée for 6');
  });
  it('drops characters that file systems reject', () => {
    expect(fileName('TCP/IP: what\nis "it"?')).toBe('TCP IP what is it');
    expect(fileName('..hidden..')).toBe('hidden');
  });
  it('limits the length without splitting an emoji', () => {
    expect(fileName('🎉'.repeat(100))).toBe('🎉'.repeat(80));
  });
  it('falls back when nothing is left', () => {
    expect(fileName(' ?? ')).toBe('Reply');
    expect(fileName('')).toBe('Reply');
  });
});
