import { useCallback, useMemo } from 'react';
import type { Configuration, Ref } from '../bindings/relayloom/internal/domain/resources/models';
import { useResourceNames } from './catalog';
import { t } from './i18nCore';
import { refToKey } from './refs';

export type OutboundOption = { value: string; label: string };

/** Outbound names and choices scoped to one configuration. */
export function useConfigOutbounds(
  ownerConfig: Configuration,
  builtins: readonly string[] = ['DIRECT'],
): { refLabel: (ref?: Ref | null) => string; outboundOptions: OutboundOption[] } {
  const names = useResourceNames();
  const groups = ownerConfig.groups;
  const groupNameById = useMemo(
    () => new Map((groups ?? []).map((group) => [group.id, group.name])),
    [groups],
  );

  const refLabel = useCallback((ref?: Ref | null): string => {
    if (!ref || !ref.kind || !ref.id) return t('cfg.config.binding.unbound');
    if (ref.kind === 'builtin') {
      if (ref.id === 'DIRECT') return t('cfg.outbound.direct');
      if (ref.id === 'REJECT') return t('cfg.outbound.reject');
      return ref.id;
    }
    if (ref.kind === 'group') return groupNameById.get(ref.id) ?? names.get(ref.id) ?? ref.id;
    return names.get(ref.id) ?? ref.id;
  }, [groupNameById, names]);

  const builtinKey = builtins.join('|');
  const outboundOptions = useMemo(() => {
    const candidates: Ref[] = [
      ...(groups ?? []).map((group) => ({ kind: 'group', id: group.id })),
      ...builtinKey.split('|').filter(Boolean).map((id) => ({ kind: 'builtin', id })),
    ];
    return candidates.map((ref) => ({ value: refToKey(ref), label: refLabel(ref) }));
  }, [groups, builtinKey, refLabel]);

  return { refLabel, outboundOptions };
}
