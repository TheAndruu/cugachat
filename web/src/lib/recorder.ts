// Helpers for recording speech with MediaRecorder.

// Formats the speech server is likely to accept, best first. Chrome and
// Firefox record WebM/Opus; Safari (including iOS) records MP4/AAC.
const candidates = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg;codecs=opus', 'audio/ogg'];

export function pickMimeType(isSupported: (t: string) => boolean): string {
  return candidates.find((t) => isSupported(t)) ?? '';
}

// A filename the speech server can sniff the format from.
export function filenameFor(mime: string): string {
  const base = mime.split(';')[0].trim().toLowerCase();
  const ext: Record<string, string> = {
    'audio/webm': 'webm',
    'video/webm': 'webm',
    'audio/mp4': 'm4a',
    'video/mp4': 'm4a',
    'audio/x-m4a': 'm4a',
    'audio/aac': 'm4a',
    'audio/ogg': 'ogg',
    'audio/wav': 'wav',
    'audio/mpeg': 'mp3',
  };
  return 'recording.' + (ext[base] ?? 'webm');
}

// Recording needs a secure page (HTTPS or localhost) and MediaRecorder.
export function canRecord(): boolean {
  return (
    typeof window !== 'undefined' &&
    window.isSecureContext &&
    !!navigator.mediaDevices?.getUserMedia &&
    typeof MediaRecorder !== 'undefined'
  );
}

export function formatSeconds(s: number): string {
  const m = Math.floor(s / 60);
  return `${m}:${String(Math.floor(s % 60)).padStart(2, '0')}`;
}
