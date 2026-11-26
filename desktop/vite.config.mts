import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

/**
 * Build config for the local desktop workbench.
 *
 * The output is loaded from local disk by Electron through the privileged
 * `app://bundle` scheme — no Next server, no Vite dev server and no HTTP
 * origin at runtime. `base: './'` keeps every asset reference relative so the
 * bundle is path-independent.
 */
export default defineConfig({
  base: './',
  plugins: [react(), {
    name: 'ship-policy-templates',
    generateBundle() {
      const folder = fileURLToPath(new URL('./src/features/policy/templates/', import.meta.url));
      for (const name of ['geo-split.json', 'personal.json']) {
        this.emitFile({ type: 'asset', fileName: `policy-templates/${name}`, source: readFileSync(`${folder}/${name}`, 'utf8') });
      }
    },
  }],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    sourcemap: false,
    target: 'chrome130',
    chunkSizeWarningLimit: 2048,
  },
});
