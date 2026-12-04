import type { ReactNode } from 'react';
import { Modal } from 'antd';
import { t } from '../../shared/i18nCore';
import { useUIGuard } from '../foundation/uiContext';

/**
 * Frame for picker flows (resource pickers, scope pickers). Unlike
 * `DetailModal` there is no draft to commit: the picker applies the choice
 * directly, so the modal only supplies the frame and the cancel path.
 */
export function PickerModal({
  title,
  close,
  width = 560,
  children,
}: {
  title: string;
  close: () => void;
  width?: number;
  children: ReactNode;
}) {
  const guard = useUIGuard();
  return (
    <Modal
      open
      centered
      width={width}
      title={title}
      footer={null}
      destroyOnHidden
      cancelText={t('common.cancel')}
      mask={{ closable: false }}
      onCancel={() => guard(close)}
      styles={{ body: { maxHeight: 'min(64vh, 640px)', overflowY: 'auto', paddingInlineEnd: 6 } }}
    >
      {children}
    </Modal>
  );
}
