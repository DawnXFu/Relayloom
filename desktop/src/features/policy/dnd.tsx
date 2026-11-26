"use client";

/**
 * Thin dnd-kit wrapper shared by the structured policy editors:
 * a DndContext wired for reorder-only lists (rows or chips) and a
 * `useRowDnd` hook for each sortable item. Grip handles own the
 * listeners so inputs inside sortable rows stay focusable/clickable.
 */

import {
  DndContext,
  KeyboardSensor,
  PointerSensor,
  closestCenter,
  useSensor,
  useSensors,
  type DragEndEvent,
} from "@dnd-kit/core";
import {
  SortableContext,
  arrayMove,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
  horizontalListSortingStrategy,
} from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import type { ReactNode } from "react";

export function SortableArea({
  keys,
  horizontal = false,
  onReorder,
  children,
}: {
  keys: string[];
  /** Horizontal chip strip vs vertical row list. */
  horizontal?: boolean;
  /** (fromIndex, toIndex) into `keys` order — caller reorders its state. */
  onReorder: (from: number, to: number) => void;
  children: ReactNode;
}) {
  const sensors = useSensors(
    useSensor(PointerSensor, {
      // A small activation distance keeps clicks from starting drags.
      activationConstraint: { distance: 4 },
    }),
    useSensor(KeyboardSensor, {
      coordinateGetter: sortableKeyboardCoordinates,
    }),
  );

  function handleDragEnd(event: DragEndEvent) {
    const { active, over } = event;
    if (!over || active.id === over.id) return;
    const from = keys.indexOf(String(active.id));
    const to = keys.indexOf(String(over.id));
    if (from >= 0 && to >= 0) onReorder(from, to);
  }

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={closestCenter}
      onDragEnd={handleDragEnd}
    >
      <SortableContext
        items={keys}
        strategy={
          horizontal
            ? horizontalListSortingStrategy
            : verticalListSortingStrategy
        }
      >
        {children}
      </SortableContext>
    </DndContext>
  );
}

/** Per-item hook: spread `handle` on the drag grip, `bind` on the row. */
export function useRowDnd(id: string) {
  const {
    attributes,
    listeners,
    setNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({ id });
  return {
    bind: {
      ref: setNodeRef,
      // CSP allows style attributes; transform must be inline for dnd-kit.
      style: {
        transform: CSS.Transform.toString(transform),
        transition: transition ?? undefined,
      },
    },
    handle: { ...attributes, ...listeners },
    dragging: isDragging,
  };
}

export { arrayMove };
