import type { ReactNode } from 'react';
import { Tooltip } from 'antd';

export type PillTone = 'accent' | 'muted' | 'success' | 'warn' | 'danger';

/** Compact outlined chip for protocol/type/format labels. */
export function Pill({
  children,
  tone,
  mono,
  className,
}: {
  children: ReactNode;
  tone?: PillTone;
  mono?: boolean;
  className?: string;
}) {
  const classes = ['pill', 'rl-pill', tone, mono ? 'rl-pill-mono' : '', className].filter(Boolean).join(' ');
  return <span className={classes}>{children}</span>;
}

/** Circular numeric count badge. */
export function CountPill({ value, title }: { value: number; title?: string }) {
  const pill = <span className="count-pill rl-count-pill">{value}</span>;
  return title ? <Tooltip title={title}>{pill}</Tooltip> : pill;
}
