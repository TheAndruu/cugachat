import { describe, expect, it } from 'vitest';
import { speakable, speechChunks } from './speech';

describe('speakable', () => {
  it('drops Markdown syntax', () => {
    expect(speakable('# Title\n\nSome **bold**, *italic* and `code` text.')).toEqual(['Title.', 'Some bold, italic and code text.']);
    expect(speakable('> quoted\n\n---\n\nTom &amp; Jerry')).toEqual(['quoted.', 'Tom & Jerry.']);
  });
  it('reads lists item by item', () => {
    expect(speakable('- one\n- two\n  - nested')).toEqual(['one.', 'two.', 'nested.']);
    expect(speakable('3. three\n4. four')).toEqual(['3. three.', '4. four.']);
    expect(speakable('- [x] done')).toEqual(['done.']);
  });
  it('reads link text, not addresses or citations', () => {
    expect(speakable('See [the docs](https://example.com/a/b).')).toEqual(['See the docs.']);
    expect(speakable('Go to https://www.example.com/a?b=c now')).toEqual(['Go to example.com now.']);
    expect(speakable('It is so [1](https://example.com)【https://example.com】')).toEqual(['It is so.']);
    expect(speakable('![a chart](https://example.com/x.png)')).toEqual([]);
  });
  it('skips code blocks and complex math', () => {
    expect(speakable('Run:\n\n```sh\nrm x\n```')).toEqual(['Run:', 'Code omitted.']);
    expect(speakable('So \\(x = 2\\) and $$\\frac{a}{b}$$')).toEqual(['So x = 2 and (formula).']);
  });
  it('omits chart blocks without saying "Code omitted"', () => {
    const md = 'Here is the trend:\n\n```chart\n{"type":"bar","labels":["Q1"],"series":[{"values":[3]}]}\n```\n\nIt rises.';
    expect(speakable(md)).toEqual(['Here is the trend:', 'It rises.']);
  });
  it('reads tables by row', () => {
    expect(speakable('| A | B |\n|---|---|\n| 1 | **2** |')).toEqual(['A, B.', '1, 2.']);
  });
  it('drops emoji but keeps digits and symbols', () => {
    expect(speakable('Great 🎉👍🏽 ❤️ 5 * 3 © 2026')).toEqual(['Great 5 * 3 © 2026.']);
    expect(speakable('🎉')).toEqual([]);
  });
});

describe('speechChunks', () => {
  it('is empty when there is nothing to say', () => {
    expect(speechChunks('')).toEqual([]);
    expect(speechChunks('---')).toEqual([]);
  });
  it('splits at sentences, with a short first piece, and loses nothing', () => {
    const md = Array.from({ length: 40 }, (_, i) => `This is sentence number ${i} of the long reply.`).join(' ');
    const chunks = speechChunks(md);
    expect(chunks.length).toBeGreaterThan(3);
    expect(chunks[0].length).toBeLessThanOrEqual(120);
    for (const c of chunks) {
      expect(c.length).toBeLessThanOrEqual(350);
      expect(c.endsWith('.')).toBe(true);
    }
    expect(chunks.join(' ')).toBe(md);
  });
  it('breaks up a run-on sentence', () => {
    for (const run of ['word '.repeat(700), 'x'.repeat(3500)]) {
      const chunks = speechChunks(run);
      expect(Math.max(...chunks.map((c) => c.length))).toBeLessThanOrEqual(1001);
      expect(chunks.join('').replace(/[\s.]/g, '')).toBe(run.replace(/\s/g, ''));
    }
  });
});
