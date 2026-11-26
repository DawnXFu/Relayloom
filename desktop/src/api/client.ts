/**
 * Desktop bridge client — the ONLY module the workbench pages use to talk to
 * the backend.
 *
 * Ported from the reviewed Next client (`archived web source before #21`): the same
 * exported function names and the same `{ data, request_id }` envelope, so the
 * reviewed feature components work unchanged. What changed is the transport:
 * instead of `fetch` plus session/CSRF bookkeeping in the renderer — which
 * would hand the renderer the backend port, the `pc_session` cookie, the CSRF
 * token and the runtime token — every call is one **named operation** on the
 * frozen preload bridge. Main owns the session, replays once when a session
 * went stale, and resolves everything into `{ok:true,data}` /
 * `{ok:false,error}`; the renderer cannot construct a request of its own.
 *
 * Error semantics survive the port, so `features/ui.tsx` keeps its behaviour:
 *
 *  - `ApiCallError` preserves the backend error code and HTTP status — the 409
 *    of a revision conflict, the 401 of an expired session, 404 texts;
 *  - `NetworkError` means the backend never answered (still starting, exited,
 *    or the IPC transport failed): "内容已保留在本页，恢复后手动重试，不会自动
 *    重新提交";
 *  - no function here retries a write on its own. A 409 is *reported*, and the
 *    page decides to re-read the newest revision and keep the draft.
 */

import type { components } from './generated/openapi-types';
import type { BridgeError, DesktopBridge, Result } from '../types';

export type ErrorBody = components['schemas']['ErrorResponse'];

export class ApiCallError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details: ErrorBody['error']['details'];
  readonly requestId: string;

  constructor(status: number, body: ErrorBody) {
    super(body.error.message);
    this.name = 'ApiCallError';
    this.status = status;
    this.code = body.error.code;
    this.details = body.error.details;
    this.requestId = body.request_id;
  }
}

export class NetworkError extends Error {
  readonly status = 0;
  readonly code = 'NETWORK_ERROR';

  constructor(message: string) {
    super(message);
    this.name = 'NetworkError';
  }
}

/**
 * Bridge failures that mean "the backend did not answer this call". They map to
 * `NetworkError` (the page keeps its content and offers a manual retry) rather
 * than to a business error envelope, because no business code was involved.
 */
const TRANSPORT_CODES = new Set([
  'BACKEND_NOT_READY',
  'BACKEND_EXITED',
  'IPC_FAILED',
  'BRIDGE_ERROR',
  'BRIDGE_MALFORMED_REPLY',
  'UNTRUSTED_SENDER',
  'NO_RESULT',
]);

function bridge(): DesktopBridge {
  const value = window.desktop;
  if (!value) {
    throw new NetworkError('桌面桥接不可用：window.desktop 未注入。');
  }
  return value;
}

function toError(error: BridgeError, what: string): Error {
  if (TRANSPORT_CODES.has(error.code)) {
    return new NetworkError(`${what} → ${error.code}: ${error.message}`);
  }
  return new ApiCallError(error.status ?? 0, {
    error: {
      code: error.code,
      message: error.message,
      details: (error.details ?? []) as ErrorBody['error']['details'],
    },
    request_id: '',
  } as ErrorBody);
}

/** One named bridge call, unwrapped into the contract's `{data}` envelope. */
async function call<T>(
  what: string,
  run: () => Promise<Result<T>>,
): Promise<{ data: T; request_id: string }> {
  const result = await run();
  if (result.ok) return { data: result.data, request_id: '' };
  throw toError(result.error, what);
}

// --- system ----------------------------------------------------------------

/**
 * The session belongs to the main process: it bootstraps `GET /api/v1/session`,
 * keeps the cookie and the CSRF token, and replays a call once if the backend
 * restarted and invalidated the session. The renderer therefore has nothing to
 * bootstrap — this export exists so the ported pages keep their boot sequence
 * (`await getSession()` before the first read) without pretending it holds a
 * credential.
 */
export async function getSession(): Promise<string> {
  bridge();
  return '';
}

export async function getSessionInfo() {
  return call('system.session', () => bridge().system.session());
}

export async function getHealth() {
  return call('system.health', () => bridge().system.health());
}

// --- policy ----------------------------------------------------------------

export async function getCurrentPolicy() {
  return call('policy.getCurrent', () => bridge().policy.getCurrent());
}

export async function savePolicy(body: {
  expected_revision: number;
  document: components['schemas']['PolicyDocument'];
}) {
  return call('policy.save', () => bridge().policy.save(body));
}

