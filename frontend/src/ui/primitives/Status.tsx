import type { ReactNode } from 'react';
import { Pill } from './Badge';
import type { PillTone } from './Badge';

export type StatusTone = 'neutral' | 'accent' | 'success' | 'warning' | 'error';

const antdColorToTone: Record<string, PillTone | undefined> = {
  success: 'success',
  warning: 'warn',
  error: 'danger',
  processing: 'accent',
  default: 'muted',
};

const statusToneMap: Record<StatusTone, PillTone | undefined> = {
  neutral: undefined,
  accent: 'accent',
  success: 'success',
  warning: 'warn',
  error: 'danger',
};

/**
 * Semantic status pill with a subtle leading dot indicator.
 * Intended strictly for health/generation/lifecycle status, never decorative tags.
 */
export function StatusPill({
  text,
  tone,
  color,
  dot = true,
  className,
}: {
  text: ReactNode;
  tone?: StatusTone;
  /** Compatibility mapping for existing callers passing AntD color names. */
  color?: string;
  dot?: boolean;
  className?: string;
}) {
  const resolvedTone = tone ? statusToneMap[tone] : color ? antdColorToTone[color] : undefined;
  return (
    <Pill
      tone={resolvedTone}
      className={['rl-status-pill', dot ? 'rl-status-dot' : '', className].filter(Boolean).join(' ')}
    >
      {text}
    </Pill>
  );
}
