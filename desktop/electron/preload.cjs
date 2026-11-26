'use strict';

/**
 * Sandboxed preload for the ticket #15 experiment.
 *
 * Runs with `sandbox: true`, `contextIsolation: true`, `nodeIntegration:
 * false`. Only `contextBridge` + `ipcRenderer` from Electron are used — no
 * Node built-ins, no `process.binding`, no generic `invoke(channel, payload)`
 * escape hatch: every exposed method is a named business operation, and main
 * validates the operation name, the sender frame and every argument.
 *
 * Results are discriminated unions and never throw across IPC:
 *   { ok: true, data }  |  { ok: false, error: { code, message, ... } }
 *
 * Experiment-only: when main is started with `--pc-experiment=1` (propagated
 * to this preload through `additionalArguments`), an extra `__probe` namespace
 * is exposed whose only purpose is negative testing of the bridge. It is not
 * part of the proposed interface and will not ship.
 */

const { contextBridge, ipcRenderer } = require('electron');

const INVOKE_CHANNEL = 'desktop:invoke';
const STATUS_CHANNEL = 'desktop:status';
const REPORT_CHANNEL = 'desktop:experiment:report';

const argv = typeof process !== 'undefined' && Array.isArray(process.argv) ? process.argv : [];
const EXPERIMENT = argv.includes('--pc-experiment=1');
/** Which fixed self-check script this run drives (`workbench`,
 * `restart` or `startup-failure`); main passes it through additionalArguments. */
const RUN_KIND =
  (argv.find((arg) => String(arg).startsWith('--pc-run-kind=')) || '').split('=')[1] || 'workbench';

function invoke(op, params) {
  return ipcRenderer
    .invoke(INVOKE_CHANNEL, { op, params: params === undefined ? {} : params })
    .then((result) =>
      result && typeof result === 'object' && 'ok' in result
        ? result
        : { ok: false, error: { code: 'BRIDGE_MALFORMED_REPLY', message: 'main returned no result shape' } },
    )
    .catch((error) => ({
      ok: false,
      error: {
        code: 'IPC_FAILED',
        message: String((error && error.message) || error).slice(0, 200),
      },
    }));
}

