export function draftChanged<T>(initial: T, current: T) {
  return JSON.stringify(initial) !== JSON.stringify(current);
}

/** Human wording for the automatic subscription refresh interval. */
export function refreshSummary(minutes: number) {
  if (minutes <= 0) return '关闭自动刷新';
  if (minutes % 1440 === 0) return `每 ${minutes / 1440} 天自动刷新`;
  if (minutes % 60 === 0) return `每 ${minutes / 60} 小时自动刷新`;
  return `每 ${minutes} 分钟自动刷新`;
}

/** Host shown in the single latency-test URL row. */
export function detectionUrlHost(url: string | undefined) {
  if (!url) return '默认地址';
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
    case 'current': return { text: '当前有效', color: 'success' };
    case 'stale': return { text: '继续交付旧产物', color: 'warning' };
    case 'missing': return { text: '暂无有效产物', color: 'default' };
    default: return { text: '正在读取', color: 'default' };
  }
}

export function detectionCounts(summary?: { allPass: number; partialPass: number; allFail: number; notTested: number; indeterminate: number }) {
  if (!summary) return [];
  return [
    { label: '全部通过', count: summary.allPass, color: 'success' },
    { label: '部分通过', count: summary.partialPass, color: 'warning' },
    { label: '全部失败', count: summary.allFail, color: 'error' },
    { label: '未检测', count: summary.notTested, color: 'default' },
    { label: '无法确认', count: summary.indeterminate, color: 'default' },
  ];
}

const diagnosticLabels: Record<string, string> = {
  KERNEL_BUSY: '当前检测任务正忙，请稍候',
  KERNEL_NOT_CONFIGURED: '内置检测组件缺失或已损坏',
  KERNEL_UNAPPROVED: '内置检测组件校验未通过',
  KERNEL_VALIDATION_FAILED: '内置检测组件校验失败',
  SUBSCRIPTION_PORT_CONFLICT: '订阅端口冲突',
  GENERATION_STALE: '正在交付上次有效产物',
  BINDING_MISSING: '有出口尚未绑定',
  MISSING_REFERENCE: '资源引用缺失',
  DNS_BOOTSTRAP_CYCLE: 'DNS 引导存在循环',
  EMPTY_GROUP: '代理组为空',
  EMPTY_SOURCE: '来源没有有效节点',
  EXPANSION_LIMIT: '资源展开超出工作量上限',
  ARTIFACT_LIMIT: '产物超过 64 MiB 上限',
  TASK_INTERRUPTED: '任务因工作区重开而中断',
  DETECTION_TIMEOUT: '检测超时',
  NON_SUBSCRIPTION_PAGE: '订阅地址返回了网页内容，而非节点订阅（请检查链接、登录状态或访问限制）',
  SOURCE_NETWORK_FAILED: '无法连接订阅地址，请检查网络或链接有效性',
  SOURCE_AUTH_FAILED: '订阅鉴权失败（HTTP 401/403）',
  SOURCE_GONE: '订阅链接已失效（HTTP 410）',
  SOURCE_HTTP_FAILED: '订阅服务器返回异常 HTTP 状态',
  SOURCE_BODY_INVALID: '订阅响应体损坏或解压失败',
  SOURCE_ENCODING_UNSUPPORTED: '不支持的响应压缩格式',
  EMPTY_INPUT: '输入内容为空',
  INVALID_ENCODING: '输入不是有效的 UTF-8 文本',
  INVALID_YAML_SUBSCRIPTION: 'Clash/Mihomo YAML 格式无效',
  INVALID_JSON_SUBSCRIPTION: 'sing-box/Xray JSON 格式无效',
  NO_COMPLETE_RECORDS: '未解析到任何可用节点',
  UNSUPPORTED_PROTOCOL: '暂不支持该节点协议',
  UNSUPPORTED_RECORD_FIELDS: '节点包含暂不支持的字段，已保留原始记录',
  INVALID_URI: '节点链接格式无效',
  INVALID_CONNECTION: '节点连接参数不完整或无效',
  INPUT_LIMIT: '输入内容超过 8 MiB 上限',
  RECORD_LIMIT: '单次导入节点数超过 10,000 条上限',
  PROBE_ENDPOINT_NOT_CONFIGURED: '未配置检测端点',
  PROBE_CONNECTION_INCOMPATIBLE: '暂不支持检测该节点连接参数',
  PROBE_START_FAILED: '启动连通性检测失败',
  TCP_PROBE_INDETERMINATE: 'TCP 连通性无法确认',
  TCP_PROBE_REJECTED: 'TCP 检测目标返回非 2xx 状态码',
  UDP_PROBE_INDETERMINATE: 'UDP 转发无法确认',
  TARGET_INCOMPATIBLE: '目标格式不支持所选节点参数',
  TARGET_RULE_INCOMPATIBLE: '目标格式不支持所选规则',
  TARGET_DNS_INCOMPATIBLE: '目标格式不支持所选 DNS 策略',
  TARGET_DNS_BOOTSTRAP_INCOMPATIBLE: '当前目标不支持该 DNS 引导配置',
};

