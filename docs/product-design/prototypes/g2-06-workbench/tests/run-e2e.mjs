import { spawn, spawnSync } from 'node:child_process';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const root = dirname(here);

const server = spawn(
  process.execPath,
  [join(root, 'node_modules/vite/bin/vite.js'), 'preview', '--port', '4173', '--host', '127.0.0.1'],
  { cwd: root, stdio: 'pipe', windowsHide: true }
);

async function waitForServer(url, timeoutMs = 15000) {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    try {
      const res = await fetch(url);
      if (res.ok) return;
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 250));
  }
  throw new Error(`Preview server did not become ready at ${url}`);
}

try {
  await waitForServer('http://127.0.0.1:4173');
  const testRun = spawnSync(process.execPath, [join(here, 'e2e.mjs')], {
    cwd: root,
    stdio: 'inherit',
    windowsHide: true,
  });
  process.exitCode = testRun.status ?? 1;
} finally {
  try {
    if (process.platform === 'win32' && server.pid) {
      spawnSync('taskkill', ['/PID', String(server.pid), '/T', '/F'], { windowsHide: true });
    } else {
      server.kill();
    }
  } catch {
    // ignore
  }
}
