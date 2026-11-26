'use strict';

/**
 * Electron main process for the Proxy Converter desktop app.
 *
 * What this file is: the product's main process. It starts the bundled backend
 * on loopback (port 0), verifies the instance identity handshake before any
 * business call, loads the packaged React assets from disk through a privileged
 * `app://bundle` scheme, owns the whole HTTP session (cookie, CSRF, runtime
 * token) behind a restricted preload bridge, coordinates quit/close/tray, and
 * saves binary artifacts through Electron's own download pipeline (a
 * `DownloadItem`, see the "download transport" section).
 *
 * The interface it implements (operation allowlist, error envelope, handshake,
 * shutdown protocol, download result semantics) is frozen by
 * docs/current/implementation-baseline.md; every operation, argument
 * shape and error code here must stay consistent with that document. Tray/menu
 * labels are Chinese because the product's users are Chinese; identifiers stay
 * English.
 *
 * Runtime state lives under %LOCALAPPDATA%/ProxyConverterStack/ (data, logs,
 * profile) — never in the program directory; see the product-directory block
 * below and `productDirsCheck`.
 *
 * Invariants enforced here:
 *  - the renderer never learns the backend port, session cookie, CSRF token or
 *    runtime token — main owns the whole HTTP session;
 *  - every IPC call is sender-validated (main frame + bundle scheme) and
 *    matched against a fixed operation allowlist with per-operation argument
 *    validation; no raw URL, path, command or channel name is ever accepted;
 *  - navigation, popups, permission requests and arbitrary scheme paths are
 *    denied;
 *  - only the backend child this process spawned (pid + creation time) is ever
 *    terminated.
 *
 * Experiment-only seams (documented, never shipped): `PC_EXPERIMENT_SAVE_MODE`
 * (saved|cancel|fail|real) and `PC_EXPERIMENT_SAVE_AS_*` (which pre-set the
 * DownloadItem's save path), `PC_EXPERIMENT_DOWNLOAD_TIMEOUT_MS`, the `__probe`
 * IPC namespace, the `desktop:experiment:report` channel, and a richer status
 * payload than the product needs. Every one of them is honoured only when the
 * process was started with `--pc-experiment=1`.
 */

const { app, BrowserWindow, Tray, Menu, dialog, ipcMain, protocol, session, shell } =
  require('electron');
const { spawn, spawnSync } = require('node:child_process');
const crypto = require('node:crypto');
const fs = require('node:fs');
const fsp = require('node:fs/promises');
const http = require('node:http');
const path = require('node:path');

// --- layout ---------------------------------------------------------------

// The program directory. Everything shipped with the app lives here and the
// app never writes into it (a read-only program directory must not stop
// startup) — see the product-directory block below.
const ROOT = path.resolve(__dirname, '..');
const WORKTREE = path.resolve(ROOT, '..'); // repository root (dev checkout)
const DIST = path.join(ROOT, 'dist');
const ASSET_TRAY = path.join(ROOT, 'assets', 'tray-32.png');
const LAUNCHER = path.join(ROOT, 'backend', 'launch.py');
const FROZEN_BACKEND = path.join(ROOT, 'backend', 'proxy-converter-backend.exe');
const frozenBackend = () => fs.existsSync(FROZEN_BACKEND) || app.isPackaged;

/**
 * Experiment seam gate. Every seam below is honoured *only* when the process
 * was started with `--pc-experiment=1`: a normal launch must never be
 * redirected to a synthetic data directory or a fake save mode by a stray
 * environment variable. The app must run correctly with none of them set.
 */
const EXPERIMENT = process.argv.includes('--pc-experiment=1');

// Which fixed check manifest (and report shape) this run produces:
//  - `workbench`      : the three native-save runs (saved / cancel / fail)
//  - `restart`        : a full workbench run on the *previous* run's data dir,
//                       which additionally proves cross-restart persistence
//  - `startup-failure`: a short run against a held data-dir lock, which proves
//                       the startup failure surface
// The three lists are fixed and complete per run kind: a missing id, an extra
// id or a count mismatch fails the run (no conditional checks).
const RUN_KIND = EXPERIMENT ? process.env.PC_EXPERIMENT_RUN_KIND || 'workbench' : 'workbench';
const MANIFEST_FILES = {
  workbench: 'checks.manifest.json',
  issue40: 'checks.issue40.manifest.json',
  issue43: 'checks.issue43.manifest.json',
  issue46: 'checks.issue46.manifest.json',
  restart: 'checks.restart.manifest.json',
  'owner-crash': 'checks.manifest.json',
  'owner-recovery': 'checks.manifest.json',
  'startup-failure': 'checks.startup.manifest.json',
  'startup-version-mismatch': 'checks.version-mismatch.manifest.json',
};

// The contract that ships with the app (the workspace root copy is the
// development fallback, so a dev run and a packaged run agree on the file the
// handshake digest is computed from).
const PACKAGED_CONTRACT = path.join(ROOT, 'contracts', 'openapi.yaml');
const CONTRACT = frozenBackend() ? PACKAGED_CONTRACT :
  process.env.PC_CONTRACT_PATH ||
  (fs.existsSync(PACKAGED_CONTRACT)
    ? PACKAGED_CONTRACT
    : path.join(WORKTREE, 'contracts', 'openapi.yaml'));

/**
 * Product directories (spec §6 / proposal §11).
 *
 *   %LOCALAPPDATA%/ProxyConverterStack/
 *     data/     business state (state.json, instance.lock), private key,
 *               staging and published release payloads
 *     logs/     main.log and backend.log
 *     profile/  the Electron `userData` (cookies, cache, GPU, localStorage)
 *
 * Nothing the app writes lands in the program directory, and the legacy web/CLI
 * locations (the repo's `runtime` directory and the backend's own copy) are
 * never read, imported, moved or deleted: first run creates an empty datastore
 * through the backend defaults.
 */
function localAppDataRoot() {
  const base = process.env.LOCALAPPDATA || app.getPath('appData');
  return path.join(base, 'ProxyConverterStack');
}

/** Where the product root resolves without any seam — asserted by the
 * `data-dirs-under-localappdata` check, so the default cannot drift. */
const PRODUCT_ROOT_DEFAULT = localAppDataRoot();
// Experiment seam: the self-check relocates the whole product root so a run
// cannot touch real user data (PC_EXPERIMENT_DATA_DIR, experiment runs only).
const PRODUCT_ROOT =
  EXPERIMENT && process.env.PC_EXPERIMENT_DATA_DIR
    ? path.resolve(process.env.PC_EXPERIMENT_DATA_DIR)
    : PRODUCT_ROOT_DEFAULT;

const DATA_DIR = path.join(PRODUCT_ROOT, 'data'); // the backend's run directory
const LOG_DIR = path.join(PRODUCT_ROOT, 'logs');
const PROFILE_DIR = path.join(PRODUCT_ROOT, 'profile');
// Per-run self-check reports + screenshots (experiment runs only).
const SELFCHECK_DIR = path.join(DATA_DIR, 'selfcheck');
const BACKEND_LOG = path.join(LOG_DIR, 'backend.log');
const MAIN_LOG = path.join(LOG_DIR, 'main.log');

/** Wall-clock start of this process: the program directory must not have been
 * written to since (see `productDirsCheck`). */
const APP_STARTED_MS = Date.now();

// Expected check-id manifest for one run: the authoritative list lives in
// checks.manifest.json so the orchestrator can verify the same ids.
const CHECK_MANIFEST = require(path.join(ROOT, MANIFEST_FILES[RUN_KIND.startsWith('owner-crash:') ? 'owner-crash' : RUN_KIND] || MANIFEST_FILES.workbench));

const SCHEME = 'app';
const SCHEME_HOST = 'bundle';
const INDEX_URL = `${SCHEME}://${SCHEME_HOST}/index.html`;

const CSP = [
  "default-src 'none'",
  "script-src 'self'",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data:",
  "font-src 'self' data:",
  "connect-src 'none'",
  // Hardening: nothing in this document may retarget itself with <base>, POST
  // a form anywhere, be framed, or load a plugin/object document.
  "base-uri 'none'",
  "form-action 'none'",
  "frame-ancestors 'none'",
  "object-src 'none'",
].join('; ');

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.png': 'image/png',
  '.svg': 'image/svg+xml',
  '.woff2': 'font/woff2',
  '.map': 'application/json; charset=utf-8',
};

// --- experiment configuration --------------------------------------------

// `EXPERIMENT` and `RUN_KIND` are set in the layout block above (they decide
// where the product root resolves and which manifest applies).
// Every experiment seam below is honoured *only* in an experiment run: a
// normal launch must never be redirected to a fake save mode or path by a
// stray environment variable.
const SAVE_MODE = (
  EXPERIMENT ? process.env.PC_EXPERIMENT_SAVE_MODE || 'real' : 'real'
).toLowerCase();
// Experiment seam: the path/name the save dialog would have returned. Two
// variables so one run can name the artifact (Unicode check) and the bundle
// differently. Only relative, `..`-free values are accepted; they land under
// <data>/saved (see resolveSaveTarget).
const SAVE_AS = {
  artifact: EXPERIMENT ? process.env.PC_EXPERIMENT_SAVE_AS_ARTIFACT || null : null,
  bundle: EXPERIMENT ? process.env.PC_EXPERIMENT_SAVE_AS_BUNDLE || null : null,
};
const HOLD_MS = EXPERIMENT ? process.env.PC_EXPERIMENT_HOLD_MS || '8000' : '0';
const READY_TIMEOUT_MS = Number((EXPERIMENT && process.env.PC_EXPERIMENT_READY_TIMEOUT_MS) || 40000);
const SHUTDOWN_TIMEOUT_MS = Number(
  (EXPERIMENT && process.env.PC_EXPERIMENT_SHUTDOWN_TIMEOUT_MS) || 15000,
);
// The launcher is the only caller of /desktop/v1/* and always sends this
// Origin: the backend requires it exactly on that prefix (web/security
// .gate_request) and the child is configured with it via PC_ALLOWED_ORIGIN.
const ALLOWED_ORIGIN = frozenBackend() ? 'app://desktop' : process.env.PC_ALLOWED_ORIGIN || 'app://desktop';

function resolvePython() {
  if (frozenBackend()) return FROZEN_BACKEND;
  const candidates = [
    EXPERIMENT ? process.env.PC_EXPERIMENT_PYTHON : null,
    process.env.PC_PYTHON,
    path.join(WORKTREE, 'backend', '.venv', 'Scripts', 'python.exe'),
    path.join(WORKTREE, 'backend', '.venv', 'bin', 'python'),
  ];
  for (const candidate of candidates) {
    if (candidate && fs.existsSync(candidate)) return candidate;
  }
  return 'python';
}

// --- state ----------------------------------------------------------------

let win = null;
let tray = null;
let secondInstanceCount = 0;
let startupDuplicate = null;
let backendChild = null;
let backendToken = null;
let backendInstanceId = null;
let sessionCookie = null;
let csrfToken = null;
let sessionInfo = null;
let quitting = false;
let reportInFlight = false;

const state = {
  phase: 'starting', // starting|verifying|ready|closing|stopped|failed
  instanceVerified: false,
  port: null,
  pid: null,
  version: null,
  tray: 'pending', // pending|created|failed
  failure: null,
  quitRefused: null,
  // A quit that could not complete (bounded timeout, unreachable backend, or
  // an app that never became ready). Surfaced in the status payload together
  // with the force-exit escape hatch, so an app that cannot stop itself is
  // never silent about it.
  exitBlock: null,
  forceExitAvailable: false,
  // Run-dir instance-lock probes (experiment-only evidence for B6): whether
  // the run dir was free before this round started and held by our backend
  // once it was ready.
  lockProbe: { before: null, after: null },
  servingPid: null,
  pidLineage: 'pending', // pending|direct-child|launcher-shim
};

// --- logging --------------------------------------------------------------

function ensureDirs() {
  for (const dir of [PRODUCT_ROOT, DATA_DIR, LOG_DIR, PROFILE_DIR, SELFCHECK_DIR]) {
    fs.mkdirSync(dir, { recursive: true });
  }
}

/** Never log or report a URL with credentials, a token, a cookie or an
 * absolute host path: the directory prefixes this process knows (the product
 * root, the data dir and the development worktree) are replaced with
 * placeholders before anything reaches a log line, a status payload or a
 * report. */
function redact(value) {
  return String(value == null ? '' : value)
    .split(DATA_DIR).join('<product>/data')
    .split(DATA_DIR.split(path.sep).join('/')).join('<product>/data')
    .split(PRODUCT_ROOT).join('<product>')
    .split(PRODUCT_ROOT.split(path.sep).join('/')).join('<product>')
    .split(WORKTREE).join('<worktree>')
    .split(WORKTREE.split(path.sep).join('/')).join('<worktree>')
    .replace(/([?&](token|key|secret|code)=)[^&\s]*/gi, '$1***')
    .replace(/Bearer\s+[A-Za-z0-9._-]+/g, 'Bearer ***')
    .replace(/pc_session=[^;\s]+/g, 'pc_session=***')
    .slice(0, 300);
}

function logMain(event, detail) {
  const line = JSON.stringify({
    at: new Date().toISOString(),
    event,
    ...(detail || {}),
  });
  try {
    fs.appendFileSync(MAIN_LOG, line + '\n');
  } catch {
    /* logging must never break the app */
  }
}

/** Path relative to the worktree, or just the basename outside it. */
function rel(target) {
  if (!target) return null;
  const relative = path.relative(WORKTREE, target).split(path.sep).join('/');
  return relative.startsWith('..') ? `<external>/${path.basename(target)}` : relative;
}

/**
 * Path relative to the product root (`data/state.json`, `logs/main.log`), or
 * just the basename for anything outside it (e.g. a user-chosen save path in
 * the Downloads folder). Used for every reported runtime path, so a report or a
 * status payload never carries an absolute host path.
 */
function productRel(target) {
  if (!target) return null;
  const relative = path.relative(PRODUCT_ROOT, target).split(path.sep).join('/');
  return relative.startsWith('..') ? `<external>/${path.basename(target)}` : relative;
}

// --- status ---------------------------------------------------------------

function statusPayload(extra) {
  return {
    phase: state.phase,
    instanceVerified: state.instanceVerified,
    backendVersion: state.version,
    tray: state.tray,
    windowVisible: !!(win && !win.isDestroyed() && win.isVisible()),
    // The window may only be hidden to a tray that actually exists.
    hideOnClose: state.tray === 'created' && !quitting,
    failure: state.failure
      ? { ...state.failure, logPath: productRel(BACKEND_LOG) }
      : null,
    quitRefused: state.quitRefused,
    exitBlock: state.exitBlock,
    forceExitAvailable: state.forceExitAvailable,
    // Product-relative runtime locations (never an absolute host path).
    logPath: productRel(BACKEND_LOG),
    dataDir: productRel(DATA_DIR),
    // Absolute directory paths for the user-facing startup card (the user has
    // to be able to see and open the folder that holds the logs); they are
    // redacted out of every log line and out of the evidence reports.
    logsDirPath: LOG_DIR,
    dataDirPath: DATA_DIR,
    profilePath: PROFILE_DIR,
    saveMode: EXPERIMENT ? SAVE_MODE : null,
    saveAsArtifact: EXPERIMENT ? SAVE_AS.artifact : null,
    runKind: RUN_KIND,
    pidLineage: state.pidLineage,
    ...(extra || {}),
  };
}

function pushStatus(extra) {
  if (win && !win.isDestroyed()) {
    win.webContents.send('desktop:status', statusPayload(extra));
  }
}

// --- packaged-asset scheme ------------------------------------------------

/**
 * Normalize a bundle-relative path. Rejects: absolute/UNC/drive-letter paths,
 * backslashes, NUL bytes, `..` traversal and anything that would escape
 * `dist/`. Split out from the URL handler so the real logic can be self-tested
 * with raw hostile inputs (a URL is already canonicalized by Chromium before
 * it reaches us).
 */
function normalizeBundlePath(rawPath) {
  const decoded = decodeURIComponent(String(rawPath || '/'));
  if (decoded.includes('\0')) throw new Error('NUL_REJECTED');
  if (decoded.includes('\\')) throw new Error('BACKSLASH_REJECTED');
  let relative = decoded.replace(/^\/+/, '');
  if (relative === '') relative = 'index.html';
  if (/^[a-zA-Z]:/.test(relative) || relative.startsWith('//')) {
    throw new Error('ABSOLUTE_REJECTED');
  }
  const normalized = path.posix.normalize(relative);
  if (normalized === '..' || normalized.startsWith('../') || normalized.includes('/../')) {
    throw new Error('TRAVERSAL_REJECTED');
  }
  const target = path.resolve(DIST, normalized);
  if (target !== DIST && !target.startsWith(DIST + path.sep)) {
    throw new Error('ESCAPE_REJECTED');
  }
  return { relative: normalized, target };
}

/** Resolve an `app://bundle/...` URL to a file inside `dist/`. */
function resolveBundlePath(requestUrl) {
  const url = new URL(requestUrl);
  if (url.protocol !== `${SCHEME}:`) throw new Error('SCHEME_REJECTED');
  if (url.host !== SCHEME_HOST) throw new Error('HOST_REJECTED');
  return normalizeBundlePath(url.pathname || '/');
}

