import { api } from './api';
import { speechChunks } from './speech';

type Clip = (signal: AbortSignal) => Promise<Blob>;

// A few samples of silence, to play during the tap (see Speaker.play).
function silence(): Blob {
  const samples = 80;
  const v = new DataView(new ArrayBuffer(44 + samples * 2));
  const text = (at: number, s: string) => [...s].forEach((c, i) => v.setUint8(at + i, c.charCodeAt(0)));
  text(0, 'RIFF');
  v.setUint32(4, 36 + samples * 2, true);
  text(8, 'WAVEfmt ');
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true); // PCM
  v.setUint16(22, 1, true); // mono
  v.setUint32(24, 8000, true);
  v.setUint32(28, 16000, true);
  v.setUint16(32, 2, true);
  v.setUint16(34, 16, true);
  text(36, 'data');
  v.setUint32(40, samples * 2, true);
  return new Blob([v.buffer], { type: 'audio/wav' });
}

// Reads replies aloud, one at a time across the whole app.
class Speaker {
  /** What is being read (a message id), or null. */
  activeId = $state<string | null>(null);
  /** Waiting for audio rather than playing it. */
  loading = $state(false);
  private audio: HTMLAudioElement | null = null;
  private run: AbortController | null = null;

  /** Read a Markdown reply aloud. Call it directly from a click. */
  read(id: string, markdown: string): Promise<void> {
    const chunks = speechChunks(markdown);
    if (!chunks.length) return Promise.reject(new Error('There is nothing to read aloud in this reply.'));
    return this.play(
      id,
      chunks.map((text) => (signal) => api.audio('/api/tts/speak', { text }, signal)),
    );
  }

  /**
   * Play clips back to back, loading each while the one before it plays.
   * Resolves when they finish or are stopped. Call it directly from a click:
   * iOS only lets an audio element play later, once the clip has loaded, if
   * it already started playing during the tap.
   */
  async play(id: string, clips: Clip[]): Promise<void> {
    this.stop();
    const run = (this.run = new AbortController());
    const { signal } = run;
    this.activeId = id;
    this.loading = true;
    const audio = (this.audio ??= new Audio());
    const unlock = URL.createObjectURL(silence());
    audio.src = unlock;
    audio.play().catch(() => {});
    try {
      let next: Promise<Blob> | null = clips[0](signal);
      for (let i = 0; next; i++) {
        const blob: Blob = await next;
        if (signal.aborted) return;
        next = clips[i + 1]?.(signal) ?? null;
        next?.catch(() => {}); // reported when its turn comes
        this.loading = false;
        await this.playBlob(audio, blob, signal);
        if (signal.aborted) return;
        this.loading = true;
      }
    } catch (e) {
      if (!signal.aborted) throw e;
    } finally {
      URL.revokeObjectURL(unlock);
      if (this.run === run) this.stop();
    }
  }

  stop() {
    this.run?.abort();
    this.run = null;
    this.audio?.pause();
    this.activeId = null;
    this.loading = false;
  }

  private playBlob(audio: HTMLAudioElement, blob: Blob, signal: AbortSignal): Promise<void> {
    const url = URL.createObjectURL(blob);
    const done = new AbortController(); // removes the listeners
    return new Promise<void>((resolve, reject) => {
      const on = { signal: done.signal };
      signal.addEventListener('abort', () => resolve(), on);
      // Checked because a late event from the previous clip can arrive here.
      audio.addEventListener('ended', () => audio.ended && resolve(), on);
      audio.addEventListener('error', () => reject(new Error("This browser couldn't play the audio.")), on);
      audio.src = url;
      audio.play().catch((e) => {
        if (e instanceof DOMException && e.name === 'NotAllowedError') reject(new Error('The browser blocked the audio. Tap again to listen.'));
        // Anything else is a stop (handled above) or fires 'error' too.
      });
    }).finally(() => {
      done.abort();
      URL.revokeObjectURL(url);
    });
  }
}

export const speaker = new Speaker();
