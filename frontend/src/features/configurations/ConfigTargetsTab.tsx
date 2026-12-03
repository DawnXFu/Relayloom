import { Alert, Checkbox } from 'antd';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { DataState, Field } from '../../shared/workbench';
import { Diagnostics } from '../diagnostics/Diagnostics';
import { TargetDelivery, formats } from './TargetDelivery';

export function ConfigTargetsTab({
  saved,
  view,
  onChange,
}: {
  saved: Configuration;
  view: Configuration;
  onChange: (next: Configuration) => void;
}) {
  const targetsChanged = JSON.stringify(saved.targets ?? []) !== JSON.stringify(view.targets ?? []);
  return <div className="editor-grid">
    <div className="form-card">
      <Field label={t('cfg.config.field.formats')}>
        <Checkbox.Group
          value={(view.targets ?? []).map((target) => target.format)}
          onChange={(selected) => {
            const targets = selected.map((format) =>
              view.targets?.find((tItem) => tItem.format === format) ??
              saved.targets?.find((tItem) => tItem.format === format) ??
              { id: '', format });
            onChange({ ...view, targets });
          }}
          options={Object.entries(formats).map(([value, label]) => ({ value, label }))} />
      </Field>
      {targetsChanged && <Alert showIcon type="info" title={t('cfg.targets.saveToApply')} />}
    </div>

    <div className="form-card">
      <strong>{t('cfg.targets.deliveryTitle')}</strong>
      <DataState empty={(saved.targets ?? []).length === 0} text={t('cfg.config.targets.none')} subtext={t('cfg.config.targets.noneHint')}>
        {(saved.targets ?? []).map((target) => <TargetDelivery key={target.id} target={target} />)}
      </DataState>
    </div>

    <div className="form-card">
      <strong>{t('cfg.config.tab.diagnostics')}</strong>
      <Diagnostics subjectId={saved.id} />
    </div>
  </div>;
}