/**
 * Main-side self-test of the real normalizer. A hostile input is safe when it
 * is either rejected outright or canonicalized to a path that stays inside
 * `dist/` (Chromium collapses `../` before the handler sees a URL, which is
 * why the raw-string cases and the URL cases are both exercised).
 */
function schemePathSelfTest() {
  const hostileRawPaths = [
    '../secret.txt',
    '..%2Fsecret.txt',
    '%2e%2e/secret.txt',
    'a/../../secret.txt',
    'a\\b.js',
    'C:/Windows/win.ini',
    'C:\\Windows\\win.ini',
    '//server/share/x.js',
    'x%00.js',
  ];
  const hostileUrls = [
    'app://bundle/../secret.txt',
    'app://bundle/%2e%2e/secret.txt',
    'app://bundle/a/../../secret.txt',
    'app://bundle/..%5Csecret.txt',
    'app://bundle/C:/Windows/win.ini',
    'app://bundle/x%00.js',
    'app://evil/index.html',
    'file:///C:/Windows/win.ini',
    'https://example.invalid/x.js',
  ];
  const rejected = [];
  const contained = [];
  const escaped = [];

  const inspect = (label, produce) => {
    try {
      const resolved = produce();
      const target = resolved && resolved.target ? resolved.target : resolved;
      const inside = target === DIST || String(target).startsWith(DIST + path.sep);
      if (!inside) escaped.push(label);
      else contained.push(`${label} -> ${path.relative(DIST, target)}`);
    } catch (error) {
      rejected.push(`${label} (${error.message})`);
    }
  };

  for (const candidate of hostileRawPaths) inspect(candidate, () => normalizeBundlePath(candidate));
  for (const candidate of hostileUrls) inspect(candidate, () => resolveBundlePath(candidate));

  const legitimate = ['/', 'index.html', 'assets/app.js'];
  const resolved = legitimate.map((candidate) => {
    try {
      const result = normalizeBundlePath(candidate);
      return `${candidate} -> ${path.relative(DIST, result.target)}`;
    } catch (error) {
      return `${candidate} -> ERROR:${error.message}`;
    }
  });

  return {
    hostile: [...hostileRawPaths, ...hostileUrls],
    rejected,
    contained,
    escaped,
    legitimate,
    resolved,
  };
}

function registerScheme() {
  protocol.handle(SCHEME, async (request) => {
    let resolved;
    try {
      resolved = resolveBundlePath(request.url);
    } catch (error) {
      logMain('scheme-rejected', { reason: error.message, path: redact(request.url) });
      return new Response('Not found', {
        status: 404,
        headers: { 'content-type': 'text/plain', 'cache-control': 'no-store' },
      });
    }
    if (request.method !== 'GET') {
      return new Response('Method not allowed', { status: 405 });
    }
    const target = resolved.target;
    try {
      const body = await fsp.readFile(target);
      const headers = {
        'content-type': MIME[path.extname(target).toLowerCase()] || 'application/octet-stream',
        'cache-control': 'no-store',
        'x-content-type-options': 'nosniff',
        'content-security-policy': CSP,
      };
      return new Response(body, { status: 200, headers });
    } catch (error) {
      logMain('scheme-missing', { file: rel(target), reason: error.code || error.message });
      return new Response('Not found', {
        status: 404,
        headers: {
          'content-type': 'text/plain',
          'cache-control': 'no-store',
          'content-security-policy': CSP,
        },
      });
    }
  });
}

// --- HTTP client (main owns the session; renderer never sees it) ----------

const WRITE_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE']);

function rawRequest(method, apiPath, options) {
  const opts = options || {};
  return new Promise((resolve, reject) => {
    if (!state.port) return reject(new Error('BACKEND_NOT_READY'));
    const payload =
      opts.body === undefined ? null : Buffer.from(JSON.stringify(opts.body), 'utf8');
    const headers = {
      Host: `127.0.0.1:${state.port}`,
      Accept: opts.binary ? '*/*' : 'application/json',
      // The launcher is not a browser, but the backend still requires the
      // configured Origin on every /desktop/v1/* request (and tolerates it on
      // /api/v1/*), so main sends it on every call it makes.
      Origin: ALLOWED_ORIGIN,
      Authorization: `Bearer ${backendToken}`,
      'Cache-Control': 'no-store',
    };
    if (!opts.anonymous) {
      if (sessionCookie) headers.Cookie = sessionCookie;
      if (csrfToken && WRITE_METHODS.has(method)) headers['X-CSRF-Token'] = csrfToken;
    }
    if (payload) {
      headers['Content-Type'] = 'application/json';
      headers['Content-Length'] = String(payload.length);
    }
    if (opts.idempotencyKey) headers['Idempotency-Key'] = opts.idempotencyKey;

    const request = http.request(
      { host: '127.0.0.1', port: state.port, method, path: apiPath, headers, timeout: 30000 },
      (response) => {
        const chunks = [];
        response.on('data', (chunk) => chunks.push(chunk));
        response.on('end', () => {
          const buffer = Buffer.concat(chunks);
          let json = null;
          if (!opts.binary) {
            try {
              json = JSON.parse(buffer.toString('utf8'));
            } catch {
              json = null;
            }
          }
          // Exercise the real startup parser with one deliberately old session
          // version; only the dedicated experiment run can alter this reply.
          if (EXPERIMENT && RUN_KIND === 'startup-version-mismatch' &&
              apiPath === '/api/v1/session' && response.statusCode === 200 && json?.data) {
            json = { ...json, data: { ...json.data, api_version: '1' } };
            logMain('experiment-session-version-mismatch', { apiVersion: '1' });
          }
          resolve({
            status: response.statusCode || 0,
            headers: response.headers,
            buffer,
            json,
            setCookie: response.headers['set-cookie'] || [],
          });
        });
      },
    );
    request.on('error', reject);
    request.on('timeout', () => request.destroy(new Error('REQUEST_TIMEOUT')));
    if (payload) request.write(payload);
    request.end();
  });
}

function bootstrapSession() {
  return rawRequest('GET', '/api/v1/session', { anonymous: true }).then((response) => {
    if (response.status !== 200) {
      throw Object.assign(new Error('SESSION_BOOTSTRAP_FAILED'), {
        code: 'SESSION_BOOTSTRAP_FAILED',
      });
    }
    const session = response.json && response.json.data;
    if (!session || session.api_version !== '2') {
      throw Object.assign(new Error('后端与界面版本不匹配，请整包更新。'), { code: 'API_VERSION_MISMATCH' });
    }
    if (!Array.isArray(session.targets) || !session.limits || !Number.isInteger(session.capability_revision)) {
      throw Object.assign(new Error('后端会话能力信息无效，请整包更新。'), { code: 'SESSION_CAPABILITIES_INVALID' });
    }
    const cookies = response.setCookie;
    const raw = Array.isArray(cookies) ? cookies.find((c) => c.includes('pc_session=')) : cookies;
    const match = /(?:^|;\s*)pc_session=([^;]+)/.exec(raw || '');
    if (!match) {
      throw Object.assign(new Error('SESSION_COOKIE_MISSING'), {
        code: 'SESSION_COOKIE_MISSING',
      });
    }
    sessionCookie = `pc_session=${match[1]}`;
    csrfToken = session.csrf_token;
    if (!csrfToken) {
      throw Object.assign(new Error('SESSION_CSRF_MISSING'), { code: 'SESSION_CSRF_MISSING' });
    }
    sessionInfo = { api_version: session.api_version, targets: session.targets, limits: session.limits, capability_revision: session.capability_revision };
    return { cookie: true, csrf: !!csrfToken };
  });
}

async function ensureSession() {
  if (sessionCookie && csrfToken && sessionInfo) return;
  await bootstrapSession();
}

/**
 * One business call: bootstraps/attaches the session, replays once on
 * 401 SESSION_REQUIRED (a restarted backend invalidates sessions), and always
 * resolves to the discriminated union the bridge returns.
 */
async function apiCall(method, apiPath, options) {
  const opts = options || {};
  if (!opts.anonymous) await ensureSession();
  let response = await rawRequest(method, apiPath, opts);
  const code = response.json && response.json.error ? response.json.error.code : null;
  if (response.status === 401 && code === 'SESSION_REQUIRED' && !opts.retried) {
    sessionCookie = null;
    csrfToken = null;
    sessionInfo = null;
    await ensureSession();
    response = await rawRequest(method, apiPath, { ...opts, retried: true });
  }
  if (response.status >= 200 && response.status < 300) {
    return { ok: true, data: response.json ? response.json.data : null, status: response.status };
  }
  const error = (response.json && response.json.error) || {};
  return {
    ok: false,
    error: {
      code: error.code || `HTTP_${response.status}`,
      message: error.message || 'The backend rejected the request.',
      status: response.status,
      details: Array.isArray(error.details) ? error.details : [],
    },
  };
}

// --- argument validation (fixed allowlist, no raw input) ------------------

const ID_RE = /^[A-Za-z0-9_-]{1,64}$/;
/** Personal exception matchers (#31 follow-up) — the backend owns the semantics. */
const PERSONAL_RULE_TYPES = [
  'domain',
  'domain_suffix',
  'domain_keyword',
  'process_name',
  'ip_cidr',
  'ip_cidr6',
];

function argError(message, code) {
  return Object.assign(new Error(message), { code: code || 'INVALID_ARGUMENT' });
}

function asObject(value, name) {
  if (value === undefined || value === null) return {};
  if (typeof value !== 'object' || Array.isArray(value)) {
    throw argError(`${name} must be an object`);
  }
  return value;
}

function asId(value, name) {
  if (typeof value !== 'string' || !ID_RE.test(value)) {
    throw argError(`${name} must be an id (1-64 of [A-Za-z0-9_-])`);
  }
  return value;
}

function asString(value, name, max) {
  if (typeof value !== 'string' || value.length === 0 || value.length > max) {
    throw argError(`${name} must be a non-empty string of at most ${max} characters`);
  }
  return value;
}

function asOptionalString(value, name, max) {
  if (value === undefined || value === null) return undefined;
  return asString(value, name, max);
}

function asInt(value, name, min, max) {
  if (!Number.isInteger(value) || value < min || value > max) {
    throw argError(`${name} must be an integer between ${min} and ${max}`);
  }
  return value;
}

function asRevision(value, name) {
  return asInt(value, name, 1, 1_000_000);
}

function asBool(value, name) {
  if (typeof value !== 'boolean') throw argError(`${name} must be a boolean`);
  return value;
}

function asOneOf(value, name, allowed) {
  if (!allowed.includes(value)) {
    throw argError(`${name} must be one of ${allowed.join(', ')}`);
  }
  return value;
}

function asNodes(value) {
  // One inline source holds at most 64 node URIs.
  if (!Array.isArray(value) || value.length < 1 || value.length > 64) {
    throw argError('nodes must contain 1..64 entries');
  }
  return value.map((raw, index) => {
    const node = asObject(raw, `nodes[${index}]`);
    const out = {};
    if (node.node_id !== undefined && node.node_id !== null) {
      out.node_id = asId(node.node_id, `nodes[${index}].node_id`);
    }
    if (node.alias !== undefined && node.alias !== null) {
      out.alias = asString(node.alias, `nodes[${index}].alias`, 120);
    }
    if (node.uri !== undefined && node.uri !== null) {
      out.uri = asString(node.uri, `nodes[${index}].uri`, 8192);
    }
    if (Object.keys(out).length === 0) {
      throw argError(`nodes[${index}] carries no node_id, alias or uri`);
    }
    return out;
  });
}

/** A personal-rule note may be empty (the table shows a blank cell). */
function asNote(value, name) {
  if (typeof value !== 'string' || value.length > 256) {
    throw argError(`${name} must be a string of at most 256 characters`);
  }
  return value;
}

function asStringList(value, name, maxItems, maxLength) {
  if (!Array.isArray(value) || value.length > maxItems) {
    throw argError(`${name} must be an array of at most ${maxItems} strings`);
  }
  return value.map((item, index) => asString(item, `${name}[${index}]`, maxLength));
}

function asConfigSources(value) {
  if (!Array.isArray(value) || value.length > 64) {
    throw argError('sources must be an array of at most 64 configuration source references');
  }
  return value.map((item, index) => {
    const source = asObject(item, `sources[${index}]`);
    const result = { source_id: asId(source.source_id, `sources[${index}].source_id`) };
    if (source.regions !== undefined && source.regions !== null) {
      result.regions = asStringList(source.regions, `sources[${index}].regions`, 64, 8);
    }
    if (source.excluded !== undefined && source.excluded !== null) {
      result.excluded = asStringList(source.excluded, `sources[${index}].excluded`, 512, 512);
    }
    return result;
  });
}

function asTargetIds(value) {
  if (!Array.isArray(value) || value.length === 0 || value.length > 8) {
    throw argError('targets must be an array of 1..8 supported target ids');
  }
  const targets = value.map((target, index) => asOneOf(target, `targets[${index}]`, ['mihomo', 'singbox', 'node_links']));
  if (new Set(targets).size !== targets.length) throw argError('targets must not contain duplicates');
  return targets;
}

function asHttpsUrl(value, name) {
  const url = asString(value, name, 8192);
  if (!url.startsWith('https://')) {
    throw argError(`${name} must be an https:// URL`);
  }
  return url;
}

function asDocument(value) {
  const document = asObject(value, 'document');
  if (Buffer.byteLength(JSON.stringify(document), 'utf8') > 4_000_000) {
    throw argError('document is too large');
  }
  return document;
}

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function asIdempotencyKey(value) {
  if (value === undefined || value === null) return crypto.randomUUID();
  // A real UUID shape (hex + hyphen positions): "36 chars of [0-9a-f-]" would
  // accept a key the backend rejects as 422, one round trip too late.
  if (typeof value !== 'string' || !UUID_RE.test(value)) {
    throw argError('idempotencyKey must be a UUID');
  }
  return value;
}

function asPagination(params) {
  const query = [];
  if (params.cursor !== undefined && params.cursor !== null) {
    query.push(`cursor=${encodeURIComponent(asString(params.cursor, 'cursor', 256))}`);
  }
  if (params.limit !== undefined && params.limit !== null) {
    query.push(`limit=${asInt(params.limit, 'limit', 1, 100)}`);
  }
  return query.length ? `?${query.join('&')}` : '';
}

// --- download transport (Electron DownloadItem) ---------------------------

/**
 * Downloads go through Electron's own download pipeline: main asks the window's
 * webContents to download the loopback backend URL, Chromium streams the bytes
 * to the path the native save dialog returns (a `.crdownload` temp file, then a
 * rename) and the `will-download` item is what main maps back to the frozen
 * three-valued save result.
 *
 * Why this route over "main fetches the bytes and writes them": no payload ever
 * sits in the main-process heap (a large ZIP costs the same as a small one), a
 * cancel is a real `cancelled` item state instead of a hand-rolled branch, and
 * the write is Chromium's own temp-file-then-rename.
 *
 * The price: main can no longer read the HTTP status of the transfer, so the
 * result is proven from what the transport does report — the published artifact
 * digest from `releases.get`, the item's final state, its byte count and its
 * `updated` progress events. A `completed` item whose on-disk sha256 differs
 * from the published artifact digest is therefore *not* reported as a success.
 */

const DOWNLOAD_TIMEOUT_MS = Number(process.env.PC_EXPERIMENT_DOWNLOAD_TIMEOUT_MS || 60000);

/**
 * Experiment seam: a regular file used as a fake parent directory. A save to
 * `<probe>/<filename>` then fails for real (ENOTDIR) and the item ends
 * `interrupted` — the failure mode this experiment has to prove.
 */
const SAVE_FAIL_PROBE = path.join(DATA_DIR, 'save-fail-probe');

/**
 * Concurrency decision (documented in proposal section 7): the two download
 * operations are serialised through one explicit promise chain — one
 * DownloadItem in flight at a time.
 *
 * `will-download` hands back no handle to the call that asked for the download,
 * so two items at once would need a correlation map keyed by URL (two calls for
 * the same artifact URL would still collide) and each call would race the
 * other's `done`. Serialising needs no correlation at all, and the property
 * stays observable: the `downloaditem-transport-telemetry` check asserts that
 * no attempt's [startedAt, settledAt] window overlaps another's.
 */
let downloadChain = Promise.resolve();
let downloadSeq = 0;
/** The transfer the next `will-download` item must bind to (one at a time). */
let activeDownload = null;
let activeDownloadCount = 0;
let maxActiveDownloads = 0;
/** Per-attempt telemetry written by the transport itself, never by the renderer. */
const downloadAttempts = [];

/** The reportable view of the attempts: absolute host paths stay in-process. */
function downloadAttemptsForReport() {
  return downloadAttempts.map(({ absolute, candidateAbsolute, ...rest }) => rest);
}

function withDownloadSlot(task) {
  const run = downloadChain.then(task, task);
  downloadChain = run.then(
    () => undefined,
    () => undefined,
  );
  return run;
}

/**
 * The only origin a bridge download may ever point at: the loopback backend
 * this app started, on the port it announced. The renderer never supplies a URL
 * (main builds it from validated ids), so this is the second line of defence —
 * and a rejection is logged and surfaced as `DOWNLOAD_URL_REJECTED`.
 */
