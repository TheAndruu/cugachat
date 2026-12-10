// TEMPORARY diagnostic for "taps land in the wrong place after rotating" in
// the iOS home-screen app. Turned on from Settings; records rotations, size
// changes and taps (where iOS says the finger was, and what it hit) so the
// log can be copied and the overlay screenshotted. Remove once diagnosed.

const KEY = 'tapDebug';
const MAX_LOG = 150;
const MAX_DOTS = 6;

export interface Dot {
  id: number;
  x: number;
  y: number;
  label: string;
}

let lastRotate = 0;
let dotSeq = 0;
let started = false;

class TapDebug {
  enabled = $state(localStorage.getItem(KEY) === '1');
  dots = $state<Dot[]>([]);
  status = $state('');
  log: string[] = [];

  setEnabled(on: boolean) {
    this.enabled = on;
    if (on) localStorage.setItem(KEY, '1');
    else localStorage.removeItem(KEY);
    if (on) start();
    else this.dots = [];
  }

  text() {
    return [`ua: ${navigator.userAgent}`, `standalone: ${matchMedia('(display-mode: standalone)').matches}`, ...this.log].join('\n');
  }
}

export const tapDebug = new TapDebug();
// For reading from Web Inspector's console: tapLog()
(window as unknown as { tapLog: () => string }).tapLog = () => tapDebug.text();

function since() {
  return lastRotate ? `r+${Math.round(performance.now() - lastRotate)}ms` : 'r+?';
}

function sizes() {
  const vv = window.visualViewport;
  const app = document.getElementById('app')?.getBoundingClientRect();
  const de = document.documentElement;
  return [
    `win ${innerWidth}x${innerHeight}`,
    `doc ${de.clientWidth}x${de.clientHeight}`,
    vv ? `vv ${Math.round(vv.width)}x${Math.round(vv.height)} @${Math.round(vv.offsetLeft)},${Math.round(vv.offsetTop)} s${vv.scale.toFixed(2)}` : 'vv -',
    app ? `app ${Math.round(app.left)},${Math.round(app.top)} ${Math.round(app.width)}x${Math.round(app.height)}` : 'app -',
    `scroll ${scrollX},${scrollY}`,
    `orient ${screen.orientation?.type ?? (window as { orientation?: number }).orientation ?? '?'}`,
  ].join(' | ');
}

function describe(el: Element | null): string {
  if (!el) return 'nothing';
  const target = el.closest('button, a, textarea, input, select, [role]') ?? el;
  const name =
    target.getAttribute('aria-label') ||
    target.getAttribute('placeholder') ||
    (target.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 24);
  const r = target.getBoundingClientRect();
  return `${target.tagName.toLowerCase()}${name ? ` "${name}"` : ''} [${Math.round(r.left)},${Math.round(r.top)} ${Math.round(r.width)}x${Math.round(r.height)}]`;
}

function add(line: string) {
  const t = (performance.now() / 1000).toFixed(2);
  tapDebug.log.push(`${t}s ${since()} ${line}`);
  if (tapDebug.log.length > MAX_LOG) tapDebug.log.shift();
}

function refresh() {
  tapDebug.status = `${since()}\n${sizes().split(' | ').join('\n')}`;
}

function start() {
  if (started) return;
  started = true;
  const on = () => tapDebug.enabled;

  const rotated = () => {
    if (!on()) return;
    lastRotate = performance.now();
    add(`ROTATE ${sizes()}`);
    // Watch the next 6 seconds closely: the bug lasts up to ~5.
    for (let ms = 100; ms <= 6000; ms += ms < 1000 ? 100 : 500) {
      setTimeout(() => {
        if (!on()) return;
        add(`  tick ${sizes()}`);
        refresh();
      }, ms);
    }
  };
  if (screen.orientation) screen.orientation.addEventListener('change', rotated);
  else window.addEventListener('orientationchange', rotated);

  window.addEventListener('resize', () => on() && (add(`resize ${sizes()}`), refresh()));
  window.visualViewport?.addEventListener('resize', () => on() && (add(`vv-resize ${sizes()}`), refresh()));
  window.visualViewport?.addEventListener('scroll', () => on() && (add(`vv-scroll ${sizes()}`), refresh()));

  // Capture phase, passive: observe only, never change what the tap does.
  window.addEventListener(
    'pointerdown',
    (e) => {
      if (!on()) return;
      const x = Math.round(e.clientX);
      const y = Math.round(e.clientY);
      const atPoint = document.elementFromPoint(e.clientX, e.clientY);
      add(`DOWN ${x},${y} target=${describe(e.target as Element)} atPoint=${describe(atPoint)} | ${sizes()}`);
      tapDebug.dots = [...tapDebug.dots, { id: ++dotSeq, x, y, label: describe(e.target as Element).split(' [')[0] }].slice(-MAX_DOTS);
      refresh();
    },
    { capture: true, passive: true },
  );
  window.addEventListener(
    'click',
    (e) => {
      if (!on()) return;
      add(`CLICK ${Math.round(e.clientX)},${Math.round(e.clientY)} target=${describe(e.target as Element)}`);
    },
    { capture: true, passive: true },
  );
  refresh();
}

if (tapDebug.enabled) start();
