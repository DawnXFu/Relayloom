import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { copyFileSync, existsSync, mkdtempSync, rmSync, statSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { basename, dirname, join, resolve } from 'node:path';
import { connectDevTools, eventually } from './browser.mjs';

if (process.platform !== 'win32') {
  throw new Error('Desktop smoke test only runs on Windows.');
}
if (process.env.CI !== 'true' && process.env.RELAYLOOM_DESKTOP_SMOKE_ALLOW_REAL_WORKSPACE !== '1') {
  throw new Error(
    'Refusing to launch packaged relayloom.exe outside CI: it writes to %LOCALAPPDATA%\\Relayloom. ' +
    'Run on GitHub Actions (windows-latest), or set RELAYLOOM_DESKTOP_SMOKE_ALLOW_REAL_WORKSPACE=1 inside a disposable environment.',
  );
}

const exePath = resolve(process.argv[2] ?? process.env.RELAYLOOM_DESKTOP_EXE ?? '../build/out/relayloom.exe');
if (!existsSync(exePath)) {
  throw new Error(`Packaged executable not found: ${exePath}`);
}

const started = performance.now();
const errors = [];

function freeLoopbackPort() {
  return new Promise((resolvePort, reject) => {
    const server = createServer();
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address();
      server.close(() => resolvePort(port));
    });
  });
}

function locate(selector, text, root, rootText, scroll) {
  const visible = (el) => el.getClientRects().length && getComputedStyle(el).visibility === 'visible';
  const scopes = [...document.querySelectorAll(root)].filter((item) => !rootText || item.innerText.includes(rootText));
  const target = scopes.flatMap((scope) => [...scope.querySelectorAll(selector)]).find((item) => visible(item) &&
    (!scroll || !item.matches(':disabled,[aria-disabled="true"]')) && (
      !text || item.textContent.trim() === text || item.getAttribute('aria-label') === text || item.title === text
    ));
  if (!target) return null;
  // Ant Design can hold the dialog still for two polls before zooming it in.
  // Wait through the prepare and start frames too, or the click can hit the mask.
  if (scroll && target.closest('[role="dialog"].ant-zoom')) return null;
  if (scroll) target.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  const { x, y, width, height } = target.getBoundingClientRect();
  if (scroll && !target.contains(document.elementFromPoint(x + width / 2, y + height / 2))) return null;
  return { x, y, width, height };
}

const WEBVIEW2_POLICY_KEY = String.raw`HKLM\SOFTWARE\Policies\Microsoft\Edge\WebView2\AdditionalBrowserArguments`;

// WebView2 Runtime v150+ ignores WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS for
// elevated (Administrator) host processes such as GitHub Actions windows-latest
// runners, while still respecting per-executable HKLM policies.
function setCiWebViewPolicy(exeName, args) {
  if (process.env.CI !== 'true') return () => {};
  try {
    execFileSync('reg', ['add', WEBVIEW2_POLICY_KEY, '/v', exeName, '/t', 'REG_SZ', '/d', args, '/f'], { stdio: 'ignore' });
  } catch {
    return () => {};
  }
  let cleared = false;
  return () => {
    if (cleared) return;
    cleared = true;
    try {
      execFileSync('reg', ['delete', WEBVIEW2_POLICY_KEY, '/v', exeName, '/f'], { stdio: 'ignore' });
    } catch {
      // Best-effort cleanup on CI runner teardown.
    }
  };
}

async function launchDesktopApp(executable) {
  const port = await freeLoopbackPort();
  const extraArgs = [process.env.WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS, `--remote-debugging-port=${port}`]
    .filter(Boolean)
    .join(' ');
  const clearPolicy = setCiWebViewPolicy(basename(executable), extraArgs);
  const child = spawn(executable, [], {
    cwd: dirname(executable),
    env: { ...process.env, WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: extraArgs },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let output = '';
  child.stdout.on('data', (chunk) => { output = (output + chunk).slice(-4000); });
  child.stderr.on('data', (chunk) => { output = (output + chunk).slice(-4000); });
  const exited = new Promise((resolveExit) => {
    child.once('exit', (code, signal) => {
      clearPolicy();
      resolveExit({ code, signal });
    });
  });
  let devtools;

  async function terminate() {
    devtools?.close();
    if (child.exitCode === null && child.signalCode === null && child.pid) {
      spawn('taskkill', ['/PID', String(child.pid), '/T', '/F'], { stdio: 'ignore' });
      await Promise.race([exited, new Promise((r) => setTimeout(r, 5000))]);
    }
    clearPolicy();
  }

  try {
    devtools = await eventually(async () => {
      if (child.exitCode !== null) {
        throw new Error(`relayloom.exe exited before WebView2 attached (code=${child.exitCode})\n${output}`);
      }
      return connectDevTools(port, {
        targetTimeout: 2500,
        match: (target) => typeof target.url === 'string' && target.url !== 'about:blank' && !target.url.includes('tray=1'),
      }).catch(() => null);
    }, 'WebView2 DevTools attachment', 30000);

    devtools.on('Runtime.consoleAPICalled', ({ type, args }) => {
      if (type === 'error') {
        errors.push({ kind: 'console.error', details: args.map((item) => item.value ?? item.description).join(' ') });
      }
    });
    devtools.on('Runtime.exceptionThrown', ({ exceptionDetails }) => {
      errors.push({ kind: 'pageerror', details: exceptionDetails.exception?.description ?? exceptionDetails.text });
    });
    await Promise.all(['Runtime.enable', 'Page.enable'].map((method) => devtools.send(method)));

    const element = (selector, text = '', root = 'body', rootText = '', scroll = false) =>
      devtools.evaluate(locate, selector, text, root, rootText, scroll);
    const click = async (selector, text = '', root = 'body', rootText = '') => {
      let previous;
      const rect = await eventually(async () => {
        const pos = await element(selector, text, root, rootText, true);
        const stable = pos && previous && Math.abs(pos.x - previous.x) < 1 && Math.abs(pos.y - previous.y) < 1;
        previous = pos;
        return stable && pos;
      }, `click ${selector} "${text}" in ${root} "${rootText}"`, 15000);
      const x = rect.x + rect.width / 2;
      const y = rect.y + rect.height / 2;
      await devtools.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y });
      await devtools.send('Input.dispatchMouseEvent', { type: 'mousePressed', x, y, button: 'left', clickCount: 1 });
      await devtools.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x, y, button: 'left', clickCount: 1 });
    };

    return { child, exited, devtools, element, click, terminate };
  } catch (error) {
    await terminate();
    throw error;
  }
}

