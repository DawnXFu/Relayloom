import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';

export default defineConfig(({ command }) => {
  if (command !== 'serve' || process.env.VITE_E2E_MOCK !== '1') return {};

  return {
    resolve: {
      alias: { '@wailsio/runtime': fileURLToPath(new URL('./e2e/mockWailsRuntime.ts', import.meta.url)) },
    },
    server: {
      host: '127.0.0.1',
      fs: { allow: ['.', '../locales'] },
    },
  };
});
