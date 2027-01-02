// A minimal history-API router.

export type Route =
  | { name: 'chat'; id?: string }
  | { name: 'login' }
  | { name: 'setup' }
  | { name: 'password' }
  | { name: 'settings' }
  | { name: 'trash' }
  | { name: 'live' }
  | { name: 'folders' }
  | { name: 'folder'; id: number }
  | { name: 'admin'; tab: string }
  | { name: 'notfound' };

export function parse(path: string): Route {
  const p = path.replace(/\/+$/, '') || '/';
  if (p === '/') return { name: 'chat' };
  let m = p.match(/^\/c\/([a-z0-9]+)$/);
  if (m) return { name: 'chat', id: m[1] };
  if (p === '/login') return { name: 'login' };
  if (p === '/setup') return { name: 'setup' };
  if (p === '/password') return { name: 'password' };
  if (p === '/settings') return { name: 'settings' };
  if (p === '/trash') return { name: 'trash' };
  if (p === '/live') return { name: 'live' };
  if (p === '/folders') return { name: 'folders' };
  m = p.match(/^\/folders\/(\d+)$/);
  if (m) return { name: 'folder', id: Number(m[1]) };
  m = p.match(/^\/admin(?:\/([a-z]+))?$/);
  if (m) return { name: 'admin', tab: m[1] || 'users' };
  return { name: 'notfound' };
}

class Router {
  route = $state<Route>(parse(location.pathname));
  /** A message to scroll to after navigating (from search results). */
  focusMessage = $state<string | null>(null);
  /** Conversation whose composer to focus after navigating (e.g. right after forking). */
  focusComposer = $state<string | null>(null);

  constructor() {
    window.addEventListener('popstate', () => {
      this.route = parse(location.pathname);
    });
  }

  go(path: string, opts: { replace?: boolean } = {}) {
    if (path === location.pathname) return;
    if (opts.replace) history.replaceState(null, '', path);
    else history.pushState(null, '', path);
    this.route = parse(path);
  }
}

export const router = new Router();

/** Svelte attachment: turn same-origin <a href> clicks into client-side navigation. */
export function link(node: HTMLElement) {
  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const href = node.getAttribute('href');
    if (!href || !href.startsWith('/')) return;
    e.preventDefault();
    router.go(href);
  };
  node.addEventListener('click', onClick);
  return () => node.removeEventListener('click', onClick);
}