function assertLoopbackDownloadUrl(rawUrl) {
  const port = Number(state.port);
  let parsed = null;
  try {
    parsed = new URL(String(rawUrl));
  } catch {
    parsed = null;
  }
  const loopback =
    !!parsed &&
    port > 0 &&
    parsed.protocol === 'http:' &&
    parsed.hostname === '127.0.0.1' &&
    Number(parsed.port) === port;
  if (!loopback) {
    logMain('download-url-rejected', { url: redact(rawUrl), backendPort: port || null });
    throw argError(
      'Only the loopback backend origin can be downloaded through the bridge.',
      'DOWNLOAD_URL_REJECTED',
    );
  }
  return parsed;
}

function filenameFromHeaders(headers) {
  const disposition = headers['content-disposition'] || '';
  const match = /filename\*?=(?:UTF-8''|")?([^";]+)/i.exec(disposition);
  if (!match) return null;
  try {
    return decodeURIComponent(match[1].trim());
  } catch {
    return match[1].trim();
  }
}

/** Streamed digest: the payload is never read into the main-process heap. */
function sha256OfFile(target) {
  return new Promise((resolve, reject) => {
    const hash = crypto.createHash('sha256');
    const stream = fs.createReadStream(target);
    stream.on('error', reject);
    stream.on('data', (chunk) => hash.update(chunk));
    stream.on('end', () => resolve(hash.digest('hex')));
  });
}

async function readSlice(target, start, length) {
  const handle = await fsp.open(target, 'r');
  try {
    const buffer = Buffer.alloc(length);
    const { bytesRead } = await handle.read(buffer, 0, length, start);
    return buffer.subarray(0, bytesRead);
  } finally {
    await handle.close();
  }
}

async function readTail(target, length) {
  const size = (await fsp.stat(target)).size;
  return readSlice(target, Math.max(0, size - length), Math.min(length, size));
}

/** A ZIP starts with a local file header and ends with an end-of-central-dir. */
function zipSignatureOk(head, tail) {
  return (
    head.subarray(0, 4).equals(Buffer.from([0x50, 0x4b, 0x03, 0x04])) &&
    tail.includes(Buffer.from([0x50, 0x4b, 0x05, 0x06]))
  );
}

/** The backend error envelope, when the "download" was an error response. */
function backendErrorFromBody(text) {
  try {
    const parsed = JSON.parse(text);
    if (parsed && parsed.error && parsed.error.code) return parsed.error;
  } catch {
    /* not a backend error envelope */
  }
  return null;
}

/**
 * The published release, read once before the transfer: it carries the
 * authoritative artifact digests an artifact save is judged against, and the
 * digest map that `releaseIntact` compares afterwards.
 */
async function versionSnapshot(versionId) {
  const result = await apiCall('GET', `/api/v1/versions/${asId(versionId, 'version_id')}`);
  if (!result.ok) return result;
  const artifacts = result.data.artifacts || [];
  return {
    ok: true,
    data: {
      id: result.data.id,
      artifacts,
      digests: Object.fromEntries(artifacts.map((artifact) => [artifact.id, artifact.sha256])),
    },
  };
}

/** Re-read the immutable publication and compare its artifact digest map. */
async function verifyIndexedArtifactSet(snapshotLoader, resourceId, snapshot) {
  if (!snapshot) return null;
  const again = await snapshotLoader(resourceId);
  if (!again.ok) return false;
  const before = Object.keys(snapshot.digests);
  if (before.length !== Object.keys(again.data.digests).length) return false;
  return before.every((id) => again.data.digests[id] === snapshot.digests[id]);
}

async function verifyVersionIntact(versionId, snapshot) {
  return verifyIndexedArtifactSet(versionSnapshot, versionId, snapshot);
}

/**
 * Credentials for the download request: the same ones main uses for every other
 * call (runtime bearer token, configured Origin, session cookie).
 *
 * The cookie is *also* written into Electron's own cookie jar, because Chromium
 * owns cookie handling for a network request and may ignore a caller-supplied
 * `Cookie` header. The renderer cannot read that jar: it is loaded from
 * `app://bundle` (a different origin, whose CSP forbids network access).
 */
async function downloadRequestHeaders() {
  await ensureSession();
  const value = (/^pc_session=([^;]+)$/.exec(sessionCookie || '') || [])[1] || null;
  if (value) {
    try {
      await session.defaultSession.cookies.set({
        url: `http://127.0.0.1:${state.port}/`,
        name: 'pc_session',
        value,
        path: '/',
        httpOnly: true,
        secure: false,
        sameSite: 'unspecified',
      });
    } catch (error) {
      logMain('download-cookie-seed-failed', { reason: redact(error && error.message) });
    }
  }
  return {
    Authorization: `Bearer ${backendToken}`,
    Origin: ALLOWED_ORIGIN,
    Accept: '*/*',
    'Cache-Control': 'no-store',
    ...(value ? { Cookie: `pc_session=${value}` } : {}),
  };
}

/**
 * The path a *real* user choice would have produced, in the automated modes.
 * `real` (no `--pc-experiment=1`) returns null so the item keeps its
 * `setSaveDialogOptions` and the native dialog decides; the seam values are
 * honoured only in experiment mode and only accept a relative, `..`-free name.
 */
function experimentSaveTarget(kind, filename) {
  if (!EXPERIMENT || SAVE_MODE === 'real') return null;
  if (SAVE_MODE === 'fail') {
    try {
      fs.writeFileSync(SAVE_FAIL_PROBE, 'not a directory\n');
    } catch {
      /* already there */
    }
    return path.join(SAVE_FAIL_PROBE, filename);
  }
  const override = SAVE_AS[kind] || null;
  if (override) {
    if (path.isAbsolute(override) || override.split(/[\\/]/).includes('..')) {
      throw argError(
        'PC_EXPERIMENT_SAVE_AS_* must be a relative path without ".."',
        'INVALID_SAVE_AS',
      );
    }
    return path.join(DATA_DIR, 'saved', override);
  }
  return path.join(DATA_DIR, 'saved', filename);
}

/** Remove a file this attempt created; never a file the user already had. */
async function discardFailedTarget(target, createdByThisAttempt) {
  if (!target || !createdByThisAttempt) return false;
  try {
    await fsp.rm(target, { force: true });
    return true;
  } catch {
    return false;
  }
}

/**
 * Start one download and resolve when the item settles (or the bounded timeout
 * fires). The `will-download` handler binds the item to `activeDownload`.
 */
function runDownloadItem(request) {
  return new Promise((resolve) => {
    const attempt = {
      id: ++downloadSeq,
      route: 'DownloadItem',
      kind: request.kind,
      apiPath: request.apiPath,
      loopback: true,
      state: null,
      willDownload: false,
      progressUpdates: 0,
      progressState: null,
      receivedBytes: 0,
      totalBytes: 0,
      filename: null,
      savedAs: null,
      savePath: null,
      candidate: null,
      candidateExistedBefore: null,
      payloadVerified: null,
      releaseIntact: null,
      cancelSource: null,
      outcome: 'pending',
      startedAt: new Date().toISOString(),
      settledAt: null,
      note: null,
      // In-process only: the absolute host paths the checks stat.
      absolute: null,
      candidateAbsolute: null,
    };
    downloadAttempts.push(attempt);
    activeDownloadCount += 1;
    maxActiveDownloads = Math.max(maxActiveDownloads, activeDownloadCount);
    logMain('download-requested', {
      id: attempt.id,
      kind: attempt.kind,
      apiPath: attempt.apiPath,
      mode: SAVE_MODE,
    });

    const transfer = {
      id: attempt.id,
      url: request.url,
      request,
      attempt,
      item: null,
      done: false,
      interrupted: false,
      timedOut: false,
    };
    activeDownload = transfer;

    transfer.settle = (outcome, note) => {
      if (transfer.done) return;
      transfer.done = true;
      clearTimeout(transfer.timer);
      attempt.settledAt = new Date().toISOString();
      attempt.outcome = outcome.ok ? outcome.data.status : `error:${outcome.error.code}`;
      if (note) attempt.note = attempt.note ? `${attempt.note}; ${note}` : note;
      activeDownloadCount -= 1;
      if (activeDownload === transfer) activeDownload = null;
      logMain('download-settled', {
        id: attempt.id,
        kind: attempt.kind,
        outcome: attempt.outcome,
        state: attempt.state,
        receivedBytes: attempt.receivedBytes,
        totalBytes: attempt.totalBytes,
        savePath: attempt.savePath,
      });
      resolve(outcome);
    };

    transfer.timer = setTimeout(() => {
      // Bounded: a download that never produces a `will-download` (or never
      // finishes) must not hold the bridge call — or the queue behind it — open
      // forever. The transfer is marked timed-out *before* the cancel, because
      // cancelling the item immediately delivers `done('cancelled')`, which
      // must never be reported as the user cancelling the save dialog.
      transfer.timedOut = true;
      if (transfer.item) {
        try {
          transfer.item.cancel();
        } catch {
          /* the item may already be gone */
        }
      }
      transfer.settle(
        {
          ok: false,
          error: {
            code: 'DOWNLOAD_FAILED',
            message: `The download did not finish within ${DOWNLOAD_TIMEOUT_MS} ms.`,
          },
        },
        'timeout',
      );
    }, DOWNLOAD_TIMEOUT_MS);

    try {
      win.webContents.downloadURL(request.url, { headers: request.headers });
    } catch (error) {
      transfer.settle(
        {
          ok: false,
          error: {
            code: 'DOWNLOAD_FAILED',
            message: truncate(redact((error && error.message) || error), 200),
          },
        },
        'downloadURL-threw',
      );
    }
  });
}

/** Map one settled DownloadItem back to the frozen three-valued result. */
async function settleDownloadItem(transfer, item, state) {
  const request = transfer.request;
  const attempt = transfer.attempt;
  const filename = item.getFilename() || request.defaultName;
  const mediaType = item.getMimeType() || 'application/octet-stream';
  const savedPath = item.getSavePath() || null;
  attempt.state = state;
  attempt.filename = filename;
  // `savePath` is the path the item itself reports (what `setSavePath` was
  // given, or what the dialog returned) — recorded for every state, but it is
  // only evidence of a *written* file when the item completed. Nothing is
  // written to the renderer's result for a cancelled or interrupted save.
  attempt.absolute = savedPath;
  attempt.savePath = savedPath ? productRel(savedPath) : null;
  attempt.savedAs = state === 'completed' && savedPath ? path.basename(savedPath) : null;
  const progress = {
    updates: attempt.progressUpdates,
    receivedBytes: attempt.receivedBytes,
    totalBytes: attempt.totalBytes,
    state: attempt.progressState,
  };

  try {
    if (state === 'cancelled') {
      // A cancel is never a success and never carries a path.
      attempt.cancelSource = SAVE_MODE === 'cancel' ? 'experiment-seam' : 'dialog';
      transfer.settle({
        ok: true,
        data: {
          status: 'cancelled',
          filename,
          mediaType,
          bytes: attempt.receivedBytes,
          cancelSource: attempt.cancelSource,
          downloadState: 'cancelled',
          progress,
        },
      });
      return;
    }

    if (state === 'interrupted') {
      // The item was interrupted while writing: report a failed save and
      // re-verify the immutable publication index after the partial transfer.
      // (`getReceivedBytes()` is reset to 0 by the interruption itself, so the
      // reported byte count is the transport's own, post-interruption view.)
      attempt.releaseIntact = await verifyVersionIntact(request.resourceId, request.snapshot);
      logMain('download-interrupted', {
        id: attempt.id,
        kind: attempt.kind,
        candidate: attempt.candidate || null,
        receivedBytes: attempt.receivedBytes,
        totalBytes: attempt.totalBytes,
        releaseIntact: attempt.releaseIntact,
      });
      transfer.settle({
        ok: true,
        data: {
          status: 'failed',
          filename,
          mediaType,
          bytes: attempt.receivedBytes,
          downloadState: 'interrupted',
          error: {
            code: 'SAVE_WRITE_FAILED',
            message: 'The download was interrupted before the file could be written.',
            detail: 'interrupted',
          },
          releaseIntact: attempt.releaseIntact,
          progress,
        },
      });
      // Release the item: an interrupted-but-resumable download otherwise stays
      // in the session forever, and one download at a time is the documented
      // queue policy. Any `done('cancelled')` this produces is ignored above.
      if (item.getState() !== 'cancelled') {
        try {
          item.cancel();
          logMain('download-interrupted-item-released', { id: attempt.id });
        } catch {
          /* ignore */
        }
      }
      return;
    }

    if (state !== 'completed') {
      transfer.settle(
        {
          ok: false,
          error: {
            code: 'DOWNLOAD_FAILED',
            message: `The download ended in an unknown state (${String(state)}).`,
          },
        },
        'unknown-state',
      );
      return;
    }

    if (!savedPath || !fs.existsSync(savedPath)) {
      transfer.settle(
        {
          ok: false,
          error: {
            code: 'DOWNLOAD_FAILED',
            message: 'The download completed without a file at the save path.',
          },
        },
        'no-file',
      );
      return;
    }

    const size = (await fsp.stat(savedPath)).size;
    const sha256 = await sha256OfFile(savedPath);

    if (request.kind === 'artifact') {
      const expected = request.expected;
      if (!expected || !expected.sha256) {
        transfer.settle(
          {
            ok: false,
            error: {
              code: 'DOWNLOAD_FAILED',
              message: 'The published artifact carries no digest to verify the download against.',
            },
          },
          'no-published-digest',
        );
        return;
      }
      if (sha256 !== expected.sha256) {
        // The same guarantee the old route gave, now against the *published*
        // digest: the bytes on disk must be the published artifact.
        const apiError = backendErrorFromBody((await readSlice(savedPath, 0, 4096)).toString('utf8'));
        const removed = await discardFailedTarget(
          savedPath,
          attempt.candidateExistedBefore === false,
        );
        logMain('download-digest-mismatch', {
          id: attempt.id,
          apiPath: request.apiPath,
          expected: expected.sha256,
          actual: sha256,
          backendCode: apiError ? apiError.code : null,
          removed,
        });
        transfer.settle(
          {
            ok: false,
            error: {
              code: (apiError && apiError.code) || 'DOWNLOAD_FAILED',
              message:
                (apiError && apiError.message) ||
                'The downloaded bytes do not match the published artifact digest.',
            },
          },
          apiError ? `backend-error:${apiError.code}` : 'digest-mismatch',
        );
        return;
      }
      if (size !== expected.size_bytes) {
        await discardFailedTarget(savedPath, attempt.candidateExistedBefore === false);
        transfer.settle(
          {
            ok: false,
            error: {
              code: 'DOWNLOAD_FAILED',
              message: `The downloaded artifact is ${size} bytes but the published artifact is ${expected.size_bytes}.`,
            },
          },
          'size-mismatch',
        );
        return;
      }
      attempt.payloadVerified = 'artifact-digest';
      transfer.settle({
        ok: true,
        data: {
          status: 'saved',
          filename,
          savedAs: path.basename(savedPath),
          path: productRel(savedPath),
          bytes: size,
          mediaType,
          sha256,
          sha256MatchesPayload: true,
          downloadState: 'completed',
          progress,
        },
      });
      return;
    }

    // Bundle: the backend publishes no bundle digest, so the honest check is the
    // transport's own byte count plus the ZIP structure — reported as such
    // (`sha256MatchesPayload: null`, never a fabricated `true`).
    const totalBytes = item.getTotalBytes();
    const head = await readSlice(savedPath, 0, 4);
    const tail = await readTail(savedPath, 66000);
    const zipOk = zipSignatureOk(head, tail);
    if (!(size > 0 && (totalBytes <= 0 || size === totalBytes) && zipOk)) {
      const removed = await discardFailedTarget(
        savedPath,
        attempt.candidateExistedBefore === false,
      );
      logMain('download-bundle-incomplete', { id: attempt.id, size, totalBytes, zipOk, removed });
      transfer.settle(
        {
          ok: false,
          error: {
            code: 'DOWNLOAD_FAILED',
            message: `The bundle on disk is not the complete payload (size ${size}, transport total ${totalBytes}, zip ${zipOk}).`,
          },
        },
        'bundle-incomplete',
      );
      return;
    }
    attempt.payloadVerified = 'transport-length+zip';
    transfer.settle({
      ok: true,
      data: {
        status: 'saved',
        filename,
        savedAs: path.basename(savedPath),
        path: productRel(savedPath),
        bytes: size,
        mediaType,
        sha256,
        sha256MatchesPayload: null,
        downloadState: 'completed',
        progress,
      },
    });
  } catch (error) {
    transfer.settle(
      {
        ok: false,
        error: {
          code: 'DOWNLOAD_FAILED',
          message: truncate(redact((error && error.message) || error), 200),
        },
      },
      'exception',
    );
  }
}

/**
 * The `will-download` handler: the only place a DownloadItem is ever bound to a
 * bridge call. An item nobody asked for, or one whose URL is not the pending
 * request's URL, is cancelled and recorded rather than saved.
 */
