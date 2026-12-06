import { useEffect, useMemo, useRef, useState } from 'react';
import type { DragEvent, KeyboardEvent, PointerEvent } from 'react';
import { HolderOutlined } from '@ant-design/icons';
import { moved } from './arrayOrder';

type DropPosition = 'before' | 'after';

// Shared across instances so nested sortable lists (e.g. nodes inside a source)
// only react to drags originating from their own scope.
let activeDrag: { scope: string; id: string } | null = null;

export type SortableOptions<T> = {
  items: readonly T[];
  getId: (item: T) => string;
  scope: string;
  disabled?: boolean;
  onReorder: (orderedIds: string[]) => Promise<unknown> | void;
};

export type DragHandleProps = {
  disabled: boolean;
  onPointerDown: (event: PointerEvent<HTMLButtonElement>) => void;
  onPointerUp: () => void;
  onKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => void;
};

export type SortableItemProps = {
  draggable: boolean;
  className: string;
  onDragStart: (event: DragEvent<HTMLElement>) => void;
  onDragOver: (event: DragEvent<HTMLElement>) => void;
  onDragLeave: (event: DragEvent<HTMLElement>) => void;
  onDrop: (event: DragEvent<HTMLElement>) => void;
  onDragEnd: (event: DragEvent<HTMLElement>) => void;
};

export function useSortableOrder<T>({
  items,
  getId,
  scope,
  disabled = false,
  onReorder,
}: SortableOptions<T>) {
  const [optimisticOrder, setOptimisticOrder] = useState<string[] | null>(null);
  const [armedId, setArmedId] = useState<string | null>(null);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [overTarget, setOverTarget] = useState<{ id: string; position: DropPosition } | null>(null);
  const busyRef = useRef(false);

  const serverKey = useMemo(() => items.map(getId).join('|'), [items, getId]);
  useEffect(() => {
    setOptimisticOrder(null);
  }, [serverKey]);

  const orderedItems = useMemo(() => {
    if (!optimisticOrder) return items;
    const byId = new Map(items.map((item) => [getId(item), item]));
    const next: T[] = [];
    const seen = new Set<string>();
    for (const id of optimisticOrder) {
      const found = byId.get(id);
      if (found) {
        next.push(found);
        seen.add(id);
      }
    }
    for (const item of items) {
      const id = getId(item);
      if (!seen.has(id)) next.push(item);
    }
    return next;
  }, [items, getId, optimisticOrder]);

  const canDrag = !disabled && items.length > 1;

  function clearDragState() {
    if (activeDrag?.scope === scope) activeDrag = null;
    setArmedId(null);
    setDraggingId(null);
    setOverTarget(null);
  }

  async function commitOrder(nextIds: string[]) {
    const currentIds = orderedItems.map(getId);
    if (nextIds.length !== currentIds.length || nextIds.every((id, i) => id === currentIds[i])) {
      return;
    }
    if (busyRef.current) return;
    busyRef.current = true;
    setOptimisticOrder(nextIds);
    try {
      await onReorder(nextIds);
    } catch {
      setOptimisticOrder(null);
    } finally {
      busyRef.current = false;
    }
  }

  function getHandleProps(id: string): DragHandleProps {
    return {
      disabled: !canDrag,
      onPointerDown: (event) => {
        if (!canDrag) return;
        event.stopPropagation();
        setArmedId(id);
      },
      onPointerUp: () => {
        if (!draggingId) setArmedId(null);
      },
      onKeyDown: (event) => {
        if (!canDrag || !event.altKey) return;
        const ids = orderedItems.map(getId);
        const index = ids.indexOf(id);
        if (index < 0) return;
        if (event.key === 'ArrowUp' && index > 0) {
          event.preventDefault();
          void commitOrder(moved(ids, index, index - 1));
        } else if (event.key === 'ArrowDown' && index < ids.length - 1) {
          event.preventDefault();
          void commitOrder(moved(ids, index, index + 1));
        }
      },
    };
  }

  function getItemProps(id: string): SortableItemProps {
    const isDragging = draggingId === id;
    const isOverBefore = overTarget?.id === id && overTarget.position === 'before' && draggingId !== id;
    const isOverAfter = overTarget?.id === id && overTarget.position === 'after' && draggingId !== id;
    const classes = ['rl-sortable-item'];
    if (isDragging) classes.push('rl-sortable-dragging');
    if (isOverBefore) classes.push('rl-sortable-over-before');
    if (isOverAfter) classes.push('rl-sortable-over-after');

    return {
      draggable: canDrag && armedId === id,
      className: classes.join(' '),
      onDragStart: (event) => {
        if (!canDrag || armedId !== id) {
          event.preventDefault();
          return;
        }
        event.stopPropagation();
        activeDrag = { scope, id };
        event.dataTransfer.effectAllowed = 'move';
        event.dataTransfer.setData('text/plain', id);
        setDraggingId(id);
      },
      onDragOver: (event) => {
        if (!canDrag || !activeDrag || activeDrag.scope !== scope) return;
        event.preventDefault();
        event.stopPropagation();
        event.dataTransfer.dropEffect = 'move';
        if (activeDrag.id === id) {
          if (overTarget) setOverTarget(null);
          return;
        }
        const rect = event.currentTarget.getBoundingClientRect();
        const position: DropPosition = event.clientY < rect.top + rect.height / 2 ? 'before' : 'after';
        if (overTarget?.id !== id || overTarget.position !== position) {
          setOverTarget({ id, position });
        }
      },
      onDragLeave: (event) => {
        if (!activeDrag || activeDrag.scope !== scope) return;
        event.stopPropagation();
        const related = event.relatedTarget as Node | null;
        if (related && event.currentTarget.contains(related)) return;
        if (overTarget?.id === id) setOverTarget(null);
      },
      onDrop: (event) => {
        if (!canDrag || !activeDrag || activeDrag.scope !== scope) return;
        event.preventDefault();
        event.stopPropagation();
        const sourceId = activeDrag.id;
        const rect = event.currentTarget.getBoundingClientRect();
        const position: DropPosition = event.clientY < rect.top + rect.height / 2 ? 'before' : 'after';
        clearDragState();
        if (sourceId === id) return;
        const ids = orderedItems.map(getId);
        const from = ids.indexOf(sourceId);
        const to = ids.indexOf(id);
        if (from < 0 || to < 0) return;
        const without = ids.filter((item) => item !== sourceId);
        const targetIdx = without.indexOf(id);
        const insertAt = position === 'after' ? targetIdx + 1 : targetIdx;
        without.splice(insertAt, 0, sourceId);
        void commitOrder(without);
      },
      onDragEnd: (event) => {
        event.stopPropagation();
        clearDragState();
      },
    };
  }

  return {
    orderedItems,
    canDrag,
    draggingId,
    getHandleProps,
    getItemProps,
  };
}

export function DragHandle({
  disabled,
  label,
  onPointerDown,
  onPointerUp,
  onKeyDown,
}: DragHandleProps & { label?: string }) {
  return (
    <button
      type="button"
      className="rl-drag-handle"
      disabled={disabled}
      aria-label={label ?? 'Drag to reorder'}
      title={disabled ? undefined : label}
      onClick={(event) => event.stopPropagation()}
      onPointerDown={onPointerDown}
      onPointerUp={onPointerUp}
      onKeyDown={onKeyDown}
    >
      <HolderOutlined aria-hidden />
    </button>
  );
}
