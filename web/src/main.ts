import { mount } from 'svelte';
import './app.css';
import App from './App.svelte';

mount(App, { target: document.getElementById('app')! });

// iOS doesn't honour touch-action for pinch in every case; its own gesture
// events do stop it. (Double-tap zoom is handled by touch-action in app.css.)
for (const type of ['gesturestart', 'gesturechange']) {
  document.addEventListener(type, (e) => e.preventDefault(), { passive: false });
}

// Service workers need a secure context (HTTPS or localhost), e.g. the
// Tailscale serve URL. Plain-HTTP LAN access simply runs without one.
if ('serviceWorker' in navigator && window.isSecureContext && import.meta.env.PROD) {
  navigator.serviceWorker.register('/sw.js').catch(() => {});
}