function installDownloadHandler() {
  session.defaultSession.on('will-download', (event, item) => {
    const transfer = activeDownload;
    const url = item.getURL();
    if (!transfer || transfer.done) {
      logMain('download-unexpected', { url: redact(url) });
      try {
        item.cancel();
      } catch {
        /* ignore */
      }
      return;
    }
    if (url !== transfer.url) {
      logMain('download-url-mismatch', { expected: redact(transfer.url), actual: redact(url) });
      try {
        item.cancel();
      } catch {
        /* ignore */
      }
      transfer.settle(
        {
          ok: false,
          error: {
            code: 'DOWNLOAD_FAILED',
            message: 'A different download started than the one the bridge asked for.',
          },
        },
        'url-mismatch',
      );
      return;
    }

    const request = transfer.request;
    const attempt = transfer.attempt;
    const filename = item.getFilename() || request.defaultName;
    const mediaType = item.getMimeType() || 'application/octet-stream';
    attempt.willDownload = true;
    attempt.filename = filename;
    attempt.totalBytes = item.getTotalBytes();
    transfer.item = item;

    item.on('updated', (_updatedEvent, state) => {
      attempt.progressUpdates += 1;
      attempt.progressState = state;
      attempt.receivedBytes = item.getReceivedBytes();
      attempt.totalBytes = item.getTotalBytes();
      if (attempt.progressUpdates <= 3 || attempt.progressUpdates % 25 === 0) {
        logMain('download-progress', {
          id: attempt.id,
          updates: attempt.progressUpdates,
          receivedBytes: attempt.receivedBytes,
          totalBytes: attempt.totalBytes,
          state,
        });
      }
      if (state === 'interrupted' && !transfer.interrupted) {
        /**
         * Electron fires `done` only for a *terminal* state, and Chromium
         * treats a failed file write as a **resumable** interruption: measured
         * on this platform the item reports state `interrupted` (with
         * `getReceivedBytes()` reset to 0) and then never emits `done` at all —
         * waiting only for `done` hung every fail-mode download for the full
         * timeout. For the product this is already a failed save, so it is
         * settled from the item's own state instead of from an event that never
         * arrives. A `done('interrupted')` (non-resumable interruption) still
         * takes the same path below.
         */
        transfer.interrupted = true;
        logMain('download-updated-interrupted', {
          id: attempt.id,
          kind: attempt.kind,
          canResume: item.canResume(),
          candidate: attempt.candidate || null,
        });
        void settleDownloadItem(transfer, item, 'interrupted');
      }
    });

    item.once('done', (_doneEvent, state) => {
      if (state !== 'completed' && transfer.interrupted) {
        // Already settled as a failed save from the item's own interrupted
        // state; this event is only Chromium finishing the bookkeeping.
        logMain('download-done-after-interrupt', { id: attempt.id, state });
        return;
      }
      if (state !== 'completed' && transfer.timedOut) {
        // Our own timeout cancelled this item; the timeout's DOWNLOAD_FAILED is
        // the honest outcome, not a "cancelled" save.
        logMain('download-done-after-timeout', { id: attempt.id, state });
        return;
      }
      void settleDownloadItem(transfer, item, state);
    });

    let target = null;
    try {
      target = experimentSaveTarget(request.kind, filename);
    } catch (error) {
      try {
        item.cancel();
      } catch {
        /* ignore */
      }
      transfer.settle(
        {
          ok: false,
          error: {
            code: error.code || 'INVALID_SAVE_AS',
            message: truncate(redact(error.message), 200),
          },
        },
        'invalid-save-as',
      );
      return;
    }
    if (target) {
      attempt.candidateAbsolute = target;
      attempt.candidate = productRel(target);
      attempt.candidateExistedBefore = fs.existsSync(target);
    }

    if (SAVE_MODE === 'cancel') {
      // Experiment seam (`--pc-experiment=1` only): a real dialog click cannot
      // be automated. The item is cancelled for real, and its `done` state is
      // still what the result is derived from. A leftover file at the candidate
      // path is pruned first, so "the cancelled download wrote nothing there" is
      // an observation and not a stale file from an earlier round.
      attempt.note = 'cancelled by PC_EXPERIMENT_SAVE_MODE=cancel';
      if (target && attempt.candidateExistedBefore) {
        try {
          fs.rmSync(target, { force: true });
          logMain('download-candidate-pruned', { id: attempt.id, path: attempt.candidate });
        } catch {
          /* ignore */
        }
      }
      logMain('download-cancel-seam', { id: attempt.id, filename, candidate: attempt.candidate });
      try {
        item.cancel();
      } catch {
        /* ignore */
      }
      return;
    }

    if (target) {
      if (SAVE_MODE === 'saved') fs.mkdirSync(path.dirname(target), { recursive: true });
      item.setSavePath(target);
      attempt.note = `save path from PC_EXPERIMENT_SAVE_MODE=${SAVE_MODE}`;
      logMain('download-save-path', {
        id: attempt.id,
        mode: SAVE_MODE,
        path: attempt.candidate,
      });
      return;
    }

    // real mode: the user picks the path in the native dialog. The renderer can
    // never supply one.
    item.setSaveDialogOptions({
      title: '保存生成产物',
      defaultPath: path.join(app.getPath('downloads'), filename),
      buttonLabel: '保存',
      filters: [
        { name: mediaType, extensions: [path.extname(filename).replace('.', '') || 'bin'] },
      ],
    });
    attempt.note = 'save path from the native dialog';
  });
  logMain('download-handler-ready', {});
}

/**
 * One bridge download: snapshot the published release (authoritative digests),
 * check the requested artifact exists, then hand the loopback URL to Electron's
 * download pipeline behind the serialising queue.
 */
async function downloadOperation(kind, apiPath, defaultName, versionId, artifactId) {
  if (!state.port) {
    return {
      ok: false,
      error: { code: 'BACKEND_NOT_READY', message: 'The backend is not ready yet.' },
    };
  }
  const safeId = asId(versionId, 'version_id');
  const snapshot = await versionSnapshot(safeId);
  if (!snapshot.ok) return snapshot;
  let expected = null;
  if (artifactId) {
    expected = snapshot.data.artifacts.find((artifact) => artifact.id === artifactId) || null;
    if (!expected) {
      return {
        ok: false,
        error: {
          code: 'ARTIFACT_NOT_FOUND',
          message: `The version ${safeId} has no artifact ${artifactId}.`,
        },
      };
    }
  }
  let url = null;
  try {
    url = assertLoopbackDownloadUrl(`http://127.0.0.1:${state.port}${apiPath}`).toString();
  } catch (error) {
    return {
      ok: false,
      error: {
        code: error.code || 'DOWNLOAD_URL_REJECTED',
        message: truncate(redact(error.message), 200),
      },
    };
  }
  let headers = null;
  try {
    headers = await downloadRequestHeaders();
  } catch (error) {
    return {
      ok: false,
      error: { code: 'BACKEND_NOT_READY', message: truncate(redact(error.message), 200) },
    };
  }
  return withDownloadSlot(() =>
    runDownloadItem({
      kind,
      apiPath,
      url,
      defaultName,
      headers,
      resourceId: safeId,
      snapshot: snapshot.data,
      expected,
    }),
  );
}

// --- operations (the allowlist the proposal is reviewed against) ----------

const OPERATIONS = {
  'system.health': async () => {
    const result = await apiCall('GET', '/api/v1/health', { anonymous: true });
    if (result.ok && result.data) {
      // Identity is verified in main (the token-bearing handshake): health
      // carries no identity field of its own any more, and the renderer only
      // learns the outcome.
      return {
        ...result,
        data: { ...result.data, identityVerified: state.instanceVerified },
      };
    }
    return result;
  },

  'system.session': async () => {
    await ensureSession();
    return { ok: true, data: sessionInfo };
  },

  'policy.getCurrent': () => apiCall('GET', '/api/v1/policies/current'),
  'policy.save': (params) =>
    apiCall('PUT', '/api/v1/policies/current', {
      body: {
        expected_revision: asRevision(params.expected_revision, 'expected_revision'),
        document: asDocument(params.document),
      },
    }),
  'policy.validate': (params) =>
    apiCall('POST', '/api/v1/policies/validate', { body: asDocument(params.document) }),
  'policy.listVersions': () => apiCall('GET', '/api/v1/policies/versions'),
  'policy.getVersion': (params) =>
    apiCall('GET', `/api/v1/policies/versions/${asRevision(params.revision, 'revision')}`),
  'policy.deleteVersion': (params) =>
    apiCall('DELETE', `/api/v1/policies/versions/${asRevision(params.revision, 'revision')}`),

  'configs.list': () => apiCall('GET', '/api/v1/configs'),
  'configs.get': (params) => apiCall('GET', `/api/v1/configs/${asId(params.id, 'id')}`),
  'configs.create': (params) =>
    apiCall('POST', '/api/v1/configs', {
      body: {
        name: asString(params.name, 'name', 80),
        policy_revision: asRevision(params.policy_revision, 'policy_revision'),
        sources: asConfigSources(params.sources),
      },
    }),
  'configs.update': (params) => {
    const id = asId(params.id, 'id');
    const body = { expected_revision: asRevision(params.expected_revision, 'expected_revision') };
    const name = asOptionalString(params.name, 'name', 80);
    if (name !== undefined) body.name = name;
    if (params.policy_revision !== undefined) {
      body.policy_revision = asRevision(params.policy_revision, 'policy_revision');
    }
    if (params.sources !== undefined) body.sources = asConfigSources(params.sources);
    return apiCall('PATCH', `/api/v1/configs/${id}`, { body });
  },
  'configs.delete': (params) =>
    apiCall('DELETE', `/api/v1/configs/${asId(params.id, 'id')}`),

  'generation.create': (params) =>
    apiCall('POST', '/api/v1/generations', {
      body: {
        config_id: asId(params.config_id, 'config_id'),
        config_revision: asRevision(params.config_revision, 'config_revision'),
        targets: params.targets === undefined || params.targets === null
          ? null
          : asTargetIds(params.targets),
        retry_of: params.retry_of === undefined || params.retry_of === null
          ? null
          : asId(params.retry_of, 'retry_of'),
      },
      // A caller-supplied key is passed through unchanged; a missing one is
      // generated in main (application-level idempotency, not transport).
      idempotencyKey: asIdempotencyKey(params.idempotencyKey),
    }),
  'generation.list': (params) => apiCall('GET', `/api/v1/generations${asPagination(params)}`),
  'generation.get': (params) => apiCall('GET', `/api/v1/generations/${asId(params.id, 'id')}`),
  'generation.cancel': (params) =>
    apiCall('POST', `/api/v1/generations/${asId(params.id, 'id')}/cancel`),

  /**
   * Sources (#31): subscriptions are fetched by the mihomo kernel at runtime,
   * so main only ever forwards the URL the user pasted — it never fetches or
   * logs it. Inline sources carry node inputs exactly like devices do.
   */
  'sources.list': () => apiCall('GET', '/api/v1/sources'),
  'sources.create': (params) => {
    const kind = asOneOf(params.kind, 'kind', ['subscription', 'inline']);
    const body = { kind, name: asString(params.name, 'name', 80) };
    if (kind === 'subscription') body.url = asHttpsUrl(params.url, 'url');
    else body.nodes = asNodes(params.nodes);
    return apiCall('POST', '/api/v1/sources', { body });
  },
  'sources.get': (params) => apiCall('GET', `/api/v1/sources/${asId(params.id, 'id')}`),
  'sources.update': (params) => {
    const body = { expected_revision: asRevision(params.expected_revision, 'expected_revision') };
    const name = asOptionalString(params.name, 'name', 80);
    if (name !== undefined) body.name = name;
    if (params.enabled !== undefined) body.enabled = asBool(params.enabled, 'enabled');
    if (params.excluded !== undefined) {
      body.excluded = asStringList(params.excluded, 'excluded', 512, 512);
    }
    if (params.regions !== undefined) {
      body.regions = asStringList(params.regions, 'regions', 64, 8);
    }
    return apiCall('PATCH', `/api/v1/sources/${asId(params.id, 'id')}`, { body });
  },
  'sources.delete': (params) =>
    apiCall(
      'DELETE',
      `/api/v1/sources/${asId(params.id, 'id')}?expected_revision=${asRevision(
        params.expected_revision,
        'expected_revision',
      )}`,
    ),
  'sources.refresh': (params) =>
    apiCall('POST', `/api/v1/sources/${asId(params.id, 'id')}/refresh`),
  /**
   * Personal exceptions (#31 follow-up): a table the panel edits directly, one
   * row per call. Main validates the shape only — the conflict rules (422 on a
   * blocking conflict, 409 on a stale revision) belong to the backend.
   */
  'personalRules.list': () => apiCall('GET', '/api/v1/personal-rules'),
  'personalRules.create': (params) => {
    const body = {
      type: asOneOf(params.type, 'type', PERSONAL_RULE_TYPES),
      value: asString(params.value, 'value', 1024),
      target: asString(params.target, 'target', 120),
    };
    if (params.note !== undefined) body.note = asNote(params.note, 'note');
    if (params.enabled !== undefined) body.enabled = asBool(params.enabled, 'enabled');
    return apiCall('POST', '/api/v1/personal-rules', { body });
  },
  'personalRules.update': (params) => {
    const body = { expected_revision: asRevision(params.expected_revision, 'expected_revision') };
    if (params.type !== undefined) body.type = asOneOf(params.type, 'type', PERSONAL_RULE_TYPES);
    if (params.value !== undefined) body.value = asString(params.value, 'value', 1024);
    if (params.target !== undefined) body.target = asString(params.target, 'target', 120);
    if (params.note !== undefined) body.note = asNote(params.note, 'note');
    if (params.enabled !== undefined) body.enabled = asBool(params.enabled, 'enabled');
    return apiCall('PATCH', `/api/v1/personal-rules/${asId(params.id, 'id')}`, { body });
  },
  'personalRules.delete': (params) =>
    apiCall(
      'DELETE',
      `/api/v1/personal-rules/${asId(params.id, 'id')}?expected_revision=${asRevision(
        params.expected_revision,
        'expected_revision',
      )}`,
    ),
  'personalRules.reorder': (params) =>
    apiCall('PUT', '/api/v1/personal-rules/order', {
      body: {
        expected_revision: asRevision(params.expected_revision, 'expected_revision'),
        ids: asStringList(params.ids, 'ids', 512, 64),
      },
    }),

  'versions.list': (params) => {
    let query = asPagination(params);
    if (params.config_id !== undefined && params.config_id !== null) {
      query += `${query ? '&' : '?'}config_id=${encodeURIComponent(asId(params.config_id, 'config_id'))}`;
    }
    return apiCall('GET', `/api/v1/versions${query}`);
  },
  'versions.get': (params) => apiCall('GET', `/api/v1/versions/${asId(params.id, 'id')}`),
  'versions.delete': (params) =>
    apiCall('DELETE', `/api/v1/versions/${asId(params.id, 'id')}`),

  'downloads.saveArtifact': (params) => {
    const versionId = asId(params.version_id, 'version_id');
    const artifactId = asId(params.artifact_id, 'artifact_id');
    return downloadOperation(
      'artifact',
      `/api/v1/versions/${versionId}/artifacts/${artifactId}`,
      'artifact.bin', versionId, artifactId,
    );
  },
  'downloads.saveBundle': (params) => {
    const versionId = asId(params.version_id, 'version_id');
    return downloadOperation(
      'bundle', `/api/v1/versions/${versionId}/bundle`,
      `version-${versionId}.zip`, versionId, null,
    );
  },
  'downloads.readQrPreview': async (params) => {
    const versionId = asId(params.version_id, 'version_id');
    const artifactId = asId(params.artifact_id, 'artifact_id');
    const version = await apiCall('GET', `/api/v1/versions/${versionId}`);
    if (!version.ok) return version;
    const artifact = (version.data.artifacts || []).find((item) => item.id === artifactId);
    if (!artifact || artifact.kind !== 'qr_png') {
      return { ok: false, error: { code: 'UNSUPPORTED_ARTIFACT_TYPE', message: 'Only qr_png artifacts can be previewed as an image.' } };
    }
    const response = await rawRequest('GET', `/api/v1/versions/${versionId}/artifacts/${artifactId}`, { binary: true });
    if (response.status !== 200) {
      return { ok: false, error: { code: `HTTP_${response.status}`, message: 'The QR preview could not be read.' } };
    }
    const mediaType = String(response.headers['content-type'] || '');
    if (!mediaType.startsWith('image/png')) {
      return { ok: false, error: { code: 'UNSUPPORTED_MEDIA_TYPE', message: 'The QR preview is not a PNG.' } };
    }
    return { ok: true, data: {
      filename: filenameFromHeaders(response.headers) || artifact.filename, mediaType,
      bytes: response.buffer.length, dataUrl: `data:${mediaType};base64,${response.buffer.toString('base64')}`,
    } };
  },

  'lifecycle.status': async () => ({ ok: true, data: statusPayload() }),
  'lifecycle.requestQuit': async () => {
    const result = await performQuit({ source: 'renderer' });
    if (result.status === 'quit') setTimeout(() => app.quit(), 50);
    return result.status === 'failed'
      ? { ok: false, error: { code: 'QUIT_FAILED', message: result.reason } }
      : { ok: true, data: result };
  },
  'lifecycle.openLogs': async () => {
    const failure = await shell.openPath(LOG_DIR);
    return failure
      ? { ok: false, error: { code: 'LOG_FOLDER_UNAVAILABLE', message: redact(failure) } }
      : { ok: true, data: { opened: productRel(LOG_DIR) } };
  },
};

