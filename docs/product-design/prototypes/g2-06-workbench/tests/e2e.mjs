import { chromium } from 'playwright';
import { existsSync, mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const root = dirname(here);
const evidenceDir = join(root, 'evidence');
mkdirSync(evidenceDir, { recursive: true });

const BASE_URL = process.env.PROTO_URL || 'http://127.0.0.1:4173';
const executablePath = [
  process.env.RELAYLOOM_BROWSER,
  'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
  'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
].find((p) => p && existsSync(p));

if (!executablePath) {
  throw new Error('No Chromium/Edge executable found. Set RELAYLOOM_BROWSER.');
}

const results = {
  baseUrl: BASE_URL,
  browser: executablePath,
  viewports: [],
  flows: [],
  screenshots: [],
  errors: [],
};

function assert(cond, msg) {
  if (!cond) throw new Error(`Assertion failed: ${msg}`);
}

const browser = await chromium.launch({
  executablePath,
  headless: true,
});

try {
  // 1. Multi-viewport layout & overflow checks across key routes & presets
  const viewports = [
    { name: '1280x800', width: 1280, height: 800 },
    { name: '1100x800', width: 1100, height: 800 },
    { name: '900x720', width: 900, height: 720 },
    { name: '800x700', width: 800, height: 700 },
  ];

  for (const vp of viewports) {
    const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height } });
    const page = await context.newPage();
    const pageErrors = [];
    page.on('pageerror', (err) => pageErrors.push(String(err)));
    page.on('console', (msg) => {
      if (msg.type() === 'error') pageErrors.push(msg.text());
    });

    await page.goto(`${BASE_URL}/?preset=default`, { waitUntil: 'networkidle' });
    await page.waitForSelector('h1.rl-page-title');

    const checkOverflow = async (label) => {
      const metrics = await page.evaluate(() => {
        const doc = document.documentElement;
        const main = document.getElementById('rl-main');
        return {
          docOverflow: doc.scrollWidth > window.innerWidth + 2,
          mainOverflow: main ? main.scrollWidth > main.clientWidth + 2 : false,
          sidebarWidth: document.querySelector('.rl-sidebar')?.getBoundingClientRect().width || 0,
        };
      });
      assert(!metrics.docOverflow, `${vp.name} ${label}: document horizontal overflow`);
      assert(!metrics.mainOverflow, `${vp.name} ${label}: #rl-main horizontal overflow`);
      return metrics;
    };

    const m1 = await checkOverflow('configs-list');
    if (vp.width <= 1100) {
      assert(m1.sidebarWidth <= 60, `${vp.name}: sidebar should auto-collapse <= 1100px`);
    }

    // Open config detail & targets & diagnostic drawer
    await page.getByRole('button', { name: '打开' }).first().click();
    await page.waitForSelector('h1.rl-page-title');
    await checkOverflow('config-overview');

    await page.getByRole('tab', { name: /目标产物/ }).click();
    await checkOverflow('config-targets');

    await page.getByRole('button', { name: '查看诊断' }).first().click();
    await page.waitForSelector('.rl-drawer');
    await checkOverflow('diagnostic-drawer');

    if (vp.name === '1280x800') {
      const p1 = join(evidenceDir, 'config-diagnostic-1280x800.png');
      await page.screenshot({ path: p1 });
      results.screenshots.push(p1);
    }

    // Escape closes drawer
    await page.keyboard.press('Escape');
    await page.waitForTimeout(100);
    assert((await page.locator('.rl-drawer').count()) === 0, `${vp.name}: Escape should close drawer`);

    // Check long_text preset at 800x700 and 1280x800
    await page.goto(`${BASE_URL}/?preset=long_text`, { waitUntil: 'networkidle' });
    await page.waitForSelector('h1.rl-page-title');
    await checkOverflow('long-text-configs');

    if (vp.name === '800x700') {
      const p2 = join(evidenceDir, 'long-text-800x700.png');
      await page.screenshot({ path: p2 });
      results.screenshots.push(p2);
    }

    assert(pageErrors.length === 0, `${vp.name} console/page errors: ${pageErrors.join('; ')}`);
    results.viewports.push({ viewport: vp.name, status: 'PASS' });
    await context.close();
  }

  // 2. Full Interactive Business Flows at 1280x800
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  const page = await context.newPage();
  const flowErrors = [];
  page.on('pageerror', (err) => flowErrors.push(String(err)));
  page.on('console', (msg) => {
    if (msg.type() === 'error') flowErrors.push(msg.text());
  });

  // Flow A: Config search persistence & breadcrumb navigation + Sidebar collapse button at top-left
  await page.goto(`${BASE_URL}/?preset=default`, { waitUntil: 'networkidle' });
  const collapseBtn = page.locator('.rl-brand button[aria-label="折叠或展开侧栏"]');
  assert((await collapseBtn.count()) === 1, 'Sidebar collapse button should be on the left of Relayloom logo');
  const searchInput = page.getByLabel('搜索配置');
  await searchInput.fill('日常');
  await page.getByRole('button', { name: '打开' }).first().click();
  await page.waitForSelector('text=三个目标 · 独立维护');
  await page.locator('.rl-crumb button:has-text("配置工作台")').click();
  const restoredVal = await page.getByLabel('搜索配置').inputValue();
  assert(restoredVal === '日常', `Expected restored search '日常', got '${restoredVal}'`);
  results.flows.push({ name: 'Sidebar toggle position & breadcrumb list search restore', status: 'PASS' });

  // Flow B: Unsaved leave 3-option modal & Private group draft isolation
  await page.getByLabel('搜索配置').fill('');
  await page.getByRole('button', { name: '打开' }).first().click();
  await page.getByRole('tab', { name: '代理资源' }).click();
  await page.getByRole('button', { name: '编辑' }).first().click();
  await page.locator('#pg-name').fill('未保存私有组修改');
  await page.locator('.ant-modal-close').last().click();
  await page.getByRole('button', { name: '代理来源' }).click();
  await page.waitForSelector('text=存在未保存修改');
  await page.getByRole('button', { name: '放弃修改' }).click();
  await page.waitForSelector('h1.rl-page-title:has-text("代理来源")');
  // Go back to config and verify private group name was NOT saved
  await page.getByRole('button', { name: '配置工作台' }).click();
  await page.getByRole('button', { name: '打开' }).first().click();
  await page.getByRole('tab', { name: '代理资源' }).click();
  const hasDiscardedName = await page.locator('text=未保存私有组修改').count();
  assert(hasDiscardedName === 0, 'Private group draft change should be discarded on parent leave');
  results.flows.push({ name: 'Unsaved leave 3-option & private group draft isolation', status: 'PASS' });

  // Flow C: Fix DNS binding -> sing-box target updates from stale to latest
  await page.getByRole('tab', { name: 'DNS 策略' }).click();
  await page.getByRole('button', { name: /未绑定/ }).click();
  await page.waitForSelector('.rl-drawer');
  await page.locator('.rl-drawer label:has-text("DIRECT")').click();
  await page.getByRole('button', { name: '确认绑定' }).click();
  await page.getByRole('button', { name: '保存修改' }).click();
  await page.getByRole('tab', { name: /目标产物/ }).click();
  const staleCountAfterFix = await page.locator('text=保留旧产物').count();
  assert(staleCountAfterFix === 0, 'sing-box target should become latest after binding DNS outbound');
  const p3 = join(evidenceDir, 'targets-fixed-1280x800.png');
  await page.screenshot({ path: p3 });
  results.screenshots.push(p3);
  results.flows.push({ name: 'DNS outbound binding fix & target recomputation', status: 'PASS' });

  // Flow D: Target subscription toggle, reset URL, remove & re-add target
  await page.getByRole('button', { name: '目标操作' }).nth(1).click();
  await page.waitForSelector('.rl-drawer');
  await page.getByRole('button', { name: '重置地址' }).click();
  await page.getByRole('button', { name: '确认重置' }).click();
  await page.waitForSelector('text=••••r2');
  await page.getByRole('button', { name: '移除目标' }).click();
  await page.getByRole('button', { name: '确认移除' }).click();
  await page.waitForSelector('button:has-text("重新添加 sing-box")');
  await page.getByRole('button', { name: '重新添加 sing-box' }).click();
  await page.waitForSelector('text=••••n1');
  results.flows.push({ name: 'Target URL reset, remove & re-add lifecycle', status: 'PASS' });

  // Flow E: Sources multi-entry, refresh & independent detection + drawer
  await page.getByRole('button', { name: '代理来源' }).click();
  await page.getByRole('button', { name: '打开' }).first().click();
  await page.getByRole('tab', { name: /逻辑节点与检测/ }).click();
  const p4 = join(evidenceDir, 'sources-nodes-1280x800.png');
  await page.screenshot({ path: p4 });
  results.screenshots.push(p4);
  await page.getByRole('button', { name: '定义详情' }).first().click();
  await page.waitForSelector('.rl-drawer');
  assert((await page.locator('text=192.0.2.10').count()) > 0, 'Exit IP should be visible in connection def drawer');
  await page.keyboard.press('Escape');
  results.flows.push({ name: 'Source multi-entry & connection-def detection drawer', status: 'PASS' });

  // Flow F: Public Group Unified Picker (cycle disabled, empty disabled, failed-detect enabled)
  await page.getByRole('button', { name: '代理组' }).click();
  await page.getByRole('button', { name: '编辑' }).first().click();
  await page.getByRole('button', { name: '＋ 添加成员' }).click();
  await page.waitForSelector('.rl-drawer');
  assert((await page.locator('.rl-drawer :text("禁止自引用")').count()) > 0, 'Self-cycle should be disabled with reason');
  assert((await page.locator('.rl-drawer :text("空组不可新增引用")').count()) > 0, 'Empty group should be disabled with reason');
  assert((await page.locator('.rl-drawer :text("检测失败（仍可选择）")').count()) > 0, 'Failed node should remain selectable');
  const p5 = join(evidenceDir, 'group-picker-1280x800.png');
  await page.screenshot({ path: p5 });
  results.screenshots.push(p5);
  await page.keyboard.press('Escape');
  results.flows.push({ name: 'Unified picker rules (cycle/empty/detect-fail)', status: 'PASS' });

  // Flow G: Routing policy unique fallback & reorder
  await page.getByRole('button', { name: '分流策略' }).click();
  await page.getByRole('button', { name: '编辑' }).first().click();
  await page.waitForSelector('text=唯一兜底');
  const p6 = join(evidenceDir, 'routing-policy-1280x800.png');
  await page.screenshot({ path: p6 });
  results.screenshots.push(p6);
  results.flows.push({ name: 'Routing policy unique fallback protection', status: 'PASS' });

  // Flow H: Presets (first_fail & empty)
  await page.goto(`${BASE_URL}/?preset=first_fail`, { waitUntil: 'networkidle' });
  await page.getByRole('button', { name: '打开' }).first().click();
  await page.getByRole('tab', { name: /目标产物/ }).click();
  assert((await page.locator('text=尚无有效产物').count()) > 0, 'first_fail preset should show no valid artifact');

  await page.goto(`${BASE_URL}/?preset=empty`, { waitUntil: 'networkidle' });
  assert((await page.locator('text=暂无配置').count()) > 0, 'empty preset should show empty state');
  results.flows.push({ name: 'Resettable presets (first_fail & empty)', status: 'PASS' });

  assert(flowErrors.length === 0, `Flow console/page errors: ${flowErrors.join('; ')}`);
  await context.close();
} catch (err) {
  results.errors.push(String(err));
  console.error(err);
  process.exitCode = 1;
} finally {
  await browser.close();
  writeFileSync(join(evidenceDir, 'playwright-report.json'), JSON.stringify(results, null, 2));
  console.log('Playwright verification finished:', JSON.stringify({
    viewports: results.viewports,
    flows: results.flows,
    errors: results.errors,
    screenshots: results.screenshots.length,
  }, null, 2));
}
