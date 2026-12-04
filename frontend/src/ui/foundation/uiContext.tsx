import { createContext, useContext, useEffect, useRef } from 'react';
import type { ReactNode } from 'react';
import { t } from '../../shared/i18nCore';

export type FormattedError = {
  title: string;
  description?: string;
};

export type ErrorFormatter = (error: unknown) => FormattedError;

function defaultFormatError(error: unknown): FormattedError {
  if (error instanceof Error && error.message) return { title: error.message };
  if (typeof error === 'string' && error) return { title: error };
  return { title: t('app.unavailable') };
}

const ErrorFormatterContext = createContext<ErrorFormatter>(defaultFormatError);

export function useFormatError(): ErrorFormatter {
  return useContext(ErrorFormatterContext);
}

export type ActiveDraft = {
  save: () => Promise<boolean>;
  discard: () => void;
};

export type DraftGuardBridge = {
  guard: (action: () => void) => void;
  register: (draft: ActiveDraft) => () => void;
};

const defaultDraftGuard: DraftGuardBridge = {
  guard: (action) => action(),
  register: () => () => {},
};

const DraftGuardContext = createContext<DraftGuardBridge>(defaultDraftGuard);

export function useUIDraftGuard(dirty: boolean, save: () => Promise<boolean>, discard: () => void) {
  const bridge = useContext(DraftGuardContext);
  const actions = useRef({ save, discard });
  actions.current = { save, discard };
  useEffect(() => {
    if (dirty) {
      return bridge.register({
        save: () => actions.current.save(),
        discard: () => actions.current.discard(),
      });
    }
  }, [dirty, bridge]);
}

export function useUIGuard() {
  return useContext(DraftGuardContext).guard;
}

/**
 * Allows the application shell to supply Wails/domain error formatting and
 * draft-guard interception via context, keeping `src/ui/` strictly decoupled
 * from application runtime modules.
 */
export function UIFoundationProvider({
  formatError = defaultFormatError,
  draftGuard = defaultDraftGuard,
  children,
}: {
  formatError?: ErrorFormatter;
  draftGuard?: DraftGuardBridge;
  children: ReactNode;
}) {
  return (
    <ErrorFormatterContext.Provider value={formatError}>
      <DraftGuardContext.Provider value={draftGuard}>
        {children}
      </DraftGuardContext.Provider>
    </ErrorFormatterContext.Provider>
  );
}
