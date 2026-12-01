import { useEffect, useState } from 'react';
import { App } from 'antd';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { TasksService } from '../../bindings/relayloom/internal/desktop';
import type { Task as DetectionTask } from '../../bindings/relayloom/internal/application/detection/models';
import { failureMessage, read } from '../../shared/api';
import { t } from '../../shared/i18nCore';

const pendingMs = 60_000;

type DetectionScope = 'all' | 'source' | 'definition';
type PendingScope = { scope: 'all' | 'source'; subjectId?: string };

export function isActiveDetection(task: DetectionTask) {
  return task.state === 'running' || task.state === 'queued';
}

function matchesScope(task: DetectionTask, scope: DetectionScope, subjectId?: string) {
  return isActiveDetection(task) && task.scope === scope && (!subjectId || task.subjectId === subjectId);
}

export function useSourceDetection() {
  const client = useQueryClient();
  const { message } = App.useApp();
  const query = useQuery({
    queryKey: ['tasks'],
    queryFn: async () => (await read(TasksService.List({ limit: 75 }))) ?? [],
  });
  const tasks = query.data ?? [];
  const [pendingDefs, setPendingDefs] = useState<Record<string, number>>({});
  const [pendingScope, setPendingScope] = useState<PendingScope>();

  const activeTask = (scope: DetectionScope, subjectId?: string) =>
    tasks.find((task) => matchesScope(task, scope, subjectId));

  // Once the queued task appears, the task list drives the progress display.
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
      await client.invalidateQueries({ queryKey: ['tasks'] });
      return true;
    } catch (err) {
      message.info(failureMessage(err));
      return false;
    }
  }

  function detectScope(scope: PendingScope['scope'], subjectId?: string) {
    const pending = { scope, subjectId };
    setPendingScope(pending);
    const clear = () => setPendingScope((prev) => prev === pending ? undefined : prev);
    window.setTimeout(clear, pendingMs);
    void startDetection(scope, subjectId).then((ok) => { if (!ok) clear(); });
  }

  function detectDefinition(id: string) {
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
      await client.invalidateQueries({ queryKey: ['tasks'] });
    } catch (err) {
      message.info(failureMessage(err));
    }
  }

  return { tasks, activeTask, detectScope, detectDefinition, cancelTask, pendingDefs, pendingScope };
}
