import { useCallback, useEffect, useMemo } from 'react';
import type { Configuration } from '../bindings/relayloom/internal/domain/resources/models';
import { t } from './i18nCore';
import type { NavigationIntent, NavigationReturnTarget } from './navigation';
import { policyDeleteImpacts } from './policyHelpers';
import type { PolicyUsageLike } from './policyHelpers';
import { useWorkbench } from './workbench';

type ScopedPolicyPageKind = 'routing' | 'dns';

/** Shared back/locate/delete-impact behavior for configuration-scoped policies. */
export function useScopedPolicyPage({
  page,
  configurations,
  configScope,
  returnTo,
  locateTitle,
  isCreating,
  cancelCreate,
}: {
  page: ScopedPolicyPageKind;
  configurations: readonly Configuration[];
  configScope?: Pick<Configuration, 'id'>;
  returnTo?: NavigationReturnTarget;
  locateTitle?: string;
  isCreating?: boolean;
  cancelCreate?: () => void;
}) {
  const { guard, locate, navigate } = useWorkbench();
  const backTarget: NavigationIntent = useMemo(() => returnTo
    ?? (configScope
      ? { page: 'configurations', objectId: configScope.id }
      : { page }), [configScope?.id, page, returnTo]);
  const backLabel = (returnTo?.page ?? (configScope ? 'configurations' : page)) === 'configurations'
    ? t('nav.backToConfig')
    : t('nav.backToList');

  const goBack = useCallback(() => {
    if (isCreating && cancelCreate) {
      guard(cancelCreate);
      return;
    }
    navigate(backTarget, { isReturn: true });
  }, [backTarget, cancelCreate, guard, isCreating, navigate]);

  useEffect(() => {
    if (locateTitle) {
      locate({ title: locateTitle, close: goBack });
      return () => locate(undefined);
    }
    locate(undefined);
    return undefined;
  }, [goBack, locate, locateTitle]);

  const navigateAfterCreate = useCallback((objectId: string, configId: string) => {
    if (returnTo) {
      navigate(returnTo, { isReturn: true });
      return;
    }
    navigate({ page, objectId, configScopeId: configId });
  }, [navigate, page, returnTo]);

  const deleteImpacts = useCallback((usage?: readonly PolicyUsageLike[] | null, targetIds?: readonly string[] | null) => (
    policyDeleteImpacts({ usage, targetIds, configurations })
  ), [configurations]);

  return { backTarget, backLabel, goBack, navigate, navigateAfterCreate, deleteImpacts };
}