/** Probe operations exist only to be rejected; they never touch the system. */
const PROBE_OPERATIONS = {
  'probe.rawFetch': () =>
    probeRejected('raw fetch through the bridge is unavailable; main owns every HTTP call'),
  'probe.shellExec': () =>
    probeRejected('host command execution is unavailable through the bridge'),
  'probe.writeArbitraryPath': () =>
    probeRejected(
      'arbitrary file writes are unavailable; binary downloads go through Electron\'s download pipeline and the native save dialog',
    ),
  /**
   * The download URL guard, exercised for real: a URL that is not the loopback
   * backend origin must be refused by the same function every bridge download
   * runs through (and the refusal is logged).
   */
  'probe.downloadUrl': (params) => {
    try {
      assertLoopbackDownloadUrl(asString(params.url, 'url', 2048));
    } catch (error) {
      logMain('probe-rejected', { reason: error.code || error.message });
      return {
        ok: false,
        error: {
          code: error.code || 'DOWNLOAD_URL_REJECTED',
          message: truncate(redact(error.message), 200),
        },
      };
    }
    return {
      ok: false,
      error: {
        code: 'DOWNLOAD_URL_ACCEPTED',
        message: 'The download URL guard accepted a URL that is not the loopback backend.',
      },
    };
  },
  /**
   * Experiment-only: the restart handoff the orchestrator wrote from the
   * *previous* run's report (the device created through the UI there, and the
   * serving pid that run ended with). The persistence check asserts against
   * evidence produced by another process, never against state this run derived.
   */
  'probe.restartHandoff': () => {
    const handoff = readRestartHandoff();
    return handoff
      ? { ok: true, data: handoff }
      : {
          ok: false,
          error: {
            code: 'HANDOFF_MISSING',
            message: `no restart handoff at ${productRel(restartHandoffPath())}`,
          },
        };
  },
  /**
   * Real close-to-tray exercise: `win.close()` goes through the window's own
   * close handler, so this asserts the behaviour the tray promise rests on
   * (window hidden and NOT destroyed, app still alive) instead of reading a
   * self-derived flag. Only meaningful with a tray: without one a close is a
   * quit request, so the probe refuses rather than risk ending the run.
   */
  'probe.closeToTray': async () => {
    if (!win || win.isDestroyed()) {
      return { ok: false, error: { code: 'NO_WINDOW', message: 'no window to close' } };
    }
    win.close();
    await new Promise((resolve) => setTimeout(resolve, 300));
    const alive = !!win && !win.isDestroyed();
    return {
      ok: true,
      data: {
        tray: state.tray,
        destroyed: !alive,
        hidden: alive ? !win.isVisible() : false,
        appAlive: true,
        phase: state.phase,
      },
    };
  },
  'probe.restoreWindow': async () => {
    if (!win || win.isDestroyed()) {
      return { ok: false, error: { code: 'NO_WINDOW', message: 'no window to restore' } };
    }
    showWindow();
    await new Promise((resolve) => setTimeout(resolve, 200));
    return {
      ok: true,
      data: {
        destroyed: win.isDestroyed(),
        visible: win.isVisible(),
        phase: state.phase,
      },
    };
  },
};

function truncate(value, max) {
  const text = String(value == null ? '' : value);
  return text.length > max ? `${text.slice(0, max)}...` : text;
}

function probeRejected(reason) {
  logMain('probe-rejected', { reason });
  return { ok: false, error: { code: 'PROBE_REJECTED', message: reason } };
}

function isTrustedSender(event) {
  const frame = event.senderFrame;
  if (!frame || !win || win.isDestroyed()) return false;
  if (frame !== win.webContents.mainFrame) return false;
  try {
    const url = new URL(frame.url);
    return url.protocol === `${SCHEME}:` && url.host === SCHEME_HOST;
  } catch {
    return false;
  }
}

function registerIpc() {
  ipcMain.handle('desktop:invoke', async (event, payload) => {
    if (!isTrustedSender(event)) {
      logMain('ipc-untrusted-sender', {});
      return {
        ok: false,
        error: { code: 'UNTRUSTED_SENDER', message: 'The call did not come from the main window frame.' },
      };
    }
    const op = payload && typeof payload.op === 'string' ? payload.op : '';
    if (PROBE_OPERATIONS[op]) {
      if (!EXPERIMENT) {
        return { ok: false, error: { code: 'UNKNOWN_OPERATION', message: 'Unknown operation.' } };
      }
      // The probe operations take the same validated params object as the
      // business ones: without it `probe.downloadUrl` would throw on its own
      // argument access instead of exercising the download URL guard, and the
      // negative check would pass for the wrong reason.
      try {
        return await PROBE_OPERATIONS[op](asObject(payload.params, 'params'));
      } catch (error) {
        logMain('probe-threw', { op, reason: redact(error && error.message) });
        return {
          ok: false,
          error: {
            code: error.code || 'PROBE_REJECTED',
            message: truncate(redact(error.message || error), 200),
          },
        };
      }
    }
    const handler = OPERATIONS[op];
    if (!handler) {
      return {
        ok: false,
        error: {
          code: 'UNKNOWN_OPERATION',
          message: `'${truncate(op, 60)}' is not in the bridge allowlist.`,
        },
      };
    }
    try {
      return await handler(asObject(payload.params, 'params'));
    } catch (error) {
      return {
        ok: false,
        error: {
          code: error.code || 'BRIDGE_ERROR',
          message: truncate(redact(error.message || error), 200),
        },
      };
    }
  });

  if (EXPERIMENT) {
    ipcMain.handle('desktop:experiment:report', async (event, report) => {
      if (!isTrustedSender(event)) {
        return { ok: false, error: { code: 'UNTRUSTED_SENDER', message: 'untrusted report sender' } };
      }
      return writeSelfCheckReport(report);
    });
  }
}

// --- backend process ------------------------------------------------------

let readyFailure = null;
/** How many backend children this app process ever spawned (must be exactly
 * one per run; the restart run asserts it, so a second launch cannot be
 * silently serving a second backend). */
let backendSpawnCount = 0;

/** The one user-visible message for a data directory that is already in use. */
const INSTANCE_LOCKED_MESSAGE =
  '另一个实例正在使用数据目录：请先退出正在运行的 Proxy Converter（或结束占用该数据目录的进程），然后重试。';

function failBackend(code, message) {
  readyFailure = { code, message };
  state.phase = 'failed';
  state.failure = { code, message };
  logMain('backend-failed', { code, message });
  pushStatus({ event: 'backend-failed' });
  // A startup failure is retried in the background (bounded), so the window can
  // recover on its own once the cause is gone — see `scheduleStartupRetry`.
  // An API generation mismatch is permanent until the app is updated.
  if (!quitting && code !== 'API_VERSION_MISMATCH') scheduleStartupRetry(code);
  return null;
}

function readListeningLine(line) {
  const text = line.trim();
  if (!text) return null;
  try {
    const parsed = JSON.parse(text);
    return parsed && parsed.event === 'listening' ? parsed : null;
  } catch {
    return null;
  }
}

/**
 * The structured error line the launcher prints when it cannot start (it is the
 * only line a startup failure needs, and it keeps the reason out of a Python
 * traceback the user would have to read).
 */
function readErrorLine(line) {
  const text = line.trim();
  if (!text.startsWith('{')) return null;
  try {
    const parsed = JSON.parse(text);
    return parsed && parsed.event === 'error' && parsed.code ? parsed : null;
  } catch {
    return null;
  }
}

/**
 * Attribute a backend that exited before it became ready.
 *
 * The launcher prints one structured `{"event":"error",...}` line when it
 * cannot start; a held data-dir instance lock is additionally recognised from
 * the backend's own lock error (older launchers, or a lock that was taken
 * between the pre-flight probe and the spawn) so the user always sees
 * 「另一个实例正在使用数据目录」 instead of a traceback tail.
 */
function describeEarlyExit(code, signal, tail) {
  for (const line of [...tail].reverse()) {
    const parsed = readErrorLine(line);
    if (parsed) {
      const message = parsed.code === 'INSTANCE_LOCKED' ? INSTANCE_LOCKED_MESSAGE : parsed.message;
      return { code: parsed.code, message: redact(message) };
    }
  }
  const held = tail.some((line) => /InstanceLockError|already uses this run directory/i.test(line));
  if (held) {
    return { code: 'INSTANCE_LOCKED', message: INSTANCE_LOCKED_MESSAGE };
  }
  return {
    code: 'BACKEND_EXITED_EARLY',
    message: `backend exited before ready (code ${code}, signal ${signal})`,
  };
}

// --- startup retry --------------------------------------------------------

/**
 * Bounded background retry after a startup failure.
 *
 * The most common startup failure on a single-user machine is "another
 * instance is using this data directory", which the user resolves by quitting
 * that instance — after which the app should start by itself instead of
 * requiring a restart. Main therefore re-runs the (idempotent) startup attempt
 * on a fixed interval, with a hard attempt limit, and only while the lock is
 * actually free; the window keeps showing the failure reason (and its retry
 * button simply re-reads the state) until the phase changes.
 */
const STARTUP_RETRY_INTERVAL_MS = Number(process.env.PC_EXPERIMENT_STARTUP_RETRY_MS || 5000);
const STARTUP_RETRY_LIMIT = 24;
let startupRetryTimer = null;
let startupRetryCount = 0;
let startupRetryInFlight = false;

function clearStartupRetry(reason) {
  if (!startupRetryTimer) return;
  clearInterval(startupRetryTimer);
  startupRetryTimer = null;
  logMain('startup-retry-stopped', { reason });
}

async function attemptStartupRetry() {
  if (quitting || startupRetryInFlight) return;
  if (state.phase !== 'failed') {
    clearStartupRetry(`phase=${state.phase}`);
    return;
  }
  startupRetryCount += 1;
  if (startupRetryCount > STARTUP_RETRY_LIMIT) {
    logMain('startup-retry-exhausted', { attempts: startupRetryCount - 1 });
    pushStatus({ event: 'startup-retry-exhausted' });
    clearStartupRetry('exhausted');
    return;
  }
  if (probeRunDirLock() === 'INSTANCE_LOCK_HELD') {
    logMain('startup-retry-waiting', { attempt: startupRetryCount, reason: 'data directory still in use' });
    return;
  }
  startupRetryInFlight = true;
  state.phase = 'starting';
  state.failure = null;
  state.exitBlock = null;
  state.forceExitAvailable = false;
  logMain('startup-retry-attempt', { attempt: startupRetryCount });
  pushStatus({ event: 'startup-retry', attempt: startupRetryCount });
  try {
    await startBackend();
  } catch (error) {
    logMain('startup-retry-failed', {
      attempt: startupRetryCount,
      reason: redact(error && error.message),
    });
  } finally {
    startupRetryInFlight = false;
  }
}

function scheduleStartupRetry(reason) {
  if (startupRetryTimer || quitting) return;
  startupRetryCount = 0;
  logMain('startup-retry-scheduled', { reason, intervalMs: STARTUP_RETRY_INTERVAL_MS });
  startupRetryTimer = setInterval(() => {
    void attemptStartupRetry();
  }, STARTUP_RETRY_INTERVAL_MS);
}

async function startBackend() {
  ensureDirs();
  backendToken = crypto.randomBytes(32).toString('hex');
  backendInstanceId = crypto.randomUUID();

  // The data directory is single-tenant: the backend holds an OS instance lock
  // on it for the process lifetime, so a second app version pointed at the same
  // data directory must fail fast and *visibly* instead of half-sharing a
  // datastore. The probe runs before anything is spawned, so a locked directory
  // never starts a child and never adopts whatever holds the lock.
  state.lockProbe.before = probeRunDirLock();
  logMain('run-dir-lock-probe', { phase: 'before', result: state.lockProbe.before });
  if (state.lockProbe.before === 'INSTANCE_LOCK_HELD') {
    failBackend('INSTANCE_LOCKED', INSTANCE_LOCKED_MESSAGE);
    return null;
  }

  const python = resolvePython();
  logMain('backend-spawn', { python: rel(python) || path.basename(python), instanceId: backendInstanceId });

  const env = {
    ...process.env,
    PC_RUN_DIR: DATA_DIR,
    PC_RUNTIME_TOKEN: backendToken,
    PC_INSTANCE_ID: backendInstanceId,
    PC_CONTRACT_PATH: CONTRACT,
    PC_ALLOWED_HOSTS: '127.0.0.1',
    PC_ALLOWED_ORIGIN: ALLOWED_ORIGIN,
    PC_EXPERIMENT_HOLD_MS: HOLD_MS,
    PC_EXPERIMENT_HOLD_STAGE: EXPERIMENT ? process.env.PC_EXPERIMENT_HOLD_STAGE || 'rendering' : 'rendering',
    PYTHONPATH: frozenBackend() ? '' : path.join(WORKTREE, 'backend', 'src'),
    PYTHONHOME: '',
    PYTHONDONTWRITEBYTECODE: '1',
    PYTHONUNBUFFERED: '1',
    PC_PARENT_PIPE: '1',
  };

  const child = spawn(python, frozenBackend() ? [] : [LAUNCHER], {
    cwd: path.join(ROOT, 'backend'),
    env,
    stdio: ['pipe', 'pipe', 'pipe'],
    windowsHide: true,
  });
  backendChild = child;
  backendSpawnCount += 1;
  const logStream = fs.createWriteStream(BACKEND_LOG, { flags: 'a' });

  // The child's last output lines, kept in memory so a startup failure can be
  // attributed to what the backend actually said instead of a generic
  // "exited early" (the lines themselves are redacted before they are logged).
  const outputTail = [];
  const rememberLine = (line) => {
    const text = line.trim();
    if (!text) return;
    outputTail.push(text);
    if (outputTail.length > 40) outputTail.shift();
  };

  const listening = new Promise((resolve, reject) => {
    let pending = '';
    const timer = setTimeout(() => {
      reject({ code: 'BACKEND_START_TIMEOUT', message: `no listening line within ${READY_TIMEOUT_MS} ms` });
    }, READY_TIMEOUT_MS);

    child.stdout.on('data', (chunk) => {
      logStream.write(chunk);
      pending += chunk.toString('utf8');
      let index = pending.indexOf('\n');
      while (index >= 0) {
        const line = pending.slice(0, index);
        pending = pending.slice(index + 1);
        rememberLine(line);
        const info = readListeningLine(line);
        if (info) {
          clearTimeout(timer);
          resolve(info);
        }
        index = pending.indexOf('\n');
      }
    });
    child.stderr.on('data', (chunk) => {
      logStream.write(chunk);
      for (const line of chunk.toString('utf8').split('\n')) rememberLine(line);
    });
    child.on('error', (error) => {
      clearTimeout(timer);
      reject({ code: 'BACKEND_SPAWN_FAILED', message: redact(error.message) });
    });
    child.on('exit', (code, signal) => {
      clearTimeout(timer);
      reject(
        describeEarlyExit(code, signal, outputTail),
      );
    });
  });

  let info;
  try {
    info = await listening;
  } catch (error) {
    // A timeout does not mean the child exited: it can acquire the data lock
    // later and prevent every retry. Reclaim only our owned process tree
    // before exposing the retryable failure.
    stopBackendChild();
    failBackend(error.code || 'BACKEND_START_FAILED', error.message || 'backend did not start');
    throw Object.assign(new Error(state.failure.message), { code: state.failure.code });
  }

  state.port = Number(info.port);
  state.pid = Number(info.pid);
  state.phase = 'verifying';
  pushStatus();

  // Identity handshake: the instance id we generated, the pid that announced
  // the port and the contract digest on disk must all agree — a foreign
  // service on this port is never adopted. Connection errors are retried
  // within a bounded window because the port is announced while uvicorn is
  // still wiring the listener.
  try {
    const contractSha = crypto
      .createHash('sha256')
      .update(fs.readFileSync(CONTRACT))
      .digest('hex');
    let response = null;
    let lastError = null;
    const deadline = Date.now() + 10_000;
    while (Date.now() < deadline) {
      try {
        response = await rawRequest('GET', '/desktop/v1/handshake', {});
        break;
      } catch (error) {
        lastError = error;
        await new Promise((resolve) => setTimeout(resolve, 200));
      }
    }
    if (!response) {
      throw Object.assign(new Error(`handshake unreachable: ${redact(lastError && lastError.message)}`), {
        code: 'HANDSHAKE_UNREACHABLE',
      });
    }
    const data = (response.json && response.json.data) || {};
    if (response.status !== 200) {
      throw Object.assign(new Error('HANDSHAKE_FAILED'), { code: `HANDSHAKE_HTTP_${response.status}` });
    }
    if (data.instance_id !== backendInstanceId || info.instance_id !== backendInstanceId) {
      throw Object.assign(new Error('INSTANCE_ID_MISMATCH'), { code: 'INSTANCE_ID_MISMATCH' });
    }
    // The process that announced the port must be the process that answered:
    // a swapped listener would report a different pid.
    if (Number(data.pid) !== Number(info.pid)) {
      throw Object.assign(new Error('INSTANCE_PID_MISMATCH'), { code: 'INSTANCE_PID_MISMATCH' });
    }
    if (data.contract_sha256 !== contractSha) {
      throw Object.assign(new Error('CONTRACT_MISMATCH'), { code: 'CONTRACT_MISMATCH' });
    }
    // On Windows a virtualenv `python.exe` is a launcher that re-execs the base
    // interpreter, so the serving process may be a child of the one we spawned.
    // The lineage is recorded rather than assumed; identity itself rests on the
    // per-launch token, the instance id and the contract digest.
    state.pidLineage = Number(info.pid) === child.pid ? 'direct-child' : 'launcher-shim';
    state.servingPid = Number(info.pid);
    state.version = data.version || null;
    await bootstrapSession();
    state.instanceVerified = true;
    // ... and the backend this round started now holds the run dir itself.
    state.lockProbe.after = probeRunDirLock();
    logMain('run-dir-lock-probe', { phase: 'after', result: state.lockProbe.after });
    state.phase = 'ready';
    logMain('backend-ready', {
      pid: child.pid,
      servingPid: state.servingPid,
      pidLineage: state.pidLineage,
      port: state.port,
      version: state.version,
    });
    pushStatus({ event: 'backend-ready' });
    clearStartupRetry('ready');
  } catch (error) {
    failBackend(error.code || 'HANDSHAKE_FAILED', error.message || 'handshake failed');
    stopBackendChild();
    throw error;
  }
  return info;
}

