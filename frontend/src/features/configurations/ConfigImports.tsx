import { useState } from 'react';
import { Alert, Button, Input, Modal, Radio, Space } from 'antd';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, fieldIssueText, read, ServiceError } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { DetailModal, Field } from '../../shared/workbench';

export function ConfigurationImportModal({ close, onImported }: {
  close: () => void;
  onImported: (config: Configuration, summary: string, issues: string[]) => void;
}) {
  const [mode, setMode] = useState<'file' | 'url'>('file');
  const [name, setName] = useState('');
  const [fileHandle, setFileHandle] = useState('');
  const [url, setUrl] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  async function run(operation: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try { await operation(); } catch (err) { setError(err); } finally { setBusy(false); }
  }

  return <Modal open centered title={t('cfg.import.title')} onCancel={() => !busy && close()}
    cancelText={t('common.cancel')} okText={t('cfg.import.submit')} confirmLoading={busy} mask={{ closable: false }}
    okButtonProps={{ disabled: !name.trim() || !(mode === 'file' ? fileHandle : url.trim()) }}
    onOk={() => void run(async () => {
      const result = await read(ConfigService.ImportConfiguration({ name: name.trim(),
        ...(mode === 'file' ? { fileHandle } : { url: url.trim() }) }));
      onImported(result.configuration, t('cfg.import.summary', { sources: result.sourceCount, nodes: result.nodeCount }),
        (result.issues ?? []).map((issue) => `${issue.path} · ${fieldIssueText(issue)}`));
    })}>
    <div className="editor-grid">
      {error != null && <Alert showIcon type="error" title={failureMessage(error)}
        description={error instanceof ServiceError && error.problem?.fieldIssues?.map((issue) => `${issue.path} · ${fieldIssueText(issue)}`).join(t('workbench.fieldIssueSeparator'))} />}
      <Radio.Group value={mode} onChange={(event) => { setMode(event.target.value); setError(undefined); }}>
        <Radio value="file">{t('cfg.import.file')}</Radio>
        <Radio value="url">{t('cfg.import.url')}</Radio>
      </Radio.Group>
      <Field label={t('cfg.config.field.displayName')}><Input autoFocus value={name} onChange={(event) => setName(event.target.value)} /></Field>
      {mode === 'file' ? <Space wrap>
        <Button disabled={busy} onClick={() => void run(async () => {
          const selected = await read(ConfigService.PickConfigurationFile());
          if (!selected.cancelled && selected.handle) setFileHandle(selected.handle);
        })}>{t('cfg.import.chooseFile')}</Button>
        {fileHandle && <span>{t('common.chosen')}</span>}
      </Space> : <Field label={t('cfg.import.url')}>
        <Input.Password value={url} autoComplete="off" spellCheck={false} onChange={(event) => setUrl(event.target.value)} />
      </Field>}
    </div>
  </Modal>;
}

export function OwnedResourceImportModal({ config, kind, close, onSaved }: {
  config: Configuration;
  kind: 'source' | 'rule_set';
  close: () => void;
  onSaved: () => Promise<void>;
}) {
  return <DetailModal title={t(kind === 'source' ? 'cfg.owned.importSource' : 'cfg.owned.importRules')}
    initial={{ name: '', mode: 'text', text: '', url: '' }} okText={t('cfg.import.submit')} close={close}
    save={async ({ name, mode, url, text }) => {
      const request = { configId: config.id, expectedRevision: config.revision, name: name.trim(),
        ...(mode === 'url' ? { url: url.trim() } : { text }) };
      await read(kind === 'source' ? ConfigService.ImportNodeLinks(request) : ConfigService.ImportRuleSet(request));
      await onSaved();
    }}>
    {(value, set) => <>
      {kind === 'source' && <Radio.Group value={value.mode} onChange={(event) => set({ ...value, mode: event.target.value })}>
        <Radio value="text">{t('cfg.owned.nodeLinks')}</Radio>
        <Radio value="url">{t('cfg.owned.providerUrl')}</Radio>
      </Radio.Group>}
      <Field label={t('cfg.config.field.displayName')}><Input autoFocus value={value.name} onChange={(event) => set({ ...value, name: event.target.value })} /></Field>
      {value.mode === 'url' ? <Field label={t('cfg.owned.providerUrl')}>
        <Input.Password value={value.url} autoComplete="off" spellCheck={false} onChange={(event) => set({ ...value, url: event.target.value })} />
      </Field> : <Field label={t(kind === 'source' ? 'cfg.owned.nodeLinks' : 'cfg.owned.rulesText')}>
        <Input.TextArea value={value.text} spellCheck={false} autoSize={{ minRows: 7, maxRows: 14 }}
          onChange={(event) => set({ ...value, text: event.target.value })} />
      </Field>}
    </>}
  </DetailModal>;
}
