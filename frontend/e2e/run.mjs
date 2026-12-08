import assert from 'node:assert/strict';
import { createServer } from 'vite';
import { eventually, launchBrowser } from './browser.mjs';

const started = performance.now();
process.env.VITE_E2E_MOCK = '1';
const server = await createServer({ server: { host: '127.0.0.1', port: 0 } });
let browser;
const errors = [];
const results = [];

async function test(name, action) {
  const start = performance.now();
  try {
    await action();
    results.push(true);
    console.log(`PASS ${name} (${Math.round(performance.now() - start)} ms)`);
  } catch (error) {
    results.push(false);
    console.error(`FAIL ${name}: ${error.message}`);
    if (browser) console.error(await browser.evaluate(() => ({
      page: document.querySelector('main h1')?.textContent,
      dialogs: [...document.querySelectorAll('[role="dialog"]')].map((item) => item.innerText.slice(0, 340)),
      selects: [...document.querySelectorAll('.ant-select-open')].map((item) => item.innerText),
    })));
  }
}

function locate(selector, text, root, rootText, scroll) {
  const visible = (element) => element.getClientRects().length && getComputedStyle(element).visibility === 'visible';
  const scopes = [...document.querySelectorAll(root)].filter((item) => !rootText || item.innerText.includes(rootText));
  const element = scopes.flatMap((scope) => [...scope.querySelectorAll(selector)]).find((item) => visible(item) &&
    (!scroll || !item.matches(':disabled,[aria-disabled="true"]')) && (
    !text || item.textContent.trim() === text || item.getAttribute('aria-label') === text || item.title === text
  ));
  if (!element) return null;
  if (scroll) element.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  const { x, y, width, height } = element.getBoundingClientRect();
  if (scroll && !element.contains(document.elementFromPoint(x + width / 2, y + height / 2))) return null;
  return { x, y, width, height };
}
const element = (selector, text = '', root = 'body', rootText = '', scroll = false) =>
  browser.evaluate(locate, selector, text, root, rootText, scroll);
const contains = (text, selector = 'main') => browser.evaluate((value, query) =>
  [...document.querySelectorAll(query)].some((node) => node.getClientRects().length && node.innerText.includes(value)), text, selector);
const waitText = (text, selector) => eventually(() => contains(text, selector), `visible "${text}" in ${selector ?? 'main'}`);
const waitGone = (text, selector) => eventually(async () => !await contains(text, selector), `"${text}" disappears`);
const click = async (selector, text = '', root = 'body', rootText = '') => {
  let previous;
  const rect = await eventually(async () => {
    const position = await element(selector, text, root, rootText, true);
    const stable = position && previous && Math.abs(position.x - previous.x) < 1 && Math.abs(position.y - previous.y) < 1;
    previous = position;
    return stable && position;
  }, `click ${selector} "${text}" in ${root} "${rootText}"`);
  const x = rect.x + rect.width / 2;
  const y = rect.y + rect.height / 2;
  await browser.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y });
  await browser.send('Input.dispatchMouseEvent', { type: 'mousePressed', x, y, button: 'left', clickCount: 1 });
  await browser.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x, y, button: 'left', clickCount: 1 });
};
const nav = async (title) => {
  await click('.nav-link', title);
  await eventually(() => element('.nav-link[aria-current="page"]', title), `active navigation "${title}"`);
};
const openConfig = async (name) => {
  await nav('配置');
  await click('button', '管理', 'article, .rl-object-card', name);
  await waitText(name, 'main h1');
};
/** Polls `check` without throwing, so a caller can retry instead of failing outright. */
const settles = async (check, timeout = 1500) => {
  const deadline = performance.now() + timeout;
  do {
    if (await check()) return true;
    await new Promise((resolve) => setTimeout(resolve, 50));
  } while (performance.now() < deadline);
  return false;
};
const choose = async (label) => {
  await click('.ant-select-item-option-content', label, '.ant-select-dropdown:not(.ant-select-dropdown-hidden)');
  await eventually(async () => !await element('.ant-select-dropdown:not(.ant-select-dropdown-hidden)'),
    `dropdown closes after selecting "${label}"`);
};
const settingsLanguage = async (row, value) => {
  await click('.ant-select', '', '.setting-row', row);
  await choose(value);
};
const modal = '[role="dialog"]';
/**
 * Presses a modal button (confirm or cancel) and waits for the dialog to close.
 *
 * One dispatch is not enough on a loaded machine: the dialog is still animating
 * while the coordinates are read, the press lands on the mask instead of the
 * button, and the dialog stays open. Without the retry the following test hits
 * the leftover mask and reports a navigation timeout far away from the cause.
 */
