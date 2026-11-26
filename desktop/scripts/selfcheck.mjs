#!/usr/bin/env node
/**
 * Self-check orchestrator for the desktop app (the acceptance harness).
 *
 * Runs the real Electron app five times and merges the evidence:
 *
 *   kind            mode    what it proves
 *   --------------  ------  ---------------------------------------------------
 *   workbench       saved   full page + bridge + downloads, real save
 *   workbench       cancel  cancelled DownloadItem semantics
 *   workbench       fail    interrupted DownloadItem semantics
 *   restart         saved   a *second app process* on the data directory the
 *                           last workbench run left: the device created through
 *                           the UI is still listed at the same revision, the
 *                           saved policy revision/document version are intact
 *                           and the *unsaved* policy draft is back in the
 *                           editor (persistence across a full quit/relaunch),
 *                           exactly one backend
 *   startup-        real    pointed at a data directory whose instance lock is
 *   failure                 held by another process: the window must show the
 *                           failure reason + log folder + retry, never an empty
 *                           workbench, and must not adopt the foreign holder
 *
 * Each run starts the real backend through `backend/launch.py` (port 0, runtime
 * bearer token, instance-identity handshake), drives the fixed check set for
 * its kind, quits gracefully, and writes
 * `<product root>/data/selfcheck/<kind>-<mode>.json` plus a PNG screenshot.
 * A run's check ids are verified against the fixed manifest for its kind — a
 * missing id, an extra id or a wrong count fails that run — and this script
 * re-verifies the same manifests on the merged evidence, so no run can pass
 * with a shrunken denominator.
 *
 * Product directories: the self-check relocates the whole product root through
 * `PC_EXPERIMENT_DATA_DIR` (default `%LOCALAPPDATA%/ProxyConverterStackSelfcheck`)
 * so a run never touches the user's real data directory, and the app's own
 * `data-dirs-under-localappdata` check proves the unrelocated default is
 * `%LOCALAPPDATA%/ProxyConverterStack` and that nothing is written into the
 * program directory.
 *
 * Evidence goes to `desktop/evidence/report.json` (sanitized: no tokens, no
 * cookies, no absolute host paths). Nothing here fabricates a result: a missing
 * or malformed run report is recorded as a failure, and this script's own
 * timeout kills the backend a hanging Electron left behind so the next run can
 * take the data directory again.
 */

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const HERE = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(HERE, '..'); // the app (program directory)
const WORKTREE = path.resolve(ROOT, '..'); // repository root (dev checkout)
const LOCALAPPDATA = process.env.LOCALAPPDATA || path.join(os.homedir(), 'AppData', 'Local');

// The relocated product root (seam) and the default one the app asserts.
const PRODUCT_ROOT =
  process.env.PC_EXPERIMENT_DATA_DIR || path.join(LOCALAPPDATA, 'ProxyConverterStackSelfcheck', `run-${Date.now()}-${Math.random().toString(16).slice(2)}`);
const PRODUCT_ROOT_DEFAULT = path.join(LOCALAPPDATA, 'ProxyConverterStack');
const DATA_DIR = path.join(PRODUCT_ROOT, 'data');
const LOG_DIR = path.join(PRODUCT_ROOT, 'logs');
const SELFCHECK_DIR = path.join(DATA_DIR, 'selfcheck');
const HANDOFF_FILE = path.join(DATA_DIR, 'restart-handoff.json');
const EVIDENCE_DIR = path.join(ROOT, 'evidence');
const VERSION_MISMATCH_ONLY = process.argv.includes('--version-mismatch');
const ISSUE43_ONLY = process.argv.includes('--issue43');
const ISSUE46_ONLY = process.argv.includes('--issue46');
const EVIDENCE_FILE = process.env.PC_SELFTEST_REPORT ||
  (VERSION_MISMATCH_ONLY
    ? path.join(EVIDENCE_DIR, 'api-version-mismatch.json')
    : ISSUE43_ONLY
      ? path.join(SELFCHECK_DIR, 'issue43-orchestrator.json')
      : ISSUE46_ONLY
        ? path.join(SELFCHECK_DIR, 'issue46-orchestrator.json')
        : path.join(EVIDENCE_DIR, 'report.json'));

const RUN_KINDS = {
  workbench: 'checks.manifest.json',
  issue40: 'checks.issue40.manifest.json',
  issue43: 'checks.issue43.manifest.json',
  issue46: 'checks.issue46.manifest.json',
  restart: 'checks.restart.manifest.json',
  'startup-failure': 'checks.startup.manifest.json',
  'startup-version-mismatch': 'checks.version-mismatch.manifest.json',
};

