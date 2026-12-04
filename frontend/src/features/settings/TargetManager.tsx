import { useState } from 'react';
import { Input, Tooltip } from 'antd';
import { DeleteOutlined } from '@ant-design/icons';
import type { DetectionTarget } from '../../bindings/relayloom/internal/desktop/models';
import { t } from '../../shared/i18nCore';
import { defaultDetectionTargets, validDetectionTargetName, validDetectionTargetUrl } from '../../shared/presentation';
import { DetailModal } from '../../ui/patterns';
import { Button, Field, Notice } from '../../ui/primitives';

const editorWidth = 560;

/** Modal editor for the selectable latency-test addresses. */
export function TargetManager({ initial, activeId, close, save }: {
  initial: DetectionTarget[];
  activeId: string;
  close: () => void;
  save: (targets: DetectionTarget[], activeId: string) => Promise<void>;
}) {
  return (
    <DetailModal
      title={t('settings.detection.manager.title')}
      width={editorWidth}
      okText={t('common.save')}
      initial={{ targets: initial, active: activeId || initial[0]?.id || '' }}
      close={close}
      save={async (value) => { await save(value.targets, value.active || value.targets[0]?.id || ''); }}
    >
      {(value, update) => (
        <TargetEditor
          targets={value.targets}
          active={value.active}
          onChange={(targets, active) => update({ targets, active })}
        />
      )}
    </DetailModal>
  );
}

function TargetEditor({ targets, active, onChange }: {
  targets: DetectionTarget[];
  active: string;
  onChange: (targets: DetectionTarget[], active: string) => void;
}) {
  const canRemove = targets.length > 1;

  function removeTarget(id: string) {
    if (!canRemove) return;
    const next = targets.filter((target) => target.id !== id);
    onChange(next, active === id ? (next[0]?.id ?? '') : active);
  }

  function restoreDefaults() {
    const missing = defaultDetectionTargets()
      .filter((preset) => !targets.some((target) => target.url === preset.url))
      .map((preset) => ({ id: preset.id ?? `default-${preset.url}`, name: preset.name, url: preset.url }));
    if (missing.length) onChange([...targets, ...missing], active);
  }

  return (
    <div className="editor-grid">
      <div className="target-list">
        {!targets.length && <div className="target-empty">{t('settings.detection.manager.empty')}</div>}
        {targets.map((target) => (
          <div
            key={target.id}
            className={'target-option' + (target.id === active ? ' active' : '')}
            role="button"
            tabIndex={0}
            onClick={() => onChange(targets, target.id)}
            onKeyDown={(event) => {
              if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); onChange(targets, target.id); }
            }}
          >
            <span className="target-check" aria-hidden="true">{target.id === active ? '●' : '○'}</span>
            <div className="target-option-main">
              <span className="target-option-name">{target.name}</span>
              <span className="target-option-url">{target.url}</span>
            </div>
            <Tooltip title={canRemove ? t('common.remove') : t('settings.detection.manager.keepOne')}>
              <Button
                size="sm"
                variant="ghost"
                danger
                aria-label={t('settings.detection.manager.removeAria', { name: target.name })}
                disabled={!canRemove}
                icon={<DeleteOutlined />}
                onClick={(event) => { event.stopPropagation(); removeTarget(target.id); }}
              />
            </Tooltip>
          </div>
        ))}
      </div>
      <div className="target-add">
        <TargetAddFields onAdd={(name, url) => {
          const id = `custom-${crypto.randomUUID()}`;
          onChange([...targets, { id, name, url }], id);
        }} />
      </div>
      <div className="setting-note">
        <Button size="sm" onClick={restoreDefaults}>{t('settings.detection.manager.restoreDefaults')}</Button>
      </div>
    </div>
  );
}

function TargetAddFields({ onAdd }: { onAdd: (name: string, url: string) => void }) {
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [error, setError] = useState<string>();

  function add() {
    if (!validDetectionTargetName(name)) {
      setError(t('cfg.detection.nameInvalid'));
      return;
    }
    if (!validDetectionTargetUrl(url)) {
      setError(t('cfg.detection.urlInvalid'));
      return;
    }
    onAdd(name.trim(), url.trim());
    setName('');
    setUrl('');
    setError(undefined);
  }

  return (
    <>
      {error && <Notice tone="error" title={error} />}
      <Field label={t('settings.detection.manager.name')}>
        <Input value={name} placeholder="GitHub" onChange={(event) => setName(event.target.value)} />
      </Field>
      <Field label={t('settings.detection.manager.url')}>
        <Input value={url} spellCheck={false} placeholder="https://..." onChange={(event) => setUrl(event.target.value)} />
      </Field>
      <Button onClick={add}>{t('common.add')}</Button>
    </>
  );
}
