/**
 * Captures the mock workspace as README screenshots.
 *
 * The mock runtime serves a full production-shaped workspace, so the README art
 * is generated from the same UI the E2E suite asserts against instead of being
 * hand-taken and slowly drifting. Each shot is captured twice per language, once
 * per color scheme, because GitHub renders `<picture>` + `prefers-color-scheme`
 * natively and an English README should not ship a Chinese interface.
 *
 * Usage:
 *   npm run capture:screenshots                      # zh + en, light, 1440x900 at 2x
 *   npm run capture:screenshots -- --lang zh
 *   npm run capture:screenshots -- --only sources,routing --scale 1
 *   npm run capture:screenshots -- --quality 90
 *   npm run capture:screenshots -- --scheme both     # add the dark variants
 *
 * Output: assets/screenshots/<lang>/<page>-<scheme>.webp
 *
 * WebP rather than PNG: the DevTools protocol encodes it directly, so no extra
 * tooling is needed, and at quality 85 a full 1440x900@2x UI frame is ~40% of
 * the PNG size with no visible difference on text at 1:1.
 */
import { mkdir, readdir, rm, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';
import { eventually, launchBrowser } from './browser.mjs';
import { createDriver } from './driving.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const outputRoot = join(here, '..', '..', 'assets', 'screenshots');

const WIDTH = 1440;
const HEIGHT = 900;
const SETTLE_MS = 400;

/**
 * Only pages the READMEs actually embed are captured; dead art rots. Each shot
 * may `open` a drill-down after navigation so the frame shows the detail view
 * that carries the product's value instead of an empty directory listing.
 *
 * Navigation labels follow the UI dictionary, but `expect` matches workspace
 * data (mock fixture names), which the mock runtime does not translate.
 *
 * The mock workspace doubles as E2E fixture data, so it also carries deliberately
 * broken rows. `focus` narrows a directory to the production configuration; the
 * shots are still real UI, just of the healthy scenario a README should show.
 */
const SHOTS = [
  {
    name: 'config-detail',
    nav: { zh: '配置', en: 'Configurations' },
    expect: '生产全量配置',
    open: { text: { zh: '管理', en: 'Manage' }, root: 'article, .rl-object-card' },
  },
];

const LANGUAGES = ['zh', 'en'];
/**
 * Only the light scheme is published: one hero per language is what comparable
 * projects show, and a bilingual README should carry a screenshot in its own
 * language rather than reach for the dark variant. --scheme both still
 * produces the dark pair for local review.
 */
const SCHEMES = ['light', 'dark'];

const argv = process.argv.slice(2);
const flag = (name, fallback) => {
  const index = argv.indexOf(`--${name}`);
  return index >= 0 && argv[index + 1] ? argv[index + 1] : fallback;
};
const csv = (value) => value.split(',').map((item) => item.trim()).filter(Boolean);
const scale = Number(flag('scale', '2'));
const quality = Number(flag('quality', '85'));
const EXTENSION = 'webp';
const languages = csv(flag('lang', LANGUAGES.join(',')));
const only = csv(flag('only', ''));
const schemes = csv(flag('scheme', 'light')).flatMap((value) => (value === 'both' ? SCHEMES : [value]));

for (const language of languages) {
  if (!LANGUAGES.includes(language)) throw new Error(`Unknown --lang "${language}"; expected ${LANGUAGES.join(' or ')}.`);
}
for (const scheme of schemes) {
  if (!SCHEMES.includes(scheme)) throw new Error(`Unknown --scheme "${scheme}"; expected ${SCHEMES.join(' or ')}.`);
}

const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

process.env.VITE_E2E_MOCK = '1';
const server = await createServer({ server: { host: '127.0.0.1', port: 0 } });
let browser;
let driver;
const written = [];

try {
  await server.listen();
  browser = await launchBrowser();
  driver = createDriver(browser);
  const url = server.resolvedUrls.local[0];

  const {
    element, waitText, settles, click, nav, choose,
  } = driver;

  /**
   * The appearance and language preferences live in localStorage, so a later
   * pass can boot in either language. The switch is addressed in whatever
   * language is currently on screen, then confirmed against the target one.
   */
  const setLanguage = async (language) => {
    const current = await browser.evaluate(() =>
      document.querySelector('.nav-link')?.textContent.trim() === '配置' ? 'zh' : 'en');
    if (current === language) return;
    const labels = current === 'zh'
      ? { settings: '设置', row: '界面语言' }
      : { settings: 'Settings', row: 'Language' };
    await nav(labels.settings);
    await click('.ant-select', '', '.setting-row', labels.row);
    await choose(language === 'zh' ? '简体中文' : 'English');
    await waitText(language === 'zh' ? '设置' : 'Settings', 'main h1');
    // Changing the language dirties the settings draft, and the draft guard turns
    // the next navigation into an "unsaved changes" dialog instead of a page
    // change — so the switch is saved before anything else is clicked.
    const save = language === 'zh' ? '保存设置' : 'Save settings';
    await click('button', save);
    await settles(async () => !await element('button', save), 4000);
    // The popup outlives the language change and would swallow the next press.
    await browser.send('Input.dispatchKeyEvent', {
      type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27,
    });
  };
  /**
   * Parks the pointer and the scroll position so no shot shows hover or mid-scroll state.
   * Also grows the viewport to the page's content height: `main` scrolls internally,
   * so a fixed 900px frame silently cropped the delivery section off the hero shot.
   */
  const settle = async () => {
    await browser.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: 1, y: 1 });
    await browser.evaluate(() => {
      window.scrollTo(0, 0);
      document.querySelectorAll('main, main *').forEach((node) => { if (node.scrollTop) node.scrollTop = 0; });
    });
    await delay(SETTLE_MS);
    const contentHeight = await browser.evaluate(() => document.querySelector('main')?.scrollHeight ?? 0);
    await driver.viewport(WIDTH, Math.max(HEIGHT, contentHeight + 44), scale);
    await delay(SETTLE_MS);
  };

  await Promise.all(['Page.enable', 'Runtime.enable'].map((method) => browser.send(method)));
  await driver.viewport(WIDTH, HEIGHT, scale);

  for (const language of languages) {
    const text = (pair) => pair[language];
    const directory = join(outputRoot, language);
    await mkdir(directory, { recursive: true });
    // A full run must not leave art behind for shots dropped from SHOTS; a partial
    // run (--only) deliberately keeps the rest of the set on disk.
    if (!only.length) {
      const keep = new Set(SHOTS.flatMap((shot) => schemes.map((scheme) => `${shot.name}-${scheme}.${EXTENSION}`)));
      for (const file of await readdir(directory).catch(() => [])) {
        if (/\.(png|webp|jpe?g)$/i.test(file) && !keep.has(file)) await rm(join(directory, file));
      }
    }

    for (const scheme of schemes) {
      await browser.send('Emulation.setEmulatedMedia', {
        features: [{ name: 'prefers-color-scheme', value: scheme }],
      });
      // A fresh document per pass drops the navigation intent the previous pass
      // stored; the shell, not a page title, is what signals a usable app.
      await browser.send('Page.navigate', { url });
      await eventually(() => browser.evaluate(() => document.querySelectorAll('.nav-link').length > 0), 'app shell');
      // A pinned appearance preference would silently ship two identical shots.
      await eventually(() => browser.evaluate((expected) => document.documentElement.dataset.theme === expected, scheme),
        `applied ${scheme} theme`);
      await setLanguage(language);

      for (const shot of SHOTS) {
        if (only.length && !only.includes(shot.name)) continue;
        await nav(text(shot.nav));
        await waitText(shot.expect);
        if (shot.focus) {
          // The scope filter persists across pages, so the second narrowed shot
          // finds the value already applied and only the label differs.
          const applied = await browser.evaluate((value) => [...document.querySelectorAll('main .ant-select')]
            .some((select) => select.innerText.trim() === value), '生产全量配置');
          if (!applied) {
            await click('.ant-select', text(shot.focus));
            await choose('生产全量配置');
          }
          await waitText('生产全量配置', '.ant-select');
        }
        if (shot.open) {
          await click('button', text(shot.open.text), shot.open.root, shot.open.rootText);
          await waitText(shot.expect, 'main h1');
        }
        await settle();
        const { data } = await browser.send('Page.captureScreenshot', {
          format: EXTENSION, quality, fromSurface: true, captureBeyondViewport: false,
        });
        const buffer = Buffer.from(data, 'base64');
        const name = `${shot.name}-${scheme}.${EXTENSION}`;
        await writeFile(join(directory, name), buffer);
        written.push({ file: `${language}/${name}`, bytes: buffer.length });
        console.log(`captured ${language}/${name}`);
        if (shot.open) await click('.rl-back-btn', '', 'main');
      }
    }
  }
} finally {
  try { await browser?.close(); } finally { await server.close(); }
}

const total = written.reduce((sum, file) => sum + file.bytes, 0);
console.log(`\n${written.length} screenshots · ${(total / 1024).toFixed(0)} KiB total · ${outputRoot}`);