const LEGACY_RUNS = [
  { kind: 'workbench', mode: 'saved', timeoutMs: 300_000 },
  { kind: 'workbench', mode: 'cancel', timeoutMs: 300_000 },
  { kind: 'workbench', mode: 'fail', timeoutMs: 300_000 },
  { kind: 'restart', mode: 'saved', timeoutMs: 300_000 },
  { kind: 'startup-failure', mode: 'real', timeoutMs: 240_000 },
];
const RUNS = VERSION_MISMATCH_ONLY
  ? [{ kind: 'startup-version-mismatch', mode: 'real', timeoutMs: 90_000 }]
  : process.argv.includes('--issue40')
    ? [{ kind: 'issue40', mode: 'saved', timeoutMs: 300_000 }]
    : ISSUE43_ONLY
      ? [{ kind: 'issue43', mode: 'saved', timeoutMs: 300_000 }]
      : ISSUE46_ONLY
        ? [{ kind: 'issue46', mode: 'saved', timeoutMs: 300_000 }]
        : LEGACY_RUNS;

/** The synthetic (Chinese) name the `saved` run's download seam uses. */
const SAVE_AS_ARTIFACT = process.env.PC_EXPERIMENT_SAVE_AS_ARTIFACT ||
  (ISSUE46_ONLY ? 'issue46-singbox.json' : '合成配置-中文.yaml');

