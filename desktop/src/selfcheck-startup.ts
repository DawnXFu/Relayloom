/**
 * Scripted self-check for the startup-failure surface (renderer half).
 *
 * This run is pointed at a data directory whose instance lock is held by
 * another process (the orchestrator holds it), so the app must fail *visibly*:
 * phase `failed` with the reason 「另一个实例正在使用数据目录」, the log folder,
 * a retry action — and no workbench that pretends the list it cannot read is
 * empty. It is a separate short run with its own fixed manifest
 * (`checks.startup.manifest.json`): the three workbench manifests require the
 * full workbench check set, and this run cannot produce it because there is no
 * backend to talk to. Both manifests are complete and fixed — neither run can
 * shrink its own denominator.
 */

import type { BridgeError, Check, DesktopBridge, ProbeBridge, Result, StatusPayload } from './types';

export interface StartupCheckReport {
  startedAt: string;
  checks: Check[];
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function expect(condition: unknown, message: string): void {
  if (!condition) throw new Error(message);
}

function element<T extends HTMLElement = HTMLElement>(selector: string): T | null {
  return document.querySelector<T>(selector);
}

function visibleElement<T extends HTMLElement = HTMLElement>(selector: string): T | null {
  for (const node of Array.from(document.querySelectorAll<T>(selector))) {
    if (!node.closest('[hidden]')) return node;
  }
  return null;
}

async function waitFor<T>(
  what: string,
  probe: () => T | null | undefined | false,
  timeoutMs = 30000,
): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const value = probe();
    if (value !== null && value !== undefined && value !== false) return value;
    if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}`);
    await delay(150);
  }
}

function text(selector: string): string {
  return element(selector)?.textContent ?? '';
}

export async function runStartupSelfCheck(onLog: (line: string) => void): Promise<StartupCheckReport> {
  const bridge = window.desktop as DesktopBridge | undefined;
  const probe = window.__probe as ProbeBridge | undefined;
  if (!bridge || !probe) {
    throw new Error('self-check requires the experiment bridge (--rl-experiment=1)');
  }

  const startedAt = new Date().toISOString();
  const checks: Check[] = [];

  async function check(id: string, fn: () => Promise<string> | string): Promise<void> {
    try {
      const detail = await fn();
      checks.push({ id, surface: 'renderer', status: 'pass', detail });
      onLog(`PASS ${id}`);
    } catch (error) {
      const detail = String((error as Error).message ?? error).slice(0, 220);
      checks.push({ id, surface: 'renderer', status: 'fail', detail });
      onLog(`FAIL ${id}: ${detail}`);
    }
  }

  const failureStatus = async (): Promise<StatusPayload> => {
    const result: Result<StatusPayload> = await bridge.lifecycle.status();
    const error = result.ok === false ? (result as { error: BridgeError }).error : null;
    expect(result.ok === true, `lifecycle.status failed: ${error?.code ?? 'unknown'}`);
    const data = (result as { ok: true; data: StatusPayload }).data;
    expect(data.phase === 'failed', `the app is not in the failed state (phase=${data.phase})`);
    return data;
  };

  await check('startup-failure-surface', async () => {
    const banner = await waitFor('the startup failure banner', () =>
      visibleElement('[data-pc-testid="startup-failure"]'),
    );
    const status = await failureStatus();
    const code = text('[data-pc-testid="startup-code"]');
    expect(code === 'INSTANCE_LOCKED', `the shown failure code is "${code}"`);
    expect(
      status.failure?.code === 'INSTANCE_LOCKED',
      `the status payload carries ${status.failure?.code ?? 'no code'}`,
    );
    const reason = text('[data-pc-testid="startup-reason"]');
    expect(
      reason.includes('另一个实例正在使用数据目录'),
      `the failure reason is not the locked-data-directory message: ${reason}`,
    );
    expect(reason === status.failure?.message, 'the shown reason is not the payload reason');
    const logPath = text('[data-pc-testid="startup-log-path"]');
    expect(logPath && logPath === status.logsDirPath, `the shown log path does not match lifecycle status: "${logPath}"`);
    expect(logPath.includes('logs'), `the shown log path does not point at the log folder: ${logPath}`);
    expect(
      visibleElement('[data-pc-testid="startup-open-logs"]') !== null,
      'the log folder shortcut is missing',
    );
    expect(visibleElement('[data-pc-testid="startup-retry"]') !== null, 'the retry action is missing');
    expect(visibleElement('[data-pc-testid="startup-phase"]') === null, 'the banner is not in the failure state');
    expect(banner !== null, 'no failure banner rendered');
    return `window shows INSTANCE_LOCKED with "${reason.slice(0, 24)}…", the log folder ${logPath}, a retry action and the open-log folder shortcut (phase ${status.phase}, instanceVerified ${String(status.instanceVerified)})`;
  });

  await check('startup-failure-retry-keeps-failure', async () => {
    const before = await failureStatus();
    const retry = await waitFor('the retry action', () => visibleElement('[data-pc-testid="startup-retry"]'));
    retry.click();
    await delay(700);
    const after = await failureStatus();
    expect(
      after.failure?.code === before.failure?.code,
      `the retry changed the failure code to ${after.failure?.code ?? 'none'}`,
    );
    const banner = await waitFor('the failure banner after the retry', () =>
      visibleElement('[data-pc-testid="startup-failure"]'),
    );
    expect(banner !== null, 'the failure banner disappeared after the retry');
    expect(
      text('[data-pc-testid="startup-reason"]').includes('另一个实例正在使用数据目录'),
      'the reason text changed after the retry',
    );
    const status = await bridge.lifecycle.status();
    expect(status.ok === true, 'the app stopped answering the bridge after a retry');
    return `retry re-checked the startup; the lock is still held, so the same failure (${after.failure?.code}) stayed on screen and the app is still alive`;
  });

  await check('startup-failure-no-workbench-data', async () => {
    expect(visibleElement('[data-pc-testid="route-configs"]') !== null, 'configuration page did not mount');
    expect(visibleElement('[data-pc-testid="configs-page"]') === null, 'failed startup displayed saved configuration data');
    expect(visibleElement('[data-pc-testid="version-row"]') === null, 'failed startup displayed version data');
    expect(visibleElement('[data-pc-testid="startup-failure"]') !== null, 'startup failure is not visible');
    return 'configuration and version data remain unavailable; failure banner stays visible';
  });

  onLog(`startup self-check finished: ${checks.filter((c) => c.status === 'pass').length}/${checks.length} passed`);
  return { startedAt, checks };
}

/** Real Electron startup with a mismatched /session version, no workbench. */
export async function runVersionMismatchSelfCheck(onLog: (line: string) => void): Promise<StartupCheckReport> {
  const bridge = window.desktop as DesktopBridge | undefined;
  const probe = window.__probe as ProbeBridge | undefined;
  if (!bridge || !probe || probe.kind !== 'startup-version-mismatch') {
    throw new Error('version mismatch check requires the dedicated Electron experiment run');
  }

  const startedAt = new Date().toISOString();
  const checks: Check[] = [];
  const expectedMessage = '后端与界面版本不匹配，请整包更新。';
  try {
    await waitFor('the API mismatch failure banner', () =>
      visibleElement('[data-pc-testid="startup-failure"]'),
    );
    const result = await bridge.lifecycle.status();
    if (!result.ok) throw new Error(`lifecycle.status failed: ${result.error.code}`);
    const status = result.data;
    expect(status.phase === 'failed', `expected phase failed, got ${status.phase}`);
    expect(status.failure?.code === 'API_VERSION_MISMATCH', `unexpected failure code ${status.failure?.code}`);
    expect(status.instanceVerified === false, 'mismatched backend was accepted');
    expect(text('[data-pc-testid="startup-code"]') === 'API_VERSION_MISMATCH', 'failure code is not visible');
    expect(text('[data-pc-testid="startup-reason"]') === expectedMessage, 'mismatch message is not visible');
    expect(status.failure?.message === expectedMessage, 'visible message differs from main status');
    checks.push({ id: 'version-mismatch-visible-failure', surface: 'renderer', status: 'pass', detail: 'phase=failed, code=API_VERSION_MISMATCH, exact update message visible' });
    onLog('PASS version-mismatch-visible-failure');
  } catch (error) {
    const detail = String((error as Error).message ?? error).slice(0, 220);
    checks.push({ id: 'version-mismatch-visible-failure', surface: 'renderer', status: 'fail', detail });
    onLog(`FAIL version-mismatch-visible-failure: ${detail}`);
  }

  try {
    expect(visibleElement('[data-pc-testid="route-configs"]') !== null, 'configuration route did not mount');
    expect(visibleElement('[data-pc-testid="configs-page"]') === null, 'configuration workbench loaded on failed startup');
    expect(visibleElement('[data-pc-testid="generation-task"]') === null, 'generation data loaded on failed startup');
    expect(visibleElement('[data-pc-testid="version-row"]') === null, 'version data loaded on failed startup');
    checks.push({ id: 'version-mismatch-no-workbench-data', surface: 'renderer', status: 'pass', detail: 'failed startup exposes no configuration, generation, or version data' });
    onLog('PASS version-mismatch-no-workbench-data');
  } catch (error) {
    const detail = String((error as Error).message ?? error).slice(0, 220);
    checks.push({ id: 'version-mismatch-no-workbench-data', surface: 'renderer', status: 'fail', detail });
    onLog(`FAIL version-mismatch-no-workbench-data: ${detail}`);
  }
  return { startedAt, checks };
}