/** Fixed operation manifest — the list the #16 review is asked to approve. */
const desktop = {
  system: {
    health: () => invoke('system.health'),
    session: () => invoke('system.session'),
  },
  policy: {
    getCurrent: () => invoke('policy.getCurrent'),
    save: (body) => invoke('policy.save', body),
    validate: (document) => invoke('policy.validate', { document }),
    listVersions: () => invoke('policy.listVersions'),
    getVersion: (revision) => invoke('policy.getVersion', { revision }),
    deleteVersion: (revision) => invoke('policy.deleteVersion', { revision }),
  },
  configs: {
    list: () => invoke('configs.list'),
    get: (id) => invoke('configs.get', { id }),
    create: (body) => invoke('configs.create', body),
    update: (id, body) => invoke('configs.update', { id, ...(body || {}) }),
    delete: (id) => invoke('configs.delete', { id }),
  },
  generation: {
    create: (body, idempotencyKey) =>
      invoke('generation.create', {
        config_id: body && body.config_id,
        config_revision: body && body.config_revision,
        targets: body && body.targets !== undefined ? body.targets : null,
        retry_of: body && body.retry_of !== undefined ? body.retry_of : null,
        idempotencyKey,
      }),
    list: (options) => invoke('generation.list', options),
    get: (id) => invoke('generation.get', { id }),
    cancel: (id) => invoke('generation.cancel', { id }),
  },
  sources: {
    list: () => invoke('sources.list'),
    create: (body) => invoke('sources.create', body),
    get: (id) => invoke('sources.get', { id }),
    update: (id, body) => invoke('sources.update', { id, ...(body || {}) }),
    delete: (id, expectedRevision) =>
      invoke('sources.delete', { id, expected_revision: expectedRevision }),
    refresh: (id) => invoke('sources.refresh', { id }),
  },
  /** Personal exceptions: the panel edits this table row by row, no draft. */
  personalRules: {
    list: () => invoke('personalRules.list'),
    create: (body) => invoke('personalRules.create', body),
    update: (id, body) => invoke('personalRules.update', { id, ...(body || {}) }),
    delete: (id, expectedRevision) =>
      invoke('personalRules.delete', { id, expected_revision: expectedRevision }),
    reorder: (body) => invoke('personalRules.reorder', body),
  },
  versions: {
    list: (options) => invoke('versions.list', options),
    get: (id) => invoke('versions.get', { id }),
    delete: (id) => invoke('versions.delete', { id }),
  },
  downloads: {
    saveArtifact: (params) => invoke('downloads.saveArtifact', params),
    saveBundle: (params) => invoke('downloads.saveBundle', params),
    readQrPreview: (params) => invoke('downloads.readQrPreview', params),
  },
  lifecycle: {
    status: () => invoke('lifecycle.status'),
    requestQuit: () => invoke('lifecycle.requestQuit'),
    openLogs: () => invoke('lifecycle.openLogs'),
    /** Subscribe to main's status pushes. Returns an unsubscribe function. */
    onStatus: (listener) => {
      if (typeof listener !== 'function') return () => {};
      const wrapped = (_event, payload) => {
        if (!payload || typeof payload !== 'object') return;
        listener({
          phase: String(payload.phase || 'unknown'),
          instanceVerified: payload.instanceVerified === true,
          backendVersion: payload.backendVersion ?? null,
          tray: String(payload.tray || 'unknown'),
          windowVisible: payload.windowVisible === true,
          hideOnClose: payload.hideOnClose === true,
          failure: payload.failure || null,
          quitRefused: payload.quitRefused || null,
          exitBlock: payload.exitBlock || null,
          forceExitAvailable: payload.forceExitAvailable === true,
          logPath: payload.logPath ?? null,
          dataDir: payload.dataDir ?? null,
          saveAsArtifact: payload.saveAsArtifact ?? null,
          pidLineage: payload.pidLineage ?? null,
          event: payload.event ?? null,
        });
      };
      ipcRenderer.on(STATUS_CHANNEL, wrapped);
      return () => ipcRenderer.removeListener(STATUS_CHANNEL, wrapped);
    },
  },
};

contextBridge.exposeInMainWorld('desktop', desktop);

if (EXPERIMENT) {
  contextBridge.exposeInMainWorld('__probe', {
    /** Which fixed self-check script this run drives. */
    kind: RUN_KIND,
    // Negative tests: every one of these must be rejected by main.
    unknownChannel: (channel, payload) =>
      ipcRenderer
        .invoke(typeof channel === 'string' ? channel : 'probe:unknown', payload)
        .then((result) => ({ ok: true, data: result }))
        .catch((error) => ({
          ok: false,
          error: { code: 'IPC_FAILED', message: String((error && error.message) || error).slice(0, 200) },
        })),
    unknownOperation: (op) => invoke(typeof op === 'string' ? op : 'unknown.operation', {}),
    rawFetch: (url) => invoke('probe.rawFetch', { url }),
    shellExec: (command) => invoke('probe.shellExec', { command }),
    writeArbitraryPath: (target) => invoke('probe.writeArbitraryPath', { path: target }),
    /** The restart handoff written by the previous run (persistence pair). */
    restartHandoff: () => invoke('probe.restartHandoff'),
    /**
     * The download URL guard of the DownloadItem transport: a URL that is not
     * the loopback backend origin must be refused (and logged) by the same
     * function every bridge download runs through.
     */
    downloadUrl: (url) => invoke('probe.downloadUrl', { url }),
    // Real close-to-tray exercise: main calls win.close() and reports whether
    // the window was hidden (not destroyed) and the app survived; the restore
    // call brings it back. Replaces a self-derived flag.
    closeToTray: () => invoke('probe.closeToTray'),
    restoreWindow: () => invoke('probe.restoreWindow'),
    // Report channel is registered by main only in experiment mode.
    report: (payload) =>
      ipcRenderer
        .invoke(REPORT_CHANNEL, payload)
        .then((result) => result)
        .catch((error) => ({
          ok: false,
          error: { code: 'IPC_FAILED', message: String((error && error.message) || error).slice(0, 200) },
        })),
  });
}
