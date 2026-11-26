import { createRoot } from 'react-dom/client';
import { ReleaseManager } from '../../src/features/releases/ReleaseManager';
import { StartupProvider } from '../../src/app/startup';
import { RouterProvider, useRouter } from '../../src/app/router';

const delay = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));
let revision = 1;
let releaseId = 'old';
const release = (id: string) => ({ id, created_at: '2026-10-20', task_id: id, policy_version: 'test',
  validation_scope: 'static_only', devices: [{ device_id: 'device', device_name: '合成设备', device_revision: 1 }],
  artifacts: [{ id: `artifact-${id}`, device_id: 'device', kind: 'mihomo_yaml', filename: `${id}.yaml`, size_bytes: 10 }] });
const ok = (data: unknown) => Promise.resolve({ ok: true, data });
let currentReads = 0;
let holdNextRead = false;
let failReads = false;
let resolveHeldRead: (() => void) | undefined;
function readCurrent() {
  currentReads++;
  if (failReads) return Promise.resolve({ ok: false, error: { code: 'BACKEND_EXITED', message: 'synthetic offline' } });
  const snapshot = { revision, devices: [{ device_id: 'device', release_id: releaseId, artifact_ids: [`artifact-${releaseId}`], policy_version: 'test', stale: false, archived: false }] };
  if (holdNextRead) {
    holdNextRead = false;
    return new Promise(resolve => { resolveHeldRead = () => resolve({ ok: true, data: snapshot }); });
  }
  return ok(snapshot);
}
// Deliberately implement only the existing read operations; any unexpected
// generation, restore or download/write call fails the regression.
Object.defineProperty(window, 'desktop', { value: {
  lifecycle: { onStatus: () => () => {}, status: () => ok({ phase: 'ready', instanceVerified: true }) },
  releases: {
    current: readCurrent,
    list: () => ok({ items: releaseId === 'old' ? [release('old')] : [release(releaseId), release('old')], next_cursor: null }),
    get: (id: string) => ok(release(id)),
  },
} });

function Navigation() {
  const { navigate } = useRouter();
  return <><button id="leave" onClick={() => navigate('/devices')}>leave</button><button id="return" onClick={() => navigate('/releases')}>return</button></>;
}
createRoot(document.getElementById('root')!).render(
  <RouterProvider initial="/releases"><StartupProvider><Navigation /><ReleaseManager /></StartupProvider></RouterProvider>,
);
async function waitFor(label: string, predicate: () => boolean, timeout = 6000) {
  const deadline = Date.now() + timeout;
  while (!predicate() && Date.now() < deadline) await delay(25);
  if (!predicate()) throw new Error(label);
}
function current(id: string) {
  return !!document.querySelector(`[data-pc-testid="current-device-release"][data-release-id="${id}"]`);
}
async function run() {
  await waitFor('initial current version was not rendered', () => current('old'));
  revision = 2; releaseId = 'new'; // atomic publication, without route change or manual refresh
  await waitFor('current version stayed old after publication while page remained open', () => current('new'));
  const newRow = document.querySelector('[data-pc-testid="release-history-row"][data-release-id="new"]');
  const oldRow = document.querySelector('[data-pc-testid="release-history-row"][data-release-id="old"]');
  if (!newRow?.textContent?.includes('当前版本') || oldRow?.textContent?.includes('当前版本')) throw new Error('current badge did not move to the newly published version');
  if (!document.querySelector('[data-artifact-id="artifact-new"]')) throw new Error('download still points to old artifact');
  document.getElementById('leave')!.click();
  await delay(100);
  const reads = currentReads;
  await delay(2300);
  if (currentReads !== reads) throw new Error('inactive page kept polling');
  revision = 3; releaseId = 'return';
  document.getElementById('return')!.click();
  await waitFor('route return did not read latest version', () => current('return'));
  holdNextRead = true;
  await waitFor('no background read to exercise cancellation', () => !!resolveHeldRead);
  document.getElementById('leave')!.click();
  await delay(100);
  revision = 4; releaseId = 'latest';
  document.getElementById('return')!.click();
  await waitFor('latest version did not load on return', () => current('latest'));
  resolveHeldRead!();
  await delay(100);
  if (!current('latest')) throw new Error('late background response overwrote the newer snapshot');
  failReads = true;
  await waitFor('background failure not visible', () => !!document.querySelector('[data-pc-testid="releases-error"]')?.textContent?.includes('自动读取版本失败'));
  if (!current('latest')) throw new Error('background failure erased existing downloads');
  const failedReads = currentReads;
  await delay(2300);
  if (currentReads !== failedReads) throw new Error('background failure kept retrying automatically');
  failReads = false; revision = 5; releaseId = 'recovered';
  (document.querySelector('[data-pc-testid="releases-refresh"]') as HTMLButtonElement).click();
  await waitFor('manual refresh did not recover', () => current('recovered'));
  console.log('REGRESSION: PASS current mapping, badge and download update without refresh; inactive polling stops; late responses ignored; offline data preserved; manual refresh recovers');
}
run().catch(error => console.log(`REGRESSION: FAIL ${error.message}`));
