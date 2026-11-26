import type { Check, DesktopBridge, ProbeBridge, Result, SaveResult } from './types';
import { waitForBackendReady } from './selfcheck-issue40';

const pause = (milliseconds: number) => new Promise((resolve) => setTimeout(resolve, milliseconds));
const TASK_ID = 'gLegacy000000000';
const VERSION_ID = 'rLegacy000000000';
const ARTIFACT_ID = 'aMihomo000000000';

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

export async function runIssue43SelfCheck(onLog: (line: string) => void) {
  const api = window.desktop as DesktopBridge;
  const probe = window.__probe as ProbeBridge;
  if (!api || !probe || probe.kind !== 'issue43') throw new Error('issue43 selfcheck needs the migration fixture and experiment bridge');

  const startedAt = new Date().toISOString();
  const checks: Check[] = [];
  const saveResults: SaveResult[] = [];
  const quitRefusals: Array<{ status: string; reason?: string; activeTaskId?: string | null }> = [];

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

  await check('issue43-existing-task-opened', async () => {
    await waitForBackendReady(api);
    const session = unwrap(await api.system.session(), 'system.session');
    assert(session.api_version === '2', 'desktop did not connect to API 2');
    await click('[data-pc-testid="nav-generation"]');
    const card = await waitFor('migrated generation task in the workbench', () => {
      const candidate = visible('[data-pc-testid="generation-task"]');
      return candidate?.dataset.taskId === TASK_ID && candidate.dataset.taskState === 'succeeded' ? candidate : null;
    });
    const task = unwrap(await api.generation.get(TASK_ID), 'generation.get');
    assert(task.version_id === VERSION_ID, 'historical task is not attached to the migrated version');
    assert(task.targets.some((target) => target.target === 'mihomo' && target.state === 'succeeded'), 'historical Mihomo target is missing');
    assert(card.dataset.taskId === task.id, 'the visible task does not match the backend task');
    return `workbench opened historical task ${task.id} with version ${task.version_id}`;
  });

  await check('issue43-existing-version-opened', async () => {
    const version = unwrap(await api.versions.get(VERSION_ID), 'versions.get');
    assert(version.state === 'complete', 'migrated version is not complete');
    assert(version.artifacts.some((artifact) => artifact.id === ARTIFACT_ID && artifact.kind === 'mihomo_yaml'), 'historical YAML metadata is missing');
    await click('[data-pc-testid="nav-versions"]');
    const row = await waitFor('migrated version row', () =>
      visible(`[data-pc-testid="version-row"][data-version-id="${VERSION_ID}"]`),
    );
    const open = row.querySelector<HTMLElement>('[data-pc-testid="version-open"]');
    assert(open, 'the migrated version has no details action');
    open.click();
    await waitFor('historical artifact download action', () =>
      visible(`[data-artifact-id="${ARTIFACT_ID}"] [data-pc-testid="version-download-artifact"]`),
    );
    return `version page opened historical version ${version.id} and its original YAML artifact`;
  });

  await check('issue43-electron-legacy-artifact-saved', async () => {
    await click(`[data-artifact-id="${ARTIFACT_ID}"] [data-pc-testid="version-download-artifact"]`);
    const notice = await waitFor('successful Electron save notice', () => {
      const page = visible('[data-pc-testid="versions-page"]');
      if (!page) return null;
      return Array.from(page.querySelectorAll<HTMLElement>('*')).find((item) =>
        item.childElementCount === 0 && (item.textContent ?? '').trim().startsWith('已保存 '),
      ) ?? null;
    }, 30000);
    return `the version page saved historical artifact ${ARTIFACT_ID}: ${(notice.textContent ?? '').trim()}`;
  });

  return { startedAt, checks, saveResults, quitRefusals, uiConfig: null, policyState: null };
}
