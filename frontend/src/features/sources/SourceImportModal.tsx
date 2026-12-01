import { useState } from 'react';
import { Alert, Button, Input, Modal, Segmented, Space } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { ImportPreview } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { diagnosticLabel } from '../../shared/presentation';
import { Field, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';

const kinds = { url: 'src.import.kind.url', file: 'src.import.kind.file', text: 'src.import.kind.text' } as const;
type Kind = keyof typeof kinds;

export function SourceImportModal({ close, onImported }: { close: () => void; onImported: (issues: number) => void }) {
  const wb = useWorkbench();
  const client = useQueryClient();
  const action = useAction();
  const [name, setName] = useState('');
  const [kind, setKind] = useState<Kind>('url');
  const [input, setInput] = useState('');
  const [handle, setHandle] = useState('');
  const [preview, setPreview] = useState<ImportPreview>();
  const canImport = !action.busy && Boolean(name.trim()) && Boolean(kind === 'file' ? handle : input.trim());
  async function importNow() {
    const result = await read(SourceService.PreviewImport({ name, kind,
      url: kind === 'url' ? input : undefined, text: kind === 'text' ? input : undefined,
      inputHandle: kind === 'file' ? handle : undefined }));
    setHandle('');
    setPreview(result);
    if (!result.token) return false;
    await read(SourceService.CommitImport({ token: result.token }));
    await client.invalidateQueries({ queryKey: ['sources'] });
    onImported(result.issueCount ?? 0);
    close();
    return true;
  }
  useDraftGuard(Boolean(name || input || handle || preview), async () => {
    if (!canImport) return false;
    try { return await importNow(); } catch { return false; }
  }, close);
  return <Modal open centered title={t('src.import.open')} onCancel={() => wb.guard(close)} mask={{ closable: false }}
    footer={<Space>
      <Button onClick={() => wb.guard(close)}>{t('common.cancel')}</Button>
      <Button type="primary" loading={action.busy} disabled={!canImport}
        onClick={() => action.run(async () => { await importNow(); })}>{t('src.import.confirm')}</Button>
    </Space>}>
    <div className="editor-grid">
      {action.notice}
      <Field label={t('src.field.sourceName')}><Input value={name} onChange={(e) => { setName(e.target.value); setPreview(undefined); }} /></Field>
      <Segmented value={kind} options={(Object.keys(kinds) as Kind[]).map((value) => ({ value, label: t(kinds[value]) }))}
        onChange={(value) => { setKind(value); setInput(''); setHandle(''); setPreview(undefined); }} />
      {kind === 'url' && <Field label={t('src.field.subscriptionUrl')}><Input.Password value={input} onChange={(e) => { setInput(e.target.value); setPreview(undefined); }} /></Field>}
      {kind === 'text' && <Field label={t('src.field.nodeLinks')}><Input.TextArea rows={5} value={input} onChange={(e) => { setInput(e.target.value); setPreview(undefined); }} /></Field>}
      {kind === 'file' && <Button onClick={() => action.run(async () => {
        const result = await read(SourceService.PickImportFile());
        if (!result.cancelled) { setHandle(result.handle ?? ''); setPreview(undefined); }
      })}>{handle ? t('src.import.reselectFile') : t('src.import.chooseFile')}</Button>}
      {preview && <Alert type={preview.code || preview.issueCount ? 'warning' : 'info'}
        title={preview.code ? diagnosticLabel(preview.code) : [
          t('src.import.preview.complete', { count: preview.completeCount }),
          t('src.import.preview.issues', { count: preview.issueCount }),
          t('src.import.preview.other', { count: preview.otherCount }),
        ].join(' · ')} />}
    </div>
  </Modal>;
}
