import React, { useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { Button } from 'antd';
import { CloseOutlined } from '@ant-design/icons';

export const ContextDrawer: React.FC<{
  open: boolean;
  title: string;
  onClose: () => void;
  footer?: React.ReactNode;
  children: React.ReactNode;
}> = ({ open, title, onClose, footer, children }) => {
  const closeBtnRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    const prevFocus = document.activeElement as HTMLElement | null;
    const timer = setTimeout(() => {
      closeBtnRef.current?.focus();
    }, 20);

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);

    return () => {
      clearTimeout(timer);
      window.removeEventListener('keydown', onKeyDown);
      if (prevFocus && typeof prevFocus.focus === 'function') {
        prevFocus.focus({ preventScroll: true });
      }
    };
  }, [open, onClose]);

  if (!open) return null;

  const content = (
    <>
      <div className="rl-drawer-scrim" onClick={onClose} aria-hidden="true" />
      <aside className="rl-drawer" role="dialog" aria-modal="false" aria-label={title}>
        <div className="rl-drawer-head">
          <h2>{title}</h2>
          <Button
            ref={closeBtnRef}
            type="text"
            size="small"
            icon={<CloseOutlined />}
            aria-label="关闭面板"
            onClick={onClose}
          />
        </div>
        <div className="rl-drawer-body">{children}</div>
        {footer && <div className="rl-drawer-foot">{footer}</div>}
      </aside>
    </>
  );

  return typeof document !== 'undefined' ? createPortal(content, document.body) : content;
};
