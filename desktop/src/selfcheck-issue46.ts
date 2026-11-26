import type { Check, Config, DesktopBridge, ProbeBridge, Result, SaveResult } from './types';
import { waitForBackendReady } from './selfcheck-issue40';

const pause = (milliseconds: number) => new Promise((resolve) => setTimeout(resolve, milliseconds));

function unwrap<T>(result: Result<T>, operation: string): T {
  if (!result.ok) throw new Error(`${operation}: ${result.error.code}: ${result.error.message}`);
  return result.data;
}

function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}

function visible(selector: string): HTMLElement | null {
  for (const item of Array.from(document.querySelectorAll<HTMLElement>(selector))) {
    if (!item.closest('[hidden]')) return item;
  }
  return null;
}

async function waitFor<T>(label: string, probe: () => T | null | undefined | false, timeout = 15000): Promise<T> {
  const deadline = Date.now() + timeout;
  while (Date.now() <= deadline) {
    const result = probe();
    if (result !== null && result !== undefined && result !== false) return result;
    await pause(100);
  }
  throw new Error(`timed out waiting for ${label}`);
}

async function click(selector: string): Promise<void> {
  const element = visible(selector);
  assert(element, `no visible element for ${selector}`);
  element.click();
  await pause(250);
}

async function typeInto(selector: string, value: string): Promise<void> {
  const element = visible(selector) as HTMLInputElement | null;
  assert(element, `no visible input for ${selector}`);
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set;
  setter?.call(element, value);
  element.dispatchEvent(new Event('input', { bubbles: true }));
  await pause(150);
}

async function chooseOption(selector: string, label: string): Promise<void> {
  const element = visible(selector);
  assert(element, `no visible selector for ${selector}`);
  element.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
  await pause(200);
  const option = await waitFor(`option ${label}`, () => {
    const dropdowns = Array.from(document.querySelectorAll<HTMLElement>('.ant-select-dropdown:not(.ant-select-dropdown-hidden)'));
    for (const dropdown of dropdowns) {
      const found = Array.from(dropdown.querySelectorAll<HTMLElement>('.ant-select-item-option'))
        .find((item) => (item.textContent ?? '').trim() === label);
      if (found) return found;
    }
    return null;
  });
  option.click();
  await pause(250);
}

