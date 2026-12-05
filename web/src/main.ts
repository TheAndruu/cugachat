import { mount } from 'svelte';
import './app.css';
import App from './App.svelte';

mount(App, { target: document.getElementById('app')! });

// Service workers need a secure context (HTTPS or localhost), e.g. the
// Tailscale serve URL. Plain-HTTP LAN access simply runs without one.
if ('serviceWorker' in navigator && window.isSecureContext && import.meta.env.PROD) {
  navigator.serviceWorker.register('/sw.js').catch(() => {});
}
