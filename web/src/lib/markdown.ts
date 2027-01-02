import { Marked, type Tokens } from 'marked';
import DOMPurify from 'dompurify';
import { MAX_CHARTS, parseChart, type ChartSpec } from './chart';
import { siteName } from './util';

// Heavy renderers load on first use so the initial bundle stays small on phones.
type Hljs = typeof import('highlight.js/lib/common').default;
type Katex = typeof import('katex').default;
let hljs: Hljs | null = null;
let katex: Katex | null = null;
let hljsLoading: Promise<void> | null = null;
let katexLoading: Promise<void> | null = null;

export function loadHighlighter(): Promise<void> {
  hljsLoading ??= import('highlight.js/lib/common').then((m) => {
    hljs = m.default;
  });
  return hljsLoading;
}

export function loadKatex(): Promise<void> {
  katexLoading ??= Promise.all([import('katex'), import('katex/dist/katex.min.css')]).then(([m]) => {
    katex = m.default;
  });
  return katexLoading;
}

export const isHighlighterLoaded = () => hljs !== null;
export const isKatexLoaded = () => katex !== null;
export function highlightElement(el: HTMLElement) {
  hljs?.highlightElement(el);
}

function escapeHtml(s: string) {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

// Chart specs are collected during a synchronous marked.parse call, then handed
// back to Markdown.svelte to mount a ChartBlock into each placeholder. Null
// while streaming, so an incomplete fence stays a normal code block.
let chartSink: ChartSpec[] | null = null;

function codeBlock(token: Tokens.Code): string {
  const lang = (token.lang || '').trim().split(/\s+/)[0].replace(/[^\w+#.-]/g, '');
  const cls = lang ? ` class="language-${lang}"` : '';
  return (
    `<div class="codeblock"><div class="codebar"><span>${escapeHtml(lang || 'text')}</span>` +
    `<button type="button" data-copy>Copy</button></div><pre><code${cls}>${escapeHtml(token.text)}</code></pre></div>`
  );
}

const marked = new Marked({ gfm: true, breaks: false });
marked.use({
  renderer: {
    code(token: Tokens.Code) {
      const lang = (token.lang || '').trim().split(/\s+/)[0];
      if (lang === 'chart' && chartSink && chartSink.length < MAX_CHARTS) {
        const spec = parseChart(token.text);
        if (spec) {
          const index = chartSink.push(spec) - 1;
          return `<div class="chart-slot" data-chart="${index}"></div>`;
        }
      }
      return codeBlock(token);
    },
  },
});

// Math is pulled out before Markdown parsing so `_` and `*` inside formulas
// aren't mangled, then rendered (or shown raw until KaTeX loads).
const MATH_RE = /\$\$([\s\S]+?)\$\$|\\\[([\s\S]+?)\\\]|\\\(([\s\S]+?)\\\)/g;

export function hasMath(md: string) {
  MATH_RE.lastIndex = 0;
  return MATH_RE.test(md);
}

function renderMath(tex: string, display: boolean): string {
  if (!katex) return `<code>${escapeHtml(display ? `$$${tex}$$` : `\\(${tex}\\)`)}</code>`;
  try {
    return katex.renderToString(tex, { displayMode: display, throwOnError: false, output: 'html' });
  } catch {
    return `<code>${escapeHtml(tex)}</code>`;
  }
}

DOMPurify.addHook('afterSanitizeAttributes', (node) => {
  if (node.tagName === 'A') {
    node.setAttribute('target', '_blank');
    node.setAttribute('rel', 'noopener noreferrer nofollow');
  }
});
// External images are blocked by CSP (no tracking pixels); show them as links.
DOMPurify.addHook('uponSanitizeElement', (node, data) => {
  if (data.tagName === 'img' && node instanceof Element) {
    const src = node.getAttribute('src') || '';
    if (!src.startsWith('/') && !src.startsWith('data:')) {
      const a = node.ownerDocument.createElement('a');
      a.setAttribute('href', src);
      a.textContent = node.getAttribute('alt') || src;
      node.replaceWith(a);
    }
  }
});

// Wide tables scroll sideways inside a wrapper (see .table-scroll in app.css).
// Done here rather than in the Markdown renderer so raw-HTML tables get it too.
DOMPurify.addHook('afterSanitizeElements', (node) => {
  if (node.nodeName !== 'TABLE' || !(node instanceof Element)) return;
  const parent = node.parentElement;
  if (parent?.classList.contains('table-scroll')) return;
  const wrap = node.ownerDocument.createElement('div');
  wrap.className = 'table-scroll';
  node.replaceWith(wrap);
  wrap.appendChild(node);
});

// Some models (e.g. gpt-oss) cite as 【https://…】; turn those into links.
const BRACKET_CITE_RE = /【\s*(https?:\/\/[^\s】]+)\s*】/g;

export interface RenderedMarkdown {
  html: string;
  charts: ChartSpec[];
}

export function renderMarkdown(md: string, opts: { streaming?: boolean } = {}): RenderedMarkdown {
  const math: string[] = [];
  const charts: ChartSpec[] = [];
  md = md.replace(BRACKET_CITE_RE, (_, url) => ` [${siteName(url) || 'source'}](${url})`);
  const src = md.replace(MATH_RE, (_, d1, d2, inl) => {
    math.push(renderMath(d1 ?? d2 ?? inl, inl === undefined));
    return `\u0000MATH${math.length - 1}\u0000`;
  });
  chartSink = opts.streaming ? null : charts;
  let html: string;
  try {
    html = marked.parse(src, { async: false }) as string;
  } finally {
    chartSink = null;
  }
  html = html.replace(/\u0000MATH(\d+)\u0000/g, (_, i) => math[Number(i)]);
  return {
    html: DOMPurify.sanitize(html, { ADD_ATTR: ['target'], FORBID_TAGS: ['style', 'form', 'input'] }),
    charts,
  };
}
