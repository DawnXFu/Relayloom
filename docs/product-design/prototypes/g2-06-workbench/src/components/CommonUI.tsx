import React from 'react';
import { Button, Tag, Typography } from 'antd';
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  ExclamationCircleOutlined,
  MinusCircleOutlined,
  SyncOutlined,
} from '@ant-design/icons';

export type StatusTone = 'ok' | 'warn' | 'err' | 'neutral' | 'info';

export const StatusBadge: React.FC<{
  tone: StatusTone;
  label: string;
  showIcon?: boolean;
}> = ({ tone, label, showIcon = false }) => {
  const renderIcon = () => {
    if (!showIcon) return <span className="rl-status-dot" aria-hidden="true" />;
    if (tone === 'ok') return <CheckCircleOutlined aria-hidden="true" />;
    if (tone === 'warn') return <ExclamationCircleOutlined aria-hidden="true" />;
    if (tone === 'err') return <CloseCircleOutlined aria-hidden="true" />;
    if (tone === 'info') return <SyncOutlined spin aria-hidden="true" />;
    return <MinusCircleOutlined aria-hidden="true" />;
  };

  return (
    <span className={`rl-status ${tone}`}>
      {renderIcon()}
      <span>{label}</span>
    </span>
  );
};

export const NoticeBanner: React.FC<{
  tone?: 'info' | 'warn' | 'err';
  title: string;
  description?: string;
  action?: React.ReactNode;
}> = ({ tone = 'info', title, description, action }) => {
  const cls = tone === 'warn' ? 'rl-notice warn' : tone === 'err' ? 'rl-notice err' : 'rl-notice';
  return (
    <div className={cls} role={tone === 'err' ? 'alert' : 'status'}>
      <div style={{ minWidth: 0, flex: 1 }}>
        <strong style={{ fontSize: 13 }}>{title}</strong>
        {description && <div className="rl-notice-desc">{description}</div>}
      </div>
      {action && <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>{action}</div>}
    </div>
  );
};

export const PageHeader: React.FC<{
  title: string;
  description?: string;
  actions?: React.ReactNode;
}> = ({ title, description, actions }) => (
  <div className="rl-page-header">
    <div style={{ minWidth: 0, flex: '1 1 280px' }}>
      <h1 className="rl-page-title">{title}</h1>
      {description && <p className="rl-page-desc">{description}</p>}
    </div>
    {actions && (
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        {actions}
      </div>
    )}
  </div>
);

export const SaveBar: React.FC<{
  dirty: boolean;
  statusText?: string;
  saving?: boolean;
  saveLabel?: string;
  cancelLabel?: string;
  errorText?: string;
  onSave: () => void;
  onCancel: () => void;
}> = ({
  dirty,
  statusText,
  saving = false,
  saveLabel = '保存修改',
  cancelLabel = '取消',
  errorText,
  onSave,
  onCancel,
}) => {
  return (
    <div className="rl-savebar" role="region" aria-label="编辑保存操作栏">
      <div style={{ display: 'flex', alignItems: 'center', gap: 12, flexWrap: 'wrap' }}>
        <StatusBadge
          tone={errorText ? 'err' : dirty ? 'warn' : 'ok'}
          label={errorText ? errorText : statusText || (dirty ? '编辑中 · 未保存修改' : '定义已保存')}
        />
      </div>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <Button onClick={onCancel} disabled={saving}>
          {cancelLabel}
        </Button>
        <Button type="primary" onClick={onSave} loading={saving}>
          {saveLabel}
        </Button>
      </div>
    </div>
  );
};

export const ObjCell: React.FC<{
  title: string;
  subtitle?: string;
  icon?: React.ReactNode;
}> = ({ title, subtitle, icon }) => (
  <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
    {icon && (
      <span
        aria-hidden="true"
        style={{
          display: 'grid',
          placeItems: 'center',
          width: 32,
          height: 32,
          borderRadius: 6,
          flex: 'none',
          background: 'var(--brand-selected)',
          color: 'var(--brand-primary)',
          fontSize: 16,
        }}
      >
        {icon}
      </span>
    )}
    <div style={{ minWidth: 0 }}>
      <Typography.Text strong style={{ display: 'block', wordBreak: 'break-word' }}>
        {title}
      </Typography.Text>
      {subtitle && (
        <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
          {subtitle}
        </Typography.Text>
      )}
    </div>
  </div>
);

export const KvGrid: React.FC<{
  items: { label: string; value: React.ReactNode }[];
}> = ({ items }) => (
  <dl className="rl-kv">
    {items.map((item) => (
      <React.Fragment key={item.label}>
        <dt>{item.label}</dt>
        <dd>{item.value}</dd>
      </React.Fragment>
    ))}
  </dl>
);

export const OwnershipTag: React.FC<{ ownership: 'public' | 'private' }> = ({ ownership }) =>
  ownership === 'public' ? (
    <Tag style={{ marginInlineEnd: 0 }}>公共</Tag>
  ) : (
    <Tag color="blue" style={{ marginInlineEnd: 0 }}>
      私有
    </Tag>
  );
