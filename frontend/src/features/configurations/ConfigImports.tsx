import { useState } from 'react';
import { Button, Input, Radio, Space } from 'antd';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, fieldIssueText, read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { DetailModal } from '../../ui/patterns';
import { Field, Notice } from '../../ui/primitives';

type ImportDraft = { mode: 'file' | 'url'; name: string; fileHandle: string; url: string };

export function ConfigurationImportModal({ close, onImported }: {
  close: () => void;
  onImported: (config: Configuration, summary: string, issues: string[]) => void;
}) {
  return (
    <DetailModal<ImportDraft>
      title={t('cfg.import.title')}
      okText={t('cfg.import.submit')}
      width={560}
      initial={{ mode: 'file', name: '', fileHandle: '', url: '' }}
      close={close}
      save={async (draft) => {
        const result = await read(ConfigService.ImportConfiguration({
          name: draft.name.trim(),
          ...(draft.mode === 'file' ? { fileHandle: draft.fileHandle } : { url: draft.url.trim() }),
        }));
        onImported(
          result.configuration,
          t('cfg.import.summary', { sources: result.sourceCount, nodes: result.nodeCount }),
          (result.issues ?? []).map((issue) => `${issue.path} · ${fieldIssueText(issue)}`),
        );
      }}
    >
      {(value, update) => <ImportFields value={value} update={update} />}
    </DetailModal>
  );
}
function ImportFields({ value, update }: { value: ImportDraft; update: (next: ImportDraft) => void }) {
  const [error, setError] = useState<unknown>();
  const [picking, setPicking] = useState(false);

  async function pick() {
    if (picking) return;
    setPicking(true);
    setError(undefined);
    try {
      const selected = await read(ConfigService.PickConfigurationFile());
      if (!selected.cancelled && selected.handle) update({ ...value, fileHandle: selected.handle });
    } catch (err) {
      setError(err);
    } finally {
      setPicking(false);
    }
  }

  return (
    <>
      {error != null && <Notice tone="error" title={failureMessage(error)} />}
      <Radio.Group value={value.mode} onChange={(event) => update({ ...value, mode: event.target.value })}>
        <Radio value="file">{t('cfg.import.file')}</Radio>
        <Radio value="url">{t('cfg.import.url')}</Radio>
      </Radio.Group>
      <Field label={t('cfg.config.field.displayName')}>
        <Input autoFocus value={value.name} onChange={(event) => update({ ...value, name: event.target.value })} />
      </Field>
      {value.mode === 'file' ? (
        <Space wrap>
          <Button disabled={picking} loading={picking} onClick={() => void pick()}>
            {t('cfg.import.chooseFile')}
          </Button>
          {value.fileHandle && <span>{t('common.chosen')}</span>}
        </Space>
      ) : (
        <Field label={t('cfg.import.url')}>
          <Input.Password
            value={value.url}
            autoComplete="off"
            spellCheck={false}
            onChange={(event) => update({ ...value, url: event.target.value })}
          />
        </Field>
      )}
    </>
  );
}
