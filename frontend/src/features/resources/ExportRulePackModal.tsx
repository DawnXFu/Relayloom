import { AutoComplete, Checkbox, Input } from 'antd';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { packRegions } from '../../shared/rulePack';
import { DetailModal } from '../../ui/patterns';
import { Field } from '../../ui/primitives';

type ExportDraft = {
  name: string;
  region: string;
  version: string;
  author: string;
  license: string;
  homepage: string;
  sourceUrl: string;
  description: string;
  ruleSetIds: string[];
};

/** Workspace-level .rlp rule pack export. */
export function ExportRulePackModal({ ruleSets, close, onExported }: {
  ruleSets: RuleSet[];
  close: () => void;
  onExported: () => void;
}) {
  return (
    <DetailModal<ExportDraft>
      title={t('res.export.title')}
      okText={t('res.export.ok')}
      width={600}
      initial={{
        name: '',
        region: 'global',
        version: '',
        author: '',
        license: '',
        homepage: '',
        sourceUrl: '',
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
            region: draft.region.trim().toLowerCase() || 'global',
            description: draft.description.trim(),
            version: draft.version.trim() || undefined,
            author: draft.author.trim() || undefined,
            license: draft.license.trim() || undefined,
            homepage: draft.homepage.trim() || undefined,
            sourceUrl: draft.sourceUrl.trim() || undefined,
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
          <div className="field-columns">
            <Field label={t('res.export.region')} hint={t('res.export.regionHint')}>
              <AutoComplete
                value={value.region}
                options={packRegions()}
                placeholder="global / cn / !cn / us"
                onChange={(region) => update({ ...value, region: region ?? '' })}
              />
            </Field>
            <Field label={t('res.export.version')}>
              <Input
                value={value.version}
                placeholder="1.0.0"
                onChange={(event) => update({ ...value, version: event.target.value })}
              />
            </Field>
          </div>
          <div className="field-columns">
            <Field label={t('res.export.author')}>
              <Input value={value.author} onChange={(event) => update({ ...value, author: event.target.value })} />
            </Field>
            <Field label={t('res.export.license')}>
              <Input
                value={value.license}
                placeholder="MIT / Apache-2.0"
                onChange={(event) => update({ ...value, license: event.target.value })}
              />
            </Field>
          </div>
          <div className="field-columns">
            <Field label={t('res.export.homepage')}>
              <Input
                value={value.homepage}
                placeholder="https://…"
                onChange={(event) => update({ ...value, homepage: event.target.value })}
              />
            </Field>
            <Field label={t('res.export.sourceUrl')} hint={t('res.export.sourceUrlHint')}>
              <Input
                value={value.sourceUrl}
                placeholder="https://…/pack.rlp"
                onChange={(event) => update({ ...value, sourceUrl: event.target.value })}
              />
            </Field>
          </div>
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
