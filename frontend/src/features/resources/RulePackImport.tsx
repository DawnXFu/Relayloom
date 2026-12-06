import { useState } from 'react';
import { Button, Checkbox, Divider, Input, Space } from 'antd';
import { ImportOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { RulePackPreview } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { groupPackSets, packDescription, packImportOutcome, packImportRequest, packName, packSetName, packSetSample, packSetSummary } from '../../shared/rulePack';
import type { DuplicateMode, PackSource } from '../../shared/rulePack';
import { ActionBar, DataState, PickerModal, ScopeTags } from '../../ui/patterns';
import { queryKeys, queryScope } from '../../shared/queryKeys';
import { useAction } from '../../shared/workbench';

/** Workspace-level rule pack import; imported sets become workspace rule sets. */
export function RulePackImport({ close, onDone }: {
  close: () => void;
  onDone: (notice: string) => void;
}) {
  const [preview, setPreview] = useState<PackSource>();
  const [packText, setPackText] = useState('');
  const [selected, setSelected] = useState<string[]>([]);
  const [conflict, setConflict] = useState<{ source: PackSource; names: string[] }>();
  const action = useAction(
    queryScope.ruleSets, queryScope.configurations, queryScope.artifact,
    queryScope.routingPolicies, queryScope.dnsPolicies,
  );
  const builtins = useQuery({ queryKey: queryKeys.builtinPacks(), queryFn: () => read(PolicyService.ListBuiltinPacks()) });

  function showExternal(result: RulePackPreview) {
    if (result.cancelled || !result.pack) return;
    setPreview({ pack: result.pack, builtin: false });
    setSelected((result.pack.ruleSets ?? []).map((set) => set.key));
  }

  function commit(source: PackSource, mode?: DuplicateMode) {
    action.run(async () => {
      const data = await read(PolicyService.ImportRulePack(packImportRequest(source, selected, mode)));
      const result = packImportOutcome(data);
      if (result.kind === 'duplicates') {
        setConflict({ source, names: result.names });
        return;
      }
      onDone(result.kind === 'skipped'
        ? t('res.pack.skippedAll')
        : t(result.count === 1 ? 'res.pack.imported.one' : 'res.pack.imported.many', { name: packName(source), count: result.count }));
    });
  }

  const back = () => {
    if (conflict) setConflict(undefined);
    else if (preview) setPreview(undefined);
    else close();
  };

  return <PickerModal width={760} close={() => { if (!action.busy) back(); }}
    title={conflict ? t('res.pack.duplicatesTitle') : t('res.import.title')}>
    <div className="modal-stack">
      {action.notice}
      {conflict ? <>
        <p>{t('res.pack.duplicatesHint')}</p>
        <ScopeTags items={conflict.names} />
      </> : preview ? <>
        <div>
          <strong>{packName(preview)}</strong>
          <p className="muted">{packDescription(preview)}</p>
          <div className="meta-line">
            {preview.pack.pack.version && <span className="muted">{t('res.import.version', { version: preview.pack.pack.version })}</span>}
            {preview.pack.pack.region && <span className="muted">{t('res.import.region', { region: preview.pack.pack.region })}</span>}
            {preview.pack.pack.author && <span className="muted">{t('res.import.author', { author: preview.pack.pack.author })}</span>}
            {preview.pack.pack.license && <span className="muted">{t('res.import.license', { license: preview.pack.pack.license })}</span>}
            {preview.pack.pack.sourceUrl && <span className="muted">{t('res.import.sourceUrl', { url: preview.pack.pack.sourceUrl })}</span>}
          </div>
        </div>
        <div className="pack-list">
          {groupPackSets(preview.pack.ruleSets ?? [], preview.builtin).map((group) => <div key={group.id}>
            {group.label && <div className="pack-group-title">{group.label}<span className="muted">{group.sets.length}</span></div>}
            {group.sets.map((set) => {
              const sample = packSetSample(set);
              const name = packSetName(set, preview.builtin);
              return <div className="pack-row" key={set.key}>
                <div>
                  {preview.builtin ? <strong>{name}</strong> : <Checkbox checked={selected.includes(set.key)} disabled={action.busy}
                    onChange={(e) => setSelected((keys) => e.target.checked ? [...keys, set.key] : keys.filter((key) => key !== set.key))}>{name}</Checkbox>}
                  <p className="muted">{packSetSummary(set)}</p>
                  {set.description && <p className="muted">{set.description}</p>}
                  {sample && <p className="muted">{sample}</p>}
                </div>
              </div>;
            })}
          </div>)}
        </div>
      </> : <>
        <DataState loading={builtins.isPending} error={builtins.error}>
          <div className="pack-list">
            {(builtins.data ?? []).map((pack) => {
              const source = { pack, builtin: true };
              return <div className="pack-row" key={pack.pack.id}>
                <div>
                  <strong>{packName(source)}</strong>
                  <p className="muted">{packDescription(source)}</p>
                </div>
                <Space className="pack-row-actions" wrap={false}>
                  <Button disabled={action.busy} onClick={() => setPreview(source)}>{t('res.pack.details')}</Button>
                  <Button type="primary" disabled={action.busy} onClick={() => commit(source)}>{t('res.pack.import')}</Button>
                </Space>
              </div>;
            })}
          </div>
        </DataState>
        <Divider titlePlacement="start" plain>{t('res.import.fromFile')}</Divider>
        <Space wrap>
          <Button icon={<ImportOutlined />} disabled={action.busy}
            onClick={() => action.run(async () => {
              const picked = await read(PolicyService.PickImportPackFile());
              if (!picked.cancelled && picked.handle) {
                showExternal(await read(PolicyService.PreviewImportPackFile(picked.handle)));
              }
            })}>{t('res.import.pickFile')}</Button>
        </Space>
        <Input.TextArea rows={4} value={packText} placeholder={t('res.import.paste')} disabled={action.busy}
          onChange={(e) => setPackText(e.target.value)} />
        <Button disabled={!packText.trim() || action.busy}
          onClick={() => action.run(async () => showExternal(await read(PolicyService.PreviewImportPackJSON(packText))))}>{t('res.import.parse')}</Button>
      </>}

      <ActionBar>
        {conflict ? <>
          <Button disabled={action.busy} onClick={back}>{t('common.cancel')}</Button>
          <Button disabled={action.busy} onClick={() => commit(conflict.source, 'copy')}>{t('res.pack.copyDuplicates')}</Button>
          <Button type="primary" disabled={action.busy} onClick={() => commit(conflict.source, 'skip')}>{t('res.pack.skipDuplicates')}</Button>
        </> : <>
          <Button disabled={action.busy} onClick={back}>{preview ? t('res.import.back') : t('common.cancel')}</Button>
          {preview && <Button type="primary" loading={action.busy} disabled={!preview.builtin && selected.length === 0}
            onClick={() => commit(preview)}>{t(preview.builtin ? 'res.pack.import' : 'res.import.commit')}</Button>}
        </>}
      </ActionBar>
    </div>
  </PickerModal>;
}