/** Validation never writes: it is the backend's own semantic validator. */
export async function validatePolicy(document: components['schemas']['PolicyDocument']) {
  return call('policy.validate', () => bridge().policy.validate(document));
}

export async function listPolicyVersions() {
  return call('policy.listVersions', () => bridge().policy.listVersions());
}

export async function getPolicyVersion(revision: number) {
  return call('policy.getVersion', () => bridge().policy.getVersion(revision));
}

/** Current revision returns 409; use savePolicy to change the live policy. */
export async function deletePolicyVersion(revision: number) {
  const result = await bridge().policy.deleteVersion(revision);
  if (!result.ok) throw toError(result.error, 'policy.deleteVersion');
}

// --- configurations -------------------------------------------------------
export async function listConfigs() {
  return call('configs.list', () => bridge().configs.list());
}
export async function getConfig(id: string) {
  return call('configs.get', () => bridge().configs.get(id));
}
export async function createConfig(body: Parameters<DesktopBridge['configs']['create']>[0]) {
  return call('configs.create', () => bridge().configs.create(body));
}
export async function updateConfig(
  id: string,
  body: Parameters<DesktopBridge['configs']['update']>[1],
) {
  return call('configs.update', () => bridge().configs.update(id, body));
}
export async function deleteConfig(id: string) {
  const result = await bridge().configs.delete(id);
  if (!result.ok) throw toError(result.error, 'configs.delete');
}

// --- generation -----------------------------------------------------------
export async function createGeneration(body: Parameters<DesktopBridge['generation']['create']>[0], key: string) {
  return call('generation.create', () => bridge().generation.create(body, key));
}
export async function listGenerations(options?: { cursor?: string; limit?: number }) {
  return call('generation.list', () => bridge().generation.list(options));
}
export async function getGeneration(id: string) {
  return call('generation.get', () => bridge().generation.get(id));
}
export async function cancelGeneration(id: string) {
  return call('generation.cancel', () => bridge().generation.cancel(id));
}

// --- sources --------------------------------------------------------------
export async function listSources() {
  return call('sources.list', () => bridge().sources.list());
}
export async function createSource(body: components['schemas']['CreateSource']) {
  return call('sources.create', () => bridge().sources.create(body));
}
export async function getSource(id: string) {
  return call('sources.get', () => bridge().sources.get(id));
}
export async function updateSource(id: string, body: components['schemas']['PatchSource']) {
  return call('sources.update', () => bridge().sources.update(id, body));
}
export async function deleteSource(id: string, expectedRevision: number) {
  const result = await bridge().sources.delete(id, expectedRevision);
  if (!result.ok) throw toError(result.error, 'sources.delete');
}
export async function refreshSource(id: string) {
  return call('sources.refresh', () => bridge().sources.refresh(id));
}
// --- personal exceptions ---------------------------------------------------
export async function listPersonalRules() {
  return call('personalRules.list', () => bridge().personalRules.list());
}
export async function createPersonalRule(body: components['schemas']['CreatePersonalRule']) {
  return call('personalRules.create', () => bridge().personalRules.create(body));
}
export async function updatePersonalRule(
  id: string,
  body: components['schemas']['PatchPersonalRule'],
) {
  return call('personalRules.update', () => bridge().personalRules.update(id, body));
}
export async function deletePersonalRule(id: string, expectedRevision: number) {
  const result = await bridge().personalRules.delete(id, expectedRevision);
  if (!result.ok) throw toError(result.error, 'personalRules.delete');
}
export async function reorderPersonalRules(body: components['schemas']['PersonalRuleOrder']) {
  return call('personalRules.reorder', () => bridge().personalRules.reorder(body));
}

// --- configuration versions -----------------------------------------------
export async function listVersions(options?: { cursor?: string; limit?: number; config_id?: string }) {
  return call('versions.list', () => bridge().versions.list(options));
}
export async function getVersion(id: string) {
  return call('versions.get', () => bridge().versions.get(id));
}
export async function deleteVersion(id: string) {
  const result = await bridge().versions.delete(id);
  if (!result.ok) throw toError(result.error, 'versions.delete');
}

// --- controlled native saves ----------------------------------------------
export async function downloadVersionArtifact(versionId: string, artifactId: string) {
  return call('downloads.saveArtifact', () => bridge().downloads.saveArtifact({ version_id: versionId, artifact_id: artifactId }));
}
export async function downloadVersionBundle(versionId: string) {
  return call('downloads.saveBundle', () => bridge().downloads.saveBundle({ version_id: versionId }));
}
export async function readVersionQrPreview(versionId: string, artifactId: string) {
  return call('downloads.readQrPreview', () => bridge().downloads.readQrPreview({ version_id: versionId, artifact_id: artifactId }));
}
