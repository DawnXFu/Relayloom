"use client";

/** Real Electron/preload/main/backend smoke run for the configuration workbench. */

import type { Check, DesktopBridge, ProbeBridge, Result, SaveResult } from './types';
import { runIssue40SelfCheck, waitForBackendReady } from './selfcheck-issue40';

function unwrap<T>(result: Result<T>, operation: string): T {
  if (!result.ok) throw new Error(`${operation}: ${result.error.code}: ${result.error.message}`);
  return result.data;
}

function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}

export async function runSelfCheck(onLog: (line: string) => void) {
  const api = window.desktop as DesktopBridge;
  const probe = window.__probe as ProbeBridge;
  if (!api || !probe) throw new Error('selfcheck needs the Electron experiment bridge');
  const checks: Check[] = [];
  async function check(id: string, run: () => Promise<string> | string): Promise<void> {
    try {
      checks.push({ id, surface: 'renderer', status: 'pass', detail: await run() });
      onLog(`PASS ${id}`);
    } catch (error) {
      const detail = String((error as Error)?.message ?? error).slice(0, 300);
      checks.push({ id, surface: 'renderer', status: 'fail', detail });
      onLog(`FAIL ${id}: ${detail}`);
    }
  }

  await check('renderer-isolation', () => {
    const globals = window as unknown as Record<string, unknown>;
    assert(globals.require === undefined && globals.process === undefined, 'host APIs leaked to renderer');
    assert(globals.desktop && globals.__probe, 'named bridge missing');
    return 'renderer has no Node globals; named bridge is available';
  });

  await check('configuration-default-navigation', () => {
    assert(document.querySelector('[data-pc-testid="nav-configs"]'), 'configuration navigation missing');
    assert(document.querySelector('[data-pc-testid="route-configs"]:not([hidden])'), 'configuration page is not the first route');
    for (const removed of ['devices', 'releases']) {
      assert(!document.querySelector(`[data-pc-testid="nav-${removed}"]`), `${removed} navigation remains`);
    }
    return 'first route is configuration; device and release tabs absent';
  });

  await check('bridge-operations-reduced', () => {
    const expected: Record<string, string[]> = {
      system: ['health', 'session'],
      policy: ['getCurrent', 'save', 'validate', 'listVersions', 'getVersion', 'deleteVersion'],
      configs: ['list', 'get', 'create', 'update', 'delete'],
      generation: ['create', 'list', 'get', 'cancel'],
      sources: ['list', 'create', 'get', 'update', 'delete', 'refresh'],
      personalRules: ['list', 'create', 'update', 'delete', 'reorder'],
      versions: ['list', 'get', 'delete'],
      downloads: ['saveArtifact', 'saveBundle', 'readQrPreview'],
      lifecycle: ['status', 'requestQuit', 'openLogs', 'onStatus'],
    };
    const groups = Object.keys(api as object).sort();
    assert(JSON.stringify(groups) === JSON.stringify(Object.keys(expected).sort()), `unexpected bridge groups: ${groups}`);
    for (const [group, names] of Object.entries(expected)) {
      const actual = Object.keys((api as unknown as Record<string, Record<string, unknown>>)[group]).sort();
      assert(JSON.stringify(actual) === JSON.stringify(names.sort()), `${group}: unexpected operations ${actual}`);
    }
    return 'preload exposes exactly the named configuration/version operations';
  });

  await check('api-version-2-session', async () => {
    await waitForBackendReady(api);
    const session = unwrap(await api.system.session(), 'system.session');
    assert(session.api_version === '2', `unexpected API version ${session.api_version}`);
    assert(session.targets.map((target) => target.output_format).join(',') === 'mihomo,node_links,singbox', 'target table differs');
    assert(session.limits.max_nodes_per_source === 64 && session.capability_revision >= 1, 'limits missing');
    assert(!('csrf_token' in session), 'renderer received the CSRF token');
    return `api_version=${session.api_version}, targets=${session.targets.length}, no credential leaked`;
  });

  await check('retired-bridge-operations-rejected', async () => {
    for (const operation of ['devices.list', 'releases.list', 'sources.migrationPreview', 'sources.replaceNodes', 'system.capabilities']) {
      const result = await probe.unknownOperation(operation);
      assert(!result.ok && result.error.code === 'UNKNOWN_OPERATION', `${operation} was accepted`);
    }
    return 'all five removed operation families rejected by main';
  });

  const base = await runIssue40SelfCheck(onLog);
  checks.push(...base.checks);
  const saveResults: SaveResult[] = [...base.saveResults];

  await check('version-bundle-native-download', async () => {
    assert(base.uiConfig, 'configuration UI did not produce a config id');
    const versions = unwrap(await api.versions.list({ config_id: base.uiConfig.id }), 'versions.list');
    const version = versions.items.find((item) => item.state === 'complete');
    assert(version && version.artifacts.length > 0, 'complete version is missing');
    const result = unwrap(await api.downloads.saveBundle({ version_id: version.id }), 'downloads.saveBundle');
    saveResults.push(result);
    const mode = unwrap(await api.lifecycle.status(), 'lifecycle.status').saveMode ?? 'saved';
    const expected = mode === 'cancel' ? 'cancelled' : mode === 'fail' ? 'failed' : 'saved';
    assert(result.status === expected, `bundle download ${result.status}, expected ${expected}`);
    return `version ${version.id} bundle ${result.status} through DownloadItem`;
  });

  await check('negative-probes-all-rejected', async () => {
    for (const result of [
      await probe.rawFetch('https://example.invalid/'),
      await probe.shellExec('whoami'),
      await probe.writeArbitraryPath('somewhere'),
      await probe.downloadUrl('https://example.invalid/artifact'),
    ]) assert(!result.ok, 'generic host operation succeeded');
    return 'arbitrary network, shell, file and external download operations rejected';
  });

  await check('close-to-tray-round-trip', async () => {
    const before = unwrap(await api.lifecycle.status(), 'lifecycle.status');
    const closed = unwrap(await probe.closeToTray(), 'probe.closeToTray');
    assert(!closed.destroyed, 'closing destroyed the window');
    if (before.tray === 'created') assert(closed.hidden, 'tray-ready window was not hidden');
    const restored = unwrap(await probe.restoreWindow(), 'probe.restoreWindow');
    assert(restored.visible && !restored.destroyed, 'window did not restore');
    return `tray=${before.tray}; window remained alive and was restored`;
  });

  if (probe.kind === 'restart') {
    await check('configuration-persists-across-restart', async () => {
      const handoff = unwrap(await probe.restartHandoff(), 'probe.restartHandoff');
      assert(handoff.config_id, 'previous process did not hand off a configuration');
      const config = unwrap(await api.configs.get(handoff.config_id), 'configs.get after restart');
      assert(config.id === handoff.config_id && config.revision === handoff.config_revision, 'configuration changed across restart');
      return `configuration ${config.id} revision ${config.revision} persisted across app relaunch`;
    });
  }

  return {
    startedAt: base.startedAt,
    checks,
    saveResults,
    quitRefusals: base.quitRefusals,
    uiConfig: base.uiConfig,
    policyState: base.policyState,
  };
}