const NOT_VERIFIED = [
  'Real OS save-dialog interaction is not automated: the saved/cancel/fail runs use the documented PC_EXPERIMENT_SAVE_MODE seam instead of clicking the Windows dialog. The seam drives the DownloadItem transport itself (item.setSavePath / item.cancel / an unwritable target), so the item states, the cancel and the interrupted write are real; only the dialog click is not. The real dialog path (setSaveDialogOptions) exists in main and is exercised only in mode=real.',
  'A write-failure interruption is resumable, and Electron only fires done for a *terminal* state: measured here (Electron 44.9.0 / Windows 11) an unwritable save path makes the item report state "interrupted" through its updated events and then never emit done at all. The transport therefore settles a failed save from the item\'s own interrupted state and cancels the item; resume/pause of such an item is not implemented (no product entry point for it).',
  'A failed DownloadItem cannot report the HTTP status of the transfer: Chromium owns the request. A completed item whose on-disk sha256 does not match the published artifact digest (or whose bytes are a backend error envelope) is mapped to ok:false instead, and the file this attempt created is removed. Non-2xx delivery through the download pipeline is therefore covered by payload verification, not by a status check.',
  'No digest exists for a bundle: the backend publishes artifact digests (which the artifact save verifies) but no bundle digest, so a saved bundle reports sha256MatchesPayload:null and is verified only for completeness (on-disk size == the transport byte count, plus a ZIP signature check).',
  'Progress is captured, not displayed: item.on("updated") is recorded per download (receivedBytes/totalBytes/state, in the result and in main.log) and the saved run asserts at least one update, but no download progress bar exists in the workbench (#17 scope: the devices page). Chromium may coalesce updates for a small payload, so the number of updates is evidence, not a rate.',
  'Large-file behaviour is not measured: the DownloadItem streams straight to disk and main hashes the file in a stream, so no payload sits in the main-process heap, but the synthetic artifacts are small — the streaming claim rests on the code path and the ZIP/length checks, not on a multi-hundred-MB transfer.',
  'The download operations are serialised (one DownloadItem at a time). Two concurrent calls are exercised by downloads-concurrent-serialised and the main-side telemetry check asserts that no two attempts overlapped; a future requirement to run several downloads truly in parallel would need the URL/id correlation this design avoids.',
  'A forged sender frame cannot be probed from inside the page: CSP frame-src is effectively "none" (default-src none), so a hostile iframe cannot even be created. Main still asserts event.senderFrame === mainFrame on every IPC call; a real cross-frame or compromised-renderer attempt is not automated.',
  'The UI checks drive the real DOM but not the OS input layer: the self-check dispatches element.click() and native value setters plus input events (React handles them as real user input), not injected mouse/keyboard events. A real keystroke-level interaction (IME composition for Chinese input, tab order, screen-reader mode) is not covered.',
  'The retry action on the startup-failure surface is asserted to re-check the state and keep the failure visible while another process holds the data-directory lock (main also retries in the background, bounded). It is NOT asserted that the app recovers by itself once the other instance exits: the startup-failure run holds the lock for its whole duration.',
  'The startup-failure run exercises the held-instance-lock failure (the data directory is in use). The other startup failure paths — an invalid interpreter (BACKEND_SPAWN_FAILED) and a handshake mismatch for a foreign service on the port — are implemented and surfaced through the same window, but are not automated here (the lock path also proves "no foreign service is adopted" for this run).',
  'Real tray-icon/menu clicks are not automated. Tray creation failure and window-close refusal while active are exercised separately by selfcheck:owner; normal close-to-tray and restore are exercised here.',
  'The 强制退出 (force-exit) dialog that follows SHUTDOWN_TIMEOUT is a real OS message box and is not automated: in experiment mode the offer is recorded in main.log and in the status payload (exitBlock / forceExitAvailable) and the run fails its shutdown check instead of succeeding silently. The process-tree kill itself is only exercised on the automated branches (experiment cleanup, this script\'s timeout).',
  'Token and Origin hardening (blank/whitespace token treated as unset, bare or non-ASCII bearer → 401, the desktop prefix answering 404/401/403, 503 SHUTDOWN_UNAVAILABLE, the abort and thread-start release of the exit-gate slot) is verified by the backend pytest suite, not by this Electron run.',
  'Abrupt termination at all seven generation stage boundaries and interrupted-task UI recovery are verified separately by npm run selfcheck:owner (evidence/owner-report.json). Power loss during individual filesystem writes and the manifest/task-state publication gap are not injected.',
  'A physically read-only program directory is not part of the automated manifest: the automated data-dirs-under-localappdata check proves the checkable half — no runtime name exists in the program directory and nothing under it changed since the process started. The stronger claim was verified separately by hand: the app was copied to a directory whose ACL refuses file creation and modification (write/append probes refused, reads allowed), and the full workbench run from that copy exited 0 with 45/45 checks. See "Evidence" in desktop/README.md for the exact commands and result.',
  'Portable packaging, PyInstaller freezing, code signing, licensing, a no-dev-environment machine check and per-user installer upgrade behaviour belong to tickets #18/#19 and are not attempted here.',
  'The app links the backend through the developer venv python (PC_EXPERIMENT_PYTHON) and serves the worktree contract; the frozen/packaged backend path and the packaged contract copy are unverified.',
  'Permanent device delete (#17b): the delete is a recycle-bin delete, so the card offers it only for an *archived* device — the live-device refusal (422 INVALID_INPUT) is therefore asserted by calling the same named bridge operation directly, not by clicking a button the UI deliberately disables. The archived paths (the 409 of a stale revision and the successful delete through the confirmation that names the device) are driven end to end through the real dialog. The cascade (node collection + node version snapshots + current-manifest entry removed) is the backend\'s reviewed semantics and is asserted only to the extent that devices.get answers 404 and the row disappears; there is no endpoint left to read the deleted device\'s node versions from.',
  'A renderer *reload* is not automated: no seam reloads the window inside a run (the report is one per process). What IS automated is the stronger case — the unsaved policy draft written by one app process is restored into the editor of the next process after a full quit and relaunch (policy-draft-restored-across-quit), which is the same code path a reload uses. The explicit-discard path is exercised through the real 重新读取（丢弃草稿）button.',
  'Drag-and-drop reordering (dnd-kit, the same @dnd-kit/* dependencies and SortableArea/useRowDnd wiring the reviewed web app uses) is ported and builds, but no check injects a pointer drag: a synthetic pointer sequence is not the same as an OS-level drag with pointer capture. The order requirement that IS asserted is end-to-end — the group order the editor shows after an edit is the order the backend stores (policy-save-and-reread).',
  'The capability diagnostics asserted for policy are the backend\'s own (CAPABILITY_UNSUPPORTED/CAPABILITY_LIMITED from core.policy): the check drives a mihomo-only rule source with a shadowrocket device in use and compares the rendered message with the string the backend returned by bridge.validate. Those are the *static* capability-table semantics; whether a real client honours the rendered config is unverified, as the /capabilities document itself says.',
  'Transport/backend failures while editing the policy (a lost session, a restarted or exited backend) are recoverable by construction — the bridge client maps them to NetworkError, the page keeps its draft in state (and in the renderer-local draft store) and offers a manual retry — but no check injects such a failure mid-edit: the run never kills its own backend. The 409 and 422 paths, which are the two the ticket calls out, ARE exercised end to end.',
];

