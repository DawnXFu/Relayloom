import { useEffect, useState } from 'react';
import { App } from 'antd';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { TasksService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { Task as DetectionTask } from '../../bindings/relayloom/internal/application/detection/models';
import { failureMessage, read, ServiceError } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope } from '../../shared/queryKeys';

const pendingMs = 60_000;

type DetectionScope = 'all' | 'source' | 'definition';
type PendingScope = { scope: 'all' | 'source'; subjectId?: string };

export function isActiveDetection(task: DetectionTask) {
  return task.state === 'running' || task.state === 'queued';
}

function matchesScope(task: DetectionTask, scope: DetectionScope, subjectId?: string) {
  return isActiveDetection(task) && task.scope === scope && (!subjectId || task.subjectId === subjectId);
}

function isKernelMissingError(err: unknown): boolean {
  if (!(err instanceof ServiceError)) return false;
  const code = err.problem?.code;
  return code === 'KERNEL_NOT_CONFIGURED' || code === 'KERNEL_UNAPPROVED';
}

export function useSourceDetection() {
  const client = useQueryClient();
  const { message } = App.useApp();
  const query = useQuery({
    queryKey: queryKeys.tasks(),
    queryFn: async () => (await read(TasksService.List({ limit: 75 }))) ?? [],
  });
  const kernels = useQuery({
    queryKey: queryKeys.workspaceKernels(),
    queryFn: () => read(WorkspaceService.ListKernelAdapters()),
  });
  const tasks = query.data ?? [];
  const [pendingDefs, setPendingDefs] = useState<Record<string, number>>({});
  const [pendingScope, setPendingScope] = useState<PendingScope>();
  const [kernelGuide, setKernelGuide] = useState(false);

  const hasActiveKernel = kernels.isSuccess
    ? (kernels.data ?? []).some((adapter) => adapter.active && adapter.installed)
    : true;

  const activeTask = (scope: DetectionScope, subjectId?: string) =>
    tasks.find((task) => matchesScope(task, scope, subjectId));

  useEffect(() => {
    if (pendingScope && query.data?.some((task) => matchesScope(task, pendingScope.scope, pendingScope.subjectId))) {
      setPendingScope(undefined);
    }
  }, [query.data, pendingScope]);

  async function startDetection(scope: DetectionScope, subjectId?: string) {
    if (activeTask(scope, subjectId)) {
      message.info(t('src.detect.alreadyRunning'));
      return false;
    }
    try {
      await read(TasksService.StartDetection({ scope, subjectId, requestId: crypto.randomUUID() }));
      await client.invalidateQueries({ queryKey: queryScope.tasks });
      return true;
    } catch (err) {
      if (isKernelMissingError(err)) {
        setKernelGuide(true);
      } else {
        message.info(failureMessage(err));
      }
      return false;
    }
  }

  function detectScope(scope: PendingScope['scope'], subjectId?: string) {
    if (!hasActiveKernel) {
      setKernelGuide(true);
      return;
    }
    const pending = { scope, subjectId };
    setPendingScope(pending);
    const clear = () => setPendingScope((prev) => prev === pending ? undefined : prev);
    window.setTimeout(clear, pendingMs);
    void startDetection(scope, subjectId).then((ok) => { if (!ok) clear(); });
  }

  function detectDefinition(id: string) {
    if (!hasActiveKernel) {
      setKernelGuide(true);
      return;
    }
    const startedAt = Date.now();
    setPendingDefs((prev) => ({ ...prev, [id]: startedAt }));
    const clear = () => setPendingDefs((prev) => {
      if (prev[id] !== startedAt) return prev;
      const next = { ...prev };
      delete next[id];
      return next;
    });
    window.setTimeout(clear, pendingMs);
    void startDetection('definition', id).then((ok) => { if (!ok) clear(); });
  }

  async function cancelTask(id: string) {
    try {
      await read(TasksService.Cancel({ id }));
      await client.invalidateQueries({ queryKey: queryScope.tasks });
    } catch (err) {
      message.info(failureMessage(err));
    }
  }

  return {
    tasks,
    hasActiveKernel,
    activeTask,
    detectScope,
    detectDefinition,
    cancelTask,
    pendingDefs,
    pendingScope,
    kernelGuide,
    closeKernelGuide: () => setKernelGuide(false),
  };
}