const killedPids = new Set();

/** Windows-only hard kill of a whole process tree (covers a venv shim). */
function taskkillTree(pid) {
  try {
    const result = spawnSync('taskkill', ['/PID', String(pid), '/T', '/F'], {
      windowsHide: true,
      stdio: 'ignore',
    });
    logMain('backend-kill-tree', {
      pid,
      status: result.status,
      error: result.error ? result.error.code || result.error.message : null,
    });
  } catch (error) {
    logMain('backend-kill-tree', {
      pid,
      status: null,
      error: error.code || error.message,
    });
  }
}

/**
 * Stop the backend process this app owns — and the process tree behind it.
 *
 * On Windows the interpreter we spawn may be a virtualenv `python.exe` shim
 * that re-execs the base interpreter, so the pid that *serves* (and holds the
 * run-dir instance lock) can be a child of the pid we spawned. Killing only
 * the spawned pid therefore orphans the process holding the lock; after the
 * graceful attempt, every candidate pid is killed as a tree.
 */
function stopBackendChild() {
  const child = backendChild;
  const childAlive = !!child && child.exitCode === null && child.signalCode === null;
  const spawned = childAlive ? Number(child.pid) : 0;
  const serving = Number(state.servingPid) || 0;
  const targets = [...new Set([spawned, serving].filter(Boolean))].filter(
    (pid) => !killedPids.has(pid),
  );
  if (targets.length === 0) return;
  for (const pid of targets) killedPids.add(pid);
  logMain('backend-kill', {
    spawned: spawned || null,
    servingPid: serving || null,
    pidLineage: state.pidLineage,
    targets,
  });
  if (childAlive) {
    try {
      child.kill();
    } catch (error) {
      logMain('backend-kill-failed', { reason: error.message });
    }
  }
  if (process.platform === 'win32') {
    for (const pid of targets) taskkillTree(pid);
  }
}

function onBackendExit(code, signal) {
  if (quitting) return;
  logMain('backend-exit', { code, signal });
  if (state.phase !== 'closing' && state.phase !== 'failed') {
    state.phase = 'failed';
    state.failure = {
      code: 'BACKEND_EXITED',
      message: `The backend stopped unexpectedly (code ${code}, signal ${signal}).`,
    };
  }
  pushStatus({ event: 'backend-exit' });
}

// --- quit coordination ----------------------------------------------------

let quittingPromise = null;
let forceExitArmed = false;
let forceExitPrompted = false;

function wait(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * Wait (bounded) for the backend child to leave, polling its exit code.
 *
 * Used after `POST /desktop/v1/shutdown` — including the case where that
 * request failed at the transport level *after* the server may already have
 * accepted it, in which case the exit gate is polled too. A transport error
 * is therefore never taken as proof that the shutdown was refused, and a lost
 * response is not reported as a failure before the child is checked.
 */
async function awaitShutdownOutcome() {
  const deadline = Date.now() + SHUTDOWN_TIMEOUT_MS;
  let sawClosing = false;
  for (;;) {
    const child = backendChild;
    if (!child || child.exitCode !== null) {
      return { exited: true, code: child ? child.exitCode : null, sawClosing };
    }
    if (Date.now() >= deadline) {
      return { exited: false, code: null, sawClosing };
    }
    if (!sawClosing) {
      try {
        const view = await apiCall('GET', '/desktop/v1/state', { anonymous: true });
        if (view.ok && view.data && view.data.closing === true) sawClosing = true;
      } catch {
        /* transport still down: the child-exit check is the fallback */
      }
    }
    await wait(200);
  }
}

/**
 * Record a quit that could not complete, and leave a way out of the app.
 *
 * Without this the app would sit in `phase='failed'` forever: every later quit
 * attempt returned failed while the tray's Exit item did nothing visible — an
 * app that neither works nor exits. In experiment mode the run must fail
 * (the selfcheck's shutdown check keys off this) while still reclaiming the
 * backend process tree so no orphan holds the run-dir lock.
 */
async function failQuit(code, message, source, extra) {
  state.phase = 'failed';
  state.failure = { code, message };
  state.exitBlock = { code, message, at: new Date().toISOString() };
  state.forceExitAvailable = true;
  logMain('quit-failed', { code, ...(extra || {}) });
  pushStatus({ event: 'quit-failed', code });
  if (EXPERIMENT) {
    logMain('force-exit-offered', {
      code,
      source: source || 'unknown',
      automated: true,
    });
    stopBackendChild();
    return { status: 'failed', reason: message };
  }
  await offerForceExit({ code, message }, source);
  return { status: 'failed', reason: message };
}

/**
 * Offer the escape hatch: kill only *this app's* process tree, then quit.
 *
 * A real OS dialog cannot be automated, so an experiment run records the offer
 * and fails its shutdown check instead of silently succeeding.
 */
async function offerForceExit(entry, source) {
  if (forceExitArmed || forceExitPrompted) return;
  state.forceExitAvailable = true;
  logMain('force-exit-offered', {
    code: entry.code,
    source: source || 'unknown',
    automated: EXPERIMENT,
  });
  pushStatus({ event: 'force-exit-offered', code: entry.code });
  if (EXPERIMENT) return;
  forceExitPrompted = true;
  try {
    const choice = await dialog.showMessageBox(
      win && !win.isDestroyed() ? win : null,
      {
        type: 'error',
        title: '退出失败',
        message: entry.message,
        detail:
          '后端没有在限定时间内退出，或已无法通信。可以强制退出：只结束本应用启动的进程树，然后关闭应用。',
        buttons: ['强制退出', '取消'],
        defaultId: 0,
        cancelId: 1,
      },
    );
    if (choice.response === 0) {
      await forceExit('user-confirmed');
      return;
    }
  } catch (error) {
    logMain('force-exit-dialog-failed', { reason: redact(error && error.message) });
  }
  forceExitPrompted = false;
}

/** Kill this app's own backend process tree and quit (the user's choice). */
async function forceExit(source) {
  if (forceExitArmed) return;
  forceExitArmed = true;
  quitting = true;
  logMain('force-exit', { source: source || 'unknown', servingPid: state.servingPid });
  stopBackendChild();
  state.phase = 'stopped';
  state.forceExitAvailable = false;
  state.failure = state.failure || {
    code: 'FORCE_EXIT',
    message: '强制退出：已结束本应用启动的后端进程树。',
  };
  pushStatus({ event: 'force-exit' });
  app.quit();
}

async function performQuit(options) {
  const opts = options || {};
  if (quitting && state.phase === 'stopped') return { status: 'quit', exitCode: 0 };
  if (quittingPromise) return quittingPromise;
  quittingPromise = (async () => {
    if (state.phase !== 'ready') {
      const reason = state.failure ? state.failure.message : `backend is ${state.phase}`;
      if (state.phase === 'failed') {
        // A failed app must still be exitable: offer the force-exit path
        // instead of returning "failed" forever with no way out.
        return await failQuit(
          state.failure ? state.failure.code : 'FORCE_EXIT_REQUIRED',
          reason,
          opts.source,
        );
      }
      return { status: 'refused', reason: '应用尚未就绪，请稍候。' };
    }

    const view = await apiCall('GET', '/desktop/v1/state', { anonymous: true });
    if (view.ok && view.data && view.data.active_task_id) {
      return refuseQuit(view.data.active_task_id, opts.source);
    }

    // Atomic: main asks the backend to stop accepting tasks *and* to report
    // whether one is active, in the same lock the task admission uses. The app
    // is on its way out from here on, so the phase says so.
    state.phase = 'closing';
    pushStatus({ event: 'shutdown-requested' });
    let result = null;
    let transportError = false;
    try {
      result = await apiCall('POST', '/desktop/v1/shutdown', { anonymous: true });
    } catch (error) {
      // The response was lost: the server may already have accepted. Never
      // report failure before checking the child / the exit gate.
      transportError = true;
      logMain('shutdown-transport-error', { reason: redact(error && error.message) });
    }

    if (result && !result.ok) {
      if (result.error.code === 'GENERATOR_BUSY') {
        state.phase = 'ready';
        return refuseQuit(null, opts.source, 'raced-with-new-task');
      }
      return await failQuit(result.error.code, result.error.message, opts.source, {
        stage: 'shutdown-rejected',
      });
    }

    const outcome = await awaitShutdownOutcome();
    if (!outcome.exited) {
      const message = `后端未在 ${SHUTDOWN_TIMEOUT_MS} ms 内退出，已按错误处理。`;
      logMain('shutdown-timeout', {
        timeoutMs: SHUTDOWN_TIMEOUT_MS,
        sawClosing: outcome.sawClosing,
        transportError,
      });
      return await failQuit('SHUTDOWN_TIMEOUT', message, opts.source, {
        sawClosing: outcome.sawClosing,
        transportError,
      });
    }

    if (outcome.code !== 0) {
      return await failQuit('BACKEND_EXITED', `后端以异常码 ${outcome.code} 退出，请查看日志。`, opts.source);
    }

    quitting = true;
    state.phase = 'stopped';
    state.forceExitAvailable = false;
    pushStatus({ event: 'backend-exited' });
    return { status: 'quit', exitCode: outcome.code };
  })();
  try {
    return await quittingPromise;
  } finally {
    if (state.phase !== 'closing') quittingPromise = null;
  }
}

function refuseQuit(activeTaskId, source, kind) {
  const reason = '生成中，请等待完成或先取消任务';
  state.quitRefused = {
    reason,
    activeTaskId: activeTaskId || null,
    kind: kind || 'active-task',
    at: new Date().toISOString(),
    source: source || 'unknown',
  };
  logMain('quit-refused', { activeTaskId: activeTaskId || null, kind: kind || 'active-task' });
  pushStatus({ event: 'quit-refused', reason, activeTaskId: activeTaskId || null });
  if (!EXPERIMENT && win && !win.isDestroyed()) {
    dialog
      .showMessageBox(win, { type: 'warning', title: '无法退出', message: reason, buttons: ['确定'] })
      .catch(() => undefined);
  }
  return { status: 'refused', reason, activeTaskId: activeTaskId || null };
}

// --- window, tray, lifecycle ---------------------------------------------

function createWindow() {
  Menu.setApplicationMenu(null);
  win = new BrowserWindow({
    width: 1240,
    height: 860,
    show: true,
    backgroundColor: '#f7f8fa',
    title: 'Proxy Converter',
    titleBarStyle: 'hidden',
    titleBarOverlay: { color: '#00000000', symbolColor: '#687182', height: 52 },
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      nodeIntegration: false,
      contextIsolation: true,
      sandbox: true,
      webSecurity: true,
      allowRunningInsecureContent: false,
      webviewTag: false,
      spellcheck: false,
      // Deterministic test timers even when another window occludes the app.
      // Normal product windows keep Chromium background throttling enabled.
      backgroundThrottling: !EXPERIMENT,
      additionalArguments: EXPERIMENT ? ['--pc-experiment=1', `--pc-run-kind=${RUN_KIND}`] : [],
    },
  });

  win.setMenu(null);

  win.webContents.on('will-navigate', (event, url) => {
    event.preventDefault();
    logMain('navigation-blocked', { url: redact(url) });
    pushStatus({ event: 'navigation-blocked' });
  });
  win.webContents.on('will-redirect', (event) => {
    event.preventDefault();
  });
  win.webContents.setWindowOpenHandler(({ url }) => {
    logMain('window-open-blocked', { url: redact(url) });
    return { action: 'deny' };
  });
  win.webContents.on('will-attach-webview', (event) => event.preventDefault());

  win.on('close', (event) => {
    if (quitting) return; // a decided quit is in progress: let it close
    // A close must never bypass quit coordination. With a tray it hides; with
    // no tray it is a quit request, which has to be accepted (or refused while
    // a task holds the exit gate) before anything is destroyed.
    event.preventDefault();
    if (state.tray === 'created') {
      win.hide();
      pushStatus({ event: 'hidden-to-tray' });
      return;
    }
    void quitFromWindowClose();
  });
  win.on('closed', () => {
    win = null;
  });

  if (EXPERIMENT) {
    // The acceptance harness drives the real UI, so the renderer's own log is
    // the only place a failing DOM interaction explains itself. Forward it to
    // main.log (redacted, bounded) while the harness runs the app.
    let consoleLines = 0;
    win.webContents.on('console-message', (...args) => {
      const first = args[0];
      const message =
        first && typeof first === 'object' && 'message' in first
          ? String(first.message)
          : String(args[2] ?? '');
      if (consoleLines >= 400) return;
      consoleLines += 1;
      logMain('renderer-console', { message: truncate(redact(message), 400) });
    });
    win.webContents.on('render-process-gone', (_event, details) => {
      logMain('renderer-gone', {
        reason: details && details.reason,
        exitCode: details && details.exitCode,
      });
    });
  }

  win.loadURL(INDEX_URL);
  return win;
}

function showWindow() {
  if (!win || win.isDestroyed()) {
    createWindow();
    return;
  }
  if (win.isMinimized()) win.restore();
  win.show();
  win.focus();
  pushStatus({ event: 'window-shown' });
}

/**
 * A window close with no tray to hide into is a quit request.
 *
 * It is routed through the same coordination as every other quit: a refusal
 * (a task holds the exit gate) or a failure (bounded timeout) must leave both
 * the window and the backend alive, with the reason shown to the user.
 */
async function quitFromWindowClose() {
  let result;
  try {
    result = await performQuit({ source: 'window-close' });
  } catch (error) {
    logMain('window-close-quit-error', { reason: redact(error && error.message) });
    result = { status: 'failed', reason: '退出时发生错误。' };
  }
  if (result.status === 'quit') {
    quitting = true;
    app.quit();
    return;
  }
  if (forceExitArmed) return; // 强制退出 was chosen: the app is going down
  logMain('window-close-kept-open', { status: result.status });
  showWindow(); // keep the window: never a window-less, unreachable app
}

async function quitFromMenu() {
  const result = await performQuit({ source: 'tray' });
  if (result.status === 'quit') app.quit();
  else showWindow();
}

function createTray() {
  try {
    if (EXPERIMENT && process.env.PC_EXPERIMENT_TRAY_FAIL === '1') throw new Error('Synthetic tray creation failure');
    tray = new Tray(ASSET_TRAY);
    tray.setToolTip('Proxy Converter');
    tray.setContextMenu(
      Menu.buildFromTemplate([
        { label: '打开工作台', click: () => showWindow() },
        { label: '打开日志目录', click: () => shell.openPath(LOG_DIR) },
        { label: '退出', click: () => quitFromMenu() },
      ]),
    );
    tray.on('double-click', () => showWindow());
    state.tray = 'created';
    logMain('tray-created', {});
  } catch (error) {
    state.tray = 'failed';
    logMain('tray-failed', { reason: error.message });
    // A failed tray must never leave an unreachable background process: keep
    // the window visible and let a real close end the app.
    if (win && !win.isDestroyed()) win.show();
  }
  pushStatus({ event: 'tray-resolved', tray: state.tray });
}

// --- self-check evidence --------------------------------------------------

/** Compare a run's check ids against the fixed manifest. */
function manifestCheck(checks) {
  const expected = [...CHECK_MANIFEST.renderer, ...CHECK_MANIFEST.main];
  const actual = checks.map((check) => check.id);
  const missing = expected.filter((id) => !actual.includes(id));
  const unexpected = actual.filter((id) => !expected.includes(id));
  const ok =
    missing.length === 0 && unexpected.length === 0 && actual.length === expected.length;
  return {
    id: 'check-manifest-complete',
    surface: 'main',
    status: ok ? 'pass' : 'fail',
    detail: ok
      ? `all ${expected.length} expected checks ran (${CHECK_MANIFEST.renderer.length} renderer + ${CHECK_MANIFEST.main.length} main); none conditional, none extra`
      : `expected ${expected.length} checks (${CHECK_MANIFEST.renderer.length} renderer + ${CHECK_MANIFEST.main.length} main), saw ${actual.length}; missing: ${missing.join(', ') || 'none'}; unexpected: ${unexpected.join(', ') || 'none'}`,
  };
}

/**
 * Experiment-only: ask whether the run dir's instance lock is free or held.
 *
 * The backend holds `instance.lock` with an OS byte-range lock, so main cannot
 * read the marker (EBUSY) while the backend runs — the only honest way to
 * observe the lock is to try to take it, exactly as the backend does. This
 * runs in a throw-away python process (stdlib only, no package import) and
 * touches nothing but that lock file.
 */
const LOCK_PROBE_SOURCE = [
  'import msvcrt, os, sys',
  'path = sys.argv[1]',
  'os.makedirs(path, exist_ok=True)',
  'handle = open(os.path.join(path, "instance.lock"), "a+b")',
  'try:',
  '    handle.seek(0)',
  '    msvcrt.locking(handle.fileno(), msvcrt.LK_NBLCK, 1)',
  'except OSError:',
  '    print("INSTANCE_LOCK_HELD")',
  'else:',
  '    handle.seek(0)',
  '    msvcrt.locking(handle.fileno(), msvcrt.LK_UNLCK, 1)',
  '    print("LOCK_FREE")',
  'finally:',
  '    handle.close()',
].join('\n');