function log(line) {
  process.stdout.write(`${line}\n`);
}

function fail(message) {
  process.stderr.write(`selfcheck: ${message}\n`);
  process.exit(2);
}

function readManifest(kind) {
  const file = path.join(ROOT, RUN_KINDS[kind]);
  return JSON.parse(fs.readFileSync(file, 'utf8'));
}

const MANIFESTS = Object.fromEntries(
  Object.keys(RUN_KINDS).map((kind) => [kind, readManifest(kind)]),
);

function expectedChecks(kind) {
  const manifest = MANIFESTS[kind];
  return [...manifest.renderer, ...manifest.main];
}

function resolvePython() {
  const candidates = [
    process.env.PC_EXPERIMENT_PYTHON,
    process.env.PC_PYTHON,
    path.join(WORKTREE, 'backend', '.venv', 'Scripts', 'python.exe'),
    path.join(WORKTREE, 'backend', '.venv', 'bin', 'python'),
  ].filter(Boolean);
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) return candidate;
  }
  fail(
    'no python interpreter found; set PC_EXPERIMENT_PYTHON to a python that has fastapi+uvicorn installed ' +
      `(tried: ${candidates.join(', ')})`,
  );
  return null;
}

function resolveElectron() {
  if (process.env.PC_SELFTEST_EXECUTABLE) return path.resolve(process.env.PC_SELFTEST_EXECUTABLE);
  try {
    // Resolve through Node's package loader so pnpm's isolated .pnpm layout works
    // as well as npm's flat node_modules/electron directory.
    const resolved = require('electron');
    if (typeof resolved === 'string' && fs.existsSync(resolved)) return resolved;
  } catch {
    /* fall back to the conventional npm paths below */
  }
  const binary = path.join(ROOT, 'node_modules', 'electron', 'dist', 'electron.exe');
  if (fs.existsSync(binary)) return binary;
  const posix = path.join(ROOT, 'node_modules', 'electron', 'dist', 'electron');
  if (fs.existsSync(posix)) return posix;
  fail('electron binary missing; install desktop dependencies before running selfcheck');
  return null;
}

// --- one Electron run ------------------------------------------------------

function run(kind, mode, python, electron, timeoutMs) {
  return new Promise((resolve) => {
    const env = {
      ...process.env,
      PC_EXPERIMENT_PYTHON: python,
      PC_EXPERIMENT_DATA_DIR: PRODUCT_ROOT,
      PC_EXPERIMENT_RUN_KIND: kind,
      PC_EXPERIMENT_HOLD_MS: process.env.PC_EXPERIMENT_HOLD_MS || '12000',
      PC_EXPERIMENT_READY_TIMEOUT_MS: process.env.PC_EXPERIMENT_READY_TIMEOUT_MS || '40000',
      PC_EXPERIMENT_SHUTDOWN_TIMEOUT_MS: process.env.PC_EXPERIMENT_SHUTDOWN_TIMEOUT_MS || '15000',
    };
    // Electron interprets this inherited Node launcher flag by running as Node,
    // which leaves its `app` and `ipcMain` APIs unavailable in the child.
    delete env.ELECTRON_RUN_AS_NODE;
    if (mode !== 'real') env.PC_EXPERIMENT_SAVE_MODE = mode;
    if (mode === 'saved') {
      // Proves a client-chosen (Chinese) save name survives IPC + the filesystem.
      env.PC_EXPERIMENT_SAVE_AS_ARTIFACT = SAVE_AS_ARTIFACT;
    }
    const child = spawn(electron, process.env.PC_SELFTEST_EXECUTABLE ? ['--pc-experiment=1'] : ['.', '--pc-experiment=1'], {
      cwd: ROOT,
      env,
      stdio: ['ignore', 'inherit', 'inherit'],
      windowsHide: true,
    });
    const timer = setTimeout(() => {
      log(`[${kind}:${mode}] timed out after ${timeoutMs / 1000}s; killing electron and the backend it started`);
      child.kill();
      killStrayBackend(`${kind}:${mode}`);
    }, timeoutMs);
    child.on('exit', (code, signal) => {
      clearTimeout(timer);
      resolve({ code: code === null ? -1 : code, signal });
    });
    child.on('error', (error) => {
      clearTimeout(timer);
      log(`[${kind}:${mode}] spawn error: ${error.message}`);
      resolve({ code: -1, signal: null });
    });
  });
}

