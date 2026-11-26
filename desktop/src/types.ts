/**
 * Bridge types for the desktop renderer.
 *
 * Business payloads come from the contract-generated
 * `api/generated/openapi-types.ts` (regenerate with `npm run contract:gen`,
 * verified by `npm run contract:check`) so a renderer payload cannot drift from
 * `contracts/openapi.yaml`. The bridge envelope itself — discriminated
 * `{ok:true,data} | {ok:false,error}` results that never throw across IPC — is
 * the frozen desktop interface of
 * the restricted bridge described in docs/README.md.
 */

import type { components } from './api/generated/openapi-types';

export type Schemas = components['schemas'];

// --- business payloads (contract-generated) --------------------------------

export type Diagnostic = Schemas['Diagnostic'];
export type ValidationReportType = Schemas['ValidationReport'];
export type NodeSummary = Schemas['NodeSummary'];
export type NodeInput = Schemas['NodeInput'];
export type Session = Schemas['Session'];
export type GenerationTask = Schemas['GenerationTask'];
export type GenerationRequest = Schemas['GenerationRequest'];
export type ConfigSourceRef = Schemas['ConfigSourceRef'];
export type Config = Schemas['Config'];
export type ConfigList = Schemas['ConfigList'];
export type CreateConfig = Schemas['CreateConfig'];
export type PatchConfig = Schemas['PatchConfig'];
export type Version = Schemas['Version'];
export type VersionList = Schemas['VersionList'];
export type PolicyDocument = Schemas['PolicyDocument'];
export type CurrentPolicy = Schemas['CurrentPolicy'];
export type PolicyVersionSummary = Schemas['PolicyVersionSummary'];
export type PolicyVersion = Schemas['PolicyVersion'];
export type Source = Schemas['Source'];
export type SourceList = Schemas['SourceList'];
export type CreateSource = Schemas['CreateSource'];
export type PatchSource = Schemas['PatchSource'];
export type PersonalRule = Schemas['PersonalRule'];
export type PersonalRuleList = Schemas['PersonalRuleList'];
export type CreatePersonalRule = Schemas['CreatePersonalRule'];
export type PatchPersonalRule = Schemas['PatchPersonalRule'];
export type PersonalRuleOrder = Schemas['PersonalRuleOrder'];
export type PersonalRuleOrderResult = Schemas['PersonalRuleOrderResult'];

// --- bridge envelope ------------------------------------------------------

export interface BridgeError {
  code: string;
  message: string;
  status?: number;
  details?: unknown[];
}

export type Result<T> = { ok: true; data: T } | { ok: false; error: BridgeError };

export interface StatusPayload {
  phase: string;
  instanceVerified: boolean;
  backendVersion: string | null;
  tray: string;
  windowVisible: boolean;
  hideOnClose: boolean;
  failure: { code: string; message: string; logPath?: string | null } | null;
  quitRefused: { reason: string; activeTaskId: string | null; kind?: string } | null;
  /** Set when a quit could not complete; `forceExitAvailable` offers the way out. */
  exitBlock?: { code: string; message: string; at?: string } | null;
  forceExitAvailable?: boolean;
  /** Product-relative runtime locations (never an absolute host path). */
  logPath: string | null;
  dataDir: string | null;
  /** Absolute paths for the user-facing startup card (see main.cjs). */
  logsDirPath?: string | null;
  dataDirPath?: string | null;
  profilePath?: string | null;
  event?: string | null;
  saveMode?: string | null;
  saveAsArtifact?: string | null;
  runKind?: string | null;
  pidLineage?: string | null;
}

/**
 * The three-valued save outcome plus the DownloadItem transport's own evidence.
 *
 * `downloadState` is the electron `DownloadItem` final state the result was
 * derived from (`completed` / `cancelled` / `interrupted`), and `progress` is
 * what the item's `updated` events reported. No download progress *UI* uses
 * this yet (documented limitation); it exists so a large file has observable
 * progress in the result and the log.
 */
export interface SaveProgress {
  updates: number;
  receivedBytes: number;
  totalBytes: number;
  state: string | null;
}

export interface SaveResult {
  status: 'saved' | 'cancelled' | 'failed';
  filename?: string;
  path?: string;
  bytes?: number;
  mediaType?: string;
  sha256?: string;
  /**
   * `true` when the on-disk sha256 was verified against an authoritative digest
   * — for an artifact, the published artifact digest from `versions.get`.
   * `null` when no published digest exists (a bundle: the backend publishes no
   * bundle digest, so only the transport's byte count and the ZIP structure are
   * verified — never reported as a digest match).
   */
  sha256MatchesPayload?: boolean | null;
  savedAs?: string;
  cancelSource?: string;
  error?: { code: string; message: string; detail?: string | null };
  releaseIntact?: boolean | null;
  downloadState?: 'completed' | 'cancelled' | 'interrupted';
  progress?: SaveProgress;
}

export interface QuitResult {
  status: string;
  reason?: string;
  activeTaskId?: string | null;
  exitCode?: number;
}

