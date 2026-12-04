import { useEffect, useState } from 'react';
import { Alert, Button, Input } from 'antd';
import { EditOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, ManualImportIssue, ManualImportResult, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { parseManualUrisJson, reorderItems, serializeManualUrisJson } from '../../shared/editorJson';
import { t } from '../../shared/i18nCore';
import { requireName } from '../../shared/presentation';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { SortableCardList, SplitEditorModal } from '../../shared/SplitEditor';
import { ConfirmImpactModal, DetailModal } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Field, IconButton, Pill } from '../../ui/primitives';
import { previewNodeRemoval } from './sourceImpact';

export function ManualEditor({ existing, sourceId, close }: {
  existing: DefinitionSummary; sourceId: string; close: () => void;
}) {
  const client = useQueryClient();
  return <DetailModal title={t('src.action.editNode')} initial={{ name: existing.name, uri: '' }} close={close} save={async (value) => {
    await read(SourceService.UpdateManualDefinition({
      ...value, definitionId: existing.id, expectedRevision: existing.revision, sourceId,
    }));
    await invalidateScopes(client, queryScope.sources, queryScope.configurations, queryScope.detection);
  }}>{(value, update) => <>
    <Field label={t('src.field.nodeName')}><Input value={value.name} onChange={(e) => update({ ...value, name: e.target.value })} /></Field>
    <Field label={t('src.field.newUri')}><Input.Password value={value.uri} placeholder={t('src.field.newUri.placeholder')}
      onChange={(e) => update({ ...value, uri: e.target.value })} /></Field>
  </>}</DetailModal>;
}

/** Opens the unified source editor: static sources get the node split view, URL subscriptions get name/address. */
export function SourceEditor({ source, close }: { source: SourceSummary; close: () => void }) {
  return source.kind === 'url' && !source.manual
    ? <SourceAddressEditor source={source} close={close} />
    : <SourceNodesEditor source={source} close={close} />;
}

function SourceAddressEditor({ source, close }: { source: SourceSummary; close: () => void }) {
  const client = useQueryClient();
  return <DetailModal title={t('src.action.editSource')} initial={{ name: source.name, url: '' }} close={close}
    save={async ({ name, url }) => {
      // Renaming bumps the workspace revision, so the address update reuses it.
      let revision = source.entryRevision ?? '';
      if (name.trim() !== source.name) {
        const updated = await read(SourceService.Update({
          id: source.id, name: name.trim(), expectedRevision: source.revision,
        }));
        revision = updated.revision;
      }
      if (url.trim()) {
        await read(SourceService.UpdateEntry({ entryId: source.entryId, url: url.trim(), expectedRevision: revision }));
      }
      await invalidateScopes(client, queryScope.sources, queryScope.configurations, queryScope.detection);
    }}>{(value, update) => <>
      <Field label={t('src.field.sourceName')}><Input value={value.name} onChange={(e) => update({ ...value, name: e.target.value })} /></Field>
      <Field label={t('src.field.subscriptionUrl')}>
        <Input.Password value={value.url} placeholder={t('src.field.subscriptionUrl.placeholder')}
          onChange={(e) => update({ ...value, url: e.target.value })} />
      </Field>
      <span className="muted">{t('src.editor.addressHint')}</span>
    </>}</DetailModal>;
}

