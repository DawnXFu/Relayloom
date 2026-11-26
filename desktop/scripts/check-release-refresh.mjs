/** Focused DOM regression: publish while the downloads page stays open.
 * Uses the real ReleaseManager + API client, a synthetic read-only bridge,
 * and Electron's DOM. No product data or backend process is involved. */
import { build } from 'vite';
import react from '@vitejs/plugin-react';
import { mkdir, writeFile } from 'node:fs/promises';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const root = fileURLToPath(new URL('../', import.meta.url));
const out = path.resolve(root, '../tmp/release-refresh-test');
await mkdir(out, { recursive: true });
await build({
  configFile: false, root, plugins: [react()], logLevel: 'error', define: { 'process.env.NODE_ENV': '"production"' },
  build: { outDir: out, emptyOutDir: false, minify: false,
    lib: { entry: path.join(root, 'scripts/tests/release-refresh.tsx'), formats: ['iife'], name: 'Regression', fileName: () => 'test.js' } },
});
await writeFile(path.join(out, 'index.html'), '<div id="root"></div><script src="test.js"></script>');
await writeFile(path.join(out, 'runner.cjs'), `
const { app, BrowserWindow } = require('electron');
app.setPath('userData', ${JSON.stringify(path.join(out, 'profile'))});
app.whenReady().then(async () => {
 const win = new BrowserWindow({ show: false, webPreferences: { backgroundThrottling: false } });
 win.webContents.on('console-message', (event) => {
  const message = event.message;
  if (message?.startsWith('REGRESSION:')) {
   console.log(message);
   app.exit(message.includes('PASS') ? 0 : 1);
  }
  if (event.level === 'error') console.error(message);
 });
 await win.loadFile(${JSON.stringify(path.join(out, 'index.html'))});
});
setTimeout(() => { console.error('REGRESSION: FAIL timeout'); app.exit(1); }, 30000);
`);
// stdin is deliberately NOT inherited: callers without a tty (CI, nohup, kanban
// workers) may hand us a closed, empty or non-tty handle, and this regression
// must not depend on one. stdout/stderr are piped back so the REGRESSION: line
// still reaches whoever ran the check.
const result = spawnSync(path.join(root, 'node_modules/electron/dist/electron.exe'), [path.join(out, 'runner.cjs')], {
  stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true, encoding: 'utf8',
});
if (result.stdout) process.stdout.write(result.stdout);
if (result.stderr) process.stderr.write(result.stderr);
if (result.error) {
  console.error(`REGRESSION: FAIL could not start electron: ${result.error.message}`);
  process.exit(1);
}
process.exit(result.status ?? 1);
