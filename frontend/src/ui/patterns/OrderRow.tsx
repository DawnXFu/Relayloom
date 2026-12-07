import type { ReactNode } from 'react';
import { Space } from 'antd';
import { ArrowDownOutlined, ArrowUpOutlined, CloseOutlined } from '@ant-design/icons';
import { t } from '../../shared/i18nCore';
import { IconButton } from '../primitives/IconButton';
import { moved } from './arrayOrder';

export { moved };

/** Compact move-up / move-down / remove controls for an ordered item. */
export function OrderControls({
  index,
  count,
  move,
  remove,
  disableMove,
  disableRemove,
}: {
  index: number;
  count: number;
  move: (to: number) => void;
  remove?: () => void;
  disableMove?: boolean;
  disableRemove?: boolean;
}) {
  return (
    <Space size={4}>
      <IconButton
        title={t('common.moveUp')}
        icon={<ArrowUpOutlined />}
        disabled={disableMove || index <= 0}
        onClick={() => move(index - 1)}
      />
      <IconButton
        title={t('common.moveDown')}
        icon={<ArrowDownOutlined />}
        disabled={disableMove || index >= count - 1}
        onClick={() => move(index + 1)}
      />
      {remove && (
        <IconButton
          title={t('common.remove')}
          icon={<CloseOutlined />}
          disabled={disableRemove}
          onClick={remove}
        />
      )}
    </Space>
  );
}

/**
 * Full ordered list row wrapping content + optional badge/meta + `OrderControls`.
 * Supports pinned rows (e.g. pinned final fallback) where move/remove are disabled or omitted.
 */
export function OrderRow({
  index,
  count,
  onMove,
  onRemove,
  pinned = false,
  readonly = false,
  disabled = false,
  leading,
  children,
  extraActions,
  className,
}: {
  index: number;
  count: number;
  onMove?: (to: number) => void;
  onRemove?: () => void;
  pinned?: boolean;
  readonly?: boolean;
  disabled?: boolean;
  leading?: ReactNode;
  children: ReactNode;
  extraActions?: ReactNode;
  className?: string;
}) {
  return (
    <div className={['rl-order-row', pinned ? 'rl-pinned' : '', className].filter(Boolean).join(' ')}>
      {leading != null && <div className="rl-order-leading">{leading}</div>}
      <div className="rl-order-content">{children}</div>
      <div className="rl-order-actions">
        {extraActions}
        {!readonly && !pinned && onMove && (
          <OrderControls
            index={index}
            count={count}
            move={onMove}
            remove={onRemove}
            disableMove={disabled}
            disableRemove={disabled}
          />
        )}
      </div>
    </div>
  );
}
