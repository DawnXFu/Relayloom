import type { ReactNode } from 'react';
import { Alert } from 'antd';

export type NoticeTone = 'info' | 'success' | 'warning' | 'error';

export function Notice({
  tone = 'info',
  title,
  description,
  closable,
  onClose,
  action,
  className,
}: {
  tone?: NoticeTone;
  title: ReactNode;
  description?: ReactNode;
  closable?: boolean;
  onClose?: () => void;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <Alert
      showIcon
      type={tone}
      title={title}
      description={description}
      closable={closable}
      onClose={onClose}
      action={action}
      className={['rl-notice', `rl-notice-${tone}`, className].filter(Boolean).join(' ')}
    />
  );
}
