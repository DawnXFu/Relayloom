import { Checkbox, Input, Select } from 'antd';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { packRegions } from '../../shared/rulePack';
import { DetailModal } from '../../ui/patterns';
import { Field } from '../../ui/primitives';

type ExportDraft = { name: string; region: string; description: string; ruleSetIds: string[] };

/** Workspace-level .rlpack.json export. Rule sets are no longer config-scoped. */
export function ExportRulePackModal({ ruleSets, close, onExported }: {
  ruleSets: RuleSet[];
  close: () => void;
  onExported: () => void;
}) {
  return (
    <DetailModal<ExportDraft>
      title={t('res.export.title')}
      okText={t('res.export.ok')}
      width={560}
      initial={{
        name: '',
        region: 'custom',
        description: '',
        ruleSetIds: ruleSets.map((set) => set.id),
      }}
      close={close}
      save={async (draft) => {
        const result = await read(PolicyService.ExportRulePack({
          ruleSetIds: draft.ruleSetIds,
          packMeta: {
            id: `pack-${crypto.randomUUID()}`,
            name: draft.name.trim(),
            region: draft.region,
            description: draft.description.trim(),
          },
        }));
        if (!result.cancelled) onExported();
      }}
    >
      {(value, update) => (
        <>
          <Field label={t('res.field.name')}>
            <Input value={value.name} onChange={(event) => update({ ...value, name: event.target.value })} />
          </Field>
          <Field label={t('res.export.region')}>
            <Select value={value.region} onChange={(region) => update({ ...value, region })} options={packRegions()} />
          </Field>
          <Field label={t('res.export.description')}>
            <Input
              value={value.description}
              onChange={(event) => update({ ...value, description: event.target.value })}
            />
          </Field>
          <Field label={t('res.page.title')}>
            <Checkbox.Group
              className="check-group"
              value={value.ruleSetIds}
              options={ruleSets.map((set) => ({ value: set.id, label: set.name }))}
              onChange={(ids) => update({ ...value, ruleSetIds: ids as string[] })}
            />
          </Field>
        </>
      )}
    </DetailModal>
  );
}
