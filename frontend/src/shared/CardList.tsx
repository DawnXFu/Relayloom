import type { ReactNode } from 'react';
import { Button, Tooltip } from 'antd';
import { DownOutlined, UpOutlined } from '@ant-design/icons';
import { diagnosticLabel, latencyDisplay } from './presentation';
import type { ProbeResultLike } from './presentation';
import { t } from './i18nCore';

/** Compact icon-only action button. Stops click propagation so it never toggles the card. */
export function IconAction({ title, icon, onClick, danger, disabled, loading }: {
  title: string; icon: ReactNode; onClick: () => void; danger?: boolean; disabled?: boolean; loading?: boolean;
}) {
  return <Tooltip title={title} placement="top" mouseEnterDelay={0.2}>
    <Button type={danger ? 'text' : 'text'} size="small" danger={danger} disabled={disabled} loading={loading}
      aria-label={title} icon={icon}
      onClick={(event) => { event.stopPropagation(); onClick(); }} />
  </Tooltip>;
}

export type PillTone = 'accent' | 'muted' | 'success' | 'warn' | 'danger';

/** Small outlined pill used for protocol/type/format chips. */
export function Pill({ children, tone }: { children: ReactNode; tone?: PillTone }) {
  return <span className={'pill' + (tone ? ' ' + tone : '')}>{children}</span>;
}

const statusTones: Record<string, PillTone | undefined> = {
  success: 'success', warning: 'warn', error: 'danger', processing: 'accent',
};

/** A pill derived from an AntD tag colour, for diagnostic/subject states. */
export function StatusPill({ text, color }: { text: string; color?: string }) {
  return <Pill tone={color ? statusTones[color] : undefined}>{text}</Pill>;
}

/** The blue circular count pill, styled after Clash Verge's group counters. */
export function CountPill({ value, title }: { value: number; title?: string }) {
  const pill = <span className="count-pill">{value}</span>;
  return title ? <Tooltip title={title}>{pill}</Tooltip> : pill;
}

export function EntityCard({ title, status, meta, actions, count, countTitle, expanded, onToggle, onOpen, children }: {
  /** Bold 15px card title. */
  title: ReactNode;
  /** Optional status chip rendered on the title line. */
  status?: ReactNode;
  /** Muted 12px metadata summary rendered on the second line. */
  meta?: ReactNode;
  /** Right-side compact icon buttons. */
  actions?: ReactNode;
  /** Optional blue circular count pill. */
  count?: number;
  /** Tooltip for the count pill; defaults to a generic label. */
  countTitle?: string;
  /** When set together with onToggle, renders a chevron and the body slot when true. */
  expanded?: boolean;
  onToggle?: () => void;
  /** Makes the header row clickable (e.g. open a detail view). */
  onOpen?: () => void;
  children?: ReactNode;
}) {
  const toggle = onToggle ?? onOpen;
  const clickable = Boolean(toggle);
  const headClick = () => { if (toggle) toggle(); };
  return <div className={'entity-card' + (expanded ? ' expanded' : '')}>
    <div className={'entity-card-head' + (clickable ? ' clickable' : '')}
      role={clickable ? 'button' : undefined} tabIndex={clickable ? 0 : undefined}
      onClick={clickable ? headClick : undefined}
      // Keep mouse clicks from parking focus on the header, which otherwise
      // leaves a stale focus ring behind after a child modal closes.
      onMouseDown={clickable ? (event) => {
        if (event.target === event.currentTarget) event.preventDefault();
      } : undefined}
      onKeyDown={clickable ? (event) => {
        if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); headClick(); }
      } : undefined}>
      <div className="entity-card-main">
        <div className="entity-card-line1">
          <span className="entity-card-title">{title}</span>
          {status}
        </div>
        {meta != null && <div className="entity-card-line2">{meta}</div>}
      </div>
      <div className="entity-card-side" onClick={(event) => event.stopPropagation()}>
        {actions}
        {typeof count === 'number' && <CountPill value={count} title={countTitle ?? t('common.quantity')} />}
        {onToggle && <Tooltip title={expanded ? t('common.collapse') : t('common.expand')}>
          <Button type="text" size="small" aria-label={expanded ? t('common.collapse') : t('common.expand')}
            icon={expanded ? <UpOutlined /> : <DownOutlined />} onClick={onToggle} />
        </Tooltip>}
      </div>
    </div>
    {expanded && children != null && <div className="entity-card-body">{children}</div>}
  </div>;
}

/** Responsive three-column mini-card grid. */
export function MiniNodeGrid({ children }: { children: ReactNode }) {
  return <div className="mini-grid">{children}</div>;
}

export function MiniItemCard({ title, pills, right, actions, onClick, highlight }: {
  title: string;
  pills?: ReactNode;
  /** Right-side content, usually a latency number or muted icon. */
  right?: ReactNode;
  /** Hover/always-visible action icons. */
  actions?: ReactNode;
  onClick?: () => void;
  /** Emphasises the card (e.g. the fixed outbound of a group). */
  highlight?: boolean;
}) {
  return <div className={'mini-item' + (onClick ? ' clickable' : '') + (highlight ? ' highlight' : '')}
    role={onClick ? 'button' : undefined} tabIndex={onClick ? 0 : undefined}
    onClick={onClick}
    onKeyDown={onClick ? (event) => {
      if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); onClick(); }
    } : undefined}>
    <div className="mini-item-main">
      <Tooltip title={title}><span className="mini-item-name">{title}</span></Tooltip>
      {pills != null && <div className="mini-item-pills">{pills}</div>}
    </div>
    <div className="mini-item-side" onClick={(event) => event.stopPropagation()}>
      {right}
      {actions}
    </div>
  </div>;
}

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
  return <span className="probe-spinner" role="status" aria-label={t('probe.testing')}>
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" focusable="false">
      <circle cx="8" cy="8" r="6" fill="none" stroke="#e5eaf0" strokeWidth="2.4" />
      <circle className="probe-arc" cx="8" cy="8" r="6" fill="none" stroke="#216fae" strokeWidth="2.4"
        strokeLinecap="round" />
    </svg>
  </span>;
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
  return <Tooltip title={<div className="probe-detail">{lines.map((line) => <div key={line}>{line}</div>)}</div>}>
    <span className={'latency probe-result ' + view.tone} tabIndex={0}>{view.text}</span>
  </Tooltip>;
}
