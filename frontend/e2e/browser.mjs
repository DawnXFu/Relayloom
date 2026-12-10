import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

function browserExecutable() {
  if (process.env.RELAYLOOM_E2E_BROWSER) return process.env.RELAYLOOM_E2E_BROWSER;
  const roots = [process.env['ProgramFiles(x86)'], process.env.ProgramFiles, process.env.LOCALAPPDATA].filter(Boolean);
  const candidates = ['Microsoft/Edge/Application/msedge.exe', 'Google/Chrome/Application/chrome.exe']
    .flatMap((relative) => roots.map((root) => join(root, relative)));
  const executable = candidates.find(existsSync);
  if (!executable) throw new Error('Edge or Chrome was not found. Set RELAYLOOM_E2E_BROWSER to a Chromium executable.');
  return executable;
}

export async function eventually(check, description, timeout = 8000) {
  const deadline = performance.now() + timeout;
  do {
    const value = await check();
    if (value) return value;
    await delay(50);
  } while (performance.now() < deadline);
  throw new Error(`Timed out: ${description}`);
}

export async function connectDevTools(port, { targetTimeout = 15000, match = () => true } = {}) {
  const page = await eventually(async () => {
    const response = await fetch(`http://127.0.0.1:${port}/json/list`).catch(() => null);
    if (!response?.ok) return null;
    const targets = await response.json().catch(() => []);
    return targets.find((target) => target.type === 'page' && target.webSocketDebuggerUrl && match(target)) ?? null;
  }, `DevTools page target on port ${port}`, targetTimeout);
  const socket = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, { once: true });
    socket.addEventListener('error', reject, { once: true });
  });
  const pending = new Map();
  const events = new Map();
  let sequence = 0;
  socket.addEventListener('message', ({ data }) => {
    const packet = JSON.parse(data);
    if (packet.id) {
      const callback = pending.get(packet.id);
      if (!callback) return;
      pending.delete(packet.id);
      clearTimeout(callback.timeout);
      if (packet.error) callback.reject(new Error(packet.error.message));
      else callback.resolve(packet.result);
    } else {
      for (const callback of events.get(packet.method) ?? []) callback(packet.params);
    }
  });
  socket.addEventListener('close', () => {
    for (const callback of pending.values()) {
      clearTimeout(callback.timeout);
      callback.reject(new Error('Browser DevTools disconnected.'));
    }
    pending.clear();
  });
  function send(method, params = {}) {
    return new Promise((resolve, reject) => {
      if (socket.readyState !== WebSocket.OPEN) { reject(new Error('Browser DevTools is closed.')); return; }
      const id = ++sequence;
      const timeout = setTimeout(() => {
        pending.delete(id);
        reject(new Error(`DevTools command timed out: ${method}`));
      }, 10000);
      pending.set(id, { resolve, reject, timeout });
      socket.send(JSON.stringify({ id, method, params }));
    });
  }
  return {
    send,
    close() { socket.close(); },
    on(method, callback) {
      const callbacks = events.get(method) ?? [];
      callbacks.push(callback);
      events.set(method, callbacks);
    },
    async evaluate(fn, ...args) {
      const reply = await send('Runtime.evaluate', {
        expression: `(${fn})(...${JSON.stringify(args)})`, returnByValue: true, awaitPromise: true,
      });
      if (reply.exceptionDetails) throw new Error(reply.exceptionDetails.exception?.description ?? reply.exceptionDetails.text);
      return reply.result.value;
    },
  };
}

export async function launchBrowser() {
  const executable = browserExecutable();
  const profile = await mkdtemp(join(tmpdir(), 'relayloom-e2e-'));
  const browser = spawn(executable, [
    '--headless=new', '--remote-debugging-port=0', '--remote-debugging-address=127.0.0.1',
    `--user-data-dir=${profile}`, '--no-first-run', '--no-default-browser-check',
    '--disable-background-networking', 'about:blank',
  ], { windowsHide: true, stdio: ['ignore', 'ignore', 'pipe'] });
  let error;
  let stderr = '';
  browser.stderr.on('data', (chunk) => { stderr = (stderr + chunk).slice(-3000); });
  browser.once('error', (reason) => { error = reason; });
  let devtools;
  async function close() {
    devtools?.close();
    if (browser.pid && browser.exitCode === null && browser.signalCode === null) {
      const exited = new Promise((resolve) => browser.once('exit', resolve));
      browser.kill();
      await exited;
    }
    await rm(profile, { recursive: true, force: true, maxRetries: 12, retryDelay: 100 });
  }
  try {
    const port = await eventually(async () => {
      if (error) throw error;
      if (browser.exitCode !== null) throw new Error(`Browser exited (${browser.exitCode})\n${stderr}`);
      const discovery = await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '');
      return Number(discovery.split(/\r?\n/)[0]);
    }, 'browser DevTools port', 15000);
    devtools = await connectDevTools(port);
    return { executable, ...devtools, close };
  } catch (error) {
    await close();
    throw error;
  }
}
