import React from 'react';
import { Modal, Typography } from 'antd';

export const DetailModal: React.FC<{
  open: boolean;
  title: string;
  subtitle?: string;
  width?: number;
  onClose: () => void;
  children: React.ReactNode;
}> = ({ open, title, subtitle, width = 920, onClose, children }) => {
  return (
    <Modal
      open={open}
      onCancel={onClose}
      footer={null}
      centered
      width={`min(${width}px, calc(100vw - 32px))`}
      mask={{ closable: false }}
      styles={{
        body: {
          maxHeight: 'calc(100vh - 150px)',
          overflowY: 'auto',
          paddingTop: 12,
        },
      }}
      title={
        <div>
          <div style={{ fontSize: 17, fontWeight: 600, color: 'var(--text-primary)' }}>
            {title}
          </div>
          {subtitle && (
            <Typography.Text type="secondary" style={{ fontSize: 12, fontWeight: 400 }}>
              {subtitle}
            </Typography.Text>
          )}
        </div>
      }
    >
      {children}
    </Modal>
  );
};
