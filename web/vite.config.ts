import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  plugins: [tailwindcss(), svelte()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    assetsInlineLimit: 0, // keep CSP simple: no data: scripts, fonts as files
    sourcemap: false,
  },
  server: {
    // `npm run dev` proxies the API to a locally running Go server.
    proxy: { '/api': { target: process.env.API_URL ?? 'http://127.0.0.1:8090', changeOrigin: false } },
  },
  test: { include: ['src/**/*.test.ts'] },
});