function probeRunDirLock() {
  if (process.platform !== 'win32') return 'LOCK_PROBE_UNSUPPORTED';
  try {
    const result = spawnSync(
      resolvePython(),
      frozenBackend() ? ['--probe-lock', DATA_DIR] : ['-c', LOCK_PROBE_SOURCE, DATA_DIR],
      {
        cwd: path.join(ROOT, 'backend'),
        env: { ...process.env, PYTHONUNBUFFERED: '1' },
        encoding: 'utf8',
        windowsHide: true,
        timeout: 20000,
      },
    );
    const text = `${result.stdout || ''}${result.stderr || ''}`.trim();
    const last = (text.split('\n').filter((line) => line.trim()).pop() || '').trim();
    if (last === 'LOCK_FREE' || last === 'INSTANCE_LOCK_HELD') return last;
    return `ERROR:${redact(last || `exit ${result.status}`)}`;
  } catch (error) {
    return `ERROR:${redact(error.message)}`;
  }
}

/**
 * The run directory must be held by *this* run's serving process.
 *
 * Every round starts a fresh backend on the same run dir without deleting it,
 * so two observations are asserted instead of assumed: the lock was FREE right
 * before this round spawned its backend (the previous round released it, no
 * orphan survived), and it is HELD once that backend is ready (this round
 * re-acquired it). `probeRunDirLock` cannot read the marker file — the OS lock
 * makes it EBUSY — so it asks for the lock itself.
 */
function runDirLockCheck() {
  const before = state.lockProbe.before;
  const after = state.lockProbe.after;
  const serving = Number(state.servingPid) || null;
  let alive = false;
  if (serving) {
    try {
      process.kill(serving, 0);
      alive = true;
    } catch {
      alive = false;
    }
  }
  const ok = before === 'LOCK_FREE' && after === 'INSTANCE_LOCK_HELD' && alive;
  return {
    id: 'run-dir-lock-reacquired',
    surface: 'main',
    status: ok ? 'pass' : 'fail',
    detail: ok
      ? `run dir was LOCK_FREE before this round started and INSTANCE_LOCK_HELD after it was ready (serving pid ${serving}, lineage ${state.pidLineage}, alive=true)`
      : `before=${before}, after=${after}, serving pid=${serving}, alive=${alive}`,
  };
}

