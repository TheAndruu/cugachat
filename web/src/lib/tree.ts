import type { Message } from './types';

/** Messages from the root down to leafId. */
export function pathTo(messages: Message[], leafId: string): Message[] {
  const byId = new Map(messages.map((m) => [m.id, m]));
  const path: Message[] = [];
  let cur = byId.get(leafId);
  const seen = new Set<string>();
  while (cur && !seen.has(cur.id)) {
    seen.add(cur.id);
    path.push(cur);
    cur = cur.parent_id ? byId.get(cur.parent_id) : undefined;
  }
  return path.reverse();
}

/** Siblings of a message (same parent), oldest first, including itself. */
export function siblings(messages: Message[], m: Message): Message[] {
  return messages.filter((x) => x.parent_id === m.parent_id && x.role === m.role);
}

/** Follow the most recent child from id down to a leaf. */
export function deepestLeaf(messages: Message[], id: string): string {
  const latest = new Map<string, Message>();
  for (const m of messages) if (m.parent_id) latest.set(m.parent_id, m); // messages are oldest-first
  let cur = id;
  const seen = new Set<string>();
  while (latest.has(cur) && !seen.has(cur)) {
    seen.add(cur);
    cur = latest.get(cur)!.id;
  }
  return cur;
}

/** If a conversation has no stored leaf, pick the newest leaf. */
export function defaultLeaf(messages: Message[]): string {
  if (messages.length === 0) return '';
  const roots = messages.filter((m) => !m.parent_id);
  return deepestLeaf(messages, roots[roots.length - 1].id);
}

/** Split reasoning that some models emit inline as <think>…</think>. */
export function splitThink(content: string): { reasoning: string; content: string } {
  const m = content.match(/^\s*<think>([\s\S]*?)(<\/think>|$)([\s\S]*)$/);
  if (!m) return { reasoning: '', content };
  return { reasoning: m[1].trim(), content: m[3].trimStart() };
}
