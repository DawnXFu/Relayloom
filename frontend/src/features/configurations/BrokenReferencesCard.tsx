import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { ConfigurationTree } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, read } from '../../shared/api';
import { refKind, useRuleSets } from '../../shared/catalog';
import { t, tk } from '../../shared/i18nCore';
import { queryKeys } from '../../shared/queryKeys';
import { ReferenceRepairActions } from '../../shared/referenceRepair';
import { replacementOptions } from '../../shared/referenceRepairModel';
import { SectionGroup } from '../../ui/patterns';
import { Notice } from '../../ui/primitives';

export function BrokenReferencesCard({ cfg, tree, disabled }: {
  cfg: Configuration;
  tree: ConfigurationTree;
  disabled: boolean;
}) {
  const sets = useRuleSets();
  const [skipped, setSkipped] = useState(0);
  const broken = useQuery({
    queryKey: queryKeys.brokenReferences(cfg.id),
    queryFn: () => read(ConfigService.GetBrokenReferences({ configId: cfg.id })),
  });
  if (broken.error) {
    return <Notice tone="error" title={failureMessage(broken.error)} />;
  }
  const result = broken.data;
  if (!result?.groups?.length) return null;
  const blocked = disabled || result.revision !== cfg.revision;

  return <SectionGroup title={t('cfg.repair.title')}>
    <Notice tone="warning" title={t('cfg.repair.warning')} />
    {skipped > 0 && <Notice tone="info" title={t('cfg.repair.skipped', { count: skipped })} />}
    {result.groups.map(({ target, label, count, locations }) => (
      <div className="editor-grid" key={`${target.kind}/${target.id}`}>
        <strong>{t('cfg.repair.target', { kind: refKind(target.kind), name: label, count })}</strong>
        <ReferenceRepairActions configId={cfg.id} revision={result.revision} target={target}
          disabled={blocked}
          options={replacementOptions(cfg, tree, target, sets.data ?? [])}
          removable={Boolean(locations?.some((location) => location.safeToRemove))}
          onSkipped={(items) => setSkipped(items.length)}
        />
        <details>
          <summary>{t('cfg.repair.locations')}</summary>
          {(locations ?? []).map((location) => (
            <div key={`${location.kind}/${location.ownerId}/${location.itemId}`} className="editor-grid">
              <span>{tk(`cfg.repair.location.${location.kind}`, undefined, location.kind)} · {location.ownerName || location.itemId}</span>
              <ReferenceRepairActions configId={cfg.id} revision={result.revision} target={target}
                locations={[location]} disabled={blocked}
                options={replacementOptions(cfg, tree, target, sets.data ?? [],
                  location.kind.startsWith('group_') ? location.ownerId : undefined)}
                removable={location.safeToRemove}
              />
            </div>
          ))}
        </details>
      </div>
    ))}
  </SectionGroup>;
}
