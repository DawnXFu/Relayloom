import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { refKind, useResourceNames } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { missingReferenceLabel } from '../../shared/presentation';
import { queryScope, invalidateScopes } from '../../shared/queryKeys';
import { useAction } from '../../shared/workbench';
import type { ConfirmCard, ConfirmImpactGroup } from '../../ui/patterns';
import type { ResourceOperation } from '../../shared/ownedResource';

/**
 * Shared confirmation and execution handler for configuration-owned resource operations
 * (`take-over`, `restore-management`, `delete-resource`).
 */
export function useOwnedResourceAction() {
  const client = useQueryClient();
  const touched = [queryScope.configurations, queryScope.sources, queryScope.ruleSets, queryScope.artifact];
  const refresh = () => invalidateScopes(client, ...touched);
  const action = useAction(...touched);
  const names = useResourceNames();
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

    action.run(async () => {
      const impact = await read(ConfigService.GetDeleteImpact({
        configId: config.id,
        resource,
      }));
      const dependents = impact.dependents ?? [];
      const targetIds = impact.targetIds ?? [];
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
          <span className="muted">
            {t('cfg.owned.deleteImpact', {
              dependents: dependents.length,
              targets: targetIds.length,
            })}
          </span>
        ),
        tone: 'danger',
        confirmText: t('common.confirmDelete'),
        onConfirm: async () => {
          await read(ConfigService.ApplyConfigurationChange({
            configId: config.id,
            expectedRevision: impact.revision || config.revision,
            kind: 'delete-resource',
            resource,
            confirmed: true,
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
