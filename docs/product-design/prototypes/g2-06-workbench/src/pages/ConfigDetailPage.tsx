import React, { useEffect, useState } from 'react';
import {
  ApiOutlined,
  AppstoreOutlined,
  ArrowRightOutlined,
  BranchesOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  CodeOutlined,
  CopyOutlined,
  DatabaseOutlined,
  DeleteOutlined,
  DownloadOutlined,
  EditOutlined,
  ExclamationCircleOutlined,
  FileTextOutlined,
  GlobalOutlined,
  LinkOutlined,
  MoreOutlined,
  PlusOutlined,
  SendOutlined,
  SettingOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import {
  App as AntdApp,
  Button,
  Input,
  Modal,
  Select,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useAppState, type ConfigTab } from '../state/AppStateContext';
import {
  KvGrid,
  NoticeBanner,
  ObjCell,
  OwnershipTag,
  SaveBar,
  StatusBadge,
} from '../components/CommonUI';
import { ContextDrawer } from '../components/ContextDrawer';
import { DetailModal } from '../components/DetailModal';
import {
  GroupMemberPickerDrawer,
  OutboundPickerDrawer,
  ScopePickerDrawer,
} from '../components/UnifiedPickers';
import type { ConfigItem, ProxyGroup, TargetArtifact, TargetFormat } from '../types/domain';
import {
  countConfigNodes,
  findGroupById,
  findNodeById,
  findSourceById,
  getBindingLabel,
  getConfigCompleteness,
} from '../utils/domainHelpers';

function cloneConfig(c: ConfigItem): ConfigItem {
  return JSON.parse(JSON.stringify(c)) as ConfigItem;
}

function getTargetFormatIcon(format: TargetFormat): React.ReactNode {
  if (format === 'mihomo') return <FileTextOutlined aria-hidden="true" />;
  if (format === 'singbox') return <CodeOutlined aria-hidden="true" />;
  return <LinkOutlined aria-hidden="true" />;
}

function renderTargetArtifactPill(t: TargetArtifact): React.ReactNode {
  if (!t.hasValidArtifact) {
    return (
      <span className="rl-pill err">
        <ExclamationCircleOutlined aria-hidden="true" />
        尚无有效产物
      </span>
    );
  }
  if (t.isStale) {
    return (
      <span className="rl-pill warn">
        <ClockCircleOutlined aria-hidden="true" />
        保留旧产物 · {t.lastValidTime}
      </span>
    );
  }
  return (
    <span className="rl-pill ok">
      <CheckCircleOutlined aria-hidden="true" />
      最新 · {t.lastValidTime}
    </span>
  );
}

export const ConfigDetailPage: React.FC = () => {
  const { message } = AntdApp.useApp();
  const {
    db,
    route,
    navigate,
    saveConfig,
    setDirtyGuard,
    toggleTargetAccess,
    resetTargetUrl,
    removeTarget,
    addTarget,
    exportTargetFile,
    promotePrivateGroup,
  } = useAppState();

  const savedConfig = db.configs.find((c) => c.id === route.objectId);

  const [draft, setDraft] = useState<ConfigItem | null>(() =>
    savedConfig ? cloneConfig(savedConfig) : null
  );
  const [isDirty, setIsDirty] = useState(false);

  // Sync draft when switching config or when savedConfig changes externally (and not dirty)
  useEffect(() => {
    if (!savedConfig) {
      setDraft(null);
      setIsDirty(false);
      return;
    }
    if (!isDirty) {
      setDraft(cloneConfig(savedConfig));
    }
  }, [savedConfig, isDirty]);

  // Sub-editor state for private group inside parent draft
  const [editingPrivateGroupId, setEditingPrivateGroupId] = useState<string | null>(null);
  const [pgPickerOpen, setPgPickerOpen] = useState(false);

  // Drawers & Modals
  const [scopePickerOpen, setScopePickerOpen] = useState(false);
  const [outboundCtx, setOutboundCtx] = useState<{
    kind: 'route' | 'dns';
    key: string;
    label: string;
  } | null>(null);
  const [diagTarget, setDiagTarget] = useState<TargetArtifact | null>(null);
  const [targetMenuTarget, setTargetMenuTarget] = useState<TargetArtifact | null>(null);
  const [confirmAction, setConfirmAction] = useState<{
    type: 'reset_url' | 'remove_target';
    target: TargetArtifact;
  } | null>(null);
  const [promoteModalGroup, setPromoteModalGroup] = useState<ProxyGroup | null>(null);
  const [promoteMode, setPromoteMode] = useState<'copy' | 'convert'>('copy');

  const activeTab = (route.tab as ConfigTab) || 'overview';

  const handleSave = React.useCallback((): boolean => {
    if (!draft) return false;
    const ok = saveConfig(draft);
    if (ok) {
      setIsDirty(false);
      setDirtyGuard({ isDirty: false });
    }
    return ok;
  }, [draft, saveConfig, setDirtyGuard]);

  const handleDiscard = React.useCallback(() => {
    if (savedConfig) {
      setDraft(cloneConfig(savedConfig));
    }
    setIsDirty(false);
    setEditingPrivateGroupId(null);
    setDirtyGuard({ isDirty: false });
  }, [savedConfig, setDirtyGuard]);

  useEffect(() => {
    setDirtyGuard({
      isDirty,
      label: draft?.name || '配置草稿',
      onSave: handleSave,
      onDiscard: handleDiscard,
    });
    return () => setDirtyGuard({ isDirty: false });
  }, [isDirty, draft?.name, handleSave, handleDiscard, setDirtyGuard]);

  const updateDraft = (updater: (prev: ConfigItem) => ConfigItem) => {
    setDraft((prev) => {
      if (!prev) return prev;
      return updater(prev);
    });
    setIsDirty(true);
  };

  if (!savedConfig || !draft) {
    return null;
  }

  const nodeCount = countConfigNodes(db, draft);
  const comp = getConfigCompleteness(db, draft);
  const routingPolicy = db.routingPolicies.find((p) => p.id === draft.routingPolicyId);
  const dnsPolicy = db.dnsPolicies.find((p) => p.id === draft.dnsPolicyId);
  const failedTargets = savedConfig.targets.filter((t) => t.lastAttemptStatus === 'failed');

  const missingFormats = (['mihomo', 'singbox', 'uri'] as TargetFormat[]).filter(
    (fmt) => !savedConfig.targets.some((t) => t.format === fmt)
  );

  return (
    <div className="rl-expanded-card">
      <Tabs
        size="small"
        animated={false}
        activeKey={activeTab}
        onChange={(key) =>
          navigate(
            { section: 'configs', view: 'detail', objectId: savedConfig.id, tab: key },
            { replace: true, skipGuard: true }
          )
        }
        items={[
          {
            key: 'overview',
            label: (
              <span className="rl-tab-label">
                <AppstoreOutlined aria-hidden="true" />
                概览
              </span>
            ),
          },
          {
            key: 'scope',
            label: (
              <span className="rl-tab-label">
                <DatabaseOutlined aria-hidden="true" />
                代理资源
              </span>
            ),
          },
          {
            key: 'binding',
            label: (
              <span className="rl-tab-label">
                <BranchesOutlined aria-hidden="true" />
                分流策略
              </span>
            ),
          },
          {
            key: 'dnsbind',
            label: (
              <span className="rl-tab-label">
                <ApiOutlined aria-hidden="true" />
                DNS 策略
              </span>
            ),
          },
          {
            key: 'targets',
            label: (
              <span className="rl-tab-label">
                <SendOutlined aria-hidden="true" />
                目标产物 ({savedConfig.targets.length})
              </span>
            ),
          },
        ]}
      />

      {activeTab === 'overview' && (
        <div>
          {isDirty && (
            <NoticeBanner
              title="存在未保存的配置草稿"
              description="当前概览展示的是草稿中的定义；保存后将自动按实际依赖重新计算三个目标。"
            />
          )}
          {failedTargets.length > 0 && (
            <NoticeBanner
              tone="warn"
              title={`${failedTargets.map((t) => t.name).join('、')} 最近生成失败`}
              description={
                failedTargets[0].lastError ||
                '受影响目标保留最近有效产物（若有）；其他目标独立更新。'
              }
              action={
                <Button
                  type="link"
                  size="small"
                  onClick={() => setDiagTarget(failedTargets[0])}
                >
                  查看原因
                </Button>
              }
            />
          )}

          <div className="rl-mini-grid">
            <div className="rl-mini-card">
              <div className="rl-mini-card-head">
                <span className="rl-mini-card-title">
                  <span className="rl-icon-badge" aria-hidden="true">
                    <DatabaseOutlined />
                  </span>
                  代理资源
                </span>
                <Tooltip title="管理代理资源">
                  <Button
                    type="text"
                    size="small"
                    icon={<SettingOutlined aria-hidden="true" />}
                    aria-label="管理代理资源"
                    onClick={() =>
                      navigate(
                        { section: 'configs', view: 'detail', objectId: savedConfig.id, tab: 'scope' },
                        { replace: true, skipGuard: true }
                      )
                    }
                  />
                </Tooltip>
              </div>
              <div className="rl-mini-metrics">
                <div className="rl-mini-metric-row">
                  <span className="rl-mini-metric-label">范围条目</span>
                  <span className="rl-mini-metric-val">
                    {draft.scope.length} 项 · {nodeCount} 个逻辑节点
                  </span>
                </div>
                <div className="rl-mini-metric-row">
                  <span className="rl-mini-metric-label">公共组</span>
                  <span className="rl-mini-metric-val">
                    {draft.scope
                      .filter((s) => s.kind === 'public_group')
                      .map((s) => findGroupById(db, s.refId)?.name || s.labelFallback || s.refId)
                      .join('、') || '无'}
                  </span>
                </div>
                <div className="rl-mini-metric-row">
                  <span className="rl-mini-metric-label">私有组</span>
                  <span className="rl-mini-metric-val">
                    {draft.privateGroups.map((g) => g.name).join('、') || '无'}
                  </span>
                </div>
              </div>
            </div>

            <div className="rl-mini-card">
              <div className="rl-mini-card-head">
                <span className="rl-mini-card-title">
                  <span className="rl-icon-badge" aria-hidden="true">
                    <BranchesOutlined />
                  </span>
                  策略绑定
                </span>
                <Tooltip title="编辑策略绑定">
                  <Button
                    type="text"
                    size="small"
                    icon={<EditOutlined aria-hidden="true" />}
                    aria-label="编辑策略绑定"
                    onClick={() =>
                      navigate(
                        { section: 'configs', view: 'detail', objectId: savedConfig.id, tab: 'binding' },
                        { replace: true, skipGuard: true }
                      )
                    }
                  />
                </Tooltip>
              </div>
              <div className="rl-mini-metrics">
                <div className="rl-mini-metric-row">
                  <span className="rl-mini-metric-label">分流策略</span>
                  <span className="rl-mini-metric-val">
                    {routingPolicy ? `${routingPolicy.name} (${routingPolicy.categories.length})` : '未选择'}
                  </span>
                </div>
                <div className="rl-mini-metric-row">
                  <span className="rl-mini-metric-label">分类绑定</span>
                  <span className={`rl-pill ${comp.routeBoundCount === comp.routeTotalCount ? 'ok' : 'warn'}`}>
                    {comp.routeBoundCount === comp.routeTotalCount ? (
                      <CheckCircleOutlined aria-hidden="true" />
                    ) : (
                      <ExclamationCircleOutlined aria-hidden="true" />
                    )}
                    {comp.routeBoundCount} / {comp.routeTotalCount} 完成
                  </span>
                </div>
                <div className="rl-mini-metric-row">
                  <span className="rl-mini-metric-label">DNS 策略</span>
                  <span className="rl-mini-metric-val">
                    {dnsPolicy ? (
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexWrap: 'wrap', justifyContent: 'flex-end' }}>
                        <span>{dnsPolicy.name}</span>
                        <span className={`rl-pill ${comp.dnsBoundCount === comp.dnsTotalCount ? 'ok' : 'warn'}`}>
                          {comp.dnsBoundCount === comp.dnsTotalCount ? (
                            <CheckCircleOutlined aria-hidden="true" />
                          ) : (
                            <ExclamationCircleOutlined aria-hidden="true" />
                          )}
                          {comp.dnsBoundCount === comp.dnsTotalCount
                            ? `${comp.dnsBoundCount}/${comp.dnsTotalCount}`
                            : `${comp.dnsTotalCount - comp.dnsBoundCount} 项待绑定`}
                        </span>
                      </span>
                    ) : (
                      '未启用'
                    )}
                  </span>
                </div>
              </div>
            </div>
          </div>

          <div className="rl-subcard">
            <div className="rl-subcard-head">
              <span className="rl-tab-label">
                <SendOutlined aria-hidden="true" style={{ color: 'var(--brand-primary)' }} />
                三个目标 · 独立维护
              </span>
              <Button
                type="link"
                size="small"
                icon={<ArrowRightOutlined aria-hidden="true" />}
                iconPlacement="end"
                onClick={() =>
                  navigate(
                    { section: 'configs', view: 'detail', objectId: savedConfig.id, tab: 'targets' },
                    { replace: true, skipGuard: true }
                  )
                }
              >
                全部目标操作
              </Button>
            </div>
            <div>
              {savedConfig.targets.map((t) => (
                <div key={t.id} className="rl-overview-target-row">
                  <div style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                    <span style={{ color: 'var(--brand-primary)', fontSize: 14, display: 'inline-flex' }}>
                      {getTargetFormatIcon(t.format)}
                    </span>
                    <Typography.Text strong>{t.name}</Typography.Text>
                    <Tag style={{ marginInlineEnd: 0 }}>{t.extLabel}</Tag>
                  </div>
                  <div className="rl-pill-row" style={{ marginTop: 0 }}>
                    <span className={`rl-pill ${t.lastAttemptStatus === 'success' ? 'ok' : 'err'}`}>
                      {t.lastAttemptStatus === 'success' ? (
                        <CheckCircleOutlined aria-hidden="true" />
                      ) : (
                        <CloseCircleOutlined aria-hidden="true" />
                      )}
                      {t.lastAttemptStatus === 'success' ? '成功' : '失败'}
                    </span>
                    {renderTargetArtifactPill(t)}
                    <span className={`rl-pill ${t.accessEnabled ? 'ok' : 'neutral'}`}>
                      {t.accessEnabled ? (
                        <GlobalOutlined aria-hidden="true" />
                      ) : (
                        <StopOutlined aria-hidden="true" />
                      )}
                      {t.accessEnabled ? '已启用' : '已停用'}
                    </span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      {activeTab === 'scope' && (
        <div>
          {isDirty && (
            <NoticeBanner
              title="编辑中 · 修改尚未生效"
              description="配置私有组随当前配置一起保存或放弃；公共来源与公共代理组在各自页面独立保存。"
            />
          )}

          <div className="rl-panel">
            <div className="rl-panel-head">
              <h2>配置基本信息</h2>
            </div>
            <div className="rl-panel-pad" style={{ display: 'grid', gap: 12, maxWidth: 540 }}>
              <div>
                <label htmlFor="cfg-edit-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                  配置名称
                </label>
                <Input
                  id="cfg-edit-name"
                  value={draft.name}
                  onChange={(e) => updateDraft((p) => ({ ...p, name: e.target.value }))}
                />
              </div>
              <div>
                <label htmlFor="cfg-edit-desc" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                  配置说明
                </label>
                <Input
                  id="cfg-edit-desc"
                  value={draft.description}
                  onChange={(e) => updateDraft((p) => ({ ...p, description: e.target.value }))}
                />
              </div>
            </div>
          </div>

          <div className="rl-panel">
            <div className="rl-panel-head">
              <h2>资源范围 ({draft.scope.length})</h2>
              <Button type="primary" size="small" onClick={() => setScopePickerOpen(true)}>
                ＋ 调整资源范围
              </Button>
            </div>
            <div className="rl-table-scroll">
              <Table
                rowKey="id"
                pagination={false}
                size="small"
                dataSource={draft.scope}
                locale={{ emptyText: '尚未添加资源范围，点击右上角「调整资源范围」' }}
                columns={[
                  {
                    title: '对象',
                    key: 'obj',
                    render: (_, item) => {
                      if (item.kind === 'dynamic_source') {
                        const s = findSourceById(db, item.refId);
                        return (
                          <ObjCell
                            title={s?.name || item.labelFallback || item.refId}
                            subtitle={s ? `${s.logicalNodes.length} 个逻辑节点` : '来源已移除'}
                          />
                        );
                      }
                      if (item.kind === 'fixed_node') {
                        const n = findNodeById(db, item.refId);
                        return (
                          <ObjCell
                            title={n?.name || item.labelFallback || item.refId}
                            subtitle="固定节点引用"
                          />
                        );
                      }
                      const g = findGroupById(db, item.refId);
                      return (
                        <ObjCell
                          title={g?.name || item.labelFallback || item.refId}
                          subtitle={g ? `公共代理组 · ${g.members.length} 个成员` : '公共组已删除'}
                        />
                      );
                    },
                  },
                  {
                    title: '引用方式',
                    key: 'refType',
                    render: (_, item) =>
                      item.kind === 'dynamic_source'
                        ? '整个来源 · 动态'
                        : item.kind === 'fixed_node'
                        ? '固定选择'
                        : '公共代理组',
                  },
                  {
                    title: '状态 / 归属',
                    key: 'status',
                    render: (_, item) =>
                      item.missing ? (
                        <StatusBadge tone="err" label="引用缺失（请移除或替换）" />
                      ) : (
                        <OwnershipTag ownership="public" />
                      ),
                  },
                  {
                    title: '操作',
                    key: 'op',
                    width: 150,
                    render: (_, item) => (
                      <div style={{ display: 'flex', gap: 4 }}>
                        {item.kind === 'dynamic_source' && !item.missing && (
                          <Button
                            type="link"
                            size="small"
                            onClick={() =>
                              navigate({
                                section: 'sources',
                                view: 'detail',
                                objectId: item.refId,
                                tab: 'entries',
                              })
                            }
                          >
                            查看来源
                          </Button>
                        )}
                        <Button
                          type="link"
                          size="small"
                          danger
                          onClick={() =>
                            updateDraft((prev) => ({
                              ...prev,
                              scope: prev.scope.filter((x) => x.id !== item.id),
                            }))
                          }
                        >
                          移出范围
                        </Button>
                      </div>
                    ),
                  },
                ]}
              />
            </div>
          </div>

          <div className="rl-panel">
            <div className="rl-panel-head">
              <h2>配置私有代理组 ({draft.privateGroups.length})</h2>
              <Button
                size="small"
                icon={<PlusOutlined />}
                onClick={() => {
                  const newPg: ProxyGroup = {
                    id: `pgrp-${Date.now()}`,
                    name: `私有组 ${draft.privateGroups.length + 1}`,
                    ownership: 'private',
                    ownerConfigId: draft.id,
                    mode: 'select',
                    members: [],
                  };
                  updateDraft((prev) => ({
                    ...prev,
                    privateGroups: [...prev.privateGroups, newPg],
                  }));
                  setEditingPrivateGroupId(newPg.id);
                }}
              >
                新建私有组
              </Button>
            </div>
            <div className="rl-table-scroll">
              <Table<ProxyGroup>
                rowKey="id"
                pagination={false}
                size="small"
                dataSource={draft.privateGroups}
                locale={{ emptyText: '暂无配置私有组' }}
                columns={[
                  { title: '名称', dataIndex: 'name' },
                  { title: '模式', dataIndex: 'mode' },
                  {
                    title: '成员',
                    key: 'cnt',
                    render: (_, g) => `${g.members.length} 个成员`,
                  },
                  {
                    title: '操作',
                    key: 'op',
                    width: 140,
                    render: (_, g) => (
                      <div style={{ display: 'flex', gap: 4 }}>
                        <Button
                          type="link"
                          size="small"
                          onClick={() =>
                            setEditingPrivateGroupId((prev) => (prev === g.id ? null : g.id))
                          }
                        >
                          {editingPrivateGroupId === g.id ? '收起卡片' : '编辑'}
                        </Button>
                        <Button
                          type="link"
                          size="small"
                          danger
                          onClick={() =>
                            updateDraft((prev) => ({
                              ...prev,
                              privateGroups: prev.privateGroups.filter((x) => x.id !== g.id),
                            }))
                          }
                        >
                          删除
                        </Button>
                      </div>
                    ),
                  },
                ]}
              />
            </div>
          </div>

          {editingPrivateGroupId && (() => {
            const pg = draft.privateGroups.find((g) => g.id === editingPrivateGroupId);
            if (!pg) return null;
            const existingKeys = new Set(pg.members.map((m) => `${m.kind}:${m.refId}`));
            const updatePg = (patch: Partial<ProxyGroup>) => {
              updateDraft((prev) => ({
                ...prev,
                privateGroups: prev.privateGroups.map((g) =>
                  g.id === pg.id ? { ...g, ...patch } : g
                ),
              }));
            };
            return (
              <DetailModal
                open={Boolean(editingPrivateGroupId)}
                title={`私有代理组 · ${pg.name}`}
                subtitle={`所属配置：${draft.name}（随配置草稿保存或放弃）`}
                width={760}
                onClose={() => setEditingPrivateGroupId(null)}
              >
                <div style={{ display: 'grid', gap: 14 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      随当前配置草稿保存或放弃，不独立提交。
                    </Typography.Text>
                    <Button size="small" type="primary" onClick={() => setPgPickerOpen(true)}>
                      ＋ 添加成员
                    </Button>
                  </div>
                  <div className="rl-cols-2">
                    <div>
                      <label htmlFor="pg-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                        名称
                      </label>
                      <Input
                        id="pg-name"
                        value={pg.name}
                        onChange={(e) => updatePg({ name: e.target.value })}
                      />
                    </div>
                    <div>
                      <label htmlFor="pg-mode" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                        选择方式
                      </label>
                      <Select
                        id="pg-mode"
                        value={pg.mode}
                        style={{ width: '100%' }}
                        onChange={(mode) => updatePg({ mode })}
                        options={[
                          { value: 'select', label: '手动选择' },
                          { value: 'urltest', label: '自动测速' },
                          { value: 'fallback', label: '故障转移' },
                          { value: 'fixed', label: '固定出口' },
                        ]}
                      />
                    </div>
                  </div>
                  <div className="rl-table-scroll">
                    <Table
                      rowKey="id"
                      pagination={false}
                      size="small"
                      dataSource={pg.members}
                      locale={{ emptyText: '暂无成员，点击右上角「＋ 添加成员」' }}
                      columns={[
                        {
                          title: '成员',
                          key: 'name',
                          render: (_, m) =>
                            m.kind === 'dynamic_source'
                              ? findSourceById(db, m.refId)?.name || m.refId
                              : m.kind === 'fixed_node'
                              ? findNodeById(db, m.refId)?.name || m.refId
                              : m.kind === 'subgroup'
                              ? findGroupById(db, m.refId, draft)?.name || m.refId
                              : m.refId,
                        },
                        {
                          title: '引用方式',
                          key: 'kind',
                          render: (_, m) =>
                            m.kind === 'dynamic_source'
                              ? '整个来源 · 动态'
                              : m.kind === 'fixed_node'
                              ? '固定节点'
                              : m.kind === 'subgroup'
                              ? '子组'
                              : '系统内置',
                        },
                        {
                          title: '操作',
                          key: 'op',
                          width: 80,
                          render: (_, m) => (
                            <Button
                              size="small"
                              danger
                              type="link"
                              onClick={() =>
                                updatePg({ members: pg.members.filter((x) => x.id !== m.id) })
                              }
                            >
                              移除
                            </Button>
                          ),
                        },
                      ]}
                    />
                  </div>
                  <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'center' }}>
                    <Button
                      size="small"
                      disabled={isDirty}
                      onClick={() => {
                        setPromoteMode('copy');
                        setPromoteModalGroup(pg);
                      }}
                    >
                      复制为公共组
                    </Button>
                    <Button
                      size="small"
                      disabled={isDirty}
                      onClick={() => {
                        setPromoteMode('convert');
                        setPromoteModalGroup(pg);
                      }}
                    >
                      转换为公共组
                    </Button>
                    {isDirty && (
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        请先保存配置草稿后再执行公共化
                      </Typography.Text>
                    )}
                  </div>
                </div>
                <GroupMemberPickerDrawer
                  open={pgPickerOpen}
                  db={db}
                  currentGroupId={pg.id}
                  ownership="private"
                  existingMemberKeys={existingKeys}
                  onClose={() => setPgPickerOpen(false)}
                  onConfirm={(items) => {
                    updatePg({
                      members: [
                        ...pg.members,
                        ...items.map((it, i) => ({
                          id: `pgm-${Date.now()}-${i}`,
                          kind: it.kind,
                          refId: it.refId,
                        })),
                      ],
                    });
                  }}
                />
                <Modal
                  open={Boolean(promoteModalGroup)}
                  zIndex={1100}
                  title={promoteMode === 'copy' ? '复制为公共代理组' : '转换为公共代理组'}
                  okText={promoteMode === 'copy' ? '确认复制' : '确认转换'}
                  cancelText="取消"
                  onCancel={() => setPromoteModalGroup(null)}
                  onOk={() => {
                    if (promoteModalGroup) {
                      promotePrivateGroup(savedConfig.id, promoteModalGroup.id, promoteMode);
                      setPromoteModalGroup(null);
                      if (promoteMode === 'convert') setEditingPrivateGroupId(null);
                    }
                  }}
                >
                  <p style={{ marginTop: 8 }}>
                    {promoteMode === 'copy'
                      ? '复制：生成新的独立公共代理组身份，原配置私有组保留不变。'
                      : '转换：保留原身份，将所有权移至公共代理组库，当前配置改为公共范围引用。'}
                  </p>
                </Modal>
              </DetailModal>
            );
          })()}

          <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />
        </div>
      )}

      {activeTab === 'binding' && (
        <div>
          <div className="rl-panel">
            <div className="rl-panel-head">
              <h2>分流策略选择</h2>
              {routingPolicy && (
                <Button
                  type="link"
                  size="small"
                  onClick={() =>
                    navigate({ section: 'routes', view: 'detail', objectId: routingPolicy.id })
                  }
                >
                  查看策略定义
                </Button>
              )}
            </div>
            <div className="rl-panel-pad" style={{ maxWidth: 440 }}>
              <Select
                aria-label="选择分流策略"
                style={{ width: '100%' }}
                placeholder="选择分流策略"
                value={draft.routingPolicyId}
                allowClear
                onChange={(polId) => {
                  updateDraft((prev) => {
                    const nextBindings: ConfigItem['routeBindings'] = {};
                    const nextPol = db.routingPolicies.find((p) => p.id === polId);
                    if (nextPol) {
                      nextPol.categories.forEach((cat) => {
                        // Preserve by stable category id only, never guess by name
                        nextBindings[cat.id] = prev.routeBindings[cat.id] ?? null;
                      });
                    }
                    return {
                      ...prev,
                      routingPolicyId: polId,
                      routeBindings: nextBindings,
                    };
                  });
                }}
                options={db.routingPolicies.map((p) => ({
                  value: p.id,
                  label: `${p.name}（${p.categories.length} 个分类）`,
                }))}
              />
            </div>
          </div>

          {routingPolicy && (
            <div className="rl-panel">
              <div className="rl-panel-head">
                <h2>分流策略：{routingPolicy.name}</h2>
              </div>
              <div className="rl-table-scroll">
                <Table
                  rowKey="id"
                  pagination={false}
                  size="small"
                  dataSource={routingPolicy.categories}
                  columns={[
                    {
                      title: '顺序',
                      key: 'order',
                      width: 65,
                      render: (_, __, idx) => String(idx + 1).padStart(2, '0'),
                    },
                    {
                      title: '分类',
                      key: 'name',
                      render: (_, cat) => (
                        <div>
                          <Typography.Text strong>{cat.name}</Typography.Text>
                          {cat.isFallback && (
                            <Tag style={{ marginLeft: 8 }}>唯一兜底</Tag>
                          )}
                        </div>
                      ),
                    },
                    {
                      title: '匹配条件',
                      key: 'rules',
                      render: (_, cat) =>
                        cat.isFallback
                          ? '未命中以上分类的剩余流量'
                          : cat.ruleRefs
                              .map((r) => {
                                if (r.kind === 'rule_node') {
                                  return db.ruleNodes.find((x) => x.id === r.refId)?.name || r.refId;
                                }
                                return (
                                  db.publicRuleSets.find((x) => x.id === r.refId)?.name ||
                                  db.privateRuleSets.find((x) => x.id === r.refId)?.name ||
                                  r.refId
                                );
                              })
                              .join(' / ') || '未指定规则',
                    },
                    {
                      title: '实际出口',
                      key: 'outbound',
                      width: 220,
                      render: (_, cat) => {
                        const info = getBindingLabel(db, draft, draft.routeBindings[cat.id]);
                        return (
                          <Button
                            size="small"
                            danger={info.isMissing}
                            onClick={() =>
                              setOutboundCtx({
                                kind: 'route',
                                key: cat.id,
                                label: `分流分类「${cat.name}」`,
                              })
                            }
                          >
                            {info.label} ▾
                          </Button>
                        );
                      },
                    },
                  ]}
                />
              </div>
            </div>
          )}

          <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />
        </div>
      )}

      {activeTab === 'dnsbind' && (
        <div>
          {comp.dnsBoundCount < comp.dnsTotalCount && (
            <NoticeBanner
              tone="warn"
              title="存在未绑定 DNS 逻辑出口需求"
              description="允许保存未完成定义；受此 DNS 策略影响的目标（如 Mihomo / sing-box）将无法更新产物，纯节点订阅不受影响。"
            />
          )}

          <div className="rl-panel">
            <div className="rl-panel-head">
              <h2>DNS 策略选择（可选）</h2>
              {dnsPolicy && (
                <Button
                  type="link"
                  size="small"
                  onClick={() =>
                    navigate({ section: 'dns', view: 'detail', objectId: dnsPolicy.id })
                  }
                >
                  查看 DNS 策略
                </Button>
              )}
            </div>
            <div className="rl-panel-pad" style={{ maxWidth: 440 }}>
              <Select
                aria-label="选择 DNS 策略"
                style={{ width: '100%' }}
                placeholder="不使用 DNS 策略"
                allowClear
                value={draft.dnsPolicyId}
                onChange={(dnsId) => {
                  updateDraft((prev) => ({
                    ...prev,
                    dnsPolicyId: dnsId,
                    dnsBindings: {},
                  }));
                }}
                options={db.dnsPolicies.map((p) => ({
                  value: p.id,
                  label: `${p.name}（${p.resolvers.length} 个解析器）`,
                }))}
              />
            </div>
          </div>

          {dnsPolicy && (
            <div className="rl-panel">
              <div className="rl-panel-head">
                <h2>{dnsPolicy.name} · 逻辑出口绑定</h2>
              </div>
              <div className="rl-table-scroll">
                <Table
                  rowKey="id"
                  pagination={false}
                  size="small"
                  dataSource={dnsPolicy.resolvers}
                  columns={[
                    { title: '逻辑出口需求', dataIndex: 'logicalOutboundNeedLabel' },
                    { title: '使用解析器', dataIndex: 'name' },
                    { title: '协议', dataIndex: 'protocol' },
                    {
                      title: '实际出口',
                      key: 'outbound',
                      width: 220,
                      render: (_, res) => {
                        const info = getBindingLabel(
                          db,
                          draft,
                          draft.dnsBindings[res.logicalOutboundNeedId]
                        );
                        return (
                          <Button
                            size="small"
                            danger={info.isMissing}
                            onClick={() =>
                              setOutboundCtx({
                                kind: 'dns',
                                key: res.logicalOutboundNeedId,
                                label: `DNS「${res.logicalOutboundNeedLabel}」`,
                              })
                            }
                          >
                            {info.label} ▾
                          </Button>
                        );
                      },
                    },
                  ]}
                />
              </div>
            </div>
          )}

          <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />
        </div>
      )}

      {activeTab === 'targets' && (
        <div>
          {missingFormats.length > 0 && (
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginBottom: 10 }}>
              {missingFormats.map((fmt) => (
                <Button
                  key={fmt}
                  size="small"
                  icon={<PlusOutlined aria-hidden="true" />}
                  onClick={() => addTarget(savedConfig.id, fmt)}
                >
                  重新添加 {fmt === 'mihomo' ? 'Mihomo' : fmt === 'singbox' ? 'sing-box' : '节点订阅'}
                </Button>
              ))}
            </div>
          )}

          <div className="rl-target-list">
            {savedConfig.targets.map((tgt) => (
              <div key={tgt.id} className="rl-target-card">
                <div className="rl-target-card-main">
                  <div className="rl-target-card-left">
                    <span className="rl-fmt-icon" aria-hidden="true">
                      {getTargetFormatIcon(tgt.format)}
                    </span>
                    <div style={{ minWidth: 0 }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                        <Typography.Text strong>{tgt.name}</Typography.Text>
                        <Tag style={{ marginInlineEnd: 0 }}>{tgt.extLabel}</Tag>
                        {tgt.format === 'uri' && (
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            仅依赖代理资源
                          </Typography.Text>
                        )}
                      </div>
                      <div className="rl-pill-row">
                        <span className={`rl-pill ${tgt.lastAttemptStatus === 'success' ? 'ok' : 'err'}`}>
                          {tgt.lastAttemptStatus === 'success' ? (
                            <CheckCircleOutlined aria-hidden="true" />
                          ) : (
                            <CloseCircleOutlined aria-hidden="true" />
                          )}
                          {tgt.lastAttemptStatus === 'success' ? '成功' : '失败'} · {tgt.lastAttemptTime}
                        </span>
                        {renderTargetArtifactPill(tgt)}
                        <span className={`rl-pill ${tgt.accessEnabled ? 'ok' : 'neutral'}`}>
                          {tgt.accessEnabled ? (
                            <GlobalOutlined aria-hidden="true" />
                          ) : (
                            <StopOutlined aria-hidden="true" />
                          )}
                          {tgt.accessEnabled ? '已启用' : '已停用'}
                        </span>
                      </div>
                    </div>
                  </div>

                  <div className="rl-target-card-right">
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                      <Tooltip title="导出文件">
                        <Button
                          size="small"
                          icon={<DownloadOutlined aria-hidden="true" />}
                          aria-label="导出文件"
                          disabled={!tgt.hasValidArtifact}
                          onClick={() => exportTargetFile(savedConfig.id, tgt.id)}
                        />
                      </Tooltip>
                      <Tooltip title="复制地址">
                        <Button
                          size="small"
                          icon={<CopyOutlined aria-hidden="true" />}
                          aria-label="复制地址"
                          disabled={!tgt.hasValidArtifact}
                          onClick={() => {
                            navigator.clipboard?.writeText(tgt.urlTokenMasked).catch(() => {});
                            message.success(`已复制模拟订阅地址：${tgt.urlTokenMasked}`);
                          }}
                        />
                      </Tooltip>
                      <Tooltip title={tgt.accessEnabled ? '停用访问' : '启用访问'}>
                        <Button
                          size="small"
                          icon={
                            tgt.accessEnabled ? (
                              <StopOutlined aria-hidden="true" />
                            ) : (
                              <GlobalOutlined aria-hidden="true" />
                            )
                          }
                          aria-label={tgt.accessEnabled ? '停用访问' : '启用访问'}
                          onClick={() => toggleTargetAccess(savedConfig.id, tgt.id)}
                        />
                      </Tooltip>
                      <Tooltip title="目标操作">
                        <Button
                          size="small"
                          icon={<MoreOutlined aria-hidden="true" />}
                          aria-label="目标操作"
                          onClick={() => setTargetMenuTarget(tgt)}
                        />
                      </Tooltip>
                    </div>
                    <code className="rl-url-chip">{tgt.urlTokenMasked}</code>
                  </div>
                </div>

                {tgt.lastAttemptStatus === 'failed' && tgt.lastError && (
                  <NoticeBanner
                    tone={tgt.hasValidArtifact ? 'warn' : 'err'}
                    title={tgt.hasValidArtifact ? '产物更新失败（保留旧产物）' : '首次生成失败'}
                    description={tgt.lastError}
                    action={
                      <Button type="link" size="small" onClick={() => setDiagTarget(tgt)}>
                        查看诊断
                      </Button>
                    }
                  />
                )}
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Unified Pickers */}
      <ScopePickerDrawer
        open={scopePickerOpen}
        db={db}
        currentScope={draft.scope}
        onClose={() => setScopePickerOpen(false)}
        onConfirm={(nextScope) => updateDraft((prev) => ({ ...prev, scope: nextScope }))}
      />

      <OutboundPickerDrawer
        open={Boolean(outboundCtx)}
        title={`选择实际出口 · ${outboundCtx?.label || ''}`}
        db={db}
        config={draft}
        currentBinding={
          outboundCtx
            ? outboundCtx.kind === 'route'
              ? draft.routeBindings[outboundCtx.key]
              : draft.dnsBindings[outboundCtx.key]
            : undefined
        }
        onClose={() => setOutboundCtx(null)}
        onSelect={(binding) => {
          if (!outboundCtx) return;
          updateDraft((prev) => {
            if (outboundCtx.kind === 'route') {
              return {
                ...prev,
                routeBindings: { ...prev.routeBindings, [outboundCtx.key]: binding },
              };
            }
            return {
              ...prev,
              dnsBindings: { ...prev.dnsBindings, [outboundCtx.key]: binding },
            };
          });
        }}
        onAddPublicGroupToScope={(groupId) => {
          updateDraft((prev) => {
            if (prev.scope.some((s) => s.kind === 'public_group' && s.refId === groupId)) {
              return prev;
            }
            return {
              ...prev,
              scope: [
                ...prev.scope,
                { id: `sc-pub-${groupId}`, kind: 'public_group', refId: groupId },
              ],
            };
          });
          message.success('已将该公共代理组显式加入当前配置范围，现在可以选择它。');
        }}
      />

      {/* Diagnostic Drawer */}
      <ContextDrawer
        open={Boolean(diagTarget)}
        title={`生成诊断 · ${diagTarget?.name || ''}`}
        onClose={() => setDiagTarget(null)}
        footer={
          <Button
            type="primary"
            onClick={() => {
              const targetTab = diagTarget?.lastError?.includes('DNS') ? 'dnsbind' : 'scope';
              setDiagTarget(null);
              navigate(
                { section: 'configs', view: 'detail', objectId: savedConfig.id, tab: targetTab },
                { replace: true, skipGuard: true }
              );
            }}
          >
            前往修复
          </Button>
        }
      >
        {diagTarget && (
          <>
            <NoticeBanner
              tone={diagTarget.hasValidArtifact ? 'warn' : 'err'}
              title={diagTarget.hasValidArtifact ? '最近生成失败 · 保留旧产物' : '尚无有效产物'}
              description={diagTarget.lastError || '存在未满足的配置依赖。'}
            />
            <KvGrid
              items={[
                { label: '目标格式', value: `${diagTarget.name} (${diagTarget.extLabel})` },
                { label: '所属配置', value: savedConfig.name },
                { label: '最近尝试', value: `${diagTarget.lastAttemptTime} · 失败` },
                {
                  label: '最后成功',
                  value: diagTarget.lastValidTime || '从未成功（无有效产物）',
                },
                {
                  label: '订阅访问',
                  value: diagTarget.accessEnabled ? '已启用（继续交付旧产物）' : '已停用',
                },
              ]}
            />
            {diagTarget.isStale && (
              <div style={{ marginTop: 16 }}>
                <NoticeBanner
                  tone="warn"
                  title="旧产物安全性提示"
                  description="旧产物与最新定义不一致，可能仍包含已移除资源的出口或凭据。"
                />
              </div>
            )}
          </>
        )}
      </ContextDrawer>

      {/* Target Operations Drawer */}
      <ContextDrawer
        open={Boolean(targetMenuTarget)}
        title={`目标操作 · ${targetMenuTarget?.name || ''}`}
        onClose={() => setTargetMenuTarget(null)}
      >
        {targetMenuTarget && (
          <div style={{ display: 'grid', gap: 16 }}>
            <KvGrid
              items={[
                { label: '格式', value: targetMenuTarget.extLabel },
                {
                  label: '有效产物',
                  value: targetMenuTarget.hasValidArtifact
                    ? targetMenuTarget.isStale
                      ? `保留旧产物 · ${targetMenuTarget.lastValidTime}`
                      : `最新 · ${targetMenuTarget.lastValidTime}`
                    : '尚无有效产物',
                },
                {
                  label: '订阅访问',
                  value: targetMenuTarget.accessEnabled ? '已启用' : '已停用',
                },
              ]}
            />

            <NoticeBanner
              tone="warn"
              title="重置订阅地址"
              description="原订阅地址将永久失效，客户端需重新导入；有效产物与文件导出不受影响。"
              action={
                <Button
                  size="small"
                  onClick={() => {
                    setConfirmAction({ type: 'reset_url', target: targetMenuTarget });
                  }}
                >
                  重置地址
                </Button>
              }
            />

            <NoticeBanner
              tone="err"
              title="移除目标"
              description="撤销该目标的有效产物与订阅地址；重新添加将分配全新地址，不影响其他目标。"
              action={
                <Button
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  onClick={() => {
                    setConfirmAction({ type: 'remove_target', target: targetMenuTarget });
                  }}
                >
                  移除目标
                </Button>
              }
            />
          </div>
        )}
      </ContextDrawer>

      {/* Destructive Confirm Modal */}
      <Modal
        open={Boolean(confirmAction)}
        zIndex={1100}
        title={
          confirmAction?.type === 'reset_url'
            ? `重置 ${confirmAction.target.name} 订阅地址？`
            : `移除 ${confirmAction?.target.name || ''} 目标？`
        }
        okText={confirmAction?.type === 'reset_url' ? '确认重置' : '确认移除'}
        okButtonProps={{ danger: true }}
        cancelText="取消"
        onCancel={() => setConfirmAction(null)}
        onOk={() => {
          if (!confirmAction) return;
          if (confirmAction.type === 'reset_url') {
            resetTargetUrl(savedConfig.id, confirmAction.target.id);
          } else {
            removeTarget(savedConfig.id, confirmAction.target.id);
            setTargetMenuTarget(null);
          }
          setConfirmAction(null);
        }}
      >
        <p style={{ marginTop: 8 }}>
          <WarningOutlined style={{ color: 'var(--status-warning)', marginRight: 6 }} />
          {confirmAction?.type === 'reset_url'
            ? '旧订阅地址将永久失效，客户端需要重新导入新地址；当前有效产物及其他目标不受影响。'
            : '将撤销当前目标的有效产物和订阅地址。若后续重新添加该格式目标，将获得全新订阅地址；其他目标不受影响。'}
        </p>
      </Modal>
    </div>
  );
};
