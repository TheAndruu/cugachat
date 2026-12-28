import { api, ApiError, setAuthHandlers } from './api';
import { SvelteSet } from 'svelte/reactivity';
import { router } from './router.svelte';
import type { Config, Conversation, Folder, User, UserModel } from './types';
import { errorText } from './util';

export interface Toast {
  id: number;
  text: string;
  kind: 'info' | 'error';
}

type Theme = 'system' | 'light' | 'dark';
const media = window.matchMedia('(prefers-color-scheme: dark)');
// Same rule as the `wide` variant in app.css: room for the permanent sidebar.
const WIDE_QUERY = '(min-width: 48rem) and (min-height: 30rem)';

export function applyTheme(theme: Theme) {
  const dark = theme === 'dark' || (theme === 'system' && media.matches);
  document.documentElement.classList.toggle('dark', dark);
  document.documentElement.classList.toggle('light', !dark);
  localStorage.setItem('theme', theme);
}

// The page itself never scrolls: #app is a fixed box that scrolls inside.
// But the iOS home-screen app, rotating back to portrait, can leave the page
// scrolled by the status bar's height (59px): it sizes the window to the
// full screen, shrinks it, and keeps the difference as a scroll. iOS still
// draws the fixed shell in place but hit-tests it as if scrolled, so every
// tap lands on whatever is 59px below the finger (the header can't be tapped
// at all) until something scrolls the page back. Confirmed on an iPhone,
// 2026-12-09. So put the page back at the top whenever it scrolls, except
// while the keyboard is open: then iOS scrolls on purpose to keep the
// focused field above the keyboard (the visual viewport is shorter than the
// layout viewport only then).
function unstickPageScroll() {
  const vv = window.visualViewport;
  let queued = false;
  const check = () => {
    queued = false;
    if (!window.scrollX && !window.scrollY) return;
    const keyboardOpen = !!vv && vv.height < document.documentElement.clientHeight - 1;
    if (!keyboardOpen) window.scrollTo(0, 0);
  };
  const queue = () => {
    if (queued) return;
    queued = true;
    requestAnimationFrame(check);
  };
  window.addEventListener('scroll', queue, { passive: true });
  vv?.addEventListener('scroll', queue);
  vv?.addEventListener('resize', queue);
}

class AppState {
  user = $state<User | null>(null);
  models = $state<UserModel[]>([]);
  folders = $state<Folder[]>([]);
  conversations = $state<Conversation[]>([]);
  /** Chats renamed, pinned or moved this session: the sidebar keeps listing them. */
  changedChats = new SvelteSet<string>();
  config = $state<Config | null>(null);
  booted = $state(false);
  sidebarOpen = $state(false);
  /** Live Wire stories added since the user last opened it. */
  liveUnread = $state(0);
  /** Text for the next new chat's message box. */
  draft = $state('');
  toasts = $state<Toast[]>([]);
  private toastId = 0;

  constructor() {
    applyTheme((localStorage.getItem('theme') as Theme) || 'system');
    media.addEventListener('change', () => applyTheme(this.user?.settings.theme ?? 'system'));
    // The drawer is hidden, not closed, on a wide screen; close it so it
    // doesn't pop back up when the screen narrows again.
    window.matchMedia(WIDE_QUERY).addEventListener('change', (e) => {
      if (e.matches) this.sidebarOpen = false;
    });
    // Turning the device closes the drawer: on a phone on its side it would
    // cover most of the short screen. The menu button opens it again. A real
    // rotation event, not an orientation media query: that one also flips
    // when a keyboard shrinks a short phone's screen, closing the drawer
    // mid-search. screen.orientation needs iOS 16.4+; older browsers get
    // orientationchange.
    const closeDrawer = () => (this.sidebarOpen = false);
    if (screen.orientation) screen.orientation.addEventListener('change', closeDrawer);
    else window.addEventListener('orientationchange', closeDrawer);
    unstickPageScroll();
    // Stories arrive every hour or two at most, so checking now and then
    // while the app is in view is enough.
    const checkLive = () => document.visibilityState === 'visible' && this.refreshLive();
    document.addEventListener('visibilitychange', checkLive);
    setInterval(checkLive, 5 * 60_000);
    setAuthHandlers(
      () => {
        this.user = null;
        router.go('/login', { replace: true });
      },
      () => router.go('/password', { replace: true }),
    );
  }

  get isAdmin() {
    return this.user?.role === 'admin';
  }

  async boot() {
    try {
      const setup = await api.get<{ needed: boolean }>('/api/setup');
      if (setup.needed) {
        router.go('/setup', { replace: true });
        return;
      }
      await this.loadBootstrap();
      if (this.user?.must_change_password) {
        router.go('/password', { replace: true });
        return;
      }
      if (['login', 'setup', 'password'].includes(router.route.name)) router.go('/', { replace: true });
      await this.refreshConversations();
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) {
        if (router.route.name !== 'login') router.go('/login', { replace: true });
      } else {
        this.toast(e instanceof Error ? e.message : 'Failed to load', 'error');
      }
    } finally {
      this.booted = true;
    }
  }

  async loadBootstrap() {
    const b = await api.get<{ user: User; models: UserModel[]; folders: Folder[]; live_unread: number; config: Config }>('/api/bootstrap');
    this.user = b.user;
    this.models = b.models;
    this.folders = b.folders;
    this.config = b.config;
    this.liveUnread = b.live_unread;
    applyTheme(b.user.settings.theme);
  }

  async afterSignIn() {
    await this.loadBootstrap();
    if (this.user?.must_change_password) {
      router.go('/password', { replace: true });
      return;
    }
    router.go('/', { replace: true });
    await this.refreshConversations();
  }

  async signOut() {
    await api.post('/api/logout').catch(() => {});
    this.user = null;
    this.conversations = [];
    this.folders = [];
    this.changedChats.clear();
    this.liveUnread = 0;
    this.draft = '';
    router.go('/login', { replace: true });
  }

  async refreshConversations() {
    this.conversations = await api.get<Conversation[]>('/api/conversations');
  }

  async refreshFolders() {
    this.folders = await api.get<Folder[]>('/api/folders');
  }

  async refreshLive() {
    if (!this.user || !this.config?.live_enabled) return;
    try {
      this.liveUnread = (await api.get<{ unread: number }>('/api/live/unread')).unread;
    } catch {
      // Just a count of new stories: try again next time.
    }
  }

  upsertConversation(c: Conversation) {
    const i = this.conversations.findIndex((x) => x.id === c.id);
    if (i >= 0) this.conversations[i] = c;
    else this.conversations = [c, ...this.conversations];
  }

  /** The model to use: conversation's, else user default, else admin default, else first. */
  pickModel(preferred?: number | null): number | null {
    const ok = (id?: number | null) => !!id && this.models.some((m) => m.id === id);
    if (ok(preferred)) return preferred!;
    if (ok(this.user?.settings.default_model_id)) return this.user!.settings.default_model_id;
    if (ok(this.config?.default_model_id)) return this.config!.default_model_id;
    return this.models[0]?.id ?? null;
  }

  toast(text: string, kind: Toast['kind'] = 'info') {
    const id = ++this.toastId;
    this.toasts = [...this.toasts, { id, text, kind }];
    setTimeout(() => (this.toasts = this.toasts.filter((t) => t.id !== id)), kind === 'error' ? 6000 : 3000);
  }

  error(e: unknown) {
    this.toast(errorText(e), 'error');
  }
}

export const app = new AppState();
