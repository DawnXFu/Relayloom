import { Tooltip } from 'antd';
import { t } from '../../../shared/i18nCore';
import { diagnosticLabel, latencyDisplay } from '../../../shared/presentation';
import type { ProbeResultLike } from '../../../shared/presentation';

function probeStateLabel(state?: string) {
  switch (state) {
    case 'pass': return t('probe.state.pass');
    case 'fail': return t('probe.state.fail');
    case 'indeterminate': return t('probe.state.indeterminate');
    default: return t('probe.state.notTested');
  }
}

/**
 * Two-keyframe SVG spinner: the outer element rotates while the arc stretches
 * and contracts. The element keeps the same identity across queued/running
 * renders so a parent refresh never restarts the animation.
 */
export function ProbeSpinner() {
  return (
    <span className="probe-spinner" role="status" aria-label={t('probe.testing')}>
      <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" focusable="false">
        <circle cx="8" cy="8" r="6" fill="none" stroke="var(--rl-border-decorative)" strokeWidth="2.4" />
        <circle
          className="probe-arc"
          cx="8"
          cy="8"
          r="6"
          fill="none"
          stroke="var(--rl-brand-primary)"
          strokeWidth="2.4"
          strokeLinecap="round"
        />
      </svg>
    </span>
  );
}

/**
 * Card readout for one probe result: a traffic-light latency when TCP passed,
 * otherwise a red short reason. Hovering reveals the full structured result.
 */
export function ProbeResultBadge({ result, loading, endpointName }: {
  result?: ProbeResultLike; loading?: boolean; endpointName?: string;
}) {
  if (loading) {
    return <span className="latency muted probe-loading"><ProbeSpinner /></span>;
  }
  const view = latencyDisplay(result);
  if (!result || !result.tcpState || result.tcpState === 'not_tested') {
    return <span className={'latency probe-result ' + view.tone}>{view.text}</span>;
  }
  const lines = [
    t('probe.detail.tcp', { value: probeStateLabel(result.tcpState) }),
    t('probe.detail.udp', { value: probeStateLabel(result.udpState ?? 'not_tested') }),
    result.tcpState === 'pass' && result.latencyMs != null ? t('probe.detail.latency', { value: Math.round(result.latencyMs) }) : '',
    result.exitIp ? t('probe.detail.exitIp', { value: result.exitIp }) : '',
    result.geo ? t('probe.detail.geo', { value: result.geo }) : '',
    endpointName ? t('probe.detail.endpoint', { value: endpointName }) : '',
    result.checkedAt ? t('probe.detail.checkedAt', { value: new Date(result.checkedAt).toLocaleString() }) : '',
    result.reason ? t('probe.detail.reason', { value: diagnosticLabel(result.reason) }) : '',
  ].filter(Boolean);
  return (
    <Tooltip title={<div className="probe-detail">{lines.map((line) => <div key={line}>{line}</div>)}</div>}>
      <span className={'latency probe-result ' + view.tone} tabIndex={0}>{view.text}</span>
    </Tooltip>
  );
}
