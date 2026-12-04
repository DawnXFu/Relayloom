import type { ReactNode } from 'react';
import { useFormatError } from '../foundation/uiContext';
import { EmptyState } from '../primitives/Empty';
import { LoadingRegion } from '../primitives/Loading';
import { Notice } from '../primitives/Notice';

export function DataState({
  error,
  loading,
  empty,
  text,
  subtext,
  action,
  children,
}: {
  error?: unknown;
  loading?: boolean;
  empty?: boolean;
  text?: string;
  subtext?: string;
  action?: ReactNode;
  children?: ReactNode;
}) {
  const formatError = useFormatError();
  if (error) {
    const formatted = formatError(error);
    return <Notice tone="error" title={formatted.title} description={formatted.description} />;
  }
  if (loading) return <LoadingRegion />;
  if (empty) return <EmptyState title={text} description={subtext} action={action} />;
  return <>{children}</>;
}
