import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../bindings/relayloom/internal/desktop';
import type { Configuration, Ref } from '../bindings/relayloom/internal/domain/resources/models';
import { read, ServiceError } from './api';
import { refKind, useResourceNames, useRuleSets } from './catalog';
import { t } from './i18nCore';
import { missingReferenceLabel } from './presentation';
import { configurationRepairScopes, invalidateScopes } from './queryKeys';
import { DeleteRepairOptions } from './referenceRepair';
import { replacementOptions } from './referenceRepairModel';
import type { DeleteRepairChoice } from './referenceRepair';
import { useAction } from './workbench';
import type { ConfirmCard, ConfirmImpactGroup } from '../ui/patterns';
import type { ResourceOperation } from './ownedResource';

/** Shared confirmation and execution handler for owned resource operations. */
export function useOwnedResourceAction() {
  const client = useQueryClient();
  const touched = configurationRepairScopes;
  const refresh = () => invalidateScopes(client, ...touched);
  const action = useAction(...touched);
  const names = useResourceNames();
  const ruleSets = useRuleSets();
  const [confirmCard, setConfirmCard] = useState<ConfirmCard>();

  function triggerResourceAction(
    config: Configuration,
    kind: ResourceOperation,
    resource: Ref,
    name: string,
    onCompleted?: () => void | Promise<void>,
  ) {
    if (kind === 'take-over') {
      setConfirmCard({
        title: t('cfg.owned.takeOver'),
        subject: name,
        description: t('cfg.owned.takeOverDescription'),
        tone: 'warning',
        confirmText: t('cfg.owned.takeOver'),
        onConfirm: async () => {
          await read(ConfigService.ApplyConfigurationChange({
            configId: config.id,
            expectedRevision: config.revision,
            kind: 'take-over',
            resource,
            confirmed: true,
          }));
          await refresh();
          await onCompleted?.();
        },
      });
      return;
    }

    if (kind === 'restore-management') {
      setConfirmCard({
        title: t('cfg.owned.restore'),
        subject: name,
        description: t('cfg.owned.restoreDescription'),
        tone: 'warning',
        confirmText: t('cfg.owned.restore'),
        onConfirm: async () => {
          await read(ConfigService.ApplyConfigurationChange({
            configId: config.id,
            expectedRevision: config.revision,
            kind: 'restore-management',
            resource,
            confirmed: true,
          }));
          await refresh();
          await onCompleted?.();
        },
      });
      return;
    }

    if (kind === 'purge-suppressed') {
      setConfirmCard({
        title: t('cfg.owned.purge'),
        subject: name,
        description: t('cfg.owned.purgeDescription'),
        confirmText: t('cfg.owned.purge'),
        onConfirm: async () => {
          await read(ConfigService.ApplyConfigurationChange({
            configId: config.id,
            expectedRevision: config.revision,
            kind,
            resource,
            confirmed: true,
          }));
          await refresh();
          await onCompleted?.();
        },
      });
      return;
    }

    action.run(async () => {
      const impact = await read(ConfigService.GetDeleteImpact({
        configId: config.id,
        resource,
      }));
      const dependents = impact.dependents ?? [];
      const targetIds = impact.targetIds ?? [];
      let choice: DeleteRepairChoice = { mode: 'mark-invalid' };
      const tree = dependents.length ? await read(ConfigService.GetConfigurationTree({ configId: config.id })) : undefined;
      const impactGroups: ConfirmImpactGroup[] = [];
      if (dependents.length > 0) {
        impactGroups.push({
          label: t('res.confirm.affected'),
          items: dependents.map((dep) => {
            const depName = names.get(dep.id) ?? missingReferenceLabel(dep.kind);
            return `${refKind(dep.kind)} · ${depName}`;
          }),
        });
      }

      setConfirmCard({
        title: resource.kind === 'group'
          ? t('res.group.confirm.deleteTitle')
          : resource.kind === 'rule_set'
            ? t('res.rules.deleteTitle')
            : t('common.delete'),
        subject: name,
        description: t('cfg.owned.deleteDescription'),
        impacts: impactGroups.length > 0 ? impactGroups : undefined,
        detail: (
          <div className="editor-grid">
            <span className="muted">
              {t('cfg.owned.deleteImpact', {
                dependents: dependents.length,
                targets: targetIds.length,
              })}
            </span>
            {dependents.length > 0 && <DeleteRepairOptions
              target={resource}
              options={replacementOptions(config, tree, resource, ruleSets.data ?? [])}
              onChange={(next) => { choice = next; }}
            />}
          </div>
        ),
        tone: 'danger',
        confirmText: t('common.confirmDelete'),
        onConfirm: async () => {
          if (choice.mode === 'replace' && !choice.replacement) {
            throw new ServiceError({
              code: 'INVALID_REFERENCE', message: t('cfg.repair.choose'),
              fieldIssues: [], diagnosticIds: [], retryable: false,
            });
          }
          await read(ConfigService.ApplyConfigurationChange({
            configId: config.id,
            expectedRevision: impact.revision || config.revision,
            kind: 'delete-resource',
            resource,
            confirmed: true,
            afterDeleteMode: choice.mode,
            replacement: choice.replacement,
          }));
          await refresh();
          await onCompleted?.();
        },
      });
    });
  }

  return {
    action,
    confirmCard,
    clearConfirm: () => setConfirmCard(undefined),
    triggerResourceAction,
  };
}
