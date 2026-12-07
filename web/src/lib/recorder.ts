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

// Running as an installed (home-screen) app rather than in a browser tab.
// iOS sets navigator.standalone; others report display-mode.
export function isInstalledApp(): boolean {
  if (typeof window === 'undefined') return false;
  return (
    (navigator as Navigator & { standalone?: boolean }).standalone === true ||
    window.matchMedia?.('(display-mode: standalone)').matches === true
  );
}

// What to tell someone whose microphone permission was refused. An
// installed app has no browser settings page to point to, and iOS forgets
// the choice when the app closes, so reopening it asks again.
export function micBlockedMessage(installed: boolean): string {
  return installed
    ? 'Microphone access was blocked. Close and reopen the app to be asked again.'
    : 'Microphone access was blocked. Allow it in your browser settings.';
}

export function formatSeconds(s: number): string {
  const m = Math.floor(s / 60);
  return `${m}:${String(Math.floor(s % 60)).padStart(2, '0')}`;
}
