import React, { createContext, useCallback, useContext, useMemo, useRef, useState } from 'react';
import { App as AntdApp, Button, Modal } from 'antd';
import type {
  AppSettings,
  ConfigItem,
  ConfigTab,
  DnsPolicy,
  MockDatabase,
  NavSection,
  PresetKey,
  ProxyGroup,
  ProxySource,
  RoutingPolicy,
  RuleNode,
  RuleSet,
  RuleTab,
  SourceTab,
  TargetFormat,
} from '../types/domain';
import { buildPresetDb } from '../data/presets';
import { nowTimeLabel, recomputeConfigTargets } from '../utils/domainHelpers';

export interface RouteState {
  section: NavSection;
  view: 'list' | 'detail' | 'import' | 'private_group_edit' | 'private_set_edit';
  objectId?: string;
  subId?: string;
  tab?: string;
  listSearch?: string;
  listFilter?: string;
  scrollTop?: number;
}

export interface DirtyGuardState {
  isDirty: boolean;
  label?: string;
  onSave?: () => boolean | Promise<boolean>;
  onDiscard?: () => void;
}

interface AppContextValue {
  db: MockDatabase;
  presetKey: PresetKey;
  resetPreset: (key: PresetKey) => void;
  route: RouteState;
  history: RouteState[];
  canGoBack: boolean;
  navigate: (next: RouteState, options?: { replace?: boolean; skipGuard?: boolean }) => void;
  goBack: () => void;
  updateListState: (patch: Partial<Pick<RouteState, 'listSearch' | 'listFilter' | 'scrollTop'>>) => void;
  setDirtyGuard: (guard: DirtyGuardState) => void;
  mainScrollRef: React.RefObject<HTMLElement | null>;

  // Domain mutations
  saveConfig: (updated: ConfigItem, options?: { simulateSaveError?: boolean }) => boolean;
  createConfig: (name: string, description?: string) => ConfigItem;
  duplicateConfig: (configId: string) => ConfigItem | undefined;
  deleteConfig: (configId: string) => void;
  toggleTargetAccess: (configId: string, targetId: string) => void;
  resetTargetUrl: (configId: string, targetId: string) => void;
  removeTarget: (configId: string, targetId: string) => void;
  addTarget: (configId: string, format: TargetFormat) => void;
  exportTargetFile: (configId: string, targetId: string) => void;

  // Sources & Detection
  importOrAppendSource: (payload: {
    mode: 'new' | 'append';
    targetSourceId?: string;
    name: string;
    inputType: 'url' | 'file' | 'uri_base64';
    address: string;
  }) => ProxySource;
  refreshSourceEntry: (sourceId: string, entryId?: string, simulateFail?: boolean) => void;
  refreshAllSources: () => void;
  detectState: { running: boolean; sourceId?: string; progressText?: string };
  startDetection: (sourceId: string, nodeId?: string) => void;
  cancelDetection: () => void;

  // Public Groups & Ownership
  savePublicGroup: (group: ProxyGroup) => void;
  createPublicGroup: (group: Omit<ProxyGroup, 'id'>) => ProxyGroup;
  deletePublicGroup: (groupId: string) => void;
  promotePrivateGroup: (configId: string, privateGroupId: string, mode: 'copy' | 'convert') => void;

  // Rules
  saveRuleNode: (node: RuleNode) => void;
  createRuleNode: (node: Omit<RuleNode, 'id'>) => RuleNode;
  deleteRuleNode: (nodeId: string) => void;
  savePublicRuleSet: (rs: RuleSet) => void;
  createPublicRuleSet: (rs: Omit<RuleSet, 'id'>) => RuleSet;
  deletePublicRuleSet: (rsId: string) => void;
  promotePrivateRuleSet: (policyId: string, privateSetId: string, mode: 'copy' | 'convert') => void;

  // Routing & DNS Policies
  saveRoutingPolicy: (policy: RoutingPolicy, privateRuleSetsForPolicy?: RuleSet[]) => void;
  createRoutingPolicy: (name: string) => RoutingPolicy;
  duplicateRoutingPolicy: (policyId: string) => RoutingPolicy | undefined;
  deleteRoutingPolicy: (policyId: string) => void;
  saveDnsPolicy: (policy: DnsPolicy) => void;
  createDnsPolicy: (name: string) => DnsPolicy;
  deleteDnsPolicy: (policyId: string) => void;

  // Settings
  updateSettings: (patch: Partial<AppSettings>) => void;
}

const AppStateContext = createContext<AppContextValue | null>(null);

