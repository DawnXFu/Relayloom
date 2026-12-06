import { t, tk } from './i18nCore.ts';
import type { MessageKey } from './i18nCore.ts';

export function draftChanged<T>(initial: T, current: T) {
  return JSON.stringify(initial) !== JSON.stringify(current);
}

export function draftEquals<T>(initial: T, current: T) {
  return !draftChanged(initial, current);
}

/** Human wording for the automatic subscription refresh interval. */
export function refreshSummary(minutes: number) {
  if (minutes <= 0) return t('presentation.refresh.off');
  if (minutes % 1440 === 0) return t('presentation.refresh.days', { count: minutes / 1440 });
  if (minutes % 60 === 0) return t('presentation.refresh.hours', { count: minutes / 60 });
  return t('presentation.refresh.minutes', { count: minutes });
}

/** Host shown in the single latency-test URL row. */
export function detectionUrlHost(url: string | undefined) {
  if (!url) return t('presentation.detection.defaultUrl');
  try { return new URL(url).hostname || url; } catch { return url; }
}

/** Compact duration for log rows: "820 ms" or "2.1s". */
export function formatDuration(ms?: number) {
  if (ms == null || ms <= 0) return '';
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

/** HH:mm:ss for today's log rows, MM/DD HH:mm:ss for older entries. */
export function formatLogTime(value: string, now: Date = new Date()) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const pad = (part: number) => String(part).padStart(2, '0');
  const clock = `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
  const sameDay = date.getFullYear() === now.getFullYear() && date.getMonth() === now.getMonth() && date.getDate() === now.getDate();
  return sameDay ? clock : `${pad(date.getMonth() + 1)}/${pad(date.getDate())} ${clock}`;
}

/** Fields a log row can be searched by; keep in sync with the log page body. */
export type LogSearchFields = {
  title?: string;
  subject?: string;
  detail?: string;
  code?: string;
  category?: string;
  level?: string;
};

export type LogMatcher = { matches: (value: string) => boolean; invalid: boolean };

/**
 * Builds a log filter term. A malformed regular expression degrades to a
 * literal substring match and reports `invalid` so the UI can warn gently
 * instead of crashing on every keystroke.
 */
export function logMatcher(term: string, options: { caseSensitive?: boolean; regex?: boolean } = {}): LogMatcher {
  const raw = term.trim();
  const caseSensitive = Boolean(options.caseSensitive);
  const literal = (needle: string) => {
    const expected = caseSensitive ? needle : needle.toLocaleLowerCase();
    return (value: string) => (caseSensitive ? value : value.toLocaleLowerCase()).includes(expected);
  };
  if (!raw) return { matches: () => true, invalid: false };
  if (!options.regex) return { matches: literal(raw), invalid: false };
  try {
    const pattern = new RegExp(raw, caseSensitive ? '' : 'i');
    return { matches: (value) => { pattern.lastIndex = 0; return pattern.test(value); }, invalid: false };
  } catch {
    return { matches: literal(raw), invalid: true };
  }
}

/** Matches one log entry against a compiled filter term across its key fields. */
export function logMatches(entry: LogSearchFields, matcher: LogMatcher) {
  const haystack = [entry.title, entry.subject, entry.detail, entry.code, entry.category, entry.level]
    .filter(Boolean).join(' ');
  return matcher.matches(haystack);
}

export type DetectionTargetLike = { id?: string | null; name: string; url: string };

/** Built-in latency-test targets; mirrors the Go defaults used for new workspaces. */
export function defaultDetectionTargets(): DetectionTargetLike[] {
  return [
    { id: 'google', name: 'Google', url: 'https://www.gstatic.com/generate_204' },
    { id: 'cloudflare', name: 'Cloudflare', url: 'https://cp.cloudflare.com/generate_204' },
    { id: 'apple', name: 'Apple', url: 'https://www.apple.com/library/test/success.html' },
  ];
}

export function validDetectionTargetName(name: string) {
  const trimmed = name.trim();
  return trimmed.length > 0 && [...trimmed].length <= 48;
}

/**
 * Trimmed name for a save action, or the localized failure a modal reports.
 * Domain rules stay authoritative on the server; this only guards an empty field.
 */
export function requireName(
  value: string,
  messageKey: MessageKey = 'res.rule.error.nameRequired',
) {
  const trimmed = value.trim();
  if (!trimmed) throw new Error(t(messageKey));
  return trimmed;
}

/**
 * Client-side mirror of detection.ValidTCPURL: HTTPS anywhere, plain HTTP only
 * for loopback, and no credentials, query or fragment.
 */
export function validDetectionTargetUrl(raw: string) {
  const text = raw.trim();
  if (!text || text.length > 2048) return false;
  try {
    const url = new URL(text);
    if (!url.hostname || url.username || url.password || url.search || url.hash) return false;
    if (url.protocol === 'https:') return true;
    if (url.protocol !== 'http:') return false;
    return url.hostname === 'localhost' || url.hostname === '[::1]' ||
      url.hostname === '127.0.0.1' || url.hostname.endsWith('.localhost');
  } catch {
    return false;
  }
}

export function leaveDecision(choice: 'save' | 'discard' | 'stay', saved: boolean) {
  return choice === 'discard' || (choice === 'save' && saved);
}

export function targetStatus(state?: string) {
  switch (state) {
    case 'current': return { text: t('presentation.target.current'), color: 'success' };
    case 'stale': return { text: t('presentation.target.stale'), color: 'warning' };
    case 'missing': return { text: t('presentation.target.missing'), color: 'default' };
    default: return { text: t('presentation.target.loading'), color: 'default' };
  }
}

export function detectionCounts(summary?: { allPass: number; partialPass: number; allFail: number; notTested: number; indeterminate: number }) {
  if (!summary) return [];
  return [
    { label: t('presentation.detection.allPass'), count: summary.allPass, color: 'success' },
    { label: t('presentation.detection.partialPass'), count: summary.partialPass, color: 'warning' },
    { label: t('presentation.detection.allFail'), count: summary.allFail, color: 'error' },
    { label: t('presentation.detection.notTested'), count: summary.notTested, color: 'default' },
    { label: t('presentation.detection.indeterminate'), count: summary.indeterminate, color: 'default' },
  ];
}

/**
 * Diagnostic titles live in the shared dictionary as `diag.<CODE>.label`, so a
 * language switch re-renders every badge without refetching. A code the
 * dictionary does not know yet still shows something: the raw code.
 */
export function diagnosticLabel(code: string) {
  return tk(`diag.${code}.label`, undefined, code);
}

export function formatDiagnosticLocation(fieldPath: string | undefined, subject: string, names: Map<string, string>) {
  if (!fieldPath) return t('presentation.location.current');
  const subjectName = subject === 'workspace' ? t('presentation.location.workspace') : names.get(subject);
  const slash = fieldPath.indexOf('/');
  const head = slash < 0 ? fieldPath : fieldPath.slice(0, slash);
  const tail = slash < 0 ? '' : fieldPath.slice(slash + 1);
  const name = tail ? names.get(tail) : undefined;
  const source = subjectName
    ? t('presentation.location.source', { name: subjectName })
    : t('presentation.location.sourceGeneric');
  switch (head) {
    case 'tasks': return t('presentation.location.tasks', { source });
    case 'entries': return t('presentation.location.entries', { source });
    case 'members': return name
      ? t('presentation.location.members', { name })
      : t('presentation.location.membersGeneric');
    case 'scope': return name
      ? t('presentation.location.scope', { name })
      : t('presentation.location.scopeGeneric');
    case 'groups': {
      const [groupId, sub] = tail.split('/');
      const groupName = groupId ? names.get(groupId) : undefined;
      if (sub === 'members') {
        return groupName ? t('presentation.location.members', { name: groupName }) : t('presentation.location.membersGeneric');
      }
      return groupName ? t('presentation.location.groups', { name: groupName }) : t('presentation.location.groupsGeneric');
    }
    case 'targets': {
      const targetName = name ?? subjectName;
      return targetName ? t('presentation.location.targets', { name: targetName }) : t('presentation.location.targetsGeneric');
    }
    case 'classifications': return name
      ? t('presentation.location.classifications', { name })
      : t('presentation.location.classificationsGeneric');
    case 'dnsMatches': return t('presentation.location.dnsMatches', { name: subjectName ?? t('presentation.location.policyGeneric') });
    case 'references': return t('presentation.location.references', { name: subjectName ?? t('presentation.location.resourceGeneric') });
    case 'artifact': return t('presentation.location.artifact', { name: subjectName ?? t('presentation.location.targetGeneric') });
    case 'subscriptionPort': return t('presentation.location.subscriptionPort');
    default: return fieldPath;
  }
}

export type LatencyTone = 'good' | 'fair' | 'slow' | 'bad' | 'muted';

export type ProbeResultLike = {
  tcpState?: string;
  udpState?: string;
  latencyMs?: number;
  reason?: string;
  checkedAt?: string;
  endpointId?: string;
  exitIp?: string;
  geo?: string;
};

export type LatencyView = { text: string; tone: LatencyTone; short: string };

/**
 * Turns a structured probe result into the card readout. A failed or
 * unconfirmed probe never falls back to "0 ms": latency is only meaningful
 * when TCP actually passed.
 */
export function latencyDisplay(result?: ProbeResultLike, loading = false): LatencyView {
  if (loading) return { text: t('presentation.latency.testing'), tone: 'muted', short: t('presentation.latency.testing') };
  if (!result || !result.tcpState || result.tcpState === 'not_tested') {
    return { text: t('presentation.latency.untested'), tone: 'muted', short: t('presentation.latency.untested') };
  }
  if (result.tcpState === 'pass') {
    if (result.latencyMs == null) return { text: t('presentation.latency.pass'), tone: 'good', short: t('presentation.latency.pass') };
    const ms = Math.max(0, Math.round(result.latencyMs));
    const tone: LatencyTone = ms < 200 ? 'good' : ms <= 500 ? 'fair' : 'slow';
    return { text: `${ms} ms`, tone, short: `${ms} ms` };
  }
  const reason = result.reason ?? '';
  let short = t('presentation.latency.error');
  if (reason.includes('TIMEOUT') || reason.includes('DEADLINE')) short = t('presentation.latency.timeout');
  else if (reason === 'PROBE_START_FAILED' || reason === 'TCP_PROBE_REJECTED') short = t('presentation.latency.failed');
  else if (reason === 'PROBE_KERNEL_UNSUPPORTED_PROTOCOL' || reason.startsWith('UNSUPPORTED') || reason === 'PROBE_CONNECTION_INCOMPATIBLE' || reason === 'TARGET_INCOMPATIBLE') short = t('presentation.latency.unsupported');
  else if (reason.startsWith('KERNEL_')) short = t('presentation.latency.kernelUnavailable');
  else if (result.tcpState === 'indeterminate' || reason === 'TCP_PROBE_INDETERMINATE' ||
    reason === 'UDP_PROBE_INDETERMINATE' || reason === 'DETECTION_INDETERMINATE') short = t('presentation.latency.unreachable');
  else if (result.tcpState === 'fail') short = t('presentation.latency.failed');
  return { text: short, tone: 'bad', short };
}

export type TombstoneLike = { kind?: string; name?: string };

const missingKindKeys = {
  rule_set: 'presentation.missingKind.ruleSet',
  proxy_group: 'presentation.missingKind.proxyGroup',
  group: 'presentation.missingKind.proxyGroup',
  proxy_node: 'presentation.missingKind.proxyNode',
  node: 'presentation.missingKind.proxyNode',
  source: 'presentation.missingKind.source',
  configuration: 'presentation.missingKind.configuration',
  routing_policy: 'presentation.missingKind.routingPolicy',
  dns_policy: 'presentation.missingKind.dnsPolicy',
  target: 'presentation.missingKind.target',
  classification: 'presentation.missingKind.classification',
} as const;

export function missingKindLabel(kind?: string) {
  const key = kind ? missingKindKeys[kind as keyof typeof missingKindKeys] : undefined;
  return key ? t(key) : t('presentation.missingKind.resource');
}

/**
 * Describes a reference whose target was deleted. Never falls back to the raw
 * identifier: a saved name is shown when the deletion recorded one, otherwise
 * the label names the kind of object that is gone.
 */
export function missingReferenceLabel(kind: string | undefined, tombstone?: TombstoneLike, options: { prefix?: boolean } = {}) {
  const name = tombstone?.name?.trim();
  if (name) {
    return (options.prefix ?? true)
      ? t('presentation.missing.prefixed', { name })
      : t('presentation.missing.name', { name });
  }
  return t('presentation.missing.deleted', { kind: missingKindLabel(kind ?? tombstone?.kind) });
}

/** One-click replacement candidate: a live resource with the deleted name and kind. */
export function sameNameReplacement<T extends { kind: string; label: string }>(
  tombstone: TombstoneLike | undefined,
  options: T[],
): T | undefined {
  const name = tombstone?.name?.trim();
  if (!name || !tombstone?.kind) return undefined;
  return options.find((option) => option.kind === tombstone.kind && option.label === name);
}

export type DiagnosticEntry = { code: string; severity: string; subject: string };

export function subjectStatus(subjectId: string, diagnostics?: DiagnosticEntry[]): { text: string; color: string } {
  const matched = diagnostics?.filter((item) => item.subject === subjectId) ?? [];
  if (!matched.length) return { text: t('presentation.status.ok'), color: 'success' };
  const missing = matched.find((item) => item.code === 'MISSING_REFERENCE');
  if (missing) return { text: t('presentation.status.missingReference'), color: 'error' };
  const firstError = matched.find((item) => item.severity === 'error');
  if (firstError) return { text: diagnosticLabel(firstError.code), color: 'error' };
  return { text: diagnosticLabel(matched[0].code), color: 'warning' };
}
