import react from '@vitejs/plugin-react';
import { fileURLToPath } from 'node:url';
import { defineConfig, searchForWorkspaceRoot } from 'vite';

const proxy = {
  '/v1': {
    target: process.env.GATEWAY_API_PROXY_TARGET || 'http://127.0.0.1:8080',
    changeOrigin: false,
  },
};

export default defineConfig({
  plugins: [react()],
  base: './',
  server: {
    port: 5174, strictPort: true, proxy,
    fs: process.env.VITE_ENTERPRISE_FIXTURES === '1' ? {
      allow: [
        searchForWorkspaceRoot(process.cwd()),
        fileURLToPath(new URL('../../contracts/fixtures/enterprise-e0/', import.meta.url)),
        fileURLToPath(new URL('../../contracts/fixtures/admin-workbench/statistics.json', import.meta.url)),
      ],
    } : undefined,
  },
  preview: { port: 4174, strictPort: true, proxy },
});
