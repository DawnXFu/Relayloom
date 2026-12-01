import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { useMissingLabels, useResourceNames } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { missingReferenceLabel } from '../../shared/presentation';
import type { ConfirmCard } from '../../shared/workbench';

export function DependencySummary({ groups, configurations }: { groups: string[]; configurations: string[] }) {
  if (!groups.length && !configurations.length) {
    return <span className="muted">{t('src.impact.none')}</span>;
  }
  return <>
    {groups.length > 0 && <DependencyList label={t('src.impact.groups')} ids={groups} />}
    {configurations.length > 0 && <DependencyList label={t('src.impact.configurations')} ids={configurations} />}
  </>;
}

function DependencyList({ label, ids }: { label: string; ids: string[] }) {
  const names = useResourceNames();
  const tombstones = useMissingLabels().data;
  return <div><strong>{t('src.impact.count', { label, count: ids.length })}</strong>
    {ids.length > 0 && <ul>{ids.map((id) => <li key={id}>{names.get(id) ?? missingReferenceLabel(undefined, tombstones?.get(id))}</li>)}</ul>}
  </div>;
}

export async function previewNodeRemoval(definition: DefinitionSummary, sourceId: string, afterRemove: () => Promise<void>) {
  const impact = await read(SourceService.PreviewDeleteManualDefinition({
    id: definition.id, expectedRevision: definition.revision, sourceId,
  }));
  const dependents = (impact.dependents ?? []).map(({ id }) => id);
  const card: ConfirmCard = {
    title: t('src.action.deleteNode'),
    subject: definition.name,
    description: t('src.deleteNode.description', { count: impact.missingNodes ?? 0 }),
    detail: dependents.length > 0
      ? <DependencyList label={t('src.impact.resources')} ids={dependents} />
      : <span className="muted">{t('src.deleteNode.none')}</span>,
    confirmText: t('common.confirmDelete'),
    onConfirm: async () => {
      await read(SourceService.DeleteManualDefinition({ token: impact.token }));
      await afterRemove();
    },
  };
  return { card, needsConfirmation: dependents.length > 0 || impact.missingNodes > 0 };
}
