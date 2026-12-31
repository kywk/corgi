import react from '@vitejs/plugin-react';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import { localeChunks } from './scripts/locale-chunks.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

export default defineConfig({
  plugins: [react()],
  base: './',
  define: {
    'import.meta.env.VITE_DEMO_MODE': JSON.stringify('1'),
  },
  build: {
    outDir: 'dist-demo',
    emptyOutDir: true,
    target: 'es2023',
    modulePreload: { polyfill: false },
    rolldownOptions: {
      input: path.resolve(__dirname, 'demo.html'),
      output: localeChunks,
    },
  },
});
