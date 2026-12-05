import { describe, expect, it } from 'vitest';
import { deepestLeaf, defaultLeaf, pathTo, siblings, splitThink } from './tree';
import type { Message } from './types';

function msg(id: string, parent: string | null, role: 'user' | 'assistant'): Message {
  return {
    id,
    parent_id: parent,
    role,
    conversation_id: 'c',
    content: id,
    tool_steps: [],
    status: 'done',
    web_search: false,
    created_at: 0,
    attachments: [],
  };
}

// u1 → a1 → u2 → a2
//    ↘ a1b
const msgs = [msg('u1', null, 'user'), msg('a1', 'u1', 'assistant'), msg('u2', 'a1', 'user'), msg('a2', 'u2', 'assistant'), msg('a1b', 'u1', 'assistant')];

describe('tree', () => {
  it('builds the path to a leaf', () => {
    expect(pathTo(msgs, 'a2').map((m) => m.id)).toEqual(['u1', 'a1', 'u2', 'a2']);
    expect(pathTo(msgs, 'a1b').map((m) => m.id)).toEqual(['u1', 'a1b']);
  });
  it('finds siblings', () => {
    expect(siblings(msgs, msgs[1]).map((m) => m.id)).toEqual(['a1', 'a1b']);
    expect(siblings(msgs, msgs[0]).map((m) => m.id)).toEqual(['u1']);
  });
  it('follows the newest descendants', () => {
    expect(deepestLeaf(msgs, 'a1')).toBe('a2');
    expect(defaultLeaf(msgs)).toBe('a1b');
    expect(defaultLeaf([])).toBe('');
  });
  it('splits inline think blocks', () => {
    expect(splitThink('<think>hmm</think>\nAnswer')).toEqual({ reasoning: 'hmm', content: 'Answer' });
    expect(splitThink('<think>still going')).toEqual({ reasoning: 'still going', content: '' });
    expect(splitThink('plain')).toEqual({ reasoning: '', content: 'plain' });
  });
});
