import { useMemo, useState } from 'react';
import { Button, Checkbox } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type {
  DNSResolver,
  DnsPack,
  DnsPreset,
  Ref,
} from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { OutboundSelect } from '../../shared/OutboundSelect';
import { queryKeys } from '../../shared/queryKeys';
import { ActionBar, DataState, PickerModal } from '../../ui/patterns';
import { Field } from '../../ui/primitives';
import { newResolverId } from './dnsSelectors';

type PresetGroup = {
  category: string;
  presets: DnsPreset[];
};

function groupPresets(presets: readonly DnsPreset[]): PresetGroup[] {
  const groups: PresetGroup[] = [];
  const byCategory = new Map<string, PresetGroup>();
  for (const preset of presets) {
    const category = preset.category || '';
    let group = byCategory.get(category);
    if (!group) {
      group = { category, presets: [] };
      byCategory.set(category, group);
      groups.push(group);
    }
    group.presets.push(preset);
  }
  return groups;
}

/**
 * Multi-select DNS preset pack picker.
 * Grouping and outbound defaults are driven by pack metadata (region/category/outboundHint)
 * so additional regional or custom packs plug in without UI changes.
 */
export function DnsPackImport({
  outboundOptions,
  outboundLabel,
  defaultProxyOutbound,
  onImport,
  close,
}: {
  outboundOptions: { value: string; label: string }[];
  outboundLabel: (ref?: Ref | null) => string;
  defaultProxyOutbound?: Ref;
  onImport: (resolvers: DNSResolver[]) => void;
  close: () => void;
}) {
  const packsQuery = useQuery({
    queryKey: queryKeys.builtinDnsPacks(),
    queryFn: () => read(PolicyService.ListBuiltinDnsPacks()),
  });

  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [proxyOutbound, setProxyOutbound] = useState<Ref | undefined>(defaultProxyOutbound);

  const packs: DnsPack[] = packsQuery.data ?? [];
  const allPresets = useMemo(() => {
    const map = new Map<string, DnsPreset>();
    for (const pack of packs) {
      for (const preset of pack.presets ?? []) {
        map.set(`${pack.pack.id}:${preset.key}`, preset);
      }
    }
    return map;
  }, [packs]);

  const hasSelectedProxyPreset = selectedKeys.some((id) => allPresets.get(id)?.outboundHint === 'proxy');

  function toggle(id: string, checked: boolean) {
    setSelectedKeys((prev) => (checked ? [...prev, id] : prev.filter((item) => item !== id)));
  }

  function handleImport() {
    const directRef: Ref = { kind: 'builtin', id: 'DIRECT' };
    const resolvers: DNSResolver[] = [];
    for (const id of selectedKeys) {
      const preset = allPresets.get(id);
      if (!preset) continue;
      const outbound: Ref = preset.outboundHint === 'proxy'
        ? (proxyOutbound ?? directRef)
        : directRef;
      resolvers.push({
        id: newResolverId(),
        name: preset.name,
        protocol: preset.protocol,
        address: preset.address,
        bootstrapId: '',
        outbound,
        outboundReq: outbound.kind === 'builtin' && outbound.id === 'DIRECT' ? 'builtin:DIRECT' : 'required',
      });
    }
    if (resolvers.length > 0) {
      onImport(resolvers);
    }
    close();
  }

  return (
    <PickerModal width={720} close={close} title={t('pol.dns.importTitle')}>
      <div className="modal-stack">
        <DataState loading={packsQuery.isPending} error={packsQuery.error}>
          {packs.map((pack) => (
            <div key={pack.pack.id} className="modal-stack">
              <div>
                <strong>{pack.pack.name}</strong>
                {pack.pack.description && <p className="muted">{pack.pack.description}</p>}
              </div>
              <div className="pack-list">
                {groupPresets(pack.presets ?? []).map((group) => (
                  <div key={group.category || 'default'}>
                    {group.category && (
                      <div className="pack-group-title">
                        {group.category}
                        <span className="muted">{group.presets.length}</span>
                      </div>
                    )}
                    {group.presets.map((preset) => {
                      const compoundKey = `${pack.pack.id}:${preset.key}`;
                      return (
                        <div className="pack-row" key={compoundKey}>
                          <div>
                            <Checkbox
                              checked={selectedKeys.includes(compoundKey)}
                              onChange={(event) => toggle(compoundKey, event.target.checked)}
                            >
                              <strong>{preset.name}</strong>
                              <span className="muted"> ({preset.protocol.toUpperCase()} · {preset.address})</span>
                            </Checkbox>
                            {preset.description && <p className="muted">{preset.description}</p>}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                ))}
              </div>
            </div>
          ))}
        </DataState>

        {hasSelectedProxyPreset && (
          <Field
            label={t('pol.dns.importProxyOutbound')}
            hint={t('pol.dns.importProxyOutboundHint')}
          >
            <OutboundSelect
              value={proxyOutbound}
              options={outboundOptions}
              labelForRef={outboundLabel}
              placeholder={t('cfg.config.binding.pick')}
              onChange={(next) => {
                if (next) setProxyOutbound(next);
              }}
            />
          </Field>
        )}

        <ActionBar>
          <Button onClick={close}>{t('common.cancel')}</Button>
          <Button type="primary" disabled={selectedKeys.length === 0} onClick={handleImport}>
            {t('pol.dns.importConfirm', { count: selectedKeys.length })}
          </Button>
        </ActionBar>
      </div>
    </PickerModal>
  );
}
