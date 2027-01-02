// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRawSnippet, flushSync, mount, unmount } from 'svelte';
import Sheet from '../components/Sheet.svelte';
import { nearEnd, portal } from './attachments';

class FakeIntersectionObserver {
  static instances: FakeIntersectionObserver[] = [];
  callback: IntersectionObserverCallback;
  observed: Element[] = [];
  disconnected = false;

  constructor(callback: IntersectionObserverCallback) {
    this.callback = callback;
    FakeIntersectionObserver.instances.push(this);
  }
  observe(el: Element) {
    this.observed.push(el);
  }
  unobserve() {}
  disconnect() {
    this.disconnected = true;
  }
  trigger(isIntersecting: boolean) {
    this.callback(
      this.observed.map((target) => ({ target, isIntersecting }) as IntersectionObserverEntry),
      this as unknown as IntersectionObserver,
    );
  }
}

describe('portal attachment', () => {
  afterEach(() => {
    document.body.innerHTML = '';
  });

  it('moves the node to the end of <body> and removes it on cleanup', () => {
    const container = document.createElement('div');
    const node = document.createElement('div');
    container.appendChild(node);
    document.body.appendChild(container);

    const cleanup = portal(node);
    expect(node.parentElement).toBe(document.body);

    cleanup();
    expect(node.isConnected).toBe(false);
  });

  it('portals a Sheet to <body> and cleans it up when closed or unmounted', () => {
    const target = document.createElement('div');
    document.body.appendChild(target);
    const children = createRawSnippet(() => ({ render: () => '<p>Body</p>' }));
    const app = mount(Sheet, { target, props: { open: true, title: 'Test', children } });
    flushSync();

    const root = document.querySelector<HTMLElement>('[role="presentation"]')!;
    expect(root).not.toBeNull();
    expect(root.parentElement).toBe(document.body);

    root.querySelector<HTMLButtonElement>('button[aria-label="Close"]')!.click();
    flushSync();
    expect(document.querySelector('[role="presentation"]')).toBeNull();

    unmount(app);
  });

  it('removes a still-open Sheet from the document on unmount', () => {
    const target = document.createElement('div');
    document.body.appendChild(target);
    const children = createRawSnippet(() => ({ render: () => '<p>Body</p>' }));
    const app = mount(Sheet, { target, props: { open: true, children } });
    flushSync();
    expect(document.querySelector('[role="presentation"]')?.parentElement).toBe(document.body);

    unmount(app);
    expect(document.querySelector('[role="presentation"]')).toBeNull();
  });
});

describe('nearEnd attachment', () => {
  beforeEach(() => {
    FakeIntersectionObserver.instances = [];
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('observes the node, calls the callback when it intersects, and disconnects on cleanup', () => {
    const node = document.createElement('div');
    const onNear = vi.fn();
    const cleanup = nearEnd(onNear)(node);

    expect(FakeIntersectionObserver.instances).toHaveLength(1);
    const observer = FakeIntersectionObserver.instances[0];
    expect(observer.observed).toEqual([node]);
    expect(onNear).not.toHaveBeenCalled();

    observer.trigger(false);
    expect(onNear).not.toHaveBeenCalled();
    observer.trigger(true);
    expect(onNear).toHaveBeenCalledTimes(1);
    observer.trigger(true);
    expect(onNear).toHaveBeenCalledTimes(2);

    cleanup();
    expect(observer.disconnected).toBe(true);
  });
});
