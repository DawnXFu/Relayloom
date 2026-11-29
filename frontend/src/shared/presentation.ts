export function draftChanged<T>(initial: T, current: T) {
  return JSON.stringify(initial) !== JSON.stringify(current);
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
  KERNEL_BUSY: '外部检测内核正忙',
  KERNEL_NOT_CONFIGURED: '尚未配置内核',
  KERNEL_UNAPPROVED: '内核摘要或版本未放行',
  KERNEL_VALIDATION_FAILED: '内核校验失败',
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
};

export function diagnosticLabel(code: string) {
  return diagnosticLabels[code] ?? code;
}
