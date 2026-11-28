import React, { useMemo, useState } from 'react';
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  CodeOutlined,
  DatabaseOutlined,
  DownOutlined,
  ExclamationCircleOutlined,
  HistoryOutlined,
  LinkOutlined,
  MinusCircleOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  SearchOutlined,
  StopOutlined,
  ThunderboltOutlined,
  UpOutlined,
} from '@ant-design/icons';
import { Button, Input, Radio, Select, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { useAppState, type SourceTab } from '../state/AppStateContext';
import {
  KvGrid,
  NoticeBanner,
  ObjCell,
  PageHeader,
  StatusBadge,
} from '../components/CommonUI';
import { ContextDrawer } from '../components/ContextDrawer';
import { DetailModal } from '../components/DetailModal';
import type { LogicalNode, ProxySource, SourceEntry } from '../types/domain';
import { getNodeDetectSummary, getSourceDetectCounts } from '../utils/domainHelpers';

function renderDetectPill(summary: {
  status: 'passed' | 'failed' | 'unconfirmed' | 'untested';
  label: string;
}): React.ReactNode {
  if (summary.status === 'passed') {
    return (
      <span className="rl-pill ok">
        <CheckCircleOutlined aria-hidden="true" />
        {summary.label}
      </span>
    );
  }
  if (summary.status === 'failed') {
    return (
      <span className="rl-pill err">
        <CloseCircleOutlined aria-hidden="true" />
        {summary.label}
      </span>
    );
  }
  if (summary.status === 'unconfirmed') {
    return (
      <span className="rl-pill warn">
        <QuestionCircleOutlined aria-hidden="true" />
        {summary.label}
      </span>
    );
  }
  return (
    <span className="rl-pill neutral">
      <MinusCircleOutlined aria-hidden="true" />
      {summary.label}
    </span>
  );
}

export const SourcesPage: React.FC = () => {
  const {
    db,
    route,
    navigate,
    updateListState,
    refreshAllSources,
    refreshSourceEntry,
    importOrAppendSource,
    detectState,
    startDetection,
    cancelDetection,
  } = useAppState();

  const search = route.listSearch ?? '';

  // Import/Append inline card state
  const [importCardOpen, setImportCardOpen] = useState(false);
  const [importMode, setImportMode] = useState<'new' | 'append'>('new');
  const [targetSourceId, setTargetSourceId] = useState<string>(db.sources[0]?.id || '');
  const [inputType, setInputType] = useState<'url' | 'file' | 'uri_base64'>('url');
  const [importName, setImportName] = useState('新导入来源');
  const [importAddress, setImportAddress] = useState('https://example.invalid/sub/demo');

  // Node detail drawer
  const [inspectNodeId, setInspectNodeId] = useState<string | null>(null);

  const filteredSources = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return db.sources;
    return db.sources.filter(
      (s) =>
        s.name.toLowerCase().includes(q) ||
        s.logicalNodes.some((n) => n.name.toLowerCase().includes(q))
    );
  }, [db.sources, search]);

  const renderImportCard = () => (
    <DetailModal
      open={importCardOpen}
      title={importMode === 'new' ? '导入代理来源' : '追加入口'}
      subtitle="识别输入并保留原始记录；不强制逐节点勾选，不以检测结果限制合法导入。"
      width={680}
      onClose={() => setImportCardOpen(false)}
    >
      <div style={{ display: 'grid', gap: 14 }}>
          <div>
            <span style={{ display: 'block', fontWeight: 500, marginBottom: 6 }}>归属方式</span>
            <Radio.Group value={importMode} onChange={(e) => setImportMode(e.target.value)}>
              <Radio value="new">创建新代理来源</Radio>
              <Radio value="append" disabled={db.sources.length === 0}>
                追加入口到已有来源
              </Radio>
            </Radio.Group>
          </div>
          {importMode === 'append' ? (
            <div>
              <label htmlFor="imp-target-src" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                目标来源
              </label>
              <Select
                id="imp-target-src"
                style={{ width: '100%' }}
                value={targetSourceId}
                onChange={setTargetSourceId}
                options={db.sources.map((s) => ({ value: s.id, label: s.name }))}
              />
            </div>
          ) : (
            <div>
              <label htmlFor="imp-src-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                来源名称
              </label>
              <Input
                id="imp-src-name"
                value={importName}
                onChange={(e) => setImportName(e.target.value)}
              />
            </div>
          )}
          <div>
            <span style={{ display: 'block', fontWeight: 500, marginBottom: 6 }}>输入格式</span>
            <Radio.Group
              optionType="button"
              buttonStyle="solid"
              value={inputType}
              onChange={(e) => setInputType(e.target.value)}
              options={[
                { label: '订阅 URL', value: 'url' },
                { label: '本地文件', value: 'file' },
                { label: 'URI / Base64', value: 'uri_base64' },
              ]}
            />
          </div>
          <div>
            <label htmlFor="imp-addr" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
              {inputType === 'url'
                ? '订阅地址（仅模拟，不发送真实网络请求）'
                : inputType === 'file'
                ? '本地文件路径（模拟）'
                : 'URI / Base64 文本（模拟）'}
            </label>
            <Input
              id="imp-addr"
              value={importAddress}
              onChange={(e) => setImportAddress(e.target.value)}
            />
          </div>
          <NoticeBanner
            title="模拟解析预览"
            description="预计识别 2 条逻辑节点与 1 条异常/非节点记录；异常记录保留在原始记录中并供诊断，不阻断合法节点入库。"
          />
          <div style={{ display: 'flex', gap: 8 }}>
            <Button
              type="primary"
              onClick={() => {
                const res = importOrAppendSource({
                  mode: importMode,
                  targetSourceId,
                  name: importName,
                  inputType,
                  address: importAddress,
                });
                setImportCardOpen(false);
                navigate({
                  section: 'sources',
                  view: 'detail',
                  objectId: res.id,
                  tab: 'entries',
                });
              }}
            >
              {importMode === 'new' ? '确认导入来源' : '确认追加入口'}
            </Button>
            <Button onClick={() => setImportCardOpen(false)}>取消</Button>
          </div>
        </div>
    </DetailModal>
  );

  const renderDetailCard = () => {
    if (route.view !== 'detail' || !route.objectId) return null;
    const src = db.sources.find((s) => s.id === route.objectId);
    if (!src) return null;

    const activeTab = (route.tab as SourceTab) || 'entries';
    const counts = getSourceDetectCounts(src);
    const failedEntry = src.entries.find((e) => e.refreshStatus === 'failed');
    const inspectNode = src.logicalNodes.find((n) => n.id === inspectNodeId) || null;
    const isDetectingThis = detectState.running && detectState.sourceId === src.id;

    return (
      <div className="rl-expanded-card">
        <Tabs
          size="small"
          animated={false}
          activeKey={activeTab}
          onChange={(key) =>
            navigate(
              { section: 'sources', view: 'detail', objectId: src.id, tab: key },
              { replace: true }
            )
          }
          tabBarExtraContent={
            <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
              <Tooltip title="刷新全部入口">
                <Button
                  size="small"
                  icon={<ReloadOutlined aria-hidden="true" />}
                  aria-label="刷新全部入口"
                  onClick={() => refreshSourceEntry(src.id)}
                />
              </Tooltip>
              <Tooltip title="追加入口">
                <Button
                  type="primary"
                  size="small"
                  icon={<PlusOutlined aria-hidden="true" />}
                  aria-label="追加入口"
                  onClick={() => {
                    setImportMode('append');
                    setTargetSourceId(src.id);
                    setImportCardOpen(true);
                  }}
                />
              </Tooltip>
            </div>
          }
          items={[
            {
              key: 'entries',
              label: (
                <span className="rl-tab-label">
                  <LinkOutlined aria-hidden="true" />
                  入口与快照 ({src.entries.length})
                </span>
              ),
            },
            {
              key: 'nodes',
              label: (
                <span className="rl-tab-label">
                  <ThunderboltOutlined aria-hidden="true" />
                  逻辑节点与检测 ({src.logicalNodes.length})
                </span>
              ),
            },
            {
              key: 'refresh',
              label: (
                <span className="rl-tab-label">
                  <HistoryOutlined aria-hidden="true" />
                  刷新变化 ({src.refreshChanges.length})
                </span>
              ),
            },
            {
              key: 'raw',
              label: (
                <span className="rl-tab-label">
                  <CodeOutlined aria-hidden="true" />
                  原始记录
                </span>
              ),
            },
          ]}
        />

        {activeTab === 'entries' && (
          <div>
            {failedEntry && (
              <NoticeBanner
                tone={failedEntry.lastSuccessTime ? 'warn' : 'err'}
                title={
                  failedEntry.lastSuccessTime
                    ? `${failedEntry.label} 刷新失败，保留有效快照`
                    : `${failedEntry.label} 首次获取失败，尚无有效快照`
                }
                description={failedEntry.errorReason}
                action={
                  <Button
                    type="link"
                    size="small"
                    onClick={() =>
                      navigate(
                        { section: 'sources', view: 'detail', objectId: src.id, tab: 'refresh' },
                        { replace: true }
                      )
                    }
                  >
                    查看变化与影响
                  </Button>
                }
              />
            )}

            <div className="rl-subcard">
              <div className="rl-table-scroll">
                <Table<SourceEntry>
                  rowKey="id"
                  pagination={false}
                  size="small"
                  dataSource={src.entries}
                  columns={[
                    {
                      title: '入口',
                      key: 'label',
                      render: (_, e) => (
                        <ObjCell title={e.label} subtitle={e.addressMasked} />
                      ),
                    },
                    {
                      title: '最近刷新尝试',
                      key: 'refresh',
                      render: (_, e) => {
                        if (e.refreshStatus === 'updated')
                          return <StatusBadge tone="ok" label={`有效更新 · ${e.lastRefreshTime}`} />;
                        if (e.refreshStatus === 'no_change')
                          return <StatusBadge tone="ok" label={`无变化 · ${e.lastRefreshTime}`} />;
                        if (e.refreshStatus === 'failed')
                          return <StatusBadge tone="err" label={`失败 · ${e.lastRefreshTime}`} />;
                        return <StatusBadge tone="neutral" label="静态输入" />;
                      },
                    },
                    {
                      title: '有效快照',
                      key: 'snap',
                      render: (_, e) =>
                        e.lastSuccessTime ? (
                          <StatusBadge
                            tone={e.refreshStatus === 'failed' ? 'warn' : 'ok'}
                            label={
                              e.refreshStatus === 'failed'
                                ? `${e.lastSuccessTime} · 保留旧快照`
                                : e.lastSuccessTime
                            }
                          />
                        ) : (
                          <StatusBadge tone="err" label="尚无有效快照" />
                        ),
                    },
                    {
                      title: '入口节点数',
                      dataIndex: 'nodeCount',
                      width: 100,
                    },
                    {
                      title: '操作',
                      key: 'op',
                      width: 190,
                      render: (_, e) =>
                        e.inputType === 'url' ? (
                          <div style={{ display: 'flex', gap: 6 }}>
                            <Button
                              size="small"
                              onClick={() => refreshSourceEntry(src.id, e.id, false)}
                            >
                              刷新
                            </Button>
                            <Button
                              size="small"
                              onClick={() => refreshSourceEntry(src.id, e.id, true)}
                            >
                              模拟失败
                            </Button>
                          </div>
                        ) : (
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            手工/本地
                          </Typography.Text>
                        ),
                    },
                  ]}
                />
              </div>
            </div>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
              逻辑节点按稳定身份关联；各入口计数之和不等于去重后的逻辑节点总数。
            </Typography.Text>
          </div>
        )}

        {activeTab === 'nodes' && (
          <div>
            <div className="rl-detect-bar">
              <div className="rl-pill-row" style={{ marginTop: 0 }}>
                <span className="rl-pill ok">
                  <CheckCircleOutlined aria-hidden="true" />
                  {counts.allPass} 全部通过
                </span>
                <span className="rl-pill warn">
                  <ExclamationCircleOutlined aria-hidden="true" />
                  {counts.partial} 部分通过
                </span>
                <span className="rl-pill err">
                  <CloseCircleOutlined aria-hidden="true" />
                  {counts.allFail} 均失败
                </span>
                <span className="rl-pill neutral">
                  <QuestionCircleOutlined aria-hidden="true" />
                  {counts.untested} 未检测 · {counts.unconfirmed} 待确认
                </span>
              </div>

              <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                <Button
                  type="primary"
                  size="small"
                  icon={<ThunderboltOutlined aria-hidden="true" />}
                  loading={isDetectingThis}
                  onClick={() => startDetection(src.id)}
                >
                  检测全部节点
                </Button>
                {isDetectingThis && (
                  <Button
                    size="small"
                    icon={<StopOutlined aria-hidden="true" />}
                    onClick={cancelDetection}
                  >
                    取消任务
                  </Button>
                )}
              </div>
            </div>

            {isDetectingThis && (
              <NoticeBanner
                title="正在执行独立连通检测"
                description={detectState.progressText}
                action={
                  <Button size="small" icon={<StopOutlined />} onClick={cancelDetection}>
                    取消检测
                  </Button>
                }
              />
            )}

            <div className="rl-subcard">
              <div className="rl-table-scroll">
                <Table<LogicalNode>
                  rowKey="id"
                  pagination={false}
                  size="small"
                  dataSource={src.logicalNodes}
                  columns={[
                    {
                      title: '逻辑节点 / 连接定义',
                      key: 'name',
                      render: (_, n) => (
                        <ObjCell
                          title={n.name}
                          subtitle={`${n.connectionDefs.length} 个连接定义`}
                        />
                      ),
                    },
                    {
                      title: 'TCP',
                      key: 'tcp',
                      render: (_, n) => renderDetectPill(getNodeDetectSummary(n).tcp),
                    },
                    {
                      title: 'UDP',
                      key: 'udp',
                      render: (_, n) => renderDetectPill(getNodeDetectSummary(n).udp),
                    },
                    {
                      title: '最近检测',
                      key: 'time',
                      render: (_, n) => n.lastDetectTime || '—',
                    },
                    {
                      title: '操作',
                      key: 'op',
                      width: 120,
                      render: (_, n) => (
                        <Button
                          type="link"
                          size="small"
                          onClick={() => setInspectNodeId(n.id)}
                        >
                          定义详情
                        </Button>
                      ),
                    },
                  ]}
                />
              </div>
            </div>
          </div>
        )}

        {activeTab === 'refresh' && (
          <div>
            <div className="rl-subcard">
              <div className="rl-table-scroll">
                <Table
                  rowKey="id"
                  pagination={false}
                  size="small"
                  dataSource={src.refreshChanges}
                  locale={{ emptyText: '最近刷新无结构变化' }}
                  columns={[
                    {
                      title: '变化类型',
                      key: 'kind',
                      width: 120,
                      render: (_, c) => {
                        if (c.kind === 'added') return <StatusBadge tone="ok" label="新增" />;
                        if (c.kind === 'removed') return <StatusBadge tone="warn" label="移除" />;
                        if (c.kind === 'modified') return <StatusBadge tone="info" label="修改" />;
                        return <StatusBadge tone="neutral" label="元信息变化" />;
                      },
                    },
                    { title: '对象', dataIndex: 'targetName' },
                    { title: '实际影响', dataIndex: 'impact' },
                  ]}
                />
              </div>
            </div>
          </div>
        )}

        {activeTab === 'raw' && (
          <div>
            <NoticeBanner
              title="原始记录与有效逻辑节点独立"
              description="敏感连接参数与凭据默认脱敏展示；非节点记录保留在此处供审计，不进入节点清单。"
            />
            {src.entries.map((ent) => (
              <div key={ent.id} className="rl-panel">
                <div className="rl-panel-head">
                  <h2>{ent.label}</h2>
                  <Tag>{ent.inputType.toUpperCase()}</Tag>
                </div>
                <div className="rl-table-scroll">
                  <Table
                    rowKey="id"
                    pagination={false}
                    size="small"
                    dataSource={ent.rawRecords}
                    locale={{ emptyText: '尚无原始记录（可能首次获取失败）' }}
                    columns={[
                      { title: '记录', dataIndex: 'label' },
                      {
                        title: '类型',
                        key: 'kind',
                        render: (_, r) => (r.kind === 'node' ? '节点' : '非节点内容'),
                      },
                      {
                        title: '解析状态',
                        key: 'status',
                        render: (_, r) =>
                          r.parseStatus === 'full' ? (
                            <StatusBadge tone="ok" label="完整" />
                          ) : r.parseStatus === 'partial' ? (
                            <StatusBadge tone="warn" label="部分解析" />
                          ) : (
                            <StatusBadge tone="neutral" label="保留原始记录" />
                          ),
                      },
                      {
                        title: '脱敏预览 / 原因',
                        key: 'preview',
                        render: (_, r) => (
                          <div>
                            {r.reason && (
                              <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                                {r.reason}
                              </Typography.Text>
                            )}
                            <pre style={{ margin: 0, fontSize: 12, fontFamily: 'Consolas, monospace', whiteSpace: 'pre-wrap' }}>
                              {r.maskedPreview}
                            </pre>
                          </div>
                        ),
                      },
                    ]}
                  />
                </div>
              </div>
            ))}
          </div>
        )}

        <ContextDrawer
          open={Boolean(inspectNode)}
          title={inspectNode ? `${inspectNode.name} · 连接定义` : ''}
          onClose={() => setInspectNodeId(null)}
          footer={
            inspectNode && (
              <Button
                type="primary"
                loading={isDetectingThis}
                onClick={() => startDetection(src.id, inspectNode.id)}
              >
                重新检测该节点
              </Button>
            )
          }
        >
          {inspectNode && (
            <div style={{ display: 'grid', gap: 14 }}>
              {inspectNode.connectionDefs.map((cd, idx) => (
                <div key={cd.id} className="rl-panel" style={{ marginBottom: 0 }}>
                  <div className="rl-panel-head">
                    <h2>连接定义 {idx + 1}</h2>
                    <Tag>{cd.protocol}</Tag>
                  </div>
                  <div className="rl-panel-pad">
                    <KvGrid
                      items={[
                        { label: '脱敏端点', value: <code>{cd.endpointMasked}</code> },
                        {
                          label: 'TCP',
                          value: (
                            <StatusBadge
                              tone={
                                cd.tcpStatus === 'passed'
                                  ? 'ok'
                                  : cd.tcpStatus === 'failed'
                                  ? 'err'
                                  : 'neutral'
                              }
                              label={
                                cd.tcpStatus === 'passed'
                                  ? `通过 · ${cd.tcpLatencyMs ?? '--'} ms`
                                  : cd.tcpStatus === 'failed'
                                  ? '失败'
                                  : cd.tcpStatus === 'unconfirmed'
                                  ? '无法确认'
                                  : '未检测'
                              }
                            />
                          ),
                        },
                        {
                          label: 'UDP',
                          value: (
                            <StatusBadge
                              tone={
                                cd.udpStatus === 'passed'
                                  ? 'ok'
                                  : cd.udpStatus === 'failed'
                                  ? 'err'
                                  : 'neutral'
                              }
                              label={
                                cd.udpStatus === 'passed'
                                  ? '通过'
                                  : cd.udpStatus === 'failed'
                                  ? '失败'
                                  : cd.udpStatus === 'unconfirmed'
                                  ? '无法确认'
                                  : '未检测'
                              }
                            />
                          ),
                        },
                        { label: '出口 IP', value: cd.exitIp || '—' },
                        { label: '地理参考', value: cd.geoRef || '—' },
                        { label: '检测时间', value: cd.detectTime || '未检测' },
                        ...(cd.errorReason
                          ? [{ label: '原因', value: <span style={{ color: 'var(--status-error)' }}>{cd.errorReason}</span> }]
                          : []),
                      ]}
                    />
                  </div>
                </div>
              ))}
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                检测结果仅供参考，不限制代理组或配置选择，也不自动改变目标产物。
              </Typography.Text>
            </div>
          )}
        </ContextDrawer>
      </div>
    );
  };

  // Sources List
  return (
    <div>
      <PageHeader
        title="代理来源"
        description="管理订阅入口、自建节点及最近有效快照；刷新与独立检测互不阻断。"
        actions={
          <>
            <Button icon={<ReloadOutlined />} onClick={refreshAllSources}>
              全部刷新
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setImportMode('new');
                setImportCardOpen((v) => !v);
              }}
            >
              导入来源
            </Button>
          </>
        }
      />

      {renderImportCard()}

      <div style={{ marginBottom: 12 }}>
        <Input
          prefix={<SearchOutlined />}
          placeholder="搜索来源或逻辑节点"
          aria-label="搜索代理来源"
          value={search}
          onChange={(e) => updateListState({ listSearch: e.target.value })}
          style={{ width: 260 }}
          allowClear
        />
      </div>

      <div className="rl-panel">
        <div className="rl-table-scroll">
          <Table<ProxySource>
            rowKey="id"
            pagination={false}
            size="middle"
            dataSource={filteredSources}
            expandable={{
              expandedRowKeys: route.view === 'detail' && route.objectId ? [route.objectId] : [],
              showExpandColumn: false,
              expandedRowRender: (src) =>
                route.view === 'detail' && route.objectId === src.id ? (
                  <div style={{ padding: '2px 0' }}>
                    {renderDetailCard()}
                  </div>
                ) : null,
            }}
            columns={[
              {
                title: '来源',
                key: 'name',
                render: (_, s) => (
                  <ObjCell
                    icon={<DatabaseOutlined />}
                    title={s.name}
                    subtitle={
                      s.kind === 'subscription'
                        ? `订阅来源 · ${s.entries.length} 个入口`
                        : '手工维护'
                    }
                  />
                ),
              },
              {
                title: '入口 / 逻辑节点',
                key: 'counts',
                width: 140,
                render: (_, s) => `${s.entries.length} / ${s.logicalNodes.length}`,
              },
              {
                title: '刷新状态',
                key: 'refresh',
                width: 180,
                render: (_, s) => {
                  const hasFail = s.entries.some((e) => e.refreshStatus === 'failed');
                  const lastSnap = s.entries.find((e) => e.lastSuccessTime)?.lastSuccessTime;
                  if (s.kind === 'manual') {
                    return <StatusBadge tone="neutral" label="静态输入" />;
                  }
                  if (hasFail) {
                    return (
                      <div>
                        <StatusBadge tone="warn" label="部分/全部失败" />
                        <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                          {lastSnap ? `最后有效 ${lastSnap}` : '尚无有效快照'}
                        </Typography.Text>
                      </div>
                    );
                  }
                  return (
                    <div>
                      <StatusBadge tone="ok" label="已更新" />
                      {lastSnap && (
                        <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                          {lastSnap}
                        </Typography.Text>
                      )}
                    </div>
                  );
                },
              },
              {
                title: '独立检测汇总',
                key: 'detect',
                width: 210,
                render: (_, s) => {
                  const c = getSourceDetectCounts(s);
                  return (
                    <div>
                      <Typography.Text style={{ fontSize: 13 }}>
                        {c.allPass} 通过 · {c.partial} 部分
                      </Typography.Text>
                      <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                        {c.allFail} 失败 · {c.untested} 未检测 · {c.unconfirmed} 待确认
                      </Typography.Text>
                    </div>
                  );
                },
              },
              {
                title: '操作',
                key: 'op',
                width: 100,
                render: (_, s) => {
                  const isExpanded = route.view === 'detail' && route.objectId === s.id;
                  return (
                    <Button
                      type="link"
                      size="small"
                      icon={isExpanded ? <UpOutlined aria-hidden="true" /> : <DownOutlined aria-hidden="true" />}
                      iconPlacement="end"
                      onClick={() =>
                        isExpanded
                          ? navigate({ section: 'sources', view: 'list', objectId: undefined })
                          : navigate({
                              section: 'sources',
                              view: 'detail',
                              objectId: s.id,
                              tab: 'entries',
                            })
                      }
                    >
                      {isExpanded ? '收起' : '打开'}
                    </Button>
                  );
                },
              },
            ]}
          />
        </div>
      </div>
    </div>
  );
};