/**
 * Hold the data directory's instance lock from outside the app.
 *
 * The startup-failure run needs a *real* held lock: the app's own probe and the
 * backend both use an OS byte lock on `<data>/instance.lock`, so this holds the
 * same lock with the same mechanism instead of faking a flag.
 */
const LOCK_HOLDER_SOURCE = [
  'import os, sys, time',
  'path = sys.argv[1]',
  'os.makedirs(path, exist_ok=True)',
  'handle = open(os.path.join(path, "instance.lock"), "a+b")',
  'handle.seek(0)',
  'if sys.platform == "win32":',
  '    import msvcrt',
  '    msvcrt.locking(handle.fileno(), msvcrt.LK_NBLCK, 1)',
  'else:',
  '    import fcntl',
  '    fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)',
  'handle.seek(0)',
  'handle.truncate()',
  'handle.write(f"pid={os.getpid()}".encode("ascii"))',
  'handle.flush()',
  'print("LOCK_HELD", flush=True)',
  'while True:',
  '    time.sleep(0.5)',
].join('\n');

function startLockHolder(python) {
  const child = spawn(python, ['-c', LOCK_HOLDER_SOURCE, DATA_DIR], {
    cwd: path.join(ROOT, 'backend'),
    env: { ...process.env, PYTHONUNBUFFERED: '1' },
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  });
  const ready = new Promise((resolve, reject) => {
    let pending = '';
    const timer = setTimeout(() => reject(new Error('lock holder did not report LOCK_HELD in 20s')), 20000);
    child.stdout.on('data', (chunk) => {
      pending += chunk.toString('utf8');
      if (pending.includes('LOCK_HELD')) {
        clearTimeout(timer);
        resolve(true);
      }
    });
    child.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`lock holder exited early (code ${code})`));
    });
    child.on('error', (error) => {
      clearTimeout(timer);
      reject(error);
    });
  });
  const stop = () => {
    try {
      if (process.platform === 'win32') {
        spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], {
          windowsHide: true,
          stdio: 'ignore',
        });
      } else {
        child.kill('SIGKILL');
      }
    } catch {
      /* already gone */
    }
  };
  return { ready, stop };
}

function isAlive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

/**
 * Kill a backend that outlived its Electron parent.
 *
 * This script's own timeout only knew about the Electron process, so a hung
 * round could leave the real backend holding the data-directory lock and make
 * the *next* round fail to start. Candidate pids come from the instance lock
 * file (the serving pid) and the most recent spawn/ready entry in main.log —
 * most-recent only, so a recycled pid from an earlier round can never be
 * targeted.
 */
