import type { ConfigurationTree } from '../bindings/relayloom/internal/desktop/models';
import type { Ref } from '../bindings/relayloom/internal/domain/resources/models';
import { Pill } from '../ui/primitives';
import { t } from './i18nCore';
import { suppressedResourceOperation } from './referenceRepairModel';

/** Operations offered on a resource that a configuration may own. */
export type ResourceOperation = 'take-over' | 'restore-management' | 'delete-resource' | 'purge-suppressed';
export type ResourceAction = (kind: ResourceOperation, resource: Ref, name: string) => void;

/** Whether the tree still records a user override for `resource`. */
export function canRestore(tree: ConfigurationTree, resource: Ref) {
  return suppressedResourceOperation(tree, resource) === 'restore-management';
}

/** Management-state pills shared by source, group and member cards. */
export function ManagementPills({ managed, missing }: { managed: boolean; missing?: boolean }) {
  return <>
    <Pill tone={managed ? 'accent' : 'muted'}>{t(managed ? 'cfg.owned.subscriptionManaged' : 'cfg.owned.manuallyManaged')}</Pill>
    {missing && <Pill tone="warn">{t('cfg.owned.missing')}</Pill>}
  </>;
}
