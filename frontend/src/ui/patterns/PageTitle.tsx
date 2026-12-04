import type { ReactNode } from 'react';
import { Button } from 'antd';
import { ArrowLeftOutlined } from '@ant-design/icons';

export type PageBackAction = {
  label: string;
  onClick: () => void;
};

export function PageTitle({
  title,
  description,
  status,
  back,
  actions,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  status?: ReactNode;
  back?: PageBackAction;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <header className={['page-header', 'rl-page-title', className].filter(Boolean).join(' ')}>
      <div className="rl-page-title-main">
        {back && (
          <div className="rl-page-back">
            <Button
              type="text"
              size="small"
              icon={<ArrowLeftOutlined />}
              className="rl-back-btn"
              onClick={back.onClick}
            >
              {back.label}
            </Button>
          </div>
        )}
        <div className="rl-page-heading-row">
          <h1>{title}</h1>
          {status != null && <span className="rl-page-status">{status}</span>}
        </div>
        {description != null && <p className="rl-page-desc">{description}</p>}
      </div>
      {actions != null && <div className="page-actions rl-page-actions">{actions}</div>}
    </header>
  );
}