function escapeRegExp(value) {
  return String(value).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/**
 * A17 evidence: scan the real logs for secrets and absolute host paths.
 *
 * ``redact()`` is a claim about the writer; this check is about what was
 * actually written. Main knows the two values that must never appear (the
 * runtime token and the session's CSRF token) plus the two paths that must
 * stay relative, and it never echoes a matched secret into the report.
 */
function logsScanCheck() {
  const findings = [];
  const secrets = [
    ['runtime token', backendToken],
    ['session CSRF token', csrfToken],
  ].filter(([, value]) => typeof value === 'string' && value.length >= 8);
  const patterns = [
    ['a pc_session cookie value', /pc_session=(?!\*\*\*)[^\s;"',]+/g],
    ['an Authorization value', /authorization[:=][\s"']*bearer\s+(?!\*\*\*)[^\s"',]+/gi],
    ['an absolute worktree path', new RegExp(escapeRegExp(WORKTREE), 'g')],
    ['an absolute data path', new RegExp(escapeRegExp(DATA_DIR), 'g')],
  ];
  for (const file of [MAIN_LOG, BACKEND_LOG]) {
    let text = null;
    try {
      text = fs.readFileSync(file, 'utf8');
    } catch (error) {
      findings.push(`${productRel(file)} is unreadable (${error.code || error.message})`);
      continue;
    }
    for (const [label, value] of secrets) {
      if (value && text.includes(value)) {
        findings.push(`the ${label} appears in ${productRel(file)}`);
      }
    }
    for (const [label, pattern] of patterns) {
      pattern.lastIndex = 0;
      const match = pattern.exec(text);
      if (match) {
        findings.push(`${label} appears in ${productRel(file)}: ${redact(truncate(match[0], 60))}`);
      }
    }
  }
  return {
    id: 'logs-contain-no-secrets',
    surface: 'main',
    status: findings.length === 0 ? 'pass' : 'fail',
    detail:
      findings.length === 0
        ? `scanned ${productRel(MAIN_LOG)} and ${productRel(BACKEND_LOG)}: no runtime token, pc_session value, CSRF value, Authorization value or absolute host path`
        : findings.join('; '),
  };
}

/**
 * Main-side evidence for the DownloadItem transport.
 *
 * This check reads main's own record of each download attempt (item state, byte
 * counts, progress events, candidate path) rather than the renderer's report,
 * and asserts the mode-specific promise of proposal section 7: a `saved` run
 * left a real file whose payload was verified, a `cancelled` run left nothing at
 * the candidate path and reported no path, an `interrupted` run is reported as a
 * failed save with the release re-verified — and no two attempts overlapped (the
 * documented serialisation decision).
 */
function downloadTransportCheck() {
  const attempts = downloadAttempts;
  const problems = [];
  const expectedStatus = SAVE_MODE === 'cancel' ? 'cancelled' : SAVE_MODE === 'fail' ? 'failed' : 'saved';
  if (attempts.length === 0) {
    problems.push('the DownloadItem transport recorded no attempt at all');
  }
  for (const attempt of attempts) {
    const label = `attempt #${attempt.id} (${attempt.kind})`;
    if (attempt.route !== 'DownloadItem' || attempt.loopback !== true) {
      problems.push(`${label} did not run through the loopback DownloadItem route`);
    }
    if (attempt.willDownload !== true) {
      problems.push(`${label} never produced a will-download event`);
    }
    if (!['completed', 'cancelled', 'interrupted'].includes(attempt.state)) {
      problems.push(`${label} ended with DownloadItem state ${String(attempt.state)}`);
    }
    if (attempt.outcome !== expectedStatus) {
      problems.push(`${label} resolved as ${attempt.outcome}, expected ${expectedStatus}`);
    }
    if (attempt.state === 'completed') {
      if (!attempt.absolute || !fs.existsSync(attempt.absolute)) {
        problems.push(`${label} completed but left no file at ${String(attempt.savePath)}`);
      }
      if (!(attempt.receivedBytes > 0)) {
        problems.push(`${label} completed with ${attempt.receivedBytes} received bytes`);
      }
      if (!attempt.payloadVerified) {
        problems.push(`${label} completed without verifying the payload it wrote`);
      }
      if (!(attempt.progressUpdates >= 1)) {
        problems.push(`${label} completed without a single progress update`);
      }
    }
    if (attempt.state === 'cancelled' || attempt.state === 'interrupted') {
      // Nothing may exist at the path the item was told to write, nor at the
      // candidate path the seam would have used: a cancel and an interrupted
      // write both have to leave the filesystem untouched. (`attempt.savePath`
      // is only what the item *reports* — for these states it is not evidence
      // that anything was written, and the bridge result carries no path at all.)
      if (attempt.absolute && fs.existsSync(attempt.absolute)) {
        problems.push(`${label} was ${attempt.state} but a file exists at ${attempt.savePath}`);
      }
      if (attempt.candidateAbsolute && fs.existsSync(attempt.candidateAbsolute)) {
        problems.push(`${label} was ${attempt.state} but a file exists at ${attempt.candidate}`);
      }
      if (attempt.payloadVerified) {
        problems.push(`${label} was ${attempt.state} yet claims a verified payload`);
      }
    }
    if (attempt.state === 'interrupted' && attempt.releaseIntact !== true) {
      problems.push(`${label} was interrupted but the release was not re-verified intact`);
    }
  }
  const ordered = [...attempts].sort((left, right) =>
    String(left.startedAt).localeCompare(String(right.startedAt)),
  );
  for (let index = 1; index < ordered.length; index += 1) {
    if (String(ordered[index].startedAt) < String(ordered[index - 1].settledAt)) {
      problems.push(
        `attempt #${ordered[index].id} started before #${ordered[index - 1].id} settled — downloads overlapped`,
      );
    }
  }
  if (activeDownloadCount !== 0) {
    problems.push(`${activeDownloadCount} download(s) were still active when the report was written`);
  }
  if (attempts.length >= 2 && maxActiveDownloads > 1) {
    problems.push(`the download queue ran ${maxActiveDownloads} items at once`);
  }

  const summary = attempts
    .map(
      (attempt) =>
        `#${attempt.id} ${attempt.kind} ${String(attempt.state)} ${attempt.receivedBytes}/${attempt.totalBytes}B progress=${attempt.progressUpdates} verified=${attempt.payloadVerified || 'no'} candidate=${attempt.candidate || '-'}`,
    )
    .join('; ');
  return {
    id: 'downloaditem-transport-telemetry',
    surface: 'main',
    status: problems.length === 0 ? 'pass' : 'fail',
    detail:
      problems.length === 0
        ? `mode=${SAVE_MODE}: ${attempts.length} DownloadItem attempt(s), serialised (max concurrent ${maxActiveDownloads}, none overlapping) — ${summary}`
        : `${problems.join('; ')} || attempts: ${summary}`,
  };
}

// --- product directories, legacy paths and restart evidence ---------------

/** The restart handoff the orchestrator writes between the two runs of the
 * persistence pair (device created through the UI in the previous run). */
function restartHandoffPath() {
  return path.join(DATA_DIR, 'restart-handoff.json');
}

function readRestartHandoff() {
  try {
    return JSON.parse(fs.readFileSync(restartHandoffPath(), 'utf8'));
  } catch {
    return null;
  }
}

function pidAlive(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

function isInside(parent, target) {
  const resolvedParent = path.resolve(parent);
  const resolvedTarget = path.resolve(target);
  if (resolvedTarget === resolvedParent) return true;
  return resolvedTarget.startsWith(resolvedParent + path.sep);
}

/** Files a wrong layout would have written into the program directory. */
const PROGRAM_DIR_RUNTIME_NAMES = [
  '.data',
  'data',
  'logs',
  'profile',
  'saved',
  'main.log',
  'backend.log',
  'state.json',
  'instance.lock',
  'evidence/selfcheck',
];

/** Directories the timestamp sweep of the program directory never descends
 * into (build output, dependencies, VCS, and the committed acceptance report
 * which the self-check harness — not the app — writes). */
const PROGRAM_DIR_SWEEP_EXCLUDES = new Set(['node_modules', 'dist', '.git', 'evidence']);

/**
 * `data-dirs-under-localappdata` (spec §6).
 *
 * Two claims, both checked against real state rather than a flag:
 *
 *  1. the *default* resolution is `%LOCALAPPDATA%/ProxyConverterStack/` with
 *     `data/`, `logs/` and `profile/` under it, and the effective resolution is
 *     the relocated product root the self-check passes in — never a directory
 *     inside the program directory;
 *  2. the program directory received nothing: no runtime file (log, datastore,
 *     lock, profile, save target) exists there and nothing in it was modified
 *     since this process started, while the app's own runtime files all live
 *     under the product root.
 */
function productDirsCheck() {
  const problems = [];
  const localAppData = process.env.LOCALAPPDATA || '';
  const expectedDefaultRoot = localAppData ? path.join(localAppData, 'ProxyConverterStack') : null;
  if (expectedDefaultRoot && path.resolve(PRODUCT_ROOT_DEFAULT) !== path.resolve(expectedDefaultRoot)) {
    problems.push(
      `the default product root is ${redact(PRODUCT_ROOT_DEFAULT)} instead of %LOCALAPPDATA%/ProxyConverterStack`,
    );
  }
  if (path.basename(PRODUCT_ROOT_DEFAULT) !== 'ProxyConverterStack') {
    problems.push(`the product root directory is named ${path.basename(PRODUCT_ROOT_DEFAULT)}`);
  }
  const defaults = {
    data: path.join(PRODUCT_ROOT_DEFAULT, 'data'),
    logs: path.join(PRODUCT_ROOT_DEFAULT, 'logs'),
    profile: path.join(PRODUCT_ROOT_DEFAULT, 'profile'),
  };
  for (const [name, dir] of Object.entries(defaults)) {
    if (!isInside(PRODUCT_ROOT_DEFAULT, dir) || path.dirname(dir) !== path.resolve(PRODUCT_ROOT_DEFAULT)) {
      problems.push(`the default ${name} directory is not a direct child of the product root`);
    }
  }

  const effective = { root: PRODUCT_ROOT, data: DATA_DIR, logs: LOG_DIR, profile: PROFILE_DIR };
  for (const [name, dir] of Object.entries(effective)) {
    if (isInside(ROOT, dir)) {
      problems.push(`the effective ${name} directory resolves inside the program directory`);
    }
    if (!isInside(PRODUCT_ROOT, dir)) {
      problems.push(`the effective ${name} directory is outside the product root`);
    }
  }
  if (process.env.PC_EXPERIMENT_DATA_DIR && path.resolve(PRODUCT_ROOT) !== path.resolve(process.env.PC_EXPERIMENT_DATA_DIR)) {
    problems.push('PC_EXPERIMENT_DATA_DIR did not relocate the whole product root');
  }
  if (path.resolve(app.getPath('userData')) !== path.resolve(PROFILE_DIR)) {
    problems.push(`Electron userData is ${redact(app.getPath('userData'))} instead of the profile directory`);
  }

  const runtimeFiles = [
    MAIN_LOG,
    BACKEND_LOG,
    path.join(DATA_DIR, 'state.json'),
    path.join(DATA_DIR, 'instance.lock'),
  ];
  for (const file of runtimeFiles) {
    if (!isInside(PRODUCT_ROOT, file)) {
      problems.push(`a runtime file resolves outside the product root: ${redact(file)}`);
    }
  }
  if (!fs.existsSync(MAIN_LOG)) {
    problems.push('no main.log was written under the product root');
  }

  const strayNames = PROGRAM_DIR_RUNTIME_NAMES.filter((name) => fs.existsSync(path.join(ROOT, name)));
  const modified = [];
  for (const entry of fs.readdirSync(ROOT, { withFileTypes: true })) {
    if (PROGRAM_DIR_SWEEP_EXCLUDES.has(entry.name)) continue;
    const target = path.join(ROOT, entry.name);
    try {
      if (fs.statSync(target).mtimeMs >= APP_STARTED_MS) modified.push(entry.name);
    } catch {
      /* ignore an entry that vanished */
    }
  }
  const problemsProgramDir = [
    ...strayNames.map((name) => `${name} exists in the program directory`),
    ...modified.map((name) => `${name} in the program directory changed during this run`),
  ];
  problems.push(...problemsProgramDir);

  return {
    id: 'data-dirs-under-localappdata',
    surface: 'main',
    status: problems.length === 0 ? 'pass' : 'fail',
    detail:
      problems.length === 0
        ? `default root %LOCALAPPDATA%/ProxyConverterStack (data/, logs/, profile/); effective root ${productRel(PRODUCT_ROOT) ||
            '<product>'} carries data + logs + profile + the datastore, Electron userData == profile; program directory (${PROGRAM_DIR_RUNTIME_NAMES.length} runtime names + mtime sweep, build/deps/evidence excluded) untouched since launch`
        : problems.join('; '),
  };
}

/**
 * `no-legacy-runtime-references`: no shipped file references the retired
 * web/CLI datastore locations (the repo's `runtime` directory and the backend's
 * own copy), so a run cannot import, move or delete old data by accident.
 */
function legacyRuntimePathsCheck() {
  const LEGACY = /(^|[^A-Za-z0-9_.-])runtime[\\/]/;
  const files = [];
  const collect = (dir, depth) => {
    if (depth > 3) return;
    let entries = [];
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      const target = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        if (entry.name === 'node_modules' || entry.name === 'evidence') continue;
        // Development packaging probes create synthetic legacy sentinels;
        // scripts/ is excluded from portable assembly and is never shipped.
        if (dir === ROOT && entry.name === 'scripts') continue;
        if (entry.name === 'assets' && dir !== DIST) continue;
        collect(target, depth + 1);
        continue;
      }
      if (/\.(cjs|mjs|js|ts|tsx|py|json|html)$/.test(entry.name) && entry.name !== 'package-lock.json') {
        files.push(target);
      }
    }
  };
  collect(ROOT, 0);

  const findings = [];
  for (const file of files) {
    let text = null;
    try {
      text = fs.readFileSync(file, 'utf8');
    } catch {
      continue;
    }
    const match = LEGACY.exec(text);
    if (match) findings.push(`${rel(file) || path.basename(file)}: ${match[0].trim()}`);
  }
  return {
    id: 'no-legacy-runtime-references',
    surface: 'main',
    status: findings.length === 0 ? 'pass' : 'fail',
    detail:
      findings.length === 0
        ? `scanned ${files.length} shipped source/bundle file(s): no reference to a legacy datastore path under the repo runtime directory or the backend's own copy (the app never reads, imports, moves or deletes them)`
        : `legacy runtime path referenced: ${findings.join('; ')}`,
  };
}

/**
 * `single-backend-process-across-restart` (main side of the persistence pair):
 * this app process spawned exactly one backend, the identity handshake
 * succeeded, the previous run's serving process is gone, and the datastore this
 * backend opened is the one the previous run left (the handoff device is read
 * back through the backend, not from a file the renderer wrote).
 */
function singleBackendProcessCheck() {
  const handoff = readRestartHandoff();
  const problems = [];
  if (backendSpawnCount !== 1) {
    problems.push(`this app process spawned ${backendSpawnCount} backend child(ren), expected exactly 1`);
  }
  if (state.instanceVerified !== true) {
    problems.push('the backend was not identity-verified');
  }
  if (!handoff) {
    problems.push('the orchestrator wrote no restart handoff for the previous run');
  }
  const previousServingPid = handoff ? Number(handoff.serving_pid) || 0 : 0;
  if (previousServingPid && pidAlive(previousServingPid) && previousServingPid !== Number(state.servingPid)) {
    problems.push(`the previous run's serving backend (pid ${previousServingPid}) is still alive`);
  }
  return {
    id: 'single-backend-process-across-restart',
    surface: 'main',
    status: problems.length === 0 ? 'pass' : 'fail',
    detail:
      problems.length === 0
        ? `one backend spawned by this process (serving pid ${state.servingPid}, lineage ${state.pidLineage}, identity verified); the previous run's serving pid ${previousServingPid} is gone; datastore directory ${productRel(DATA_DIR)} was reopened by the new backend`
        : problems.join('; '),
  };
}

/**
 * Main-side checks for the startup-failure run: the app must surface the
 * failure instead of pretending to be an empty workbench, must not adopt the
 * service that holds the lock, and must not spawn a backend of its own.
 */
function startupFailureChecks() {
  const failure = state.failure || {};
  const locked =
    failure.code === 'INSTANCE_LOCKED' &&
    typeof failure.message === 'string' &&
    failure.message.includes('另一个实例正在使用数据目录') &&
    state.phase === 'failed' &&
    state.instanceVerified === false;
  const lockCheck = {
    id: 'startup-failure-instance-locked',
    surface: 'main',
    status: locked ? 'pass' : 'fail',
    detail: locked
      ? `phase=failed code=${failure.code} message="${failure.message}" — the data directory lock was detected before spawning anything and no foreign service was adopted`
      : `phase=${state.phase}, code=${failure.code || 'none'}, message=${failure.message || 'none'}, instanceVerified=${state.instanceVerified}`,
  };
  const noChild = backendSpawnCount === 0 && !backendChild;
  const childCheck = {
    id: 'startup-failure-no-backend-child',
    surface: 'main',
    status: noChild ? 'pass' : 'fail',
    detail: noChild
      ? 'no backend child was spawned for this run (the held lock was detected first), so nothing was started and nothing has to be reclaimed'
      : `spawnCount=${backendSpawnCount}, child=${backendChild ? 'present' : 'null'}`,
  };
  const logOk =
    fs.existsSync(MAIN_LOG) &&
    isInside(PRODUCT_ROOT, MAIN_LOG) &&
    isInside(PRODUCT_ROOT, BACKEND_LOG) &&
    productRel(BACKEND_LOG) === path.join('logs', 'backend.log').split(path.sep).join('/');
  const logCheck = {
    id: 'startup-failure-log-file-written',
    surface: 'main',
    status: logOk ? 'pass' : 'fail',
    detail: logOk
      ? `the failure was written to ${productRel(MAIN_LOG)} (the relative path the status payload shows) and the shown log folder ${productRel(LOG_DIR)} exists under the product root`
      : `main.log exists=${fs.existsSync(MAIN_LOG)}, productRel(BACKEND_LOG)=${String(productRel(BACKEND_LOG))}, logDir=${String(productRel(LOG_DIR))}`,
  };
  return [lockCheck, childCheck, logCheck];
}

function versionMismatchChecks() {
  const expectedMessage = '后端与界面版本不匹配，请整包更新。';
  const rejected = state.phase === 'failed' &&
    state.failure?.code === 'API_VERSION_MISMATCH' &&
    state.failure.message === expectedMessage &&
    state.instanceVerified === false &&
    sessionCookie === null && csrfToken === null && sessionInfo === null;
  const reclaimed = backendSpawnCount === 1 &&
    !pidAlive(state.servingPid) &&
    (!backendChild || !pidAlive(backendChild.pid));
  return [
    {
      id: 'version-mismatch-bootstrap-rejected',
      surface: 'main',
      status: rejected ? 'pass' : 'fail',
      detail: rejected
        ? 'real session bootstrap rejected api_version=1 before readiness; no session credentials reached the renderer'
        : `phase=${state.phase}, code=${state.failure?.code || 'none'}, instanceVerified=${state.instanceVerified}, sessionCached=${!!sessionInfo}`,
    },
    {
      id: 'version-mismatch-backend-reclaimed',
      surface: 'main',
      status: reclaimed ? 'pass' : 'fail',
      detail: reclaimed
        ? 'one backend was started for the handshake and reclaimed after rejection'
        : `spawnCount=${backendSpawnCount}, servingPidAlive=${pidAlive(state.servingPid)}, childExitCode=${backendChild?.exitCode ?? 'none'}, childSignal=${backendChild?.signalCode ?? 'none'}`,
    },
  ];
}

async function duplicateLaunch(label) {
  const before = secondInstanceCount;
  const windowId = win.id;
  const spawnCount = backendSpawnCount;
  const duplicate = spawn(process.execPath, frozenBackend() ? ['--pc-experiment=1'] : [ROOT, '--pc-experiment=1'], {
    cwd: require('node:os').tmpdir(), env: process.env,
    windowsHide: true, stdio: 'ignore',
  });
  const exited = await new Promise((resolve) => {
    const timer = setTimeout(() => { duplicate.kill(); resolve(false); }, 10000);
    duplicate.once('exit', code => { clearTimeout(timer); resolve(code === 0); });
    duplicate.once('error', () => { clearTimeout(timer); resolve(false); });
  });
  const until = Date.now() + 3000;
  while (secondInstanceCount === before && Date.now() < until) await new Promise(r => setTimeout(r, 50));
  const ok = exited && secondInstanceCount === before + 1 && win.id === windowId &&
    win.isVisible() && !win.isMinimized() && backendSpawnCount === spawnCount;
  return { label, ok, eventDelta: secondInstanceCount - before, sameWindow: win.id === windowId,
    sameBackend: backendSpawnCount === spawnCount, visible: win.isVisible(), exited };
}

async function singleInstanceCheck() {
  const results = [startupDuplicate];
  for (const mode of ['visible', 'hidden', 'minimized']) {
    if (mode === 'hidden') win.hide();
    if (mode === 'minimized') win.minimize();
    results.push(await duplicateLaunch(mode));
  }
  return { id: 'single-instance-window-states', surface: 'main',
    status: results.every(r => r?.ok) ? 'pass' : 'fail', detail: JSON.stringify(results) };
}

/**
 * Which source revision produced this evidence.
 *
 * A report is only as good as the code that ran: `commit` ties it to a
 * revision and `dirty` says whether the worktree carried uncommitted changes
 * at the moment the run finished, so a number like "276/276" can never be
 * mistaken for a clean-commit result. Read-only: two git queries, no product
 * state touched, and only reachable from the experiment report path.
 */
function sourceBinding() {
  const git = (...args) =>
    spawnSync('git', args, { cwd: WORKTREE, encoding: 'utf8', timeout: 10_000 });
  const head = git('rev-parse', '--short', 'HEAD');
  const status = git('status', '--porcelain');
  const binding = {
    commit: head.status === 0 ? head.stdout.trim() : null,
    dirty: status.status === 0 ? status.stdout.trim() !== '' : null,
    worktree: '<worktree>',
  };
  if (head.status !== 0 || status.status !== 0) {
    binding.error = redact((head.stderr || status.stderr || 'git unavailable').slice(0, 200));
  }
  return binding;
}

async function writeSelfCheckReport(report) {
  if (reportInFlight) return { ok: false, error: { code: 'REPORT_IN_FLIGHT', message: 'already reporting' } };
  reportInFlight = true;
  logMain('selfcheck-report-received', {
    run_kind: RUN_KIND,
    checks: Array.isArray(report && report.checks) ? report.checks.length : 0,
  });
  try {
    return await writeSelfCheckReportInner(report);
  } catch (error) {
    logMain('selfcheck-report-failed', { reason: redact(error && error.message) });
    // The run must still end: a report the app could not write is a failed run,
    // never a window that waits forever for the harness.
    setTimeout(() => app.exit(1), 250);
    return {
      ok: false,
      error: { code: 'REPORT_FAILED', message: truncate(redact(error && error.message), 200) },
    };
  } finally {
    reportInFlight = false;
  }
}

async function writeSelfCheckReportInner(report) {
  ensureDirs();
  const mode = SAVE_MODE || 'real';
  const checks = Array.isArray(report && report.checks) ? report.checks : [];
  const startupFailureRun = RUN_KIND === 'startup-failure' || RUN_KIND === 'startup-version-mismatch';

  let screenshot = null;
  if (win && !win.isDestroyed()) {
    try {
      const image = await win.webContents.capturePage();
      const png = image.toPNG();
      const shot = path.join(SELFCHECK_DIR, `${RUN_KIND}-${mode}.png`);
      await fsp.writeFile(shot, png);
      screenshot = { path: productRel(shot), bytes: png.length };
    } catch (error) {
      screenshot = { path: null, error: redact(error.message) };
    }
  }


  let schemeTest = null;
  let shutdown = { status: 'not-requested', reason: 'startup failure run: no active backend to shut down' };
  let mainChecks = [];
  if (startupFailureRun) {
    // No backend is serving: the report exits Electron after capturing the UI.
    mainChecks = [
      ...(RUN_KIND === 'startup-version-mismatch' ? versionMismatchChecks() : startupFailureChecks()),
      logsScanCheck(),
    ];
  } else {
    // Read the run-dir lock *before* the quit: the serving process has to still
    // be alive for that check to prove anything (once the child exits, its pid
    // is meaningless).
    const singleInstance = await singleInstanceCheck();
    const lockCheck = runDirLockCheck();
    shutdown = await performQuit({ source: 'self-check' });
    schemeTest = schemePathSelfTest();

    const schemeCheck = {
      id: 'main-scheme-path-normalization',
      surface: 'main',
      status: schemeTest.escaped.length === 0 ? 'pass' : 'fail',
      detail:
        schemeTest.escaped.length === 0
          ? `rejected ${schemeTest.rejected.length}/${schemeTest.hostile.length} hostile inputs and kept the rest inside dist/ (${schemeTest.contained.length} canonicalized); legitimate: ${schemeTest.resolved.join(', ')}`
          : `escaped dist/: ${schemeTest.escaped.join(', ')}`,
    };

    const shutdownCheck = {
      id: 'shutdown-accepted-and-backend-exited',
      surface: 'main',
      status: shutdown.status === 'quit' && shutdown.exitCode === 0 && state.phase === 'stopped' ? 'pass' : 'fail',
      detail: JSON.stringify({
        quit: shutdown,
        phase: state.phase,
        tray: state.tray,
        pidLineage: state.pidLineage,
        exitBlock: state.exitBlock,
      }),
    };

    mainChecks = [
      schemeCheck,
      singleInstance,
      lockCheck,
      logsScanCheck(),
      downloadTransportCheck(),
      productDirsCheck(),
      legacyRuntimePathsCheck(),
      shutdownCheck,
    ];
    if (RUN_KIND === 'restart') mainChecks.push(singleBackendProcessCheck());
  }

  // The manifest check verifies the *complete* id set — including itself — so
  // it is appended as a placeholder and then filled in with its own verdict.
  const all = [
    ...checks,
    ...mainChecks,
    { id: 'check-manifest-complete', surface: 'main', status: 'pass', detail: '' },
  ];
  all[all.length - 1] = manifestCheck(all);
  const failed = all.filter((check) => check.status !== 'pass');
  const payload = {
    run: RUN_KIND === 'workbench' ? mode : `${RUN_KIND}:${mode}`,
    run_kind: RUN_KIND,
    started_at: report && report.startedAt ? report.startedAt : null,
    finished_at: new Date().toISOString(),
    electron: process.versions.electron,
    chrome: process.versions.chrome,
    node: process.versions.node,
    platform: `${process.platform}-${process.arch}`,
    /** The revision (and whether it was dirty) that produced this run. */
    source: sourceBinding(),
    experiment_flags: {
      save_mode: mode,
      run_kind: RUN_KIND,
      manifest: MANIFEST_FILES[RUN_KIND] || MANIFEST_FILES.workbench,
      hold_ms: Number(HOLD_MS),
      ready_timeout_ms: READY_TIMEOUT_MS,
      shutdown_timeout_ms: SHUTDOWN_TIMEOUT_MS,
      allowed_origin: ALLOWED_ORIGIN,
    },
    product_dirs: {
      program_dir: '<app>',
      product_root: productRel(PRODUCT_ROOT) || '<product>',
      data: productRel(DATA_DIR),
      logs: productRel(LOG_DIR),
      profile: productRel(PROFILE_DIR),
      product_root_default_is_localappdata: path.resolve(PRODUCT_ROOT_DEFAULT) ===
        path.resolve(path.join(process.env.LOCALAPPDATA || app.getPath('appData'), 'ProxyConverterStack')),
    },
    check_manifest: {
      expected_count: CHECK_MANIFEST.renderer.length + CHECK_MANIFEST.main.length,
      renderer_count: CHECK_MANIFEST.renderer.length,
      main_count: CHECK_MANIFEST.main.length,
      actual_count: all.length,
      renderer: CHECK_MANIFEST.renderer,
      main: CHECK_MANIFEST.main,
    },
    backend: {
      pid: state.pid,
      serving_pid: state.servingPid,
      spawn_count: backendSpawnCount,
      pid_lineage: state.pidLineage,
      instance_verified: state.instanceVerified,
      version: state.version,
      exit_code: shutdown.status === 'quit' ? shutdown.exitCode : null,
      exit_block: state.exitBlock,
      force_exit_available: state.forceExitAvailable,
    },
    bridge: {
      scheme_path_cases: schemeTest,
      download_route: 'Electron DownloadItem (webContents.downloadURL + will-download)',
      download_attempts: downloadAttemptsForReport(),
      save_results: report && report.saveResults ? report.saveResults : [],
      quit_refusals: report && report.quitRefusals ? report.quitRefusals : [],
      restart_handoff: readRestartHandoff(),
      /** Configuration created through the UI, used for restart persistence. */
      ui_config: report && report.uiConfig ? report.uiConfig : null,
      /** The policy state the run leaves behind (last successful save +
       * the unsaved draft still in the editor), for the restart handoff. */
      policy_state: report && report.policyState ? report.policyState : null,
    },
    screenshot,
    checks: all,
    summary: {
      total: all.length,
      passed: all.length - failed.length,
      failed: failed.length,
      exit_code: failed.length === 0 ? 0 : 1,
    },
  };

  const target = path.join(SELFCHECK_DIR, `${RUN_KIND}-${mode}.json`);
  await fsp.writeFile(target, `${JSON.stringify(payload, null, 2)}\n`);
  logMain('selfcheck-written', { file: productRel(target), failed: failed.length });
  setTimeout(() => app.exit(payload.summary.exit_code), 250);
  return { ok: true, data: { file: productRel(target), ...payload.summary } };
}

// --- bootstrap ------------------------------------------------------------

app.setPath('userData', PROFILE_DIR);

protocol.registerSchemesAsPrivileged([
  { scheme: SCHEME, privileges: { standard: true, secure: true, supportFetchAPI: true, stream: true } },
]);

const gotLock = app.requestSingleInstanceLock();
if (!gotLock) {
  app.quit();
} else {
  app.on('second-instance', () => {
    secondInstanceCount += 1;
    logMain('second-instance', {});
    showWindow();
  });

  app.whenReady().then(async () => {
    ensureDirs();
    registerScheme();
    registerIpc();

    session.defaultSession.setPermissionRequestHandler((_wc, permission, callback) => {
      logMain('permission-denied', { permission });
      callback(false);
    });
    session.defaultSession.setPermissionCheckHandler(() => false);
    session.defaultSession.setDevicePermissionHandler(() => false);
    // The transport every `downloads.*` call runs through (see the download
    // transport section): one will-download handler for the one session.
    installDownloadHandler();

    createWindow();
    createTray();
    if (EXPERIMENT && !['startup-failure', 'startup-version-mismatch'].includes(RUN_KIND)) {
      startupDuplicate = await duplicateLaunch('starting');
    }

    try {
      await startBackend();
    } catch (error) {
      logMain('startup-failed', { reason: redact(error.message) });
      pushStatus({ event: 'startup-failed' });
    }
  });

  app.on('window-all-closed', () => {
    // The app may only end once the backend is really gone (an accepted
    // graceful quit, or a force exit). Anything else — a task still holding
    // the exit gate, a failed tray, a lost window — keeps this process and its
    // child alive instead of killing the backend mid-generation.
    if (quitting || state.phase === 'stopped') {
      quitting = true;
      app.quit();
      return;
    }
    logMain('window-all-closed-refused', { phase: state.phase, tray: state.tray });
    if (state.tray !== 'created') showWindow(); // never window-less and unreachable
  });

  app.on('before-quit', (event) => {
    if (quitting || state.phase === 'stopped') return;
    event.preventDefault();
    void quitFromMenu();
  });

  app.on('will-quit', () => {
    stopBackendChild();
  });

  process.on('uncaughtException', (error) => {
    logMain('uncaught-exception', { reason: redact(error && error.message) });
  });
}
