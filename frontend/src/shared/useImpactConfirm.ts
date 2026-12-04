import { useCallback, useState } from 'react';
import { ServiceError } from './api';

export interface ImpactGroup {
  label: string;
  items: string[];
}

/** Everything the impact card shows, minus the confirm action. */
export interface ImpactCardDescriptor {
  title: string;
  subject?: string;
  description?: string;
  detail?: string;
  impacts?: ImpactGroup[];
  confirmText?: string;
  tone?: 'danger' | 'warning';
}

export interface ImpactCard extends ImpactCardDescriptor {
  onConfirm: () => Promise<void>;
}

/** The backend requires an explicit confirmation before applying the change. */
export function isConfirmationRequired(error: unknown): boolean {
  return error instanceof ServiceError && error.problem?.code === 'CONFIRMATION_REQUIRED';
}

export interface ImpactConfirmOptions<P> {
  /** Fetches the impact preview for the gated request. */
  preview: (error: unknown) => Promise<P>;
  /** Maps a preview onto the confirm card's content. */
  card: (preview: P) => ImpactCardDescriptor;
  /** Runs the confirmed operation (usually apply-by-token). */
  confirm: (preview: P) => Promise<void>;
}

export interface ImpactConfirm<P> {
  /** Pass to `<ConfirmImpactModal card={impact.card} close={impact.close} />`. */
  card: ImpactCard | undefined;
  /** Shows the preview when `error` is a confirmation gate; resolves whether it did. */
  require: (error: unknown) => Promise<boolean>;
  close: () => void;
}

/**
 * The single `CONFIRMATION_REQUIRED` → impact preview → confirm flow.
 *
 * Pages hand the thrown `ServiceError` to `require`; everything else about the
 * gated operation (what it would change, how it is applied) stays with the page.
 */
export function useImpactConfirm<P>(options: ImpactConfirmOptions<P>): ImpactConfirm<P> {
  const [card, setCard] = useState<ImpactCard>();

  const close = useCallback(() => setCard(undefined), []);

  const require = useCallback(
    async (error: unknown) => {
      if (!isConfirmationRequired(error)) return false;
      const preview = await options.preview(error);
      const descriptor = options.card(preview);
      setCard({
        ...descriptor,
        onConfirm: async () => {
          await options.confirm(preview);
          setCard(undefined);
        },
      });
      return true;
    },
    [options],
  );

  return { card, require, close };
}