function killStrayBackend(label) {
  const candidates = new Set();
  try {
    const lock = fs.readFileSync(path.join(DATA_DIR, 'instance.lock'), 'utf8').trim();
    const match = /^pid=(\d+)$/.exec(lock);
    if (match) candidates.add(Number(match[1]));
  } catch {
    /* the data dir was never created */
  }
  try {
    const lines = fs.readFileSync(path.join(LOG_DIR, 'main.log'), 'utf8').split('\n');
    for (const line of lines.reverse()) {
      if (!line.trim()) continue;
      let entry = null;
      try {
        entry = JSON.parse(line);
      } catch {
        continue;
      }
      if (entry.event !== 'backend-ready' && entry.event !== 'backend-spawn') continue;
      if (typeof entry.servingPid === 'number') candidates.add(entry.servingPid);
      if (typeof entry.pid === 'number') candidates.add(entry.pid);
      break;
    }
  } catch {
    /* no log yet */
  }

  for (const pid of candidates) {
    if (!isAlive(pid)) continue;
    try {
      if (process.platform === 'win32') {
        spawnSync('taskkill', ['/PID', String(pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' });
      } else {
        process.kill(pid, 'SIGKILL');
      }
      log(`[${label}] killed the stray backend process tree (pid ${pid})`);
    } catch (error) {
      log(`[${label}] could not kill the stray backend pid ${pid}: ${error.message}`);
    }
  }
}

// --- evidence --------------------------------------------------------------

function sanitize(value) {
  const text = typeof value === 'string' ? value : JSON.stringify(value);
  return text
    .split(WORKTREE.split(path.sep).join('/')).join('<worktree>')
    .split(WORKTREE).join('<worktree>')
    .split(PRODUCT_ROOT_DEFAULT.split(path.sep).join('/')).join('<product>')
    .split(PRODUCT_ROOT_DEFAULT).join('<product>')
    .split(PRODUCT_ROOT.split(path.sep).join('/')).join('<product>')
    .split(PRODUCT_ROOT).join('<product>')
    .replace(/Bearer\s+[A-Za-z0-9._-]+/g, 'Bearer ***')
    .replace(/pc_session=[^;"\s]+/g, 'pc_session=***');
}

/** Apply the sanitizer to every string in the report, so a new field can never
 * leak a token, a cookie or a host path by accident. */
function deepSanitize(value) {
  if (typeof value === 'string') return sanitize(value);
  if (Array.isArray(value)) return value.map(deepSanitize);
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, deepSanitize(item)]));
  }
  return value;
}

function runReportFile(kind, mode) {
  return path.join(SELFCHECK_DIR, `${kind}-${mode}.json`);
}

function readRunReport(kind, mode, exit) {
  const file = runReportFile(kind, mode);
  if (!fs.existsSync(file)) {
    return {
      run: `${kind}:${mode}`,
      run_kind: kind,
      exit_code: exit.code,
      checks: [
        {
          id: 'run-produced-report',
          surface: 'main',
          status: 'fail',
          detail: `no report at ${sanitize(file)} (electron exit ${exit.code}, signal ${exit.signal})`,
        },
      ],
      summary: { total: 1, passed: 0, failed: 1, exit_code: 1 },
      missing_report: true,
    };
  }
  try {
    const raw = JSON.parse(fs.readFileSync(file, 'utf8'));
    return {
      run: raw.run ?? `${kind}:${mode}`,
      run_kind: raw.run_kind ?? kind,
      exit_code: exit.code,
      /** Which revision produced this run (`commit`) and whether the worktree
       * carried uncommitted changes at that moment (`dirty`) — written by main
       * so a check count can always be tied back to the code that ran. */
      source: raw.source ?? null,
      started_at: raw.started_at,
      finished_at: raw.finished_at,
      environment: {
        electron: raw.electron,
        chrome: raw.chrome,
        node: raw.node,
        platform: raw.platform,
      },
      experiment_flags: raw.experiment_flags,
      product_dirs: raw.product_dirs,
      backend: raw.backend,
      bridge: {
        download_route: raw.bridge?.download_route ?? null,
        download_attempts: raw.bridge?.download_attempts ?? [],
        scheme_path_cases: raw.bridge?.scheme_path_cases
          ? {
              hostile: raw.bridge.scheme_path_cases.hostile,
              rejected: raw.bridge.scheme_path_cases.rejected,
              contained: raw.bridge.scheme_path_cases.contained,
              escaped: raw.bridge.scheme_path_cases.escaped,
              resolved: raw.bridge.scheme_path_cases.resolved,
            }
          : null,
        save_results: raw.bridge?.save_results ?? [],
        quit_refusals: raw.bridge?.quit_refusals ?? [],
        ui_config: raw.bridge?.ui_config ?? null,
        policy_state: raw.bridge?.policy_state ?? null,
        restart_handoff: raw.bridge?.restart_handoff ?? null,
      },
      screenshot: raw.screenshot
        ? { path: sanitize(raw.screenshot.path || ''), bytes: raw.screenshot.bytes ?? null }
        : null,
      checks: (raw.checks || []).map((check) => ({
        ...check,
        detail: sanitize(check.detail ?? ''),
      })),
      summary: raw.summary,
      exit_matches_report: (raw.summary?.exit_code ?? 1) === exit.code,
    };
  } catch (error) {
    return {
      run: `${kind}:${mode}`,
      run_kind: kind,
      exit_code: exit.code,
      checks: [
        {
          id: 'run-produced-report',
          surface: 'main',
          status: 'fail',
          detail: `unreadable report (${sanitize(error.message)})`,
        },
      ],
      summary: { total: 1, passed: 0, failed: 1, exit_code: 1 },
      missing_report: true,
    };
  }
}

/**
 * Re-verify one run's report against the fixed expected check ids of its kind.
 *
 * Main already fails a run whose own report is incomplete; the orchestrator
 * checks the same manifest on the merged evidence, so a run cannot pass with a
 * shrunken (or padded) denominator.
 */
function verifyManifest(kind, report) {
  const expected = expectedChecks(kind);
  const ids = (report.checks || []).map((check) => check.id);
  const missing = expected.filter((id) => !ids.includes(id));
  const unexpected = ids.filter((id) => !expected.includes(id));
  const countOk = (report.summary?.total ?? -1) === expected.length;
  const ok = missing.length === 0 && unexpected.length === 0 && countOk;
  return {
    ok,
    expected: expected.length,
    actual: ids.length,
    missing,
    unexpected,
    detail: ok
      ? `${ids.length}/${expected.length} expected checks present (${kind} manifest), none conditional, none extra`
      : `expected ${expected.length} checks for kind ${kind}, found ${ids.length} (count matches: ${countOk}); missing: ${missing.join(', ') || 'none'}; unexpected: ${unexpected.join(', ') || 'none'}`,
  };
}

/**
 * The persistence pair: every workbench run reports the device its UI create
 * check made plus the policy revision and the unsaved policy draft it left
 * behind; the `restart` run that follows the last of them must find exactly
 * those — same device id/name/revision, same policy revision and document
 * version, and the draft back in the editor — after a full app quit and
 * relaunch. The handoff is therefore rewritten by each workbench run (the last
 * one wins) instead of only by `saved`.
 */
function writeRestartHandoff(report) {
  const config = report?.bridge?.ui_config ?? null;
  if (!config || !config.id || typeof config.revision !== 'number') {
    return { ok: false, detail: 'the run reported no configuration created through the UI' };
  }
  const payload = {
    previous_run: report.run ?? 'workbench',
    config_id: config.id,
    config_revision: config.revision,
    serving_pid: report?.backend?.serving_pid ?? null,
    finished_at: new Date().toISOString(),
  };
  fs.writeFileSync(HANDOFF_FILE, `${JSON.stringify(payload, null, 2)}\n`);
  return { ok: true, detail: `configuration ${payload.config_id} revision ${payload.config_revision} handed to restart process` };
}

async function main() {
  if (!fs.existsSync(path.join(ROOT, 'dist', 'index.html'))) {
    fail('desktop/dist is missing; run `npm run build` first');
  }
  const python = resolvePython();
  const electron = resolveElectron();
  // Clean synthetic state per evidence run (the whole sequence shares one
  // relocated product root, so the restart run can see the saved run's data).
  if (path.resolve(PRODUCT_ROOT).toLowerCase() === path.resolve(PRODUCT_ROOT_DEFAULT).toLowerCase()) fail('Refusing real product directory as selfcheck fixture');
  if (fs.existsSync(DATA_DIR) && fs.readdirSync(DATA_DIR).length) fail('Selfcheck requires a fresh synthetic data directory; existing data is never deleted');
  fs.mkdirSync(SELFCHECK_DIR, { recursive: true });
  fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
  if (ISSUE43_ONLY) {
    const seeded = spawnSync(python, [path.join(HERE, 'seed-issue43-workspace.py'), DATA_DIR], {
      cwd: WORKTREE,
      encoding: 'utf8',
      windowsHide: true,
    });
    if (seeded.error || seeded.status !== 0) {
      fail(`Could not seed the schema-1 migration fixture: ${seeded.error?.message ?? seeded.stderr ?? `exit ${seeded.status}`}`);
    }
    log(`fixture       : ${(seeded.stdout || '').trim()}`);
  }

  log(`app           : ${sanitize(ROOT)}`);
  log(`worktree      : ${sanitize(WORKTREE)}`);
  log(`python        : ${sanitize(python)}`);
  log(`electron      : ${sanitize(electron)}`);
  log(`product root  : ${sanitize(PRODUCT_ROOT)} (default ${sanitize(PRODUCT_ROOT_DEFAULT)})`);
  log(`runs          : ${RUNS.map((entry) => `${entry.kind}:${entry.mode}`).join(', ')}`);

  const runs = [];
  const handoffs = [];
  let exitCode = 0;
  for (const entry of RUNS) {
    const label = `${entry.kind}:${entry.mode}`;
    log(`\n=== run: ${label} ===`);
    let holder = null;
    if (entry.kind === 'startup-failure') {
      // Hold the data directory from outside the app, so the app's instance-lock
      // probe (and the backend's own lock) really fail.
      holder = startLockHolder(python);
      try {
        await holder.ready;
        log(`[${label}] another process now holds the data-directory instance lock (its pid is in ${sanitize(path.join(DATA_DIR, 'instance.lock'))})`);
      } catch (error) {
        log(`[${label}] could not hold the instance lock: ${error.message}`);
        exitCode = 1;
      }
    }
    let exit;
    try {
      exit = await run(entry.kind, entry.mode, python, electron, entry.timeoutMs);
    } finally {
      if (holder) holder.stop();
    }
    log(`[${label}] electron exit code: ${exit.code}${exit.signal ? ` (signal ${exit.signal})` : ''}`);
    const report = readRunReport(entry.kind, entry.mode, exit);
    const manifest = verifyManifest(entry.kind, report);
    report.manifest_ok = manifest.ok;
    report.manifest_detail = manifest.detail;
    report.manifest_ids_ok = entry.kind.startsWith('startup-') ? [] : manifest.missing;
    runs.push(report);
    const failed = report.summary?.failed ?? 1;
    log(`[${label}] checks: ${report.summary?.passed ?? 0}/${report.summary?.total ?? 0} passed, ${failed} failed`);
    log(`[${label}] check manifest (${RUN_KINDS[entry.kind]}): ${manifest.ok ? 'OK' : 'MISMATCH'} — ${manifest.detail}`);
    if (report.missing_report) {
      for (const check of report.checks) log(`[${label}]   ${check.status.toUpperCase()} ${check.id}: ${check.detail}`);
    } else {
      for (const check of report.checks.filter((c) => c.status !== 'pass')) {
        log(`[${label}]   FAIL ${check.id}: ${check.detail}`);
      }
    }
    if (exit.code !== 0 || failed > 0 || !manifest.ok) exitCode = 1;

    // The persistence pair: hand the *last* workbench run's UI-created device,
    // saved policy revision and unsaved policy draft to the run that follows it
    // on the same data directory.
    if (entry.kind === 'workbench') {
      const handoff = writeRestartHandoff(report);
      handoffs.push({ from: label, ...handoff });
      log(`[${label}] restart handoff: ${handoff.ok ? 'OK' : 'MISSING'} — ${handoff.detail}`);
      if (!handoff.ok) exitCode = 1;
    }
  }

  const totals = runs.reduce(
    (acc, run) => ({
      total: acc.total + (run.summary?.total ?? 0),
      passed: acc.passed + (run.summary?.passed ?? 0),
      failed: acc.failed + (run.summary?.failed ?? 1),
    }),
    { total: 0, passed: 0, failed: 0 },
  );

  const payload = {
    app: 'proxy-converter-desktop',
    ticket: process.env.PC_SELFTEST_EXECUTABLE ? '22 (frozen portable local verification)' : '21 (desktop-only product after audited retirement)',
    proposal: 'docs/current/implementation-baseline.md',
    status: exitCode === 0 ? 'all checks passed' : 'FAILED — see failing checks',
    generated_at: new Date().toISOString(),
    worktree: '<worktree>',
    command: 'npm run selfcheck (scripts/selfcheck.mjs → electron . --pc-experiment=1 per run kind)',
    environment: runs[0]?.environment ?? {},
    product_dirs: runs[0]?.product_dirs ?? null,
    check_manifests: Object.fromEntries(
      Object.entries(MANIFESTS).map(([kind, manifest]) => [
        kind,
        {
          file: RUN_KINDS[kind],
          expected_count: manifest.renderer.length + manifest.main.length,
          renderer_count: manifest.renderer.length,
          main_count: manifest.main.length,
          renderer: manifest.renderer,
          main: manifest.main,
          runs: runs
            .filter((run) => run.run_kind === kind)
            .map((run) => ({
              run: run.run,
              ok: run.manifest_ok === true,
              detail: run.manifest_detail ?? '',
              total: run.summary?.total ?? null,
            })),
        },
      ]),
    ),
    restart_handoff: handoffs,
    persistence_pair: VERSION_MISMATCH_ONLY ? null : {
      producer: 'the last workbench run before the restart run (workbench:fail)',
      consumer: 'restart:saved',
      detail:
        handoffs[handoffs.length - 1]?.detail ?? 'no handoff was written (see the failing checks)',
    },
    runs,
    summary: { ...totals, exit_code: exitCode },
    not_verified_limitations: VERSION_MISMATCH_ONLY ? [] : NOT_VERIFIED,
  };

  fs.writeFileSync(EVIDENCE_FILE, `${JSON.stringify(deepSanitize(payload), null, 2)}\n`);
  log(`\nsummary: ${totals.passed}/${totals.total} checks passed, ${totals.failed} failed → exit ${exitCode}`);
  log(`evidence: ${sanitize(EVIDENCE_FILE)}`);
  process.exit(exitCode);
}

main().catch((error) => {
  fail(`unexpected failure: ${error.stack || error.message}`);
});