export function diagnosticLabel(code: string) {
  return diagnosticLabels[code] ?? code;
}

export function formatDiagnosticLocation(fieldPath: string | undefined, subject: string, names: Map<string, string>) {
  if (!fieldPath) return '当前对象';
  const subjectName = subject === 'workspace' ? '工作区' : names.get(subject);
  const slash = fieldPath.indexOf('/');
  const head = slash < 0 ? fieldPath : fieldPath.slice(0, slash);
  const tail = slash < 0 ? '' : fieldPath.slice(slash + 1);
  const name = tail ? names.get(tail) : undefined;
  const source = subjectName ? `来源「${subjectName}」` : '订阅来源';
  switch (head) {
    case 'tasks': return `${source}的连通性检测`;
    case 'entries': return `${source}的解析与刷新`;
    case 'members': return name ? `「${name}」的组成员` : '代理组成员';
    case 'scope': return name ? `「${name}」的配置范围` : '配置范围';
    case 'classifications': return name ? `「${name}」的分流项` : '分流策略项';
    case 'dnsMatches': return `「${subjectName ?? '策略'}」的 DNS 匹配项`;
    case 'references': return `「${subjectName ?? '资源'}」的引用关系`;
    case 'artifact': return `「${subjectName ?? '目标'}」的生成产物`;
    case 'subscriptionPort': return '本机订阅端口';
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
  if (loading) return { text: '检测中', tone: 'muted', short: '检测中' };
  if (!result || !result.tcpState || result.tcpState === 'not_tested') {
    return { text: '未检测', tone: 'muted', short: '未检测' };
  }
  if (result.tcpState === 'pass') {
    if (result.latencyMs == null) return { text: '通过', tone: 'good', short: '通过' };
    const ms = Math.max(0, Math.round(result.latencyMs));
    const tone: LatencyTone = ms < 200 ? 'good' : ms <= 500 ? 'fair' : 'slow';
    return { text: `${ms} ms`, tone, short: `${ms} ms` };
  }
  const reason = result.reason ?? '';
  let short = '✕ 错误';
  if (reason.includes('TIMEOUT') || reason.includes('DEADLINE')) short = '✕ 超时';
  else if (reason === 'PROBE_START_FAILED' || reason === 'TCP_PROBE_REJECTED') short = '✕ 失败';
  else if (reason.startsWith('UNSUPPORTED') || reason === 'PROBE_CONNECTION_INCOMPATIBLE' || reason === 'TARGET_INCOMPATIBLE') short = '✕ 不支持';
  else if (result.tcpState === 'indeterminate' || reason === 'TCP_PROBE_INDETERMINATE' ||
    reason === 'UDP_PROBE_INDETERMINATE' || reason === 'DETECTION_INDETERMINATE') short = '✕ 不可达';
  else if (result.tcpState === 'fail') short = '✕ 失败';
  return { text: short, tone: 'bad', short };
}

export type DiagnosticEntry = { code: string; severity: string; subject: string };

export function subjectStatus(subjectId: string, diagnostics?: DiagnosticEntry[]): { text: string; color: string } {
  const matched = diagnostics?.filter((item) => item.subject === subjectId) ?? [];
  if (!matched.length) return { text: '正常', color: 'success' };
  const missing = matched.find((item) => item.code === 'MISSING_REFERENCE');
  if (missing) return { text: '引用缺失', color: 'error' };
  const firstError = matched.find((item) => item.severity === 'error');
  if (firstError) return { text: diagnosticLabel(firstError.code), color: 'error' };
  return { text: diagnosticLabel(matched[0].code), color: 'warning' };
}
