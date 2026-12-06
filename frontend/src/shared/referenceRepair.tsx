import { useState } from 'react';
import { Popover, Radio, Select, Space } from 'antd';
import { DeleteOutlined } from '@ant-design/icons';
import { ConfigService } from '../bindings/relayloom/internal/desktop';
import type { BrokenReferenceLocation } from '../bindings/relayloom/internal/application/configurations/models';
import type { Ref } from '../bindings/relayloom/internal/domain/resources/models';
import { Button, IconButton } from '../ui/primitives';
import { read } from './api';
import { t } from './i18nCore';
import { configurationRepairScopes } from './queryKeys';
import { useAction } from './workbench';
import type { ReplacementOption } from './referenceRepairModel';

function ReplacementSelect({ options, value, onChange, disabled }: {
  options: ReplacementOption[];
  value?: string;
  onChange: (id?: string) => void;
  disabled?: boolean;
}) {
  return <Select
    aria-label={t('cfg.repair.choose')}
    placeholder={t('cfg.repair.choose')}
    showSearch={{ optionFilterProp: 'label' }}
    style={{ minWidth: 180 }}
    options={options}
    value={value}
    disabled={disabled}
    onChange={onChange}
  />;
}

export type DeleteRepairChoice = { mode: 'mark-invalid' | 'replace' | 'remove-safe'; replacement?: Ref };

export function DeleteRepairOptions({ options, target, onChange }: {
  options: ReplacementOption[];
  target: Ref;
  onChange: (choice: DeleteRepairChoice) => void;
}) {
  const [choice, setChoice] = useState<DeleteRepairChoice>({ mode: 'mark-invalid' });
  function update(next: DeleteRepairChoice) {
    setChoice(next);
    onChange(next);
  }
  return <Space orientation="vertical">
    <Radio.Group
      value={choice.mode}
      onChange={(event) => update({ mode: event.target.value })}
    >
      <Space orientation="vertical">
        <Radio value="mark-invalid">{t('cfg.repair.markInvalid')}</Radio>
        <Radio value="replace" disabled={!options.length}>{t('cfg.repair.replaceAll')}</Radio>
        <Radio value="remove-safe">{t('cfg.repair.removeSafe')}</Radio>
      </Space>
    </Radio.Group>
    {choice.mode === 'replace' && <ReplacementSelect options={options} value={choice.replacement?.id}
      onChange={(id) => update({ mode: 'replace', replacement: id ? { kind: target.kind, id } : undefined })} />}
    {choice.mode === 'remove-safe' && <span className="muted">{t('cfg.repair.removeSafeHint')}</span>}
  </Space>;
}

export function ReferenceRepairActions({ configId, revision, target, options, locations, removable, disabled, onSkipped }: {
  configId: string;
  revision: string;
  target: Ref;
  options: ReplacementOption[];
  locations?: BrokenReferenceLocation[];
  removable: boolean;
  disabled?: boolean;
  onSkipped?: (locations: BrokenReferenceLocation[]) => void;
}) {
  const [open, setOpen] = useState(false);
  const [replacementId, setReplacementId] = useState<string>();
  const action = useAction(...configurationRepairScopes);
  const blocked = disabled || action.busy;
  const inline = Boolean(locations?.length);

  function repair(mode: 'replace' | 'remove') {
    action.run(async () => {
      const result = await read(ConfigService.RepairReferences({
        configId, expectedRevision: revision, target, mode, locations,
        replacement: mode === 'replace' && replacementId ? { kind: target.kind, id: replacementId } : undefined,
      }));
      setOpen(false);
      setReplacementId(undefined);
      onSkipped?.(result.skipped ?? []);
    });
  }
  const selector = <Space wrap>
    <ReplacementSelect options={options} value={replacementId} onChange={setReplacementId} disabled={blocked} />
    <Button size="sm" disabled={blocked || !options.some(({ value }) => value === replacementId)}
      onClick={() => repair('replace')}>{t('cfg.repair.apply')}</Button>
  </Space>;
  return <div className="editor-grid">
    <Space wrap>
      {options.length > 0 && (inline
        ? <Popover trigger="click" open={open} onOpenChange={setOpen} content={selector}>
          <Button size="sm" disabled={blocked}>{t('cfg.repair.replace')}</Button>
        </Popover>
        : selector)}
      {removable && (inline
        ? <IconButton danger icon={<DeleteOutlined />} title={t('cfg.repair.remove')} disabled={blocked} onClick={() => repair('remove')} />
        : <Button size="sm" disabled={blocked} onClick={() => repair('remove')}>{t('cfg.repair.removeSafe')}</Button>)}
    </Space>
    {action.notice}
  </div>;
}
