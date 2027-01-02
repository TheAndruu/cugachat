// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { link, parse, router } from './router.svelte';
import LinkFixture from './test-fixtures/LinkFixture.svelte';

function click(el: HTMLElement, init: MouseEventInit = {}) {
  const event = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ...init });
  // Read defaultPrevented at the target, before the safety listener below sees it.
  let prevented = false;
  const observe = (e: Event) => {
    prevented = (e as MouseEvent).defaultPrevented;
  };
  el.addEventListener('click', observe);
  el.dispatchEvent(event);
  el.removeEventListener('click', observe);
  return { event, prevented };
}

function resetRoute() {
  history.replaceState(null, '', '/');
  router.route = parse('/');
  router.focusMessage = null;
}

describe('link attachment', () => {
  let stopNavigation: (e: Event) => void;

  beforeEach(() => {
    resetRoute();
    // Keep jsdom from trying to navigate when a click is intentionally ignored.
    stopNavigation = (e) => e.preventDefault();
    window.addEventListener('click', stopNavigation);
  });

  afterEach(() => {
    window.removeEventListener('click', stopNavigation);
    vi.restoreAllMocks();
    document.body.innerHTML = '';
  });

  it('turns same-origin anchor clicks into client-side navigation', () => {
    const a = document.createElement('a');
    a.setAttribute('href', '/settings');
    document.body.appendChild(a);
    const cleanup = link(a);

    const { prevented } = click(a);

    expect(prevented).toBe(true);
    expect(location.pathname).toBe('/settings');
    expect(router.route).toEqual({ name: 'settings' });
    cleanup();
  });

  it('removes its listener on cleanup', () => {
    const a = document.createElement('a');
    a.setAttribute('href', '/settings');
    document.body.appendChild(a);
    const cleanup = link(a);
    cleanup();

    const go = vi.spyOn(router, 'go');
    click(a);

    expect(go).not.toHaveBeenCalled();
    expect(location.pathname).toBe('/');
    expect(router.route).toEqual({ name: 'chat' });
  });

  it('ignores modified, non-primary, external, relative and already-handled clicks', () => {
    const go = vi.spyOn(router, 'go');
    for (const [href, init] of [
      ['/settings', { metaKey: true }],
      ['/settings', { ctrlKey: true }],
      ['/settings', { shiftKey: true }],
      ['/settings', { altKey: true }],
      ['/settings', { button: 1 }],
      ['https://example.com', {}],
      ['settings', {}],
      ['', {}],
    ] as const) {
      const a = document.createElement('a');
      if (href) a.setAttribute('href', href);
      document.body.appendChild(a);
      const cleanup = link(a);
      const { prevented } = click(a, init);
      expect(prevented, `${href} ${JSON.stringify(init)}`).toBe(false);
      cleanup();
      a.remove();
    }

    const a = document.createElement('a');
    a.setAttribute('href', '/settings');
    document.body.appendChild(a);
    const cleanup = link(a);
    const event = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    event.preventDefault();
    a.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);
    cleanup();

    expect(go).not.toHaveBeenCalled();
    expect(router.route).toEqual({ name: 'chat' });
  });

  it('runs the template onclick handler after navigation, as before', () => {
    const clicks: string[] = [];
    const target = document.createElement('div');
    document.body.appendChild(target);
    const app = mount(LinkFixture, { target, props: { clicks } });
    flushSync();
    const a = target.querySelector('a')!;

    click(a);

    expect(clicks).toEqual(['settings:true']);
    expect(location.pathname).toBe('/settings');
    expect(router.route).toEqual({ name: 'settings' });
    unmount(app);
  });

  it('cleans up the template attachment when the component unmounts', () => {
    const clicks: string[] = [];
    const target = document.createElement('div');
    document.body.appendChild(target);
    const app = mount(LinkFixture, { target, props: { clicks } });
    flushSync();
    const a = target.querySelector('a')!;
    unmount(app);
    document.body.appendChild(a);
    resetRoute();

    const go = vi.spyOn(router, 'go');
    click(a);

    expect(go).not.toHaveBeenCalled();
    expect(clicks).toEqual([]);
    expect(router.route).toEqual({ name: 'chat' });
  });
});
