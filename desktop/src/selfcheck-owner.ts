import type { Config, GenerationTask, Result } from './types';

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
function unwrap<T>(result: Result<T>): T {
  if (!result.ok) throw new Error(`${result.error.code}: ${result.error.message}`);
  return result.data;
}
function assert(ok: unknown, message: string): asserts ok {
  if (!ok) throw new Error(message);
}

async function makeConfig(name: string): Promise<Config> {
  const api = window.desktop!;
  const policy = unwrap(await api.policy.getCurrent());
  let sources = unwrap(await api.sources.list());
  let source = sources.items.find((item) => item.kind === 'inline' && item.enabled);
  if (!source) {
    source = unwrap(await api.sources.create({
      kind: 'inline',
      name: `${name}-source`,
      nodes: [{
        alias: 'synthetic-node',
        uri: 'vless://61111111-2222-3333-4444-555555555555@owner.example.invalid:443?security=reality&flow=xtls-rprx-vision&type=tcp&sni=example.invalid&pbk=AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE&sid=ab',
      }],
    }));
    sources = unwrap(await api.sources.list());
    source = sources.items.find((item) => item.id === source!.id)!;
  }
  assert(source?.id, 'inline source id missing');
  return unwrap(await api.configs.create({
    name,
    policy_revision: policy.revision,
    sources: [{ source_id: source.id }],
  }));
}

const generationBody = (config: Config) => ({
  config_id: config.id,
  config_revision: config.revision,
  targets: ['mihomo'] as ('mihomo')[],
  retry_of: null,
});

async function awaitTerminal(task: GenerationTask, timeout = 600): Promise<GenerationTask> {
  const api = window.desktop!;
  let current = task;
  for (let index = 0; !['succeeded', 'failed', 'cancelled', 'interrupted', 'partial'].includes(current.state); index += 1) {
    assert(index < timeout, `generation ${task.id} timed out`);
    await pause(100);
    current = unwrap(await api.generation.get(task.id));
  }
  return current;
}

/** Isolated lifecycle scenario used by the owner-crash selfcheck runner. */
export async function runOwnerScenario(kind: string) {
  const stage = kind.startsWith('owner-crash:') ? kind.split(':')[1]! : 'rendering';
  const api = window.desktop!;
  for (let index = 0; ; index += 1) {
    const status = unwrap(await api.lifecycle.status());
    if (status.phase === 'ready') break;
    assert(index < 400 && status.phase !== 'failed', 'backend did not become ready');
    await pause(100);
  }

  if (kind.startsWith('owner-crash') || kind === 'owner-tray') {
    const config = await makeConfig(`owner-crash-${Date.now()}`);
    const body = generationBody(config);
    const published = await awaitTerminal(unwrap(await api.generation.create(body, crypto.randomUUID())));
    assert(published.state === 'succeeded' && published.version_id, 'seed config generation failed');
    const active = unwrap(await api.generation.create(body, crypto.randomUUID()));
    let task = active;
    for (let index = 0; task.stage !== stage; index += 1) {
      assert(index < 200 && !['failed', 'succeeded', 'cancelled', 'interrupted', 'partial'].includes(task.state), 'crash task did not reach requested stage');
      await pause(50);
      task = unwrap(await api.generation.get(task.id));
    }
    if (kind === 'owner-tray') {
      assert(unwrap(await api.lifecycle.status()).tray === 'failed', 'tray failure was not exercised');
      const closed = unwrap(await window.__probe!.closeToTray());
      assert(!closed.hidden && !closed.destroyed, 'failed tray hid/destroyed the window');
      const status = unwrap(await api.lifecycle.status());
      assert(status.quitRefused && status.phase === 'ready', 'active task did not block close');
      assert(document.querySelector('[data-pc-testid="tray-failure-warning"]'), 'tray failure not reported in UI');
      unwrap(await api.generation.cancel(task.id));
      for (let index = 0; ; index += 1) {
        const current = unwrap(await api.generation.get(task.id));
        if (current.state === 'cancelled') break;
        assert(index < 300, 'cancel never reached terminal');
        await pause(50);
      }
      console.log('OWNER_TRAY_OK:failed tray kept window visible; active close refused; terminal cancel permits quit');
      unwrap(await api.lifecycle.requestQuit());
      return;
    }
    console.log(`OWNER_CRASH_READY:${JSON.stringify({ task: task.id, version: published.version_id, config: config.id })}`);
    return; // The external harness kills Electron, never the backend directly.
  }

  const before = unwrap(await api.generation.list({ limit: 100 }));
  const interrupted = before.items.find((item) => item.state === 'interrupted');
  assert(interrupted && interrupted.diagnostics.length, 'no interrupted task/diagnostic recovered');
  const published = before.items.find((item) => item.state === 'succeeded' && item.version_id);
  assert(published?.version_id, 'published task version was lost');
  const version = unwrap(await api.versions.get(published.version_id));
  assert(version.artifacts.length > 0, 'published version artifacts were lost');
  document.querySelector<HTMLElement>('[data-pc-testid="nav-generation"]')!.click();
  for (let index = 0; ; index += 1) {
    const card = document.querySelector('[data-pc-testid="generation-task"]');
    if (card?.getAttribute('data-task-state') === 'interrupted') break;
    assert(index < 100, 'interrupted task not rendered');
    await pause(100);
  }
  const after = unwrap(await api.generation.list({ limit: 100 }));
  assert(after.items.length === before.items.length, 'restart auto-submitted a task');
  const configs = unwrap(await api.configs.list());
  const config = configs.items.find((item) => item.id === published.snapshot_revisions.config_id);
  assert(config, 'published config snapshot is no longer available');
  const retry = await awaitTerminal(unwrap(await api.generation.create(generationBody(config), crypto.randomUUID())));
  assert(retry.state === 'succeeded' && retry.version_id, 'generation after crash failed');
  console.log('OWNER_RECOVERY_OK:interrupted task displayed; version intact; no replay; config generation succeeded after restart');
  unwrap(await api.lifecycle.requestQuit());
}
