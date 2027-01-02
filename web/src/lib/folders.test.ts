// @vitest-environment jsdom
import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('./app.svelte', async () => {
  const { mockApp } = await import('./test-fixtures/mockApp.svelte');
  return { app: mockApp };
});

import Folders from '../routes/Folders.svelte';
import { mockApp } from './test-fixtures/mockApp.svelte';

describe('Folders folder stats', () => {
  beforeEach(() => {
    mockApp.folders = [
      { id: 1, name: 'Work', sort_order: 0 },
      { id: 2, name: 'Archive', sort_order: 1 },
    ];
    mockApp.conversations = [
      { folder_id: 1, updated_at: Date.UTC(2026, 0, 5) },
      { folder_id: 1, updated_at: Date.UTC(2026, 0, 8) },
      { folder_id: null, updated_at: Date.UTC(2026, 0, 9) },
    ];
  });

  afterEach(() => {
    document.body.innerHTML = '';
  });

  it('updates folder rows when the app conversations change', () => {
    const target = document.createElement('div');
    document.body.appendChild(target);
    const app = mount(Folders, { target });
    flushSync();

    const rows = () =>
      [...target.querySelectorAll('li')].map((li) => li.textContent?.replace(/\s+/g, ' ').trim());
    expect(rows()[0]).toContain('Work');
    expect(rows()[0]).toMatch(/2 chats ·/);
    expect(rows()[1]).toContain('Archive');
    expect(rows()[1]).toContain('Empty');

    mockApp.conversations.push({ folder_id: 2, updated_at: Date.UTC(2026, 0, 10) });
    flushSync();

    expect(rows()[0]).toMatch(/2 chats ·/);
    expect(rows()[1]).toMatch(/1 chat ·/);
    expect(rows()[1]).not.toContain('Empty');

    unmount(app);
  });
});
