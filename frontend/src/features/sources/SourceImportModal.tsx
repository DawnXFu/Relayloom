import { useState } from 'react';
import { Button, Input, Segmented, Space } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { SourceService } from '../../bindings/relayloom/internal/desktop';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { diagnosticLabel } from '../../shared/presentation';
import { queryScope } from '../../shared/queryKeys';
import { DetailModal } from '../../ui/patterns';
import { Field, Notice } from '../../ui/primitives';

const kinds = { url: 'src.import.kind.url', file: 'src.import.kind.file', text: 'src.import.kind.text' } as const;
type Kind = keyof typeof kinds;
type ImportDraft = { name: string; kind: Kind; input: string; handle: string };

export function SourceImportModal({ close, onImported }: { close: () => void; onImported: (issues: number) => void }) {
  const client = useQueryClient();
  return (
    <DetailModal<ImportDraft>
      title={t('src.import.open')}
      okText={t('src.import.confirm')}
      width={560}
      initial={{ name: '', kind: 'url', input: '', handle: '' }}
      close={close}
      save={async (draft) => {
        const result = await read(SourceService.PreviewImport({
          name: draft.name,
          kind: draft.kind,
          url: draft.kind === 'url' ? draft.input : undefined,
          text: draft.kind === 'text' ? draft.input : undefined,
          inputHandle: draft.kind === 'file' ? draft.handle : undefined,
        }));
        if (!result.token) {
          throw new Error(result.code ? diagnosticLabel(result.code) : t('src.import.previewFailed'));
        }
        await read(SourceService.CommitImport({ token: result.token }));
        await client.invalidateQueries({ queryKey: queryScope.sources });
        onImported(result.issueCount ?? 0);
      }}
    >
      {(value, update) => <ImportFields value={value} update={update} />}
    </DetailModal>
  );
}

function ImportFields({ value, update }: { value: ImportDraft; update: (next: ImportDraft) => void }) {
  const [picking, setPicking] = useState(false);
  const [error, setError] = useState<unknown>();

  async function pick() {
    if (picking) return;
    setPicking(true);
    setError(undefined);
    try {
      const result = await read(SourceService.PickImportFile());
      if (!result.cancelled) update({ ...value, handle: result.handle ?? '' });
    } catch (err) {
      setError(err);
    } finally {
      setPicking(false);
    }
  }

  return (
    <>
      {error != null && <Notice tone="error" title={t('src.import.pickFailed')} />}
      <Field label={t('src.field.sourceName')}>
        <Input value={value.name} onChange={(event) => update({ ...value, name: event.target.value })} />
      </Field>
      <Segmented
        value={value.kind}
        options={(Object.keys(kinds) as Kind[]).map((kind) => ({ value: kind, label: t(kinds[kind]) }))}
        onChange={(kind) => update({ ...value, kind: kind as Kind, input: '', handle: '' })}
      />
      {value.kind === 'url' && (
        <Field label={t('src.field.subscriptionUrl')}>
          <Input.Password
            value={value.input}
            onChange={(event) => update({ ...value, input: event.target.value })}
          />
        </Field>
      )}
      {value.kind === 'text' && (
        <Field label={t('src.field.nodeLinks')}>
          <Input.TextArea
            rows={5}
            value={value.input}
            onChange={(event) => update({ ...value, input: event.target.value })}
          />
        </Field>
      )}
      {value.kind === 'file' && (
        <Space wrap>
          <Button loading={picking} disabled={picking} onClick={() => void pick()}>
            {value.handle ? t('src.import.reselectFile') : t('src.import.chooseFile')}
          </Button>
        </Space>
      )}
    </>
  );
}