async function detectLocale(app) {
  return eventually(async () => {
    const labels = await app.devtools.evaluate(() =>
      [...document.querySelectorAll('.nav-link')].map((node) => node.textContent?.trim() ?? ''));
    if (labels.includes('设置')) return 'zh-CN';
    if (labels.includes('Settings')) return 'en-US';
    return null;
  }, 'initial Relayloom navigation render', 20000);
}

async function waitForLocale(app, expectedLocale) {
  const expectedLabel = expectedLocale === 'zh-CN' ? '设置' : 'Settings';
  return eventually(async () => {
    const labels = await app.devtools.evaluate(() =>
      [...document.querySelectorAll('.nav-link')].map((node) => node.textContent?.trim() ?? ''));
    return labels.includes(expectedLabel) ? expectedLocale : null;
  }, `persisted locale ${expectedLocale} render`, 20000);
}

async function quitCleanly(app, locale) {
  const settingsNav = locale === 'zh-CN' ? '设置' : 'Settings';
  const quitLabel = locale === 'zh-CN' ? '退出' : 'Quit';
  await app.click('.nav-link', settingsNav);
  await app.click('button', quitLabel, 'main');
  await app.click('button', quitLabel, '[role="dialog"]');
  const result = await Promise.race([
    app.exited,
    new Promise((_, reject) => setTimeout(() => reject(new Error('Timed out waiting for relayloom.exe to quit cleanly')), 15000)),
  ]);
  assert.equal(result.code, 0, `Expected clean exit code 0, got ${result.code} (signal=${result.signal})`);
}

let app;
let relocatedDirectory;
try {
  // 1. Launch packaged exe, verify real WebView2 + Wails render
  app = await launchDesktopApp(exePath);
  const initialLocale = await detectLocale(app);
  const targetLocale = initialLocale === 'zh-CN' ? 'en-US' : 'zh-CN';
  console.log(`PASS Boot & render (initial locale=${initialLocale})`);

  // 2. Change a persisted setting through real UI -> Wails bridge -> SQLite
  const settingsNav = initialLocale === 'zh-CN' ? '设置' : 'Settings';
  const languageRow = initialLocale === 'zh-CN' ? '界面语言' : 'Language';
  const optionLabel = targetLocale === 'zh-CN' ? '简体中文' : 'English';
  const saveLabel = targetLocale === 'zh-CN' ? '保存设置' : 'Save settings';

  await app.click('.nav-link', settingsNav);
  await app.click('.ant-select', '', '.setting-row', languageRow);
  await app.click('.ant-select-item-option-content', optionLabel, '.ant-select-dropdown:not(.ant-select-dropdown-hidden)');
  await app.click('button', saveLabel);
  await eventually(async () => !await app.element('button', saveLabel), 'settings save completed', 15000);

  const dbPath = join(process.env.LOCALAPPDATA ?? '', 'Relayloom', 'workspace.sqlite');
  assert.ok(existsSync(dbPath) && statSync(dbPath).size > 0, `Expected real SQLite workspace at ${dbPath}`);
  console.log(`PASS Save setting via real Wails bridge (switched to ${targetLocale}, workspace.sqlite verified)`);

  // 3. Quit cleanly and verify the same setting from a different executable directory
  await quitCleanly(app, targetLocale);
  app = null;
  console.log('PASS Clean quit via WorkspaceService.RequestQuit');

  relocatedDirectory = mkdtempSync(join(tmpdir(), 'relayloom-desktop-smoke-'));
  const relocatedExecutable = join(relocatedDirectory, basename(exePath));
  copyFileSync(exePath, relocatedExecutable);
  app = await launchDesktopApp(relocatedExecutable);
  const restartedLocale = await waitForLocale(app, targetLocale);
  assert.equal(restartedLocale, targetLocale, `Expected persisted locale ${targetLocale} after relocation, got ${restartedLocale}`);
  console.log(`PASS Workspace reused from a different executable directory (locale=${restartedLocale})`);

  // 4. Clean teardown & health check
  await quitCleanly(app, restartedLocale);
  app = null;
  assert.deepEqual(errors, [], `Unexpected runtime errors: ${JSON.stringify(errors)}`);
  console.log(`Desktop smoke passed in ${Math.round(performance.now() - started)} ms · 0 console/page errors`);
} finally {
  if (app) await app.terminate();
  if (relocatedDirectory) rmSync(relocatedDirectory, { recursive: true, force: true, maxRetries: 5 });
}
