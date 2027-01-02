// Turns a Markdown reply into short pieces of plain text to read aloud.
import { Marked, type Token, type Tokens } from 'marked';
import { siteName } from './util';

const marked = new Marked({ gfm: true });

// Short pieces start playing sooner; the first is shortest, since that's the
// one the listener waits for. The rest load while the one before plays.
const FIRST_CHARS = 120;
const CHUNK_CHARS = 350;
// A single sentence may run longer than a chunk, up to this. The server's
// limit is 4096.
const MAX_CHARS = 1000;

const MATH_RE = /\$\$([\s\S]+?)\$\$|\\\[([\s\S]+?)\\\]|\\\(([\s\S]+?)\\\)/g;
// Citations some models write as 【…】, and emoji, which voices read by name.
const CITE_RE = /【[^】]*】/g;
const EMOJI_RE = /(?:\p{Extended_Pictographic}\uFE0F|\p{Emoji_Presentation})[\u{1F3FB}-\u{1F3FF}\uFE0F\u200D]*/gu;

const ENTITIES: Record<string, string> = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", '#39': "'", nbsp: ' ' };
const decode = (s: string) => s.replace(/&(amp|lt|gt|quot|apos|#39|nbsp);/g, (_, e: string) => ENTITIES[e]);

function inline(tokens: Token[] | undefined): string {
  return (tokens ?? [])
    .map((t): string => {
      switch (t.type) {
        case 'link': {
          const text = inline(t.tokens);
          if (/^\W*\d+\W*$/.test(text)) return ''; // a numbered citation
          return /^(https?:\/\/|www\.)/i.test(text) ? siteName(t.href) : text;
        }
        case 'br':
          return ' ';
        case 'image':
        case 'html':
        case 'checkbox':
          return '';
        case 'codespan':
          return t.text;
        default:
          return 'tokens' in t && t.tokens ? inline(t.tokens) : decode('text' in t ? String(t.text) : '');
      }
    })
    .join('');
}

// End every block with punctuation so the voice pauses there.
function sentence(s: string): string {
  s = s.replace(EMOJI_RE, '').replace(/\s+/g, ' ').trim();
  if (!/[\p{L}\p{N}]/u.test(s)) return '';
  return /[.!?:;,…。！？]["'”’)\]]*$/.test(s) ? s : s + '.';
}

function blocks(tokens: Token[]): string[] {
  return tokens.flatMap((t): string[] => {
    switch (t.type) {
      case 'code': {
        const code = t as Tokens.Code;
        if ((code.lang || '').trim().split(/\s+/)[0] === 'chart') return [];
        return ['Code omitted.'];
      }
      case 'list': {
        const list = t as Tokens.List;
        return list.items.flatMap((item, i) => {
          const parts = blocks(item.tokens);
          if (list.ordered && parts.length) parts[0] = `${Number(list.start || 1) + i}. ${parts[0]}`;
          return parts;
        });
      }
      case 'table': {
        const table = t as Tokens.Table;
        return [table.header, ...table.rows].map((row) =>
          sentence(
            row
              .map((c) => inline(c.tokens).trim())
              .filter(Boolean)
              .join(', '),
          ),
        );
      }
      case 'blockquote':
        return blocks(t.tokens ?? []);
      case 'html':
        return [sentence(decode(String(t.text).replace(/<[^>]*>/g, ' ')))];
      case 'space':
      case 'hr':
      case 'def':
        return [];
      default:
        return [sentence(inline([t]))];
    }
  }).filter(Boolean);
}

/** The reply as plain text, one entry per paragraph, heading, list item or table row. */
export function speakable(md: string): string[] {
  const src = md.replace(CITE_RE, '').replace(MATH_RE, (_, d1, d2, inl) => {
    const tex = String(d1 ?? d2 ?? inl).trim();
    // Simple math reads fine as is; LaTeX commands don't.
    return /^[\w\s+=.,%-]+$/.test(tex) && !tex.includes('_') ? tex : ' (formula) ';
  });
  return blocks(marked.lexer(src));
}

function sentences(text: string): string[] {
  // Missing in Firefox before 125.
  if (typeof Intl.Segmenter === 'undefined') return text.match(/.+?(?:[.!?]+(?=\s)|$)\s*/g) ?? [text];
  return Array.from(new Intl.Segmenter(undefined, { granularity: 'sentence' }).segment(text), (s) => s.segment);
}

// Break up a run-on "sentence" at spaces, or anywhere if it has none.
function split(s: string): string[] {
  const out: string[] = [];
  while (s.length > MAX_CHARS) {
    const space = s.lastIndexOf(' ', MAX_CHARS);
    const at = space > 0 ? space : MAX_CHARS;
    out.push(s.slice(0, at));
    s = s.slice(at);
  }
  return [...out, s];
}

/** The reply in pieces to synthesize and play one after another. */
export function speechChunks(md: string): string[] {
  const out: string[] = [];
  let cur = '';
  const flush = () => {
    if (cur.trim()) out.push(cur.trim());
    cur = '';
  };
  for (const block of speakable(md)) {
    for (const s of sentences(block).flatMap(split)) {
      if (cur && cur.length + s.length > (out.length ? CHUNK_CHARS : FIRST_CHARS)) flush();
      cur += s;
    }
    cur += ' ';
  }
  flush();
  return out;
}
