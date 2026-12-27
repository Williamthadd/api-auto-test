import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// The dev server proxies /api to the Go API so the browser talks to a single
// origin (no CORS in development). Set API_PROXY_TARGET in the root .env.
const apiTarget = process.env.API_PROXY_TARGET ?? 'http://127.0.0.1:8088';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    // The login with ChatGPT leads back to 127.0.0.1; http://localhost:5173 works as well.
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': { target: apiTarget, ws: true },
    },
  },
  build: {
    sourcemap: true,
  },
});