/** Dual-pane editor for any static source: paste URIs on the left, reorder nodes on the right. */
function SourceNodesEditor({ source, close }: { source: SourceSummary; close: () => void }) {
  const client = useQueryClient();
  const list = useQuery({
    queryKey: queryKeys.sourceEditable(source.id),
    queryFn: () => read(SourceService.ListEditableDefinitions({ sourceId: source.id })),
  });
  const [name, setName] = useState(source.name);
  const [items, setItems] = useState<DefinitionSummary[]>([]);
  const [revision, setRevision] = useState('');
  const [text, setText] = useState('');
  const [issues, setIssues] = useState<ManualImportIssue[]>([]);
  const [highlight, setHighlight] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [editing, setEditing] = useState<DefinitionSummary>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  useEffect(() => {
    if (!list.data) return;
    setItems(list.data.items ?? []);
    setRevision(list.data.revision);
  }, [list.data]);

  function apply(result: ManualImportResult) {
    setItems(result.items ?? []);
    setRevision(result.revision);
    setHighlight((result.added ?? []).map((item) => item.id));
    setIssues(result.issues ?? []);
    void client.invalidateQueries({ queryKey: queryScope.sources });
  }
  async function batch(position: 'prepend' | 'append') {
    if (!text.trim() || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const result = await read(SourceService.BatchImportManualDefinitions({
        text, position, expectedRevision: revision || undefined, sourceId: source.id,
      }));
      apply(result);
      if ((result.added ?? []).length) setText('');
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  async function reorder(from: number, to: number) {
    if (busy) return;
    const next = reorderItems(items, from, to);
    const prior = items;
    setItems(next);
    setHighlight([]);
    setBusy(true);
    setError(undefined);
    try {
      const result = await read(SourceService.ReorderManualDefinitions({
        definitionIds: next.map((item) => item.id), expectedRevision: revision || undefined, sourceId: source.id,
      }));
      apply(result);
    } catch (err) {
      setItems(prior);
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  async function previewDelete(definition: DefinitionSummary) {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const { card, needsConfirmation } = await previewNodeRemoval(definition, source.id, async () => {
        setConfirm(undefined);
        await list.refetch();
        await client.invalidateQueries({ queryKey: queryScope.sources });
      });
      if (needsConfirmation) {
        setConfirm(card);
        return;
      }
      await card.onConfirm();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  return <><SplitEditorModal<{ uris: string[] }>
    title={t('src.editor.title', { name: source.name })}
    dirty={name.trim() !== source.name}
    error={error ?? list.error}
    onClose={close}
    headerBar={<Field label={t('src.field.sourceName')}><Input value={name} onChange={(event) => setName(event.target.value)} /></Field>}
    onSave={async (override) => {
      requireName(name, 'src.editor.nameRequired');
      let current = revision;
      if (override) {
        const result = await read(SourceService.ReplaceManualDefinitions({
          text: override.uris.join('\n'), expectedRevision: revision || undefined, sourceId: source.id,
        }));
        if ((result.issues ?? []).length) {
          setIssues(result.issues ?? []);
          const detail = (result.issues ?? [])
            .map((issue) => t('src.editor.lineMessage', { line: issue.line, message: issue.message }))
            .join(t('src.editor.issueSeparator'));
          throw new Error(t('src.editor.parseFailed', { issues: detail }));
        }
        apply(result);
        current = result.revision;
      }
      if (name.trim() !== source.name) {
        await read(SourceService.Update({ id: source.id, name: name.trim(), expectedRevision: current }));
        await client.invalidateQueries({ queryKey: queryScope.sources });
      }
      return true;
    }}
    left={<div className="rule-form">
      <p className="muted">{t('src.editor.pasteHint')}</p>
      <Input.TextArea rows={8} value={text} spellCheck={false}
        placeholder={t('src.editor.pastePlaceholder')}
        className="source-paste-area" onChange={(event) => setText(event.target.value)} />
      <Button type="primary" className="full-btn" loading={busy} disabled={!text.trim()} onClick={() => void batch('prepend')}>{t('src.editor.prepend')}</Button>
      <Button type="primary" className="full-btn" loading={busy} disabled={!text.trim()} onClick={() => void batch('append')}>{t('src.editor.append')}</Button>
      <p className="muted">{t('src.editor.orderHint')}</p>
    </div>}
    right={<>
      <div className="section-toolbar"><strong>{t('src.editor.savedNodes')}</strong><span className="muted">{t('src.editor.savedCount', { count: items.length })}</span></div>
      {issues.length > 0 && <Alert type="warning" showIcon title={t('src.import.partialTitle')}
        description={<ul>{issues.map((issue, index) => <li key={issue.line + '-' + issue.code + '-' + index}>{t('src.import.lineIssue', { line: issue.line, message: issue.message })}</li>)}</ul>}
        closable onClose={() => setIssues([])} />}
      <SortableCardList items={items} keyOf={(item) => item.id}
        filterText={(item) => item.name + ' ' + item.protocol}
        searchPlaceholder={t('src.list.filterPlaceholder')} emptyText={t('src.list.empty')}
        highlightKeys={highlight}
        onReorder={(from, to) => void reorder(from, to)}
        onDelete={(item) => void previewDelete(item)}
        extraActions={(item) => <IconButton title={t('src.action.editNode')} icon={<EditOutlined />} onClick={() => setEditing(item)} />}
        renderCard={(item) => <>
          <div className="sortable-card-line"><span className="sortable-card-title">{item.name}</span></div>
          <div className="sortable-card-pills">
            <Pill tone="accent">{item.protocol}</Pill>
            {item.transport && <Pill>{item.transport}</Pill>}
            {item.tls && <Pill>TLS</Pill>}
            {item.udp && <Pill>UDP</Pill>}
          </div>
        </>} />
    </>}
    json={{
      serialize: () => serializeManualUrisJson([]),
      parse: parseManualUrisJson,
      apply: (value) => {
        // Keep pasted URIs when toggling back to visual; JSON save still replaces atomically.
        if (value.uris.length) setText(value.uris.join('\n'));
      },
      hint: t('src.editor.jsonHint'),
      notice: <Alert type="warning" showIcon title={t('src.editor.jsonNotice')} />,
    }}
  />
  <ConfirmImpactModal card={confirm} close={() => setConfirm(undefined)} />
  {editing && <ManualEditor existing={editing} sourceId={source.id} close={() => setEditing(undefined)} />}
  </>;
}
