import { useId, useState } from 'react';
import type { ReactNode } from 'react';
import { RightOutlined } from '@ant-design/icons';

export function Disclosure({
  title,
  meta,
  actions,
  defaultOpen = false,
  open: controlledOpen,
  onOpenChange,
  className,
  children,
}: {
  title: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
  children: ReactNode;
}) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const isOpen = controlledOpen ?? uncontrolledOpen;
  const contentId = useId();

  function toggle() {
    const next = !isOpen;
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  }

  return (
    <div className={['rl-disclosure', isOpen ? 'rl-open' : '', className].filter(Boolean).join(' ')}>
      <div className="rl-disclosure-head">
        <button
          type="button"
          className="rl-disclosure-trigger"
          aria-expanded={isOpen}
          aria-controls={contentId}
          onClick={toggle}
        >
          <RightOutlined className="rl-disclosure-chevron" aria-hidden="true" />
          <span className="rl-disclosure-title">{title}</span>
          {meta != null && <span className="rl-disclosure-meta">{meta}</span>}
        </button>
        {actions != null && <div className="rl-disclosure-actions">{actions}</div>}
      </div>
      {isOpen && (
        <div id={contentId} className="rl-disclosure-body">
          {children}
        </div>
      )}
    </div>
  );
}
