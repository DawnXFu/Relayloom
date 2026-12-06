import type { ReactNode } from 'react';
import { Button, Tooltip } from 'antd';
import { DownOutlined, UpOutlined } from '@ant-design/icons';
import { t } from '../../shared/i18nCore';
import { CountPill } from '../primitives/Badge';

/**
 * Pure object card container with optional header click/expand, count badge,
 * status line, right-side actions, and optional bottom footer slot (e.g. ResourceLink).
 * Mouse clicks never leave a stale focus ring on the header.
 */
export function ObjectCard({
  leading,
  title,
  status,
  meta,
  actions,
  count,
  countTitle,
  expanded,
  onToggle,
  onOpen,
  footer,
  selected,
  stretch,
  className,
  children,
}: {
  leading?: ReactNode;
  title: ReactNode;
  status?: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  count?: number;
  countTitle?: string;
  expanded?: boolean;
  onToggle?: () => void;
  onOpen?: () => void;
  footer?: ReactNode;
  selected?: boolean;
  stretch?: boolean;
  className?: string;
  children?: ReactNode;
}) {
  const toggle = onToggle ?? onOpen;
  const clickable = Boolean(toggle);
  const headClick = () => {
    if (toggle) toggle();
  };

  return (
    <article
      className={[
        'entity-card',
        'rl-object-card',
        expanded ? 'expanded rl-expanded' : '',
        selected ? 'rl-selected' : '',
        stretch ? 'rl-stretch' : '',
        className,
      ].filter(Boolean).join(' ')}
    >
      <div
        className={['entity-card-head', 'rl-object-card-head', clickable ? 'clickable' : ''].filter(Boolean).join(' ')}
        role={clickable ? 'button' : undefined}
        tabIndex={clickable ? 0 : undefined}
        aria-expanded={onToggle ? Boolean(expanded) : undefined}
        onClick={clickable ? headClick : undefined}
        onMouseDown={clickable ? (event) => {
          if (event.target === event.currentTarget) event.preventDefault();
        } : undefined}
        onKeyDown={clickable ? (event) => {
          if (event.key === 'Enter' || event.key === ' ') {
            event.preventDefault();
            headClick();
          }
        } : undefined}
      >
        {leading}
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
          {onToggle && (
            <Tooltip title={expanded ? t('common.collapse') : t('common.expand')}>
              <Button
                type="text"
                size="small"
                aria-label={expanded ? t('common.collapse') : t('common.expand')}
                icon={expanded ? <UpOutlined /> : <DownOutlined />}
                onClick={onToggle}
              />
            </Tooltip>
          )}
        </div>
      </div>
      {(expanded || (onToggle == null && children != null)) && children != null && (
        <div className="entity-card-body rl-object-card-body">{children}</div>
      )}
      {footer != null && <div className="rl-object-card-footer">{footer}</div>}
    </article>
  );
}

/** Responsive multi-column grid for compact object cards. */
export function ObjectGrid({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={['mini-grid', 'rl-object-grid', className].filter(Boolean).join(' ')}>{children}</div>;
}

/** Compact sub-card for dense grids (nodes, group members, etc.). */
export function CompactObjectCard({
  title,
  pills,
  right,
  actions,
  onClick,
  highlight,
  className,
}: {
  title: string;
  pills?: ReactNode;
  right?: ReactNode;
  actions?: ReactNode;
  onClick?: () => void;
  highlight?: boolean;
  className?: string;
}) {
  return (
    <div
      className={['mini-item', 'rl-compact-card', onClick ? 'clickable' : '', highlight ? 'highlight' : '', className].filter(Boolean).join(' ')}
      role={onClick ? 'button' : undefined}
      tabIndex={onClick ? 0 : undefined}
      onClick={onClick}
      onKeyDown={onClick ? (event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          onClick();
        }
      } : undefined}
    >
      <div className="mini-item-main">
        <span className="mini-item-name" title={title}>{title}</span>
        {pills != null && <div className="mini-item-pills">{pills}</div>}
      </div>
      <div className="mini-item-side" onClick={(event) => event.stopPropagation()}>
        {right}
        {actions}
      </div>
    </div>
  );
}