/** The restart handoff the self-check orchestrator writes between two runs. */
export interface RestartHandoff {
  previous_run: string;
  config_id: string;
  config_revision: number;
  serving_pid: number | null;
  finished_at: string;
  /**
   * The policy state the previous app process left behind: the revision and
   * document version its last successful save landed on, plus the version
   * string of the *unsaved* draft the process left in the editor. Written from
   * the previous run's own report, so the next process compares against what
   * that process actually did — not against a value it derives itself.
   */
  policy?: {
    revision: number;
    document_version: string;
    draft_version: string | null;
  } | null;
}

// --- the frozen bridge surface -------------------------------------------

export interface DesktopBridge {
  system: {
    health(): Promise<Result<{ status: string; version: string; active_generation: string | null; identityVerified: boolean }>>;
    session(): Promise<Result<Omit<Session, 'csrf_token'>>>;
  };
  policy: {
    getCurrent(): Promise<Result<CurrentPolicy>>;
    save(body: {
      expected_revision: number;
      document: PolicyDocument;
    }): Promise<Result<CurrentPolicy>>;
    validate(document: PolicyDocument): Promise<Result<ValidationReportType>>;
    listVersions(): Promise<Result<{ items: PolicyVersionSummary[] }>>;
    getVersion(revision: number): Promise<Result<PolicyVersion>>;
    deleteVersion(revision: number): Promise<Result<null>>;
  };
  configs: {
    list(): Promise<Result<ConfigList>>;
    get(id: string): Promise<Result<Config>>;
    create(body: CreateConfig): Promise<Result<Config>>;
    update(id: string, body: PatchConfig): Promise<Result<Config>>;
    delete(id: string): Promise<Result<null>>;
  };
  generation: {
    create(body: GenerationRequest, idempotencyKey?: string): Promise<Result<GenerationTask>>;
    list(options?: {
      cursor?: string;
      limit?: number;
    }): Promise<Result<{ items: GenerationTask[]; next_cursor: string | null }>>;
    get(id: string): Promise<Result<GenerationTask>>;
    cancel(id: string): Promise<Result<GenerationTask>>;
  };
  sources: {
    list(): Promise<Result<SourceList>>;
    create(body: CreateSource): Promise<Result<Source>>;
    get(id: string): Promise<Result<Source>>;
    update(id: string, body: PatchSource): Promise<Result<Source>>;
    delete(id: string, expectedRevision: number): Promise<Result<null>>;
    refresh(id: string): Promise<Result<Source>>;
  };
  /**
   * Personal exceptions live in their own backend table (#31 follow-up): each
   * call writes through immediately, so nothing here touches the policy draft.
   */
  personalRules: {
    list(): Promise<Result<PersonalRuleList>>;
    create(body: CreatePersonalRule): Promise<Result<PersonalRule>>;
    update(id: string, body: PatchPersonalRule): Promise<Result<PersonalRule>>;
    delete(id: string, expectedRevision: number): Promise<Result<null>>;
    reorder(body: PersonalRuleOrder): Promise<Result<PersonalRuleOrderResult>>;
  };
  versions: {
    list(options?: { cursor?: string; limit?: number; config_id?: string }): Promise<Result<VersionList>>;
    get(id: string): Promise<Result<Version>>;
    delete(id: string): Promise<Result<null>>;
  };
  downloads: {
    saveArtifact(params: { version_id: string; artifact_id: string }): Promise<Result<SaveResult>>;
    saveBundle(params: { version_id: string }): Promise<Result<SaveResult>>;
    readQrPreview(params: { version_id: string; artifact_id: string }): Promise<Result<{ filename: string; mediaType: string; bytes: number; dataUrl: string }>>;
  };
  lifecycle: {
    status(): Promise<Result<StatusPayload>>;
    requestQuit(): Promise<Result<QuitResult>>;
    openLogs(): Promise<Result<{ opened: string }>>;
    onStatus(listener: (payload: StatusPayload) => void): () => void;
  };
}

/** Self-check-only negative-testing surface (never part of the app surface). */
export interface ProbeBridge {
  /** Which fixed self-check script this run drives. */
  kind: string;
  unknownChannel(channel: string, payload?: unknown): Promise<Result<unknown>>;
  unknownOperation(op: string): Promise<Result<unknown>>;
  rawFetch(url: string): Promise<Result<unknown>>;
  shellExec(command: string): Promise<Result<unknown>>;
  writeArbitraryPath(target: string): Promise<Result<unknown>>;
  /** The DownloadItem transport's URL guard: a non-loopback URL must be refused. */
  downloadUrl(url: string): Promise<Result<unknown>>;
  /** The restart handoff written by the previous run (persistence pair). */
  restartHandoff(): Promise<Result<RestartHandoff>>;
  /** Real close-to-tray: win.close() hides the window (it must not destroy it). */
  closeToTray(): Promise<
    Result<{
      tray: string;
      destroyed: boolean;
      hidden: boolean;
      appAlive: boolean;
      phase: string;
    }>
  >;
  /** Bring the hidden window back (proves the round trip, not just the hide). */
  restoreWindow(): Promise<
    Result<{ destroyed: boolean; visible: boolean; phase: string }>
  >;
  report(payload: unknown): Promise<Result<unknown>>;
}

export interface Check {
  id: string;
  surface: 'renderer' | 'main';
  status: 'pass' | 'fail';
  detail: string;
}

declare global {
  interface Window {
    desktop?: DesktopBridge;
    __probe?: ProbeBridge;
  }
}

export {};
