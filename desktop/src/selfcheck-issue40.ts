import type { Check, Config, DesktopBridge, ProbeBridge, Result, SaveResult } from './types';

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

export async function waitForBackendReady(api: DesktopBridge): Promise<void> {
  const deadline = Date.now() + 45_000;
  let lastDetail = 'lifecycle status unavailable';
  while (Date.now() < deadline) {
    const result = await api.lifecycle.status();
    if (result.ok) {
      const status = result.data;
      if (status.phase === 'ready' && status.instanceVerified) return;
      if (status.phase === 'failed') {
        const failure = status.failure;
        const code = failure?.code ?? 'BACKEND_START_FAILED';
        const message = failure?.message ?? 'unknown startup failure';
        throw new Error(`backend startup failed — ${code}: ${message}`);
      }
      lastDetail = `phase=${status.phase}, instanceVerified=${status.instanceVerified}`;
    } else {
      lastDetail = `${result.error.code}: ${result.error.message}`;
    }
    await pause(150);
  }
  throw new Error(`backend did not become ready within 45000 ms — ${lastDetail}`);
}

async function click(selector: string): Promise<void> {
  const element = visible(selector);
  assert(element, `no visible element for ${selector}`);
  element.click();
  await pause(200);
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

export async function runIssue40SelfCheck(onLog: (line: string) => void) {
  const api = window.desktop as DesktopBridge;
  const probe = window.__probe as ProbeBridge;
  if (!api || !probe) throw new Error('issue40 selfcheck needs the experiment bridge');

  const startedAt = new Date().toISOString();
  const checks: Check[] = [];
  const saveResults: SaveResult[] = [];
  const quitRefusals: Array<{ status: string; reason?: string; activeTaskId?: string | null }> = [];
  let sourceId: string | null = null;
  let configId: string | null = null;
  let taskId: string | null = null;
  let versionId: string | null = null;
  let artifactId: string | null = null;
  let nodeArtifactId: string | null = null;
  let yamlFilename: string | null = null;
  let savedStatus: string | null = null;

  async function check(id: string, run: () => Promise<string> | string): Promise<void> {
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

  await check('issue40-config-create-through-ui', async () => {
    await waitForBackendReady(api);
    const session = unwrap(await api.system.session(), 'system.session');
    assert(session.api_version === '2' && session.targets.length >= 2, 'session handshake is not API 2');
    const policy = unwrap(await api.policy.getCurrent(), 'policy.getCurrent');
    const source = unwrap(await api.sources.create({
      kind: 'inline',
      name: `issue40-source-${Date.now()}`,
      nodes: [{
        alias: 'issue40-synthetic-node',
        uri: 'vless://11111111-2222-3333-4444-555555555555@node.example.invalid:443?security=reality&flow=xtls-rprx-vision&type=tcp&sni=cdn.example.invalid&pbk=AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE&sid=ab#issue40-synthetic-node',
      }],
    }), 'sources.create');
    sourceId = source.id;

    await click('[data-pc-testid="nav-configs"]');
    await waitFor('configuration page', () => visible('[data-pc-testid="configs-page"]'));
    await waitFor('configuration form', () => visible('[data-pc-testid="config-name"]'));
    await click('[data-pc-testid="config-refresh"]');
    await waitFor('new inline source loaded on configuration page', () =>
      visible('[data-pc-testid="route-configs"] .ant-empty') === null,
    );
    await click('[data-pc-testid="config-new"]');
    const name = `issue40-config-${Date.now()}`;
    await typeInto('[data-pc-testid="config-name"]', name);
    await chooseOption('[data-pc-testid="config-source-picker"]', source.name);
    await click('[data-pc-testid="config-save"]');

    let saved: Config | null = null;
    for (let index = 0; index < 80 && saved === null; index += 1) {
      const result = await api.configs.list();
      if (result.ok) {
        saved = result.data.items.find((item) => item.name === name) ?? null;
      } else if (!['ECONNRESET', 'ECONNREFUSED', 'BACKEND_NOT_READY'].includes(result.error.code)) {
        throw new Error(`configs.list: ${result.error.code}: ${result.error.message}`);
      }
      if (saved === null) await pause(100);
    }
    assert(saved, 'config was not saved through the UI');
    configId = saved.id;
    assert(saved.policy_revision === policy.revision, 'config did not pin the current policy revision');
    assert(saved.sources.length === 1 && saved.sources[0]?.source_id === source.id, 'config did not retain its selected source');
    return `created ${saved.name} revision ${saved.revision} with ordered source ${source.id}`;
  });

  await check('issue40-config-reopen-through-ui', async () => {
    assert(configId, 'config was not created by the preceding UI check');
    const detail = unwrap(await api.configs.get(configId), 'configs.get');
    assert(detail.id === configId && detail.sources[0]?.source_id === sourceId, 'reopened config differs from saved config');
    const label = `${detail.name} · 修订 ${detail.revision}`;
    await click('[data-pc-testid="config-new"]');
    await chooseOption('[data-pc-testid="config-picker"]', label);
    await waitFor('reopened configuration name', () => {
      const field = visible('[data-pc-testid="config-name"]') as HTMLInputElement | null;
      return field?.value === detail.name ? field : null;
    });
    return `reopened ${detail.id} revision ${detail.revision} from the saved configuration picker`;
  });

  await check('issue40-config-mihomo-generation', async () => {
    assert(configId, 'config is missing');
    const detail = unwrap(await api.configs.get(configId), 'configs.get before generation');

    await click('[data-pc-testid="nav-generation"]');
    await waitFor('generation page', () => visible('[data-pc-testid="generation-page"]'));
    await chooseOption('[data-pc-testid="generation-config-picker"]', `${detail.name} · 配置修订 ${detail.revision} · 策略修订 ${detail.policy_revision}`);
    const targetSelector = visible('[data-pc-testid="generation-target-selector"]');
    assert(targetSelector, 'generation target selector is missing');
    const selectedTargets = targetSelector.querySelectorAll('input[type="checkbox"]:checked').length;
    assert(selectedTargets === 3, `expected Mihomo, sing-box and node-links selected by default, found ${selectedTargets}`);
    await click('[data-pc-testid="generation-start"]');

    const card = await waitFor('terminal configuration task', () => {
      const candidate = visible('[data-pc-testid="generation-task"]');
      return candidate && ['succeeded', 'failed', 'cancelled', 'interrupted', 'partial'].includes(candidate.dataset.taskState ?? '')
        ? candidate
        : null;
    }, 90000);
    taskId = card.dataset.taskId ?? null;
    assert(taskId, 'successful task id is missing');
    const task = unwrap(await api.generation.get(taskId), 'generation.get');
    assert(task.state === 'partial', `generation ended in ${task.state}; default sing-box must fail independently`);
    assert(task.version_id, 'partial task has no version_id');
    versionId = task.version_id;
    assert(task.snapshot_revisions.config_id === detail.id, 'task snapshot has the wrong config id');
    assert(task.snapshot_revisions.config_revision === detail.revision, 'task snapshot has the wrong config revision');
    assert(task.targets.some((target) => target.target === 'mihomo' && target.state === 'succeeded'), 'Mihomo target did not succeed');
    assert(task.targets.some((target) => target.target === 'node_links' && target.state === 'succeeded'), 'node-links target did not succeed');
    const singboxTarget = task.targets.find((target) => target.target === 'singbox');
    assert(singboxTarget?.state === 'failed', 'default-policy sing-box target should fail independently');
    assert(singboxTarget.diagnostics.some((diagnostic) => diagnostic.severity === 'error'), 'sing-box failure has no error diagnostic');
    const version = unwrap(await api.versions.get(task.version_id), 'versions.get');
    const artifact = version.artifacts.find((item) => item.target === 'mihomo' && item.kind === 'mihomo_yaml');
    assert(artifact, 'Mihomo YAML artifact is missing');
    artifactId = artifact.id;
    const nodeArtifact = version.artifacts.find((item) => item.target === 'node_links' && item.kind === 'nodes_text');
    assert(nodeArtifact, 'node-links text artifact is missing');
    assert(version.artifacts.some((item) => item.target === 'node_links' && item.kind === 'qr_png'), 'node-links QR artifact is missing');
    nodeArtifactId = nodeArtifact.id;
    assert(version.config_id === detail.id && version.config_revision === detail.revision, 'version did not pin the config snapshot');
    return `task ${task.id} published Mihomo and node-links in version ${version.id}; sing-box failed independently under the default policy`;
  });

  await check('issue40-electron-yaml-download', async () => {
    assert(versionId && artifactId, 'version artifact is missing');
    await click('[data-pc-testid="generation-download-yaml"]');
    const result = await waitFor('native YAML download result', () => {
      const element = visible('[data-pc-testid="generation-download-result"]');
      return element?.dataset.saveStatus ? element : null;
    }, 30000);
    savedStatus = result.dataset.saveStatus ?? null;
    yamlFilename = result.textContent ?? null;
    const mode = unwrap(await api.lifecycle.status(), 'lifecycle.status').saveMode ?? 'saved';
    const expected = mode === 'cancel' ? 'cancelled' : mode === 'fail' ? 'failed' : 'saved';
    assert(savedStatus === expected, `Electron download ended with ${savedStatus}; expected ${expected}`);
    assert(yamlFilename, 'the UI did not report the native save result');
    return `Electron DownloadItem ${expected} artifact ${artifactId} through the UI`;
  });

  await check('issue41-electron-node-links-download', async () => {
    assert(versionId && nodeArtifactId, 'node-links version artifact is missing');
    await click(`[data-pc-testid="generation-download-artifact"][data-artifact-id="${nodeArtifactId}"]`);
    const result = await waitFor('native node-links download result', () => {
      const element = visible('[data-pc-testid="generation-download-result"]');
      return element?.dataset.saveStatus ? element : null;
    }, 30000);
    const mode = unwrap(await api.lifecycle.status(), 'lifecycle.status').saveMode ?? 'saved';
    const expected = mode === 'cancel' ? 'cancelled' : mode === 'fail' ? 'failed' : 'saved';
    assert(result.dataset.saveStatus === expected, `Electron node-links download ended with ${result.dataset.saveStatus}; expected ${expected}`);
    return `Electron DownloadItem ${expected} node-links artifact ${nodeArtifactId} through the UI`;
  });

  await check('issue40-version-index-and-page', async () => {
    assert(versionId, 'version id is missing');
    const versions = unwrap(await api.versions.list({ limit: 20, config_id: configId ?? undefined }), 'versions.list');
    assert(versions.items.some((item) => item.id === versionId), 'version is absent from versions.list');
    const version = unwrap(await api.versions.get(versionId), 'versions.get');
    assert(version.artifacts.some((item) => item.id === artifactId && item.filename.endsWith('.yaml')), 'version artifact metadata is missing');
    await click('[data-pc-testid="nav-versions"]');
    await waitFor('version page', () => visible('[data-pc-testid="versions-page"]'));
    await waitFor('generated version row', () => visible(`[data-pc-testid="version-row"][data-version-id="${versionId}"]`));
    return `versions.list/get and the mounted version page expose version ${version.id}`;
  });

  const saved = configId ? await api.configs.get(configId) : null;
  const uiConfig = saved?.ok ? { id: saved.data.id, revision: saved.data.revision } : null;
  return { startedAt, checks, saveResults, quitRefusals, uiConfig, policyState: null };
}
