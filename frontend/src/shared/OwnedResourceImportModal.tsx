import { Button, Input, Radio, Space } from 'antd';
import { ConfigService } from '../bindings/relayloom/internal/desktop';
import type { Configuration } from '../bindings/relayloom/internal/domain/resources/models';
import { read } from './api';
import { t } from './i18nCore';
import { DetailModal } from '../ui/patterns';
import { Field, Notice } from '../ui/primitives';

export function OwnedResourceImportModal({ config, kind, close, onSaved }: {
  config: Configuration;
  kind: 'source' | 'rule_set';
  close: () => void;
  onSaved: () => Promise<void>;
}) {
  return (
    <DetailModal
      title={t(kind === 'source' ? 'cfg.owned.importSource' : 'cfg.owned.importRules')}
      initial={{ name: '', mode: 'text', text: '', url: '' }}
      okText={t('cfg.import.submit')}
      close={close}
      save={async ({ name, mode, url, text }) => {
        const request = {
          configId: config.id,
          expectedRevision: config.revision,
          name: name.trim(),
          ...(mode === 'url' ? { url: url.trim() } : { text }),
        };
        await read(kind === 'source'
          ? ConfigService.ImportNodeLinks(request)
          : ConfigService.ImportRuleSet(request));
        await onSaved();
      }}
    >
      {(value, set) => (
        <>
          {kind === 'source' && (
            <Radio.Group value={value.mode} onChange={(event) => set({ ...value, mode: event.target.value })}>
              <Radio value="text">{t('cfg.owned.nodeLinks')}</Radio>
              <Radio value="url">{t('cfg.owned.providerUrl')}</Radio>
            </Radio.Group>
          )}
          <Field label={t('cfg.config.field.displayName')}>
            <Input autoFocus value={value.name} onChange={(event) => set({ ...value, name: event.target.value })} />
          </Field>
          {value.mode === 'url' ? (
            <Field label={t('cfg.owned.providerUrl')}>
              <Input.Password
                value={value.url}
                autoComplete="off"
                spellCheck={false}
                onChange={(event) => set({ ...value, url: event.target.value })}
              />
            </Field>
          ) : (
            <Field label={t(kind === 'source' ? 'cfg.owned.nodeLinks' : 'cfg.owned.rulesText')}>
              <Input.TextArea
                value={value.text}
                spellCheck={false}
                autoSize={{ minRows: 7, maxRows: 14 }}
                onChange={(event) => set({ ...value, text: event.target.value })}
              />
            </Field>
          )}
        </>
      )}
    </DetailModal>
  );
}