export async function runIssue46SelfCheck(onLog: (line: string) => void) {
  const api = window.desktop as DesktopBridge;
  const probe = window.__probe as ProbeBridge;
  if (!api || !probe || probe.kind !== 'issue46') {
    throw new Error('issue46 selfcheck needs the experiment bridge');
  }

  const startedAt = new Date().toISOString();
  const checks: Check[] = [];
  const saveResults: SaveResult[] = [];
  const quitRefusals: Array<{ status: string; reason?: string; activeTaskId?: string | null }> = [];
  let config: Config | null = null;
  let configId: string | null = null;
  let taskId: string | null = null;
  let versionId: string | null = null;
  let artifactId: string | null = null;

  async function check(id: string, run: () => Promise<string>): Promise<void> {
    try {
      const detail = await run();
      checks.push({ id, surface: 'renderer', status: 'pass', detail });
      onLog(`PASS ${id}`);
    } catch (error) {
      const detail = String((error as Error)?.message ?? error).slice(0, 300);
      checks.push({ id, surface: 'renderer', status: 'fail', detail });
      onLog(`FAIL ${id}: ${detail}`);
    }
  }

  await check('issue46-config-saved-through-ui', async () => {
    await waitForBackendReady(api);
    const session = unwrap(await api.system.session(), 'system.session');
    assert(session.api_version === '2', 'desktop did not connect to API 2');
    const policy = unwrap(await api.policy.getCurrent(), 'policy.getCurrent');
    const singboxPolicy = structuredClone(policy.document);
    singboxPolicy.ordered_rules = [{ type: 'match', target: 'REJECT' }];
    singboxPolicy.rule_sources = [];
    singboxPolicy.dns_intent = {
      ...singboxPolicy.dns_intent,
      default_resolvers: [singboxPolicy.dns_intent.default_resolvers[0]!],
      private_domains: [],
      proxy_resolution: 'client_default',
    };

    await click('[data-pc-testid="nav-policy"]');
    await waitFor('policy editor page', () => visible('[data-pc-testid="policy-page"]'));
    await click('[data-pc-testid="policy-tab-json"]');
    const textarea = visible('[data-pc-testid="policy-json-textarea"]') as HTMLTextAreaElement | null;
    assert(textarea, 'policy JSON editor is missing');
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set;
    assert(setter, 'policy JSON editor value setter is missing');
    setter.call(textarea, JSON.stringify(singboxPolicy, null, 2));
    textarea.dispatchEvent(new Event('input', { bubbles: true }));
    await pause(200);
    await click('[data-pc-testid="policy-save"]');

    let savedPolicy: typeof policy | null = null;
    for (let index = 0; index < 80 && savedPolicy === null; index += 1) {
      const result = await api.policy.getCurrent();
      if (!result.ok) throw new Error(`policy.getCurrent: ${result.error.code}: ${result.error.message}`);
      if (result.data.revision > policy.revision) savedPolicy = result.data;
      else await pause(100);
    }
    assert(savedPolicy, 'policy editor did not save a new revision');
    assert(savedPolicy.document.rule_sources.length === 0, 'policy editor did not save sing-box rule sources');
    assert(savedPolicy.document.ordered_rules.length === 1, 'policy editor did not save the sing-box test rules');
    assert(savedPolicy.document.dns_intent.default_resolvers.length === 1, 'policy editor did not save the sing-box test resolver');

    const source = unwrap(await api.sources.create({
      kind: 'inline',
      name: `issue46-source-${Date.now()}`,
      nodes: [{
        alias: 'issue46-synthetic-node',
        uri: 'vless://11111111-2222-3333-4444-555555555555@node.example.invalid:443?security=reality&flow=xtls-rprx-vision&type=tcp&sni=cdn.example.invalid&pbk=AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE&sid=ab&fp=chrome#issue46-synthetic-node',
      }],
    }), 'sources.create');

    await click('[data-pc-testid="nav-configs"]');
    await waitFor('configuration page', () => visible('[data-pc-testid="configs-page"]'));
    await waitFor('configuration form', () => visible('[data-pc-testid="config-name"]'));
    await click('[data-pc-testid="config-refresh"]');
    await waitFor('new inline source loaded on configuration page', () =>
      visible('[data-pc-testid="route-configs"] .ant-empty') === null,
    );
    await click('[data-pc-testid="config-new"]');
    const name = `issue46-config-${Date.now()}`;
    await typeInto('[data-pc-testid="config-name"]', name);
    await chooseOption('[data-pc-testid="config-source-picker"]', source.name);
    await click('[data-pc-testid="config-save"]');

    for (let index = 0; index < 80 && config === null; index += 1) {
      const result = await api.configs.list();
      if (result.ok) config = result.data.items.find((item) => item.name === name) ?? null;
      else if (!['ECONNRESET', 'ECONNREFUSED', 'BACKEND_NOT_READY'].includes(result.error.code)) {
        throw new Error(`configs.list: ${result.error.code}: ${result.error.message}`);
      }
      if (config === null) await pause(100);
    }
    assert(config, 'configuration was not saved through the UI');
    configId = config.id;
    assert(config.policy_revision === savedPolicy.revision, 'saved config did not pin the sing-box test policy revision');
    assert(config.sources.length === 1 && config.sources[0]?.source_id === source.id, 'saved config lost its source');
    return `saved ${config.name} revision ${config.revision} with its source and policy revision`;
  });

  await check('issue46-singbox-selected-and-generated', async () => {
    assert(config, 'configuration is missing');
    await click('[data-pc-testid="nav-generation"]');
    await waitFor('generation page', () => visible('[data-pc-testid="generation-page"]'));
    await chooseOption(
      '[data-pc-testid="generation-config-picker"]',
      `${config.name} · 配置修订 ${config.revision} · 策略修订 ${config.policy_revision}`,
    );
    const targetSelector = visible('[data-pc-testid="generation-target-selector"]');
    assert(targetSelector, 'generation target selector is missing');
    const targetControl = (target: string) => {
      const control = visible(`[data-pc-testid="generation-target-${target}"]`);
      assert(control, `generation target ${target} is missing`);
      const input = control.matches('input[type="checkbox"]')
        ? control as HTMLInputElement
        : control.querySelector<HTMLInputElement>('input[type="checkbox"]');
      const isChecked = () => input
        ? input.checked
        : control.getAttribute('aria-checked') === 'true'
          || control.classList.contains('ant-checkbox-wrapper-checked')
          || Boolean(control.querySelector('.ant-checkbox-checked'));
      assert(input || control.hasAttribute('aria-checked') || control.querySelector('.ant-checkbox'),
        `generation target ${target} has no observable checkbox: ${control.outerHTML.slice(0, 240)}`);
      return { control, isChecked };
    };
    for (const target of ['mihomo', 'node_links']) {
      const { control, isChecked } = targetControl(target);
      if (isChecked()) {
        control.click();
        await pause(250);
      }
    }
    const singboxTarget = targetControl('singbox');
    if (!singboxTarget.isChecked()) {
      singboxTarget.control.click();
      await pause(250);
    }
    const selected = Array.from(targetSelector.querySelectorAll<HTMLInputElement>('input[type="checkbox"]:checked'))
      .map((input) => input.value);
    assert(selected.length === 1 && selected[0] === 'singbox', `selected targets were ${selected.join(', ')}`);
    await click('[data-pc-testid="generation-start"]');

    const card = await waitFor('terminal sing-box generation task', () => {
      const candidate = visible('[data-pc-testid="generation-task"]');
      return candidate && ['succeeded', 'partial', 'failed', 'cancelled', 'interrupted'].includes(candidate.dataset.taskState ?? '')
        ? candidate
        : null;
    }, 90000);
    taskId = card.dataset.taskId ?? null;
    assert(taskId, 'generation task id is missing');
    const task = unwrap(await api.generation.get(taskId), 'generation.get');
    assert(task.state === 'succeeded', `generation ended in ${task.state}`);
    assert(task.snapshot_revisions.config_id === config.id, 'task config snapshot id is wrong');
    assert(task.snapshot_revisions.config_revision === config.revision, 'task config snapshot revision is wrong');
    assert(task.targets.length === 1, `expected one target, found ${task.targets.length}`);
    assert(task.targets[0]?.target === 'singbox' && task.targets[0]?.state === 'succeeded', 'sing-box target did not succeed');

    const status = await waitFor('visible sing-box target status', () => {
      const row = visible('[data-pc-testid="generation-target-run"][data-target-id="singbox"]');
      return row?.dataset.targetState === 'succeeded' ? row : null;
    });
    assert(status.dataset.targetId === 'singbox', 'visible target status is not sing-box');
    assert(task.version_id, 'successful sing-box task has no version id');
    versionId = task.version_id;
    const version = unwrap(await api.versions.get(versionId), 'versions.get');
    const artifact = version.artifacts.find((item) => item.target === 'singbox' && item.kind === 'singbox_json');
    assert(artifact, 'singbox_json artifact metadata is missing');
    assert(artifact.filename.endsWith('.json'), 'sing-box artifact filename is not JSON');
    artifactId = artifact.id;
    const downloadButton = await waitFor('sing-box JSON download button', () =>
      visible(`[data-pc-testid="generation-download-artifact"][data-target="singbox"][data-artifact-id="${artifact.id}"]`),
    );
    assert(downloadButton.dataset.artifactId === artifact.id, 'download button does not match the published artifact');
    return `task ${task.id} marked sing-box succeeded and published JSON artifact ${artifact.id}`;
  });

  await check('issue46-electron-singbox-json-downloaded', async () => {
    assert(versionId && artifactId, 'sing-box artifact is missing');
    await click(`[data-pc-testid="generation-download-artifact"][data-target="singbox"][data-artifact-id="${artifactId}"]`);
    const result = await waitFor('Electron sing-box save result', () => {
      const element = visible('[data-pc-testid="generation-download-result"]');
      return element?.dataset.saveStatus ? element : null;
    }, 30000);
    const mode = unwrap(await api.lifecycle.status(), 'lifecycle.status').saveMode ?? 'saved';
    const expected = mode === 'cancel' ? 'cancelled' : mode === 'fail' ? 'failed' : 'saved';
    assert(result.dataset.saveStatus === expected, `Electron download ended with ${result.dataset.saveStatus}; expected ${expected}`);
    assert(expected === 'saved', `Electron could not save the sing-box JSON in ${mode} mode`);
    return `Electron DownloadItem saved sing-box JSON artifact ${artifactId}`;
  });

  const savedConfig = configId ? await api.configs.get(configId) : null;
  const uiConfig = savedConfig?.ok
    ? { id: savedConfig.data.id, revision: savedConfig.data.revision }
    : null;
  return {
    startedAt,
    checks,
    saveResults,
    quitRefusals,
    uiConfig,
    policyState: null,
  };
}