const closeModal = async (text, attempts = 3) => {
  for (let attempt = 1; attempt <= attempts; attempt += 1) {
    await click('button', text, modal);
    if (await settles(async () => !await element(modal))) return;
  }
  throw new Error(`"${text}" left ${modal} open after ${attempts} clicks`);
};
const viewport = (width, height) => browser.send('Emulation.setDeviceMetricsOverride', {
  width, height, deviceScaleFactor: 1, mobile: false,
});
const pages = [
  ['配置', '生产全量配置'], ['来源与节点', '亚太订阅'], ['代理组', '主选择组'], ['规则集', '流媒体服务'],
  ['分流策略', '生产全量配置'], ['DNS 策略', '生产 DNS'], ['日志', '生产配置已生成'], ['设置', '界面语言'],
];

try {
  await server.listen();
  browser = await launchBrowser();
  browser.on('Runtime.consoleAPICalled', ({ type, args }) => {
    if (type === 'error') errors.push({ kind: 'console.error', details: args.map((item) => item.value ?? item.description).join(' ') });
  });
  browser.on('Runtime.exceptionThrown', ({ exceptionDetails }) => {
    errors.push({ kind: 'pageerror', details: exceptionDetails.exception?.description ?? exceptionDetails.text });
  });
  await Promise.all(['Runtime.enable', 'Page.enable'].map((method) => browser.send(method)));
  await viewport(1440, 900);
  const url = server.resolvedUrls.local[0];
  await browser.send('Page.navigate', { url });

  for (const [title, content] of pages) {
    await test(`Navigation · ${title}`, async () => {
      await nav(title);
      await waitText(title, 'main h1');
      await waitText(content);
    });
  }

  await test('Configuration composition, targets, and back navigation', async () => {
    await openConfig('生产全量配置');
    for (const text of ['来源与节点', '代理组', '分流策略', '生产 DNS', 'Mihomo', 'sing-box']) await waitText(text);
    await click('.rl-back-btn', '', 'main');
    await waitText('空白草稿配置');
  });

  await test('Routing source selection previews and saves the new effective order', async () => {
    await nav('分流策略');
    await click('button', '编辑', '.rl-object-row', '生产全量配置');
    await waitText('规则来源');
    await click('.routing-upstream-select');
    await choose('失效引用测试配置');
    await click('button', '预览生效顺序', 'main');
    await waitText('上游兜底测试', 'main ol');
    await click('button', '保存', 'main');
    await waitText('已保存');
  });

  await test('Ordered rule sets append, move, save, and reopen in the same order', async () => {
    await nav('分流策略');
    await click('button', '编辑', '.rl-object-row', '生产全量配置');
    const order = '.rule-set-order';
    const readOrder = () => browser.evaluate((selector) =>
      [...document.querySelectorAll(`${selector} .rule-set-order-name`)].map((item) => item.textContent), order);
    await waitText('流媒体服务', order);
    await click('.ant-select input[role="combobox"]', '', order);
    await click('.ant-select-item-option-content', '办公服务', '.ant-select-dropdown:not(.ant-select-dropdown-hidden)');
    await eventually(async () => (await readOrder()).join(',') === '流媒体服务,办公服务', 'rule set appended');
    await click('button', '上移', `${order} .rl-order-row`, '办公服务');
    assert.deepEqual(await readOrder(), ['办公服务', '流媒体服务']);
    await click('button', '保存', 'main');
    await waitText('已保存');
    await nav('配置');
    await nav('分流策略');
    await click('button', '编辑', '.rl-object-row', '生产全量配置');
    await waitText('办公服务', order);
    assert.deepEqual(await readOrder(), ['办公服务', '流媒体服务']);
  });

  await test('0041 · purge orphan tombstone and preserve restorable item', async () => {
    await nav('来源与节点');
    await waitText('已抑制的订阅对象');
    await waitText('RetiredFeed');
    await click('button', '彻底清除', 'main');
    await waitText('RetiredFeed', modal);
    await closeModal('彻底清除');
    await waitGone('RetiredFeed');
    await waitText('可恢复的上游来源');
    await nav('配置');
    await nav('来源与节点');
    await waitText('可恢复的上游来源');
    assert.equal(await contains('RetiredFeed'), false);
  });

  await test('0041 · grouped batch replacement and live repair', async () => {
    await openConfig('失效引用测试配置');
    await waitText('已退役线路 · 5 处引用');
    await click('summary', '查看引用位置', '.editor-grid', '已退役线路');
    for (const text of ['代理组成员', '代理组固定选择', '分流规则出口', 'DNS 解析器出口']) await waitText(text);
    await click('.ant-select input[role="combobox"]', '', '.editor-grid', '已退役线路');
    await choose('备用节点');
    await click('button', '应用替换', '.editor-grid', '已退役线路');
    await waitGone('已退役线路');
    await waitText('失效行内节点');
  });

  await test('0041 · inline remove and cleared broken references', async () => {
    await nav('代理组');
    const group = '行内修复代理组';
    await waitText(group);
    await click('button', '展开', '.rl-object-card', group);
    await click('button', '移除', '.rl-object-card', group);
    await eventually(async () => !await element('button', '移除', '.rl-object-card', group), 'inline repair action disappears');
    await openConfig('失效引用测试配置');
    await waitText('分流');
    await waitGone('失效引用', 'main h2, main h3');
    assert.equal(await contains('失效行内节点'), false);
  });

  await test('0041 · referenced-resource deletion presents all three policies', async () => {
    await nav('代理组');
    await click('button', '删除', '.rl-object-card', '主选择组');
    await waitText('主选择组', modal);
    for (const text of ['保留失效标记（默认）', '全部替换为其他对象', '清理可安全移除项']) await waitText(text, modal);
    const choices = await browser.evaluate(() => [...document.querySelectorAll('[role="dialog"] input[type="radio"]')]
      .map(({ value, checked, disabled }) => ({ value, checked, disabled })));
    assert.deepEqual(choices, [
      { value: 'mark-invalid', checked: true, disabled: false },
      { value: 'replace', checked: false, disabled: false },
      { value: 'remove-safe', checked: false, disabled: false },
    ]);
    await closeModal('取消');
  });

  await test('Ant Design Select stays inside the viewport under reduced motion', async () => {
    await browser.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
    await nav('代理组');
    await click('button', '编辑', '.rl-object-card', '主选择组');
    await waitText('编辑代理组', modal);
    await click('.ant-select', '', modal);
    await eventually(async () => {
      const rect = await element('.ant-select-dropdown:not(.ant-select-dropdown-hidden)');
      return rect && rect.x >= 0 && rect.y >= 0 && rect.width > 0 && rect.height > 0 &&
        rect.x + rect.width <= 1442 && rect.y + rect.height <= 902;
    }, 'reduced-motion dropdown is fully visible inside 1440 × 900');
    await choose('手动选择');
    await closeModal('取消');
    await browser.send('Emulation.setEmulatedMedia', { features: [] });
  });

  for (const [width, height] of [[1440, 900], [1024, 768]]) {
    await test(`Layout · ${width} × ${height}, all pages and tooltip hover`, async () => {
      await viewport(width, height);
      const dimensions = () => browser.evaluate(() => {
        const root = document.documentElement;
        const main = document.querySelector('main');
        return { rootWidth: root.scrollWidth - root.clientWidth, rootHeight: root.scrollHeight - root.clientHeight,
          mainWidth: main.scrollWidth - main.clientWidth };
      });
      for (const [title, text] of pages) {
        await nav(title);
        await waitText(text);
        const { rootWidth, rootHeight, mainWidth } = await dimensions();
        assert(rootWidth <= 2 && rootHeight <= 2 && mainWidth <= 2, `${title} overflow: ${JSON.stringify({ rootWidth, rootHeight, mainWidth })}`);
      }
      await nav('配置');
      await waitText('生产全量配置');
      const rect = await eventually(() => element('button', '删除', 'main', '', true), 'tooltip trigger');
      await browser.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 });
      await waitText('删除', '[role="tooltip"]');
      const { rootWidth, rootHeight } = await dimensions();
      assert(rootWidth <= 2 && rootHeight <= 2, 'Tooltip adds a viewport scrollbar.');
    });
  }

  await test('Appearance · live switch, reload, and system preference', async () => {
    const emulate = (scheme) => browser.send('Emulation.setEmulatedMedia', {
      features: [{ name: 'prefers-color-scheme', value: scheme }],
    });
    const waitScheme = (scheme) => eventually(() => browser.evaluate((expected) =>
      document.documentElement.dataset.theme === expected &&
      getComputedStyle(document.body).backgroundColor === (expected === 'dark' ? 'rgb(17, 24, 36)' : 'rgb(244, 247, 251)'),
    scheme), `applied ${scheme} theme`);
    await emulate('light');
    await nav('设置');
    await settingsLanguage('外观主题', '暗色');
    await waitScheme('dark');
    await browser.send('Page.reload');
    await waitText('外观主题');
    await waitScheme('dark');
    await click('.ant-select', '', '.setting-row', '外观主题');
    const popupBackground = await browser.evaluate(() =>
      getComputedStyle(document.querySelector('.ant-select-dropdown:not(.ant-select-dropdown-hidden)')).backgroundColor);
    assert.equal(popupBackground, 'rgb(32, 46, 66)');
    await choose('跟随系统');
    await waitScheme('light');
    await emulate('dark');
    await waitScheme('dark');
    await settingsLanguage('外观主题', '亮色');
    await waitScheme('light');
    await settingsLanguage('外观主题', '跟随系统');
    await emulate('light');
    await waitScheme('light');
  });

  await test('Subscription port · retry waits for the edited port to be saved', async () => {
    await nav('设置');
    const row = '本机订阅服务';
    const retry = '重试监听';
    await click('input[role="spinbutton"]', '', '.setting-row', row);
    await browser.send('Input.dispatchKeyEvent', { type: 'keyDown', key: 'ArrowUp', code: 'ArrowUp', windowsVirtualKeyCode: 38 });
    await browser.send('Input.dispatchKeyEvent', { type: 'keyUp', key: 'ArrowUp', code: 'ArrowUp', windowsVirtualKeyCode: 38 });
    await waitText('保存设置');
    const retryDisabled = () => element('button:disabled', retry, '.setting-row', row);
    assert.ok(await retryDisabled(), 'Retry must not bind the saved port while the input shows a different port.');
    await waitText('请先保存设置以应用新端口。');
    await click('button', '保存设置');
    await waitGone('请先保存设置以应用新端口。');
    await click('button', retry, '.setting-row', row);
    await nav('配置');
    await nav('设置');
    await eventually(() => browser.evaluate(() =>
      [...document.querySelectorAll('.setting-row')].some((row) =>
        row.innerText.includes('本机订阅服务') && row.querySelector('input')?.value === '17892')),
    'saved subscription port survives leaving settings');
  });

  await test('i18n · Chinese → English → Chinese, without raw keys', async () => {
    await nav('设置');
    await settingsLanguage('界面语言', 'English');
    await waitText('Settings', 'main h1');
    await waitText('Language');
    const rawKeys = () => browser.evaluate(() => document.querySelector('main').innerText.split('\n')
      .filter((text) => /^(app|nav|cfg|language|settings|delivery|kernel)\.[\w.-]+$/.test(text.trim())));
    assert.deepEqual(await rawKeys(), []);
    await settingsLanguage('Language', '简体中文');
    await waitText('设置', 'main h1');
    await waitText('界面语言');
    assert.deepEqual(await rawKeys(), []);
  });

  await test('Global health · zero console errors, page errors, and unhandled RPCs', async () => {
    assert.deepEqual(errors, []);
  });
} finally {
  try { await browser?.close(); } finally { await server.close(); }
}

const passed = results.filter(Boolean).length;
console.log(`${passed}/${results.length} passed in ${(performance.now() - started).toFixed(0)} ms · ${errors.filter(({ kind }) => kind === 'console.error').length} console errors · ${errors.filter(({ kind }) => kind === 'pageerror').length} page errors · ${errors.filter(({ details }) => details.includes('Unhandled RPC:')).length} unhandled RPCs`);
if (passed !== results.length) process.exitCode = 1;
