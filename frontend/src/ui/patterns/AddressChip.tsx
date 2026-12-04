import { useState } from 'react';
import { App } from 'antd';
import { CheckOutlined, CopyOutlined, EyeInvisibleOutlined, EyeOutlined } from '@ant-design/icons';
import { t } from '../../shared/i18nCore';
import { IconButton } from '../primitives/IconButton';
import { maskAddress } from './addressMask';

export { maskAddress };

/**
 * Displays a sensitive delivery/subscription address in masked form by default,
 * with explicit reveal/hide toggle and clipboard copy.
 */
export function AddressChip({
  value,
  maskedValue,
  defaultRevealed = false,
  onCopy,
  className,
}: {
  value: string;
  maskedValue?: string;
  defaultRevealed?: boolean;
  onCopy?: (value: string) => void;
  className?: string;
}) {
  const { message } = App.useApp();
  const [revealed, setRevealed] = useState(defaultRevealed);
  const [copied, setCopied] = useState(false);

  const displayed = revealed ? value : (maskedValue ?? maskAddress(value));

  async function handleCopy() {
    if (!value) return;
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      onCopy?.(value);
      void message.success(t('ui.address.copied'));
      setTimeout(() => setCopied(false), 1600);
    } catch {
      void message.error(t('ui.address.copyFailed'));
    }
  }

  return (
    <div className={['rl-address-chip', revealed ? 'rl-revealed' : '', className].filter(Boolean).join(' ')}>
      <code
        className="rl-address-text sensitive-address"
        aria-label={revealed ? value : t('ui.address.maskedLabel')}
      >
        {displayed}
      </code>
      <span className="rl-address-actions">
        <IconButton
          title={revealed ? t('ui.address.hide') : t('ui.address.reveal')}
          icon={revealed ? <EyeInvisibleOutlined /> : <EyeOutlined />}
          onClick={() => setRevealed((prev) => !prev)}
        />
        <IconButton
          title={copied ? t('ui.address.copied') : t('ui.address.copy')}
          icon={copied ? <CheckOutlined /> : <CopyOutlined />}
          onClick={() => { void handleCopy(); }}
        />
      </span>
    </div>
  );
}
