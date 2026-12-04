import { useState } from 'react';
import type { ReactNode } from 'react';
import { Modal } from 'antd';
import { t } from '../../shared/i18nCore';
import { useFormatError, useUIDraftGuard, useUIGuard } from '../foundation/uiContext';
import { Notice } from '../primitives/Notice';

export function DetailModal<T>({
  title,
  initial,
  save,
  close,
  okText = t('common.save'),
  width = 920,
  children,
}: {
  title: string;
  initial: T;
  save: (value: T) => Promise<void>;
  close: () => void;
  okText?: string;
  width?: number;
  children: (value: T, update: (value: T) => void) => ReactNode;
}) {
  const formatError = useFormatError();
  const guard = useUIGuard();
  const [value, setValue] = useState(initial);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);

  const dirty = JSON.stringify(initial) !== JSON.stringify(value);

  async function commit() {
    if (busy) return false;
    setError(undefined);
    setBusy(true);
    try {
      await save(value);
      close();
      return true;
    } catch (err) {
      setError(err);
      return false;
    } finally {
      setBusy(false);
    }
  }

  useUIDraftGuard(dirty, commit, close);
  const formattedError = error != null ? formatError(error) : undefined;

  return (
    <Modal
      title={title}
      open
      centered
      width={width}
      okText={okText}
      cancelText={t('common.cancel')}
      confirmLoading={busy}
      mask={{ closable: false }}
      onOk={() => void commit()}
      onCancel={() => { if (!busy) guard(close); }}
      styles={{ body: { maxHeight: 'min(64vh, 640px)', overflowY: 'auto', paddingInlineEnd: 6 } }}
    >
      <div className="editor-grid">
        {formattedError && (
          <Notice tone="error" title={formattedError.title} description={formattedError.description} />
        )}
        {children(value, setValue)}
      </div>
    </Modal>
  );
}
