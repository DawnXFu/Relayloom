import { useState } from 'react';
import { App } from 'antd';
import { t } from '../../shared/i18nCore';
import { PickerModal } from '../../ui/patterns';
import { Button, Notice } from '../../ui/primitives';

/** Read-only license viewer with a copy-to-clipboard action. */
export function LicenseModal({ text, close }: { text: string; close: () => void }) {
  const { message } = App.useApp();
  const [copied, setCopied] = useState<'ok' | 'failed'>();

  return (
    <PickerModal title={t('settings.about.license.title')} width={720} close={close}>
      <pre className="license-text">{text}</pre>
      <div className="license-actions">
        <Button
          size="sm"
          onClick={() => {
            void navigator.clipboard.writeText(text).then(
              () => { setCopied('ok'); void message.success(t('settings.about.license.copied')); },
              () => { setCopied('failed'); void message.error(t('settings.about.license.copyFailed')); },
            );
          }}
        >
          {t('settings.about.license.copy')}
        </Button>
        {copied === 'failed' && <Notice tone="error" title={t('settings.about.license.copyFailed')} />}
      </div>
    </PickerModal>
  );
}
