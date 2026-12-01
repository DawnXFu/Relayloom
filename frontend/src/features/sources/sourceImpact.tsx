import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { useResourceNames } from '../../shared/catalog';
import type { ConfirmCard } from '../../shared/workbench';

export function DependencySummary({ groups, configurations }: { groups: string[]; configurations: string[] }) {
  if (!groups.length && !configurations.length) {
    return <span className="muted">没有代理组或配置引用这些入口。</span>;
  }
  return <>
    {groups.length > 0 && <DependencyList label="受影响的代理组" ids={groups} />}
    {configurations.length > 0 && <DependencyList label="受影响的配置" ids={configurations} />}
  </>;
}

function DependencyList({ label, ids }: { label: string; ids: string[] }) {
  const names = useResourceNames();
  return <div><strong>{label}（{ids.length}）</strong>
    {ids.length > 0 && <ul>{ids.map((id) => <li key={id}>{names.get(id) ?? <code>{id}</code>}</li>)}</ul>}
  </div>;
}

export async function previewNodeRemoval(definition: DefinitionSummary, sourceId: string, afterRemove: () => Promise<void>) {
  const impact = await read(SourceService.PreviewDeleteManualDefinition({
    id: definition.id, expectedRevision: definition.revision, sourceId,
  }));
  const dependents = (impact.dependents ?? []).map(({ id }) => id);
  const card: ConfirmCard = {
    title: '删除节点',
    subject: definition.name,
    description: `删除该连接定义后，${impact.missingNodes ?? 0} 个逻辑节点失去来源。`,
    detail: dependents.length > 0
      ? <DependencyList label="受影响的资源与配置" ids={dependents} />
      : <span className="muted">没有代理组或配置引用该节点。</span>,
    confirmText: '确认删除',
    onConfirm: async () => {
      await read(SourceService.DeleteManualDefinition({ token: impact.token }));
      await afterRemove();
    },
  };
  return { card, needsConfirmation: dependents.length > 0 || impact.missingNodes > 0 };
}