export const AppStateProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const { message } = AntdApp.useApp();
  const initialPreset = (() => {
    const q = new URLSearchParams(window.location.search).get('preset') as PresetKey | null;
    if (q && ['default', 'first_fail', 'empty', 'long_text'].includes(q)) return q;
    return 'default';
  })();

  const [presetKey, setPresetKey] = useState<PresetKey>(initialPreset);
  const [db, setDb] = useState<MockDatabase>(() => buildPresetDb(initialPreset));
  const [route, setRoute] = useState<RouteState>({ section: 'configs', view: 'list' });
  const [history, setHistory] = useState<RouteState[]>([]);
  const [dirtyGuard, setDirtyGuardState] = useState<DirtyGuardState>({ isDirty: false });
  const dirtyGuardRef = useRef<DirtyGuardState>({ isDirty: false });
  const mainScrollRef = useRef<HTMLElement | null>(null);
  const lastListStateRef = useRef<Partial<Record<NavSection, Pick<RouteState, 'listSearch' | 'listFilter' | 'scrollTop'>>>>({});

  const [pendingNav, setPendingNav] = useState<{
    type: 'nav' | 'back';
    next?: RouteState;
    replace?: boolean;
  } | null>(null);

  const [detectState, setDetectState] = useState<{
    running: boolean;
    sourceId?: string;
    progressText?: string;
  }>({ running: false });
  const detectTimerRef = useRef<number | null>(null);

  const setDirtyGuard = useCallback((guard: DirtyGuardState) => {
    dirtyGuardRef.current = guard;
    setDirtyGuardState(guard);
  }, []);

  const applyRoute = useCallback(
    (next: RouteState, replace = false) => {
      const currentScroll = mainScrollRef.current?.scrollTop ?? 0;
      let resolvedNext = next;
      setRoute((prev) => {
        if (prev.view === 'list') {
          lastListStateRef.current[prev.section] = {
            listSearch: prev.listSearch,
            listFilter: prev.listFilter,
            scrollTop: currentScroll,
          };
        }
        if (next.view === 'list' && next.listSearch === undefined && next.listFilter === undefined) {
          const saved = lastListStateRef.current[next.section];
          if (saved) {
            resolvedNext = { ...next, ...saved };
          }
        }
        if (!replace) {
          setHistory((h) => [...h, { ...prev, scrollTop: currentScroll }]);
        }
        return resolvedNext;
      });
      setTimeout(() => {
        if (mainScrollRef.current) {
          mainScrollRef.current.scrollTop = resolvedNext.scrollTop ?? 0;
          mainScrollRef.current.focus({ preventScroll: true });
        }
      }, 0);
    },
    []
  );

  const navigate = useCallback(
    (next: RouteState, options?: { replace?: boolean; skipGuard?: boolean }) => {
      if (!options?.skipGuard && dirtyGuardRef.current.isDirty) {
        setPendingNav({ type: 'nav', next, replace: options?.replace });
        return;
      }
      if (options?.skipGuard) {
        setDirtyGuard({ isDirty: false });
      }
      applyRoute(next, options?.replace);
    },
    [applyRoute, setDirtyGuard]
  );

  const performBack = useCallback(() => {
    setHistory((h) => {
      if (h.length === 0) return h;
      const target = h[h.length - 1];
      setRoute(target);
      setTimeout(() => {
        if (mainScrollRef.current) {
          mainScrollRef.current.scrollTop = target.scrollTop ?? 0;
          mainScrollRef.current.focus({ preventScroll: true });
        }
      }, 0);
      return h.slice(0, -1);
    });
  }, []);

  const goBack = useCallback(() => {
    if (history.length === 0) return;
    if (dirtyGuardRef.current.isDirty) {
      setPendingNav({ type: 'back' });
      return;
    }
    performBack();
  }, [history.length, performBack]);

  const updateListState = useCallback(
    (patch: Partial<Pick<RouteState, 'listSearch' | 'listFilter' | 'scrollTop'>>) => {
      setRoute((prev) => ({ ...prev, ...patch }));
    },
    []
  );

  const resetPreset = useCallback(
    (key: PresetKey) => {
      if (detectTimerRef.current) {
        window.clearTimeout(detectTimerRef.current);
        detectTimerRef.current = null;
      }
      setDetectState({ running: false });
      setDirtyGuard({ isDirty: false });
      setPresetKey(key);
      setDb(buildPresetDb(key));
      setHistory([]);
      setRoute({ section: 'configs', view: 'list' });
      message.info(`已重置为场景：${buildPresetDb(key).presetName}`);
    },
    [setDirtyGuard]
  );

  // --- Domain Mutations ---
  const saveConfig = useCallback(
    (updated: ConfigItem, options?: { simulateSaveError?: boolean }): boolean => {
      if (options?.simulateSaveError) {
        message.error('模拟保存失败：保留在当前编辑草稿，未覆盖已保存定义。');
        return false;
      }
      const time = nowTimeLabel();
      setDb((prev) => {
        const nextConfigs = prev.configs.map((c) => {
          if (c.id !== updated.id) return c;
          return {
            ...updated,
            targets: recomputeConfigTargets(prev, updated, time),
          };
        });
        return { ...prev, configs: nextConfigs };
      });
      message.success('配置定义已保存，各目标已按实际依赖自动计算。');
      return true;
    },
    []
  );

  const createConfig = useCallback((name: string, description = '新建配置定义'): ConfigItem => {
    const id = `cfg-${Date.now()}`;
    const time = nowTimeLabel();
    const newCfg: ConfigItem = {
      id,
      name: name.trim() || '未命名配置',
      description,
      scope: [],
      privateGroups: [],
      routeBindings: {},
      dnsBindings: {},
      targets: [
        {
          id: `tgt-${id}-mihomo`,
          format: 'mihomo',
          name: 'Mihomo',
          extLabel: 'YAML',
          lastAttemptStatus: 'failed',
          lastAttemptTime: time,
          lastError: '尚未配置代理资源范围，无法生成有效产物。',
          hasValidArtifact: false,
          isStale: false,
          accessEnabled: false,
          tokenVersion: 1,
          urlTokenMasked: `http://127.0.0.1:18080/sub/mihomo/••••${String(Date.now()).slice(-2)}`,
        },
        {
          id: `tgt-${id}-singbox`,
          format: 'singbox',
          name: 'sing-box',
          extLabel: 'JSON',
          lastAttemptStatus: 'failed',
          lastAttemptTime: time,
          lastError: '尚未配置代理资源范围，无法生成有效产物。',
          hasValidArtifact: false,
          isStale: false,
          accessEnabled: false,
          tokenVersion: 1,
          urlTokenMasked: `http://127.0.0.1:18080/sub/singbox/••••${String(Date.now()).slice(-2)}`,
        },
        {
          id: `tgt-${id}-uri`,
          format: 'uri',
          name: '节点订阅',
          extLabel: 'URI / Base64',
          lastAttemptStatus: 'failed',
          lastAttemptTime: time,
          lastError: '当前有效代理节点数为 0，无法生成节点订阅。',
          hasValidArtifact: false,
          isStale: false,
          accessEnabled: false,
          tokenVersion: 1,
          urlTokenMasked: `http://127.0.0.1:18080/sub/uri/••••${String(Date.now()).slice(-2)}`,
        },
      ],
    };
    setDb((prev) => ({ ...prev, configs: [newCfg, ...prev.configs] }));
    message.success(`已创建配置「${newCfg.name}」`);
    return newCfg;
  }, []);

  const duplicateConfig = useCallback((configId: string): ConfigItem | undefined => {
    let created: ConfigItem | undefined;
    const time = nowTimeLabel();
    setDb((prev) => {
      const orig = prev.configs.find((c) => c.id === configId);
      if (!orig) return prev;
      const newId = `cfg-${Date.now()}`;
      const pgroupMap = new Map<string, string>();
      const clonedPrivateGroups: ProxyGroup[] = orig.privateGroups.map((pg, idx) => {
        const npgId = `pgrp-${newId}-${idx}`;
        pgroupMap.set(pg.id, npgId);
        return {
          ...pg,
          id: npgId,
          ownerConfigId: newId,
          members: pg.members.map((m) => ({ ...m })),
        };
      });
      const remapBinding = (b: ConfigItem['routeBindings'][string]) => {
        if (!b) return null;
        if (b.kind === 'group' && pgroupMap.has(b.refId)) {
          return { ...b, refId: pgroupMap.get(b.refId)! };
        }
        return { ...b };
      };
      const routeBindings: ConfigItem['routeBindings'] = {};
      Object.entries(orig.routeBindings).forEach(([k, v]) => {
        routeBindings[k] = remapBinding(v);
      });
      const dnsBindings: ConfigItem['dnsBindings'] = {};
      Object.entries(orig.dnsBindings).forEach(([k, v]) => {
        dnsBindings[k] = remapBinding(v);
      });
      created = {
        ...orig,
        id: newId,
        name: `${orig.name}（副本）`,
        scope: orig.scope.map((s) => ({ ...s })),
        privateGroups: clonedPrivateGroups,
        routeBindings,
        dnsBindings,
        targets: orig.targets.map((t, idx) => ({
          ...t,
          id: `tgt-${newId}-${idx}`,
          accessEnabled: false,
          tokenVersion: 1,
          urlTokenMasked: `http://127.0.0.1:18080/sub/${t.format}/••••c${idx}`,
          lastAttemptTime: time,
        })),
      };
      return { ...prev, configs: [created, ...prev.configs] };
    });
    if (created) message.success(`已复制配置为「${created.name}」（私有组已独立复制，公共引用保留）`);
    return created;
  }, []);

  const deleteConfig = useCallback((configId: string) => {
    setDb((prev) => ({
      ...prev,
      configs: prev.configs.filter((c) => c.id !== configId),
    }));
    message.success('配置已删除，所属目标产物与订阅地址已撤销，公共资源保留。');
  }, []);

  const toggleTargetAccess = useCallback((configId: string, targetId: string) => {
    setDb((prev) => ({
      ...prev,
      configs: prev.configs.map((c) =>
        c.id !== configId
          ? c
          : {
              ...c,
              targets: c.targets.map((t) =>
                t.id !== targetId ? t : { ...t, accessEnabled: !t.accessEnabled }
              ),
            }
      ),
    }));
    message.success('订阅访问状态已切换（不影响产物生成与文件导出）。');
  }, []);

  const resetTargetUrl = useCallback((configId: string, targetId: string) => {
    setDb((prev) => ({
      ...prev,
      configs: prev.configs.map((c) =>
        c.id !== configId
          ? c
          : {
              ...c,
              targets: c.targets.map((t) => {
                if (t.id !== targetId) return t;
                const nextVer = t.tokenVersion + 1;
                return {
                  ...t,
                  tokenVersion: nextVer,
                  urlTokenMasked: `http://127.0.0.1:18080/sub/${t.format}/••••r${nextVer}`,
                };
              }),
            }
      ),
    }));
    message.success('订阅地址已重置，旧地址立即失效。');
  }, []);

  const removeTarget = useCallback((configId: string, targetId: string) => {
    setDb((prev) => ({
      ...prev,
      configs: prev.configs.map((c) =>
        c.id !== configId
          ? c
          : {
              ...c,
              targets: c.targets.filter((t) => t.id !== targetId),
            }
      ),
    }));
    message.success('已移除该目标及其订阅地址。');
  }, []);

  const addTarget = useCallback((configId: string, format: TargetFormat) => {
    const time = nowTimeLabel();
    const meta: Record<TargetFormat, { name: string; extLabel: string }> = {
      mihomo: { name: 'Mihomo', extLabel: 'YAML' },
      singbox: { name: 'sing-box', extLabel: 'JSON' },
      uri: { name: '节点订阅', extLabel: 'URI / Base64' },
    };
    setDb((prev) => {
      const nextConfigs = prev.configs.map((c) => {
        if (c.id !== configId) return c;
        if (c.targets.some((t) => t.format === format)) return c;
        const newTgt = {
          id: `tgt-${configId}-${format}-${Date.now()}`,
          format,
          name: meta[format].name,
          extLabel: meta[format].extLabel,
          lastAttemptStatus: 'generating' as const,
          lastAttemptTime: time,
          hasValidArtifact: false,
          isStale: false,
          accessEnabled: false,
          tokenVersion: 1,
          urlTokenMasked: `http://127.0.0.1:18080/sub/${format}/••••n1`,
        };
        const withTgt = { ...c, targets: [...c.targets, newTgt] };
        return { ...withTgt, targets: recomputeConfigTargets(prev, withTgt, time) };
      });
      return { ...prev, configs: nextConfigs };
    });
    message.success(`已重新添加目标 ${meta[format].name}，并生成全新订阅地址。`);
  }, []);

  const exportTargetFile = useCallback((configId: string, targetId: string) => {
    const cfg = db.configs.find((c) => c.id === configId);
    const tgt = cfg?.targets.find((t) => t.id === targetId);
    if (!tgt || !tgt.hasValidArtifact) {
      message.warning('当前尚无有效产物，不能导出伪内容。');
      return;
    }
    message.success(`已导出模拟产物文件：${cfg?.name}-${tgt.name}.${tgt.format === 'mihomo' ? 'yaml' : tgt.format === 'singbox' ? 'json' : 'txt'}`);
  }, [db.configs]);

  // --- Sources & Detection ---
  const importOrAppendSource = useCallback(
    (payload: {
      mode: 'new' | 'append';
      targetSourceId?: string;
      name: string;
      inputType: 'url' | 'file' | 'uri_base64';
      address: string;
    }): ProxySource => {
      const time = nowTimeLabel();
      const newNodeId = `node-imp-${Date.now()}`;
      const entryId = `ent-${Date.now()}`;
      const masked =
        payload.inputType === 'url'
          ? `${payload.address.slice(0, 24)}••••`
          : payload.inputType === 'file'
          ? `file://${payload.address || 'imported.yaml'}`
          : 'uri://imported-entries/••••';

      const newEntry = {
        id: entryId,
        label: payload.mode === 'new' ? '主入口' : `追加入口（${time}）`,
        inputType: payload.inputType,
        addressMasked: masked,
        refreshStatus: payload.inputType === 'url' ? ('updated' as const) : ('static' as const),
        lastRefreshTime: time,
        lastSuccessTime: time,
        nodeCount: 2,
        rawRecords: [
          {
            id: `raw-${Date.now()}-1`,
            label: '导入记录 001',
            kind: 'node' as const,
            parseStatus: 'full' as const,
            maskedPreview: 'type: example-a\nserver: imp.example.invalid\ncredential: ••••••••',
          },
          {
            id: `raw-${Date.now()}-2`,
            label: '导入记录 002（异常示例）',
            kind: 'non_node' as const,
            parseStatus: 'partial' as const,
            reason: '部分字段未识别，已保留原始记录',
            maskedPreview: 'type: unknown\nraw: ••••••••',
          },
        ],
      };

      let resultSource!: ProxySource;
      setDb((prev) => {
        if (payload.mode === 'append' && payload.targetSourceId) {
          const nextSources = prev.sources.map((s) => {
            if (s.id !== payload.targetSourceId) return s;
            const addedNode = {
              id: newNodeId,
              sourceId: s.id,
              name: `追加入口节点 ${time}`,
              connectionDefs: [
                {
                  id: `cd-${Date.now()}`,
                  protocol: '示例协议 A',
                  endpointMasked: 'append.example.invalid:443',
                  tcpStatus: 'untested' as const,
                  udpStatus: 'untested' as const,
                },
              ],
            };
            resultSource = {
              ...s,
              entries: [...s.entries, newEntry],
              logicalNodes: [...s.logicalNodes, addedNode],
              refreshChanges: [
                {
                  id: `chg-${Date.now()}`,
                  kind: 'added',
                  targetName: addedNode.name,
                  impact: '追加入口生效，动态来源组自动包含',
                },
                ...s.refreshChanges,
              ],
            };
            return resultSource;
          });
          return { ...prev, sources: nextSources };
        }

        const srcId = `src-${Date.now()}`;
        resultSource = {
          id: srcId,
          name: payload.name.trim() || '新导入来源',
          kind: payload.inputType === 'url' ? 'subscription' : 'manual',
          entries: [newEntry],
          logicalNodes: [
            {
              id: `${newNodeId}-1`,
              sourceId: srcId,
              name: `${payload.name.trim() || '新来源'} · 节点 01`,
              connectionDefs: [
                {
                  id: `cd-${Date.now()}-1`,
                  protocol: '示例协议 A',
                  endpointMasked: 'n1.example.invalid:443',
                  tcpStatus: 'untested',
                  udpStatus: 'untested',
                },
              ],
            },
            {
              id: `${newNodeId}-2`,
              sourceId: srcId,
              name: `${payload.name.trim() || '新来源'} · 节点 02`,
              connectionDefs: [
                {
                  id: `cd-${Date.now()}-2`,
                  protocol: '示例协议 B',
                  endpointMasked: 'n2.example.invalid:8443',
                  tcpStatus: 'untested',
                  udpStatus: 'untested',
                },
              ],
            },
          ],
          refreshChanges: [
            {
              id: `chg-${Date.now()}`,
              kind: 'added',
              targetName: '首次导入 2 个逻辑节点',
              impact: '未检测即可被代理组与配置选择',
            },
          ],
        };
        return { ...prev, sources: [resultSource, ...prev.sources] };
      });
      message.success('来源导入/追加成功，已保留原始记录（未强制等待连通检测）。');
      return resultSource;
    },
    []
  );

  const refreshSourceEntry = useCallback(
    (sourceId: string, entryId?: string, simulateFail = false) => {
      const time = nowTimeLabel();
      setDb((prev) => ({
        ...prev,
        sources: prev.sources.map((s) => {
          if (s.id !== sourceId) return s;
          return {
            ...s,
            entries: s.entries.map((e) => {
              if (entryId && e.id !== entryId) return e;
              if (e.inputType !== 'url') return e;
              if (simulateFail) {
                return {
                  ...e,
                  refreshStatus: 'failed',
                  lastRefreshTime: time,
                  errorReason: '模拟刷新失败：请求超时，保留最近有效快照',
                };
              }
              return {
                ...e,
                refreshStatus: 'updated',
                lastRefreshTime: time,
                lastSuccessTime: time,
                errorReason: undefined,
              };
            }),
          };
        }),
      }));
      if (simulateFail) {
        message.warning('模拟刷新失败：已保留最近有效快照与失败原因。');
      } else {
        message.success('来源刷新完成（独立于节点连通检测）。');
      }
    },
    []
  );

  const refreshAllSources = useCallback(() => {
    const time = nowTimeLabel();
    setDb((prev) => ({
      ...prev,
      sources: prev.sources.map((s) => ({
        ...s,
        entries: s.entries.map((e) =>
          e.inputType === 'url' && e.refreshStatus !== 'failed'
            ? { ...e, refreshStatus: 'no_change', lastRefreshTime: time }
            : e
        ),
      })),
    }));
    message.success('全部可刷新入口已尝试更新（失败入口保留各自快照与原因）。');
  }, []);

  const cancelDetection = useCallback(() => {
    if (detectTimerRef.current) {
      window.clearTimeout(detectTimerRef.current);
      detectTimerRef.current = null;
    }
    setDetectState({ running: false });
    message.info('已取消当前检测任务，未完成的节点保持原检测状态。');
  }, []);

  const startDetection = useCallback((sourceId: string, nodeId?: string) => {
    if (detectTimerRef.current) {
      window.clearTimeout(detectTimerRef.current);
    }
    setDetectState({
      running: true,
      sourceId,
      progressText: nodeId ? '正在检测选中逻辑节点…' : '正在检测来源下全部连接定义…',
    });
    const time = nowTimeLabel();
    detectTimerRef.current = window.setTimeout(() => {
      setDb((prev) => ({
        ...prev,
        sources: prev.sources.map((s) => {
          if (s.id !== sourceId) return s;
          return {
            ...s,
            logicalNodes: s.logicalNodes.map((n) => {
              if (nodeId && n.id !== nodeId) return n;
              return {
                ...n,
                lastDetectTime: time,
                connectionDefs: n.connectionDefs.map((cd, idx) => {
                  if (cd.tcpStatus === 'untested') {
                    return {
                      ...cd,
                      tcpStatus: idx % 2 === 0 ? 'passed' : 'unconfirmed',
                      tcpLatencyMs: idx % 2 === 0 ? 74 : undefined,
                      udpStatus: idx % 2 === 0 ? 'passed' : 'unconfirmed',
                      exitIp: idx % 2 === 0 ? '192.0.2.77' : undefined,
                      geoRef: idx % 2 === 0 ? '新加坡（示例）' : undefined,
                      detectTime: time,
                      errorReason: idx % 2 === 0 ? undefined : 'UDP 目标未返回响应',
                    };
                  }
                  return { ...cd, detectTime: time };
                }),
              };
            }),
          };
        }),
      }));
      setDetectState({ running: false });
      detectTimerRef.current = null;
      message.success('独立检测完成（仅更新检测结果，不改变选择或产物）。');
    }, 900);
  }, []);

  // --- Public Groups ---
  const savePublicGroup = useCallback((group: ProxyGroup) => {
    const time = nowTimeLabel();
    setDb((prev) => {
      const nextGroups = prev.publicGroups.map((g) => (g.id === group.id ? group : g));
      const nextDb = { ...prev, publicGroups: nextGroups };
      return {
        ...nextDb,
        configs: nextDb.configs.map((c) => ({
          ...c,
          targets: recomputeConfigTargets(nextDb, c, time),
        })),
      };
    });
    message.success(`公共代理组「${group.name}」已独立保存。`);
  }, []);

  const createPublicGroup = useCallback((group: Omit<ProxyGroup, 'id'>): ProxyGroup => {
    const created: ProxyGroup = { ...group, id: `grp-${Date.now()}`, ownership: 'public' };
    setDb((prev) => ({ ...prev, publicGroups: [created, ...prev.publicGroups] }));
    message.success(`已创建公共代理组「${created.name}」`);
    return created;
  }, []);

  const deletePublicGroup = useCallback((groupId: string) => {
    const time = nowTimeLabel();
    setDb((prev) => {
      const targetName = prev.publicGroups.find((g) => g.id === groupId)?.name || groupId;
      const nextPublicGroups = prev.publicGroups
        .filter((g) => g.id !== groupId)
        .map((g) => ({
          ...g,
          members: g.members.map((m) =>
            m.kind === 'subgroup' && m.refId === groupId
              ? { ...m, missing: true, labelFallback: targetName }
              : m
          ),
        }));
      const nextConfigs = prev.configs.map((c) => {
        const nextScope = c.scope.map((s) =>
          s.kind === 'public_group' && s.refId === groupId
            ? { ...s, missing: true, labelFallback: targetName }
            : s
        );
        const nextRouteBindings = { ...c.routeBindings };
        Object.keys(nextRouteBindings).forEach((k) => {
          const b = nextRouteBindings[k];
          if (b?.kind === 'group' && b.refId === groupId) {
            nextRouteBindings[k] = { ...b, missing: true, labelFallback: targetName };
          }
        });
        const nextDnsBindings = { ...c.dnsBindings };
        Object.keys(nextDnsBindings).forEach((k) => {
          const b = nextDnsBindings[k];
          if (b?.kind === 'group' && b.refId === groupId) {
            nextDnsBindings[k] = { ...b, missing: true, labelFallback: targetName };
          }
        });
        const updated = {
          ...c,
          scope: nextScope,
          routeBindings: nextRouteBindings,
          dnsBindings: nextDnsBindings,
        };
        return { ...updated, targets: recomputeConfigTargets({ ...prev, publicGroups: nextPublicGroups }, updated, time) };
      });
      return { ...prev, publicGroups: nextPublicGroups, configs: nextConfigs };
    });
    message.warning('已删除公共代理组；原引用位置已保留缺失标识，未自动解绑。');
  }, []);

  const promotePrivateGroup = useCallback(
    (configId: string, privateGroupId: string, mode: 'copy' | 'convert') => {
      setDb((prev) => {
        const cfg = prev.configs.find((c) => c.id === configId);
        const pg = cfg?.privateGroups.find((g) => g.id === privateGroupId);
        if (!cfg || !pg) return prev;

        if (mode === 'copy') {
          const newPub: ProxyGroup = {
            ...pg,
            id: `grp-${Date.now()}`,
            name: `${pg.name}（公共副本）`,
            ownership: 'public',
            ownerConfigId: undefined,
            members: pg.members.map((m) => ({ ...m })),
          };
          message.success(`已复制为公共代理组「${newPub.name}」，原配置私有组保留。`);
          return { ...prev, publicGroups: [newPub, ...prev.publicGroups] };
        }

        const converted: ProxyGroup = {
          ...pg,
          ownership: 'public',
          ownerConfigId: undefined,
          members: pg.members.map((m) => ({ ...m })),
        };
        const nextConfigs = prev.configs.map((c) => {
          if (c.id !== configId) return c;
          return {
            ...c,
            privateGroups: c.privateGroups.filter((g) => g.id !== privateGroupId),
            scope: [...c.scope, { id: `sc-${Date.now()}`, kind: 'public_group' as const, refId: converted.id }],
          };
        });
        message.success(`已将「${pg.name}」转换为公共代理组，原配置改为公共引用。`);
        return {
          ...prev,
          publicGroups: [converted, ...prev.publicGroups],
          configs: nextConfigs,
        };
      });
    },
    []
  );

  // --- Rules ---
  const saveRuleNode = useCallback((node: RuleNode) => {
    setDb((prev) => ({
      ...prev,
      ruleNodes: prev.ruleNodes.map((n) => (n.id === node.id ? node : n)),
    }));
    message.success(`规则集节点「${node.name}」已保存。`);
  }, []);

  const createRuleNode = useCallback((node: Omit<RuleNode, 'id'>): RuleNode => {
    const created: RuleNode = { ...node, id: `rn-${Date.now()}` };
    setDb((prev) => ({ ...prev, ruleNodes: [created, ...prev.ruleNodes] }));
    message.success(`已创建规则集节点「${created.name}」`);
    return created;
  }, []);

  const deleteRuleNode = useCallback((nodeId: string) => {
    setDb((prev) => {
      const name = prev.ruleNodes.find((n) => n.id === nodeId)?.name || nodeId;
      const markMissing = (rs: RuleSet): RuleSet => ({
        ...rs,
        items: rs.items.map((it) =>
          it.kind === 'rule_node' && it.refId === nodeId ? { ...it, missing: true, labelFallback: name } : it
        ),
      });
      return {
        ...prev,
        ruleNodes: prev.ruleNodes.filter((n) => n.id !== nodeId),
        publicRuleSets: prev.publicRuleSets.map(markMissing),
        privateRuleSets: prev.privateRuleSets.map(markMissing),
      };
    });
    message.warning('已删除规则集节点，原引用已保留缺失标识。');
  }, []);

  const savePublicRuleSet = useCallback((rs: RuleSet) => {
    setDb((prev) => ({
      ...prev,
      publicRuleSets: prev.publicRuleSets.map((x) => (x.id === rs.id ? rs : x)),
    }));
    message.success(`公共规则集「${rs.name}」已保存。`);
  }, []);

  const createPublicRuleSet = useCallback((rs: Omit<RuleSet, 'id'>): RuleSet => {
    const created: RuleSet = { ...rs, id: `rs-${Date.now()}`, ownership: 'public' };
    setDb((prev) => ({ ...prev, publicRuleSets: [created, ...prev.publicRuleSets] }));
    message.success(`已创建公共规则集「${created.name}」`);
    return created;
  }, []);

  const deletePublicRuleSet = useCallback((rsId: string) => {
    setDb((prev) => ({
      ...prev,
      publicRuleSets: prev.publicRuleSets.filter((x) => x.id !== rsId),
    }));
    message.warning('已删除公共规则集。');
  }, []);

  const promotePrivateRuleSet = useCallback(
    (policyId: string, privateSetId: string, mode: 'copy' | 'convert') => {
      setDb((prev) => {
        const prs = prev.privateRuleSets.find((x) => x.id === privateSetId && x.ownerPolicyId === policyId);
        if (!prs) return prev;
        if (mode === 'copy') {
          const copied: RuleSet = {
            ...prs,
            id: `rs-${Date.now()}`,
            name: `${prs.name}（公共副本）`,
            ownership: 'public',
            ownerPolicyId: undefined,
          };
          message.success(`已复制为公共规则集「${copied.name}」。`);
          return { ...prev, publicRuleSets: [copied, ...prev.publicRuleSets] };
        }
        const converted: RuleSet = {
          ...prs,
          ownership: 'public',
          ownerPolicyId: undefined,
        };
        message.success(`已将「${prs.name}」转换为公共规则集。`);
        return {
          ...prev,
          privateRuleSets: prev.privateRuleSets.filter((x) => x.id !== privateSetId),
          publicRuleSets: [converted, ...prev.publicRuleSets],
        };
      });
    },
    []
  );

  // --- Routing & DNS ---
  const saveRoutingPolicy = useCallback((policy: RoutingPolicy, privateRuleSetsForPolicy?: RuleSet[]) => {
    const time = nowTimeLabel();
    setDb((prev) => {
      const nextPolicies = prev.routingPolicies.map((p) => (p.id === policy.id ? policy : p));
      const nextPrivateSets = privateRuleSetsForPolicy
        ? [
            ...prev.privateRuleSets.filter((s) => s.ownerPolicyId !== policy.id),
            ...privateRuleSetsForPolicy,
          ]
        : prev.privateRuleSets;
      const nextDb = { ...prev, routingPolicies: nextPolicies, privateRuleSets: nextPrivateSets };
      return {
        ...nextDb,
        configs: nextDb.configs.map((c) =>
          c.routingPolicyId === policy.id
            ? { ...c, targets: recomputeConfigTargets(nextDb, c, time) }
            : c
        ),
      };
    });
    message.success(`分流策略「${policy.name}」及所属私有规则集已保存。`);
  }, []);

  const createRoutingPolicy = useCallback((name: string): RoutingPolicy => {
    const created: RoutingPolicy = {
      id: `pol-${Date.now()}`,
      name: name.trim() || '新建分流策略',
      categories: [
        { id: `cat-${Date.now()}-fb`, name: '其他流量', ruleRefs: [], isFallback: true },
      ],
    };
    setDb((prev) => ({ ...prev, routingPolicies: [created, ...prev.routingPolicies] }));
    message.success(`已创建分流策略「${created.name}」`);
    return created;
  }, []);

  const duplicateRoutingPolicy = useCallback((policyId: string): RoutingPolicy | undefined => {
    let created: RoutingPolicy | undefined;
    setDb((prev) => {
      const orig = prev.routingPolicies.find((p) => p.id === policyId);
      if (!orig) return prev;
      const newId = `pol-${Date.now()}`;
      created = {
        ...orig,
        id: newId,
        name: `${orig.name}（副本）`,
        categories: orig.categories.map((c, idx) => ({
          ...c,
          id: `cat-${newId}-${idx}`,
          ruleRefs: c.ruleRefs.map((r) => ({ ...r })),
        })),
      };
      return { ...prev, routingPolicies: [created, ...prev.routingPolicies] };
    });
    if (created) message.success(`已复制分流策略「${created.name}」`);
    return created;
  }, []);

  const deleteRoutingPolicy = useCallback((policyId: string) => {
    setDb((prev) => ({
      ...prev,
      routingPolicies: prev.routingPolicies.filter((p) => p.id !== policyId),
      privateRuleSets: prev.privateRuleSets.filter((s) => s.ownerPolicyId !== policyId),
    }));
    message.warning('已删除分流策略及其所属私有规则集。');
  }, []);

  const saveDnsPolicy = useCallback((policy: DnsPolicy) => {
    const time = nowTimeLabel();
    setDb((prev) => {
      const nextDns = prev.dnsPolicies.map((p) => (p.id === policy.id ? policy : p));
      const nextDb = { ...prev, dnsPolicies: nextDns };
      return {
        ...nextDb,
        configs: nextDb.configs.map((c) =>
          c.dnsPolicyId === policy.id
            ? { ...c, targets: recomputeConfigTargets(nextDb, c, time) }
            : c
        ),
      };
    });
    message.success(`DNS 策略「${policy.name}」已保存。`);
  }, []);

  const createDnsPolicy = useCallback((name: string): DnsPolicy => {
    const resId = `res-${Date.now()}`;
    const created: DnsPolicy = {
      id: `dns-${Date.now()}`,
      name: name.trim() || '新建 DNS 策略',
      resolvers: [
        {
          id: resId,
          name: '系统解析器',
          protocol: 'system',
          address: 'system://local',
          logicalOutboundNeedId: `need-${Date.now()}`,
          logicalOutboundNeedLabel: '本地解析',
        },
      ],
      rules: [{ id: `dr-${Date.now()}`, matchLabel: '默认未命中', resolverId: resId, isDefault: true }],
    };
    setDb((prev) => ({ ...prev, dnsPolicies: [created, ...prev.dnsPolicies] }));
    message.success(`已创建 DNS 策略「${created.name}」`);
    return created;
  }, []);

  const deleteDnsPolicy = useCallback((policyId: string) => {
    setDb((prev) => ({
      ...prev,
      dnsPolicies: prev.dnsPolicies.filter((p) => p.id !== policyId),
    }));
    message.warning('已删除 DNS 策略。');
  }, []);

  const updateSettings = useCallback((patch: Partial<AppSettings>) => {
    setDb((prev) => ({ ...prev, settings: { ...prev.settings, ...patch } }));
    message.success('设置已更新（本地模拟状态）。');
  }, []);

  const value = useMemo<AppContextValue>(
    () => ({
      db,
      presetKey,
      resetPreset,
      route,
      history,
      canGoBack: history.length > 0,
      navigate,
      goBack,
      updateListState,
      setDirtyGuard,
      mainScrollRef,
      saveConfig,
      createConfig,
      duplicateConfig,
      deleteConfig,
      toggleTargetAccess,
      resetTargetUrl,
      removeTarget,
      addTarget,
      exportTargetFile,
      importOrAppendSource,
      refreshSourceEntry,
      refreshAllSources,
      detectState,
      startDetection,
      cancelDetection,
      savePublicGroup,
      createPublicGroup,
      deletePublicGroup,
      promotePrivateGroup,
      saveRuleNode,
      createRuleNode,
      deleteRuleNode,
      savePublicRuleSet,
      createPublicRuleSet,
      deletePublicRuleSet,
      promotePrivateRuleSet,
      saveRoutingPolicy,
      createRoutingPolicy,
      duplicateRoutingPolicy,
      deleteRoutingPolicy,
      saveDnsPolicy,
      createDnsPolicy,
      deleteDnsPolicy,
      updateSettings,
    }),
    [
      db,
      presetKey,
      resetPreset,
      route,
      history,
      navigate,
      goBack,
      updateListState,
      setDirtyGuard,
      saveConfig,
      createConfig,
      duplicateConfig,
      deleteConfig,
      toggleTargetAccess,
      resetTargetUrl,
      removeTarget,
      addTarget,
      exportTargetFile,
      importOrAppendSource,
      refreshSourceEntry,
      refreshAllSources,
      detectState,
      startDetection,
      cancelDetection,
      savePublicGroup,
      createPublicGroup,
      deletePublicGroup,
      promotePrivateGroup,
      saveRuleNode,
      createRuleNode,
      deleteRuleNode,
      savePublicRuleSet,
      createPublicRuleSet,
      deletePublicRuleSet,
      promotePrivateRuleSet,
      saveRoutingPolicy,
      createRoutingPolicy,
      duplicateRoutingPolicy,
      deleteRoutingPolicy,
      saveDnsPolicy,
      createDnsPolicy,
      deleteDnsPolicy,
      updateSettings,
    ]
  );

  const handleLeaveDiscard = () => {
    dirtyGuard.onDiscard?.();
    setDirtyGuard({ isDirty: false });
    const nav = pendingNav;
    setPendingNav(null);
    if (nav?.type === 'back') performBack();
    else if (nav?.next) applyRoute(nav.next, nav.replace);
  };

  const handleLeaveSave = async () => {
    const ok = dirtyGuard.onSave ? await dirtyGuard.onSave() : true;
    if (!ok) {
      setPendingNav(null);
      return;
    }
    setDirtyGuard({ isDirty: false });
    const nav = pendingNav;
    setPendingNav(null);
    if (nav?.type === 'back') performBack();
    else if (nav?.next) applyRoute(nav.next, nav.replace);
  };

  return (
    <AppStateContext.Provider value={value}>
      {children}
      <Modal
        open={Boolean(pendingNav)}
        title="存在未保存修改"
        onCancel={() => setPendingNav(null)}
        footer={[
          <Button key="continue" onClick={() => setPendingNav(null)}>
            继续编辑
          </Button>,
          <Button key="discard" danger onClick={handleLeaveDiscard}>
            放弃修改
          </Button>,
          <Button key="save" type="primary" onClick={handleLeaveSave}>
            保存修改
          </Button>,
        ]}
      >
        <p style={{ marginTop: 8 }}>
          当前工作空间（{dirtyGuard.label || '草稿'}）存在尚未保存的修改。保存后才会生效并触发相关目标重新计算；放弃将取消当前草稿及未保存的所属私有资源。
        </p>
      </Modal>
    </AppStateContext.Provider>
  );
};

export function useAppState(): AppContextValue {
  const ctx = useContext(AppStateContext);
  if (!ctx) throw new Error('useAppState must be used within AppStateProvider');
  return ctx;
}

export type { ConfigTab, SourceTab, RuleTab };
