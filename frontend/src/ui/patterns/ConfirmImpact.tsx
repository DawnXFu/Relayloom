import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Modal, Space } from 'antd';
import { ExclamationCircleFilled } from '@ant-design/icons';
import { t } from '../../shared/i18nCore';
import { useFormatError } from '../foundation/uiContext';
import { Notice } from '../primitives/Notice';

export type ConfirmImpactGroup = {
  label: string;
  items: string[];
};

export type ConfirmImpactCard = {
  title: string;
  subject?: ReactNode;
  description?: ReactNode;
  detail?: ReactNode;
  impacts?: ConfirmImpactGroup[];
  confirmText?: string;
  tone?: 'danger' | 'warning';
  onConfirm: () => Promise<void>;
};

export type ConfirmCard = ConfirmImpactCard;

/**
 * Centered impact-confirmation modal for destructive or irreversible operations.
 * Guards against double submission and formats errors via `UIErrorFormatterContext`.
 */
export function ConfirmImpactModal({
  card,
  close,
}: {
  card?: ConfirmImpactCard;
  close: () => void;
}) {
  const formatError = useFormatError();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  useEffect(() => {
    setError(undefined);
  }, [card]);

  async function confirm() {
    if (!card || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      await card.onConfirm();
      close();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  const tone = card?.tone ?? 'danger';
  const formattedError = error != null ? formatError(error) : undefined;

  return (
    <Modal
      open={Boolean(card)}
      centered
      width={460}
      destroyOnHidden
      keyboard={!busy}
      mask={{ closable: false }}
      onCancel={() => { if (!busy) close(); }}
      title={
        <span className="confirm-title rl-confirm-title">
          <ExclamationCircleFilled className={`confirm-icon ${tone}`} />
          {card?.title}
        </span>
      }
      footer={
        <Space>
          <Button disabled={busy} onClick={close}>{t('common.cancel')}</Button>
          <Button
            danger={tone === 'danger'}
            type="primary"
            loading={busy}
            onClick={() => void confirm()}
          >
            {card?.confirmText ?? (tone === 'danger' ? t('common.confirmDelete') : t('common.confirm'))}
          </Button>
        </Space>
      }
    >
      <div className="confirm-card rl-confirm-card">
        {formattedError && (
          <Notice tone="error" title={formattedError.title} description={formattedError.description} />
        )}
        {card?.subject != null && <div className="confirm-subject rl-confirm-subject">{card.subject}</div>}
        {card?.description != null && <div className="confirm-desc rl-confirm-desc">{card.description}</div>}
        {card?.impacts && card.impacts.length > 0 && (
          <div className="confirm-detail rl-confirm-impacts">
            {card.impacts.map((group) => (
              <div key={group.label} className="rl-confirm-impact-group">
                <strong>{group.label}</strong>
                {group.items.length > 0 && (
                  <ul>
                    {group.items.map((item, idx) => <li key={`${group.label}-${idx}`}>{item}</li>)}
                  </ul>
                )}
              </div>
            ))}
          </div>
        )}
        {card?.detail != null && <div className="confirm-detail rl-confirm-detail">{card.detail}</div>}
      </div>
    </Modal>
  );
}
