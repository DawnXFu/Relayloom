import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { spawn, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const repositoryRoot = path.resolve(root, '..');
/*
 * Revision binding for the crash-scenario report, matching the `source` shape
 * the experiment path writes (commit / dirty / worktree). Read-only: two git
 * queries, no product state touched. A failed query records `error` instead of
 * inventing a commit, so an unattributable report is visibly unattributable.
 */
function sourceBinding() {
  const scrub = value => String(value == null ? '' : value)
    .split(repositoryRoot).join('<worktree>')
    .split(repositoryRoot.split(path.sep).join('/')).join('<worktree>')
    .slice(0, 200);
  const git = (...args) => spawnSync('git', args, { cwd: repositoryRoot, encoding: 'utf8', timeout: 10000 });
  const head = git('rev-parse', '--short', 'HEAD');
  const status = git('status', '--porcelain');
  const binding = {
    commit: head.status === 0 ? head.stdout.trim() : null,
    dirty: status.status === 0 ? status.stdout.trim() !== '' : null,
    worktree: '<worktree>',
  };
  if (head.status !== 0 || status.status !== 0) {
    binding.error = scrub(head.stderr || status.stderr || 'git unavailable');
  }
  return binding;
}
let product;
let stage;
const logPath = () => path.join(product, 'logs', 'main.log');
const electron = process.env.PC_SELFTEST_EXECUTABLE || path.join(root, 'node_modules', 'electron', 'dist', 'electron.exe');
const checks = [];
let child;
const pause = ms => new Promise(r => setTimeout(r, ms));
const alive = pid => { try { process.kill(pid, 0); return true; } catch { return false; } };
const lines = () => fs.existsSync(logPath()) ? fs.readFileSync(logPath(), 'utf8').trim().split('\n').map(s => JSON.parse(s)) : [];
async function until(test, label, timeout = 90000) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const value = test();
    if (value) return value;
    if (lines().some(l => l.message?.includes('OWNER_SCENARIO_FAILED'))) throw new Error(`${label}: renderer scenario failed`);
    await pause(50);
  }
  throw new Error(`${label}: timeout`);
}
function launch(kind) {
  return spawn(electron, process.env.PC_SELFTEST_EXECUTABLE ? ['--pc-experiment=1'] : [root, '--pc-experiment=1'], {
    cwd: root, windowsHide: true, stdio: 'ignore',
    env: { ...process.env, PC_EXPERIMENT_DATA_DIR: product, PC_EXPERIMENT_RUN_KIND: kind,
      PC_EXPERIMENT_TRAY_FAIL: kind === 'owner-tray' ? '1' : '0', PC_EXPERIMENT_HOLD_MS: '1500', PC_EXPERIMENT_HOLD_STAGE: stage, PC_EXPERIMENT_READY_TIMEOUT_MS: '40000' },
  });
}
try {
 for (stage of ['snapshot', 'parsing', 'compiling', 'validating', 'rendering', 'staging', 'committing']) {
  product = fs.mkdtempSync(path.join(os.tmpdir(), 'pc-owner-'));
  child = launch(`owner-crash:${stage}`);
  await until(() => lines().some(l => l.message?.includes('OWNER_CRASH_READY:')), 'crash checkpoint');
  const backend = lines().filter(l => l.event === 'backend-ready').at(-1).servingPid;
  if (!alive(backend)) throw new Error('backend was not alive before crash');
  const stateBefore = JSON.parse(fs.readFileSync(path.join(product, 'data', 'state.json')));
  const running = Object.values(stateBefore.tasks).find(t => t.state === 'running');
  if (!running || running.stage !== stage) throw new Error('no running task at crash');
  // Terminate only Electron's main process. No /T: child reclamation must be
  // caused by the product's owner pipe, not by this test killing the tree.
  const kill = spawnSync('taskkill', ['/PID', String(child.pid), '/F'], { windowsHide: true });
  if (kill.status !== 0) throw new Error('main process kill failed');
  await until(() => !alive(backend), 'owned backend reclamation', 10000);
  checks.push({ id: `${stage}:main-hard-kill-reclaims-owned-backend`, status: 'pass', detail: 'Only Electron main was terminated; serving Python exited without a tree kill.' });
  child = launch('owner-recovery');
  await until(() => lines().some(l => l.message?.includes('OWNER_RECOVERY_OK:')), 'recovery checkpoint');
  await until(() => child.exitCode !== null, 'normal quit after recovery');
  if (child.exitCode !== 0) throw new Error(`recovery exit ${child.exitCode}`);
  const serving = lines().filter(l => l.event === 'backend-ready').at(-1).servingPid;
  if (alive(serving)) throw new Error('backend remained after normal quit');
  checks.push({ id: `${stage}:recovery-interrupted-and-published`, status: 'pass', detail: 'Restart reacquired data lock; interrupted task and diagnostics rendered; prior release and current manifest survived; no automatic submit; explicit resubmit succeeded; normal quit left no backend.' });
 }
  product = fs.mkdtempSync(path.join(os.tmpdir(), 'pc-owner-tray-'));
  stage = 'rendering';
  child = launch('owner-tray');
  await until(() => lines().some(l => l.message?.includes('OWNER_TRAY_OK:')), 'tray failure');
  await until(() => child.exitCode !== null, 'tray failure quit');
  if (child.exitCode !== 0) throw new Error('tray failure exit was not clean');
  checks.push({ id: 'tray-failure-keeps-operable-window', status: 'pass', detail: 'Tray creation threw; warning rendered; real win.close() during generation kept window visible and refused shutdown; after cancellation reached terminal the app exited.' });
} catch (error) {
  checks.push({ id: 'owner-lifecycle-acceptance', status: 'fail', detail: String(error.message).replaceAll(product, '<synthetic-product>') });
  // Cleanup is limited to the exact process this harness spawned. The product
  // pipe must reclaim its backend; there is no broad process-name cleanup.
  if (child && child.exitCode === null) child.kill();
} finally {
  const expected = ['snapshot', 'parsing', 'compiling', 'validating', 'rendering', 'staging', 'committing'].flatMap(stage => [`${stage}:main-hard-kill-reclaims-owned-backend`, `${stage}:recovery-interrupted-and-published`]);
  expected.push('tray-failure-keeps-operable-window');
  const ok = checks.length === expected.length && expected.every(id => checks.some(c => c.id === id && c.status === 'pass'));
  const report = { command: 'npm run selfcheck:owner', checks, expected, exit_code: ok ? 0 : 1,
    /** The revision (and whether it was dirty) that produced this run. */
    source: sourceBinding(),
    limitations: ['Stage-boundary hard kills are covered; power loss during individual OS writes and the post-manifest/pre-task-state publication gap are not injected.'] };
  fs.mkdirSync(path.join(root, 'evidence'), { recursive: true });
  fs.writeFileSync(process.env.PC_OWNER_REPORT || path.join(root, 'evidence', 'owner-report.json'), `${JSON.stringify(report, null, 2)}\n`);
  console.log(JSON.stringify(report));
  process.exitCode = report.exit_code;
}
