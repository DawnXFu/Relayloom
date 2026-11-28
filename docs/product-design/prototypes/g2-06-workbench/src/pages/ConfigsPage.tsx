import React, { useMemo, useState } from 'react';
import {
  AppstoreOutlined,
  CopyOutlined,
  DeleteOutlined,
  DownOutlined,
  MoreOutlined,
  PlusOutlined,
  SearchOutlined,
  UpOutlined,
} from '@ant-design/icons';
import { Button, Dropdown, Input, Modal, Select, Table, Typography } from 'antd';
import { useAppState } from '../state/AppStateContext';
import { ObjCell, PageHeader, StatusBadge } from '../components/CommonUI';
import { ConfigDetailPage } from './ConfigDetailPage';
import { countConfigNodes, getConfigCompleteness } from '../utils/domainHelpers';
import type { ConfigItem } from '../types/domain';

export const ConfigsPage: React.FC = () => {
  const { db, route, updateListState, navigate, createConfig, duplicateConfig, deleteConfig } =
    useAppState();

  const search = route.listSearch ?? '';
  const statusFilter = route.listFilter ?? 'all';

  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [newDesc, setNewDesc] = useState('');
  const [deleteTarget, setDeleteTarget] = useState<ConfigItem | null>(null);

  const stats = useMemo(() => {
    let totalTargets = 0;
    let latestTargets = 0;
    let attentionTargets = 0;
    db.configs.forEach((c) => {
      c.targets.forEach((t) => {
        totalTargets++;
        if (t.lastAttemptStatus === 'success' && !t.isStale) latestTargets++;
        else attentionTargets++;
      });
    });
    return { totalTargets, latestTargets, attentionTargets };
  }, [db.configs]);

  const filteredConfigs = useMemo(() => {
    const q = search.trim().toLowerCase();
    return db.configs.filter((c) => {
      const comp = getConfigCompleteness(db, c);
      const hasTargetIssue = c.targets.some((t) => t.lastAttemptStatus === 'failed');
      if (statusFilter === 'complete' && (!comp.isComplete || hasTargetIssue)) return false;
      if (statusFilter === 'attention' && comp.isComplete && !hasTargetIssue) return false;
      if (!q) return true;
      return (
        c.name.toLowerCase().includes(q) ||
        c.description.toLowerCase().includes(q)
      );
    });
  }, [db, search, statusFilter]);

  const handleCreate = () => {
    const created = createConfig(newName || '新配置', newDesc || '本地配置工作台');
    setCreateModalOpen(false);
    setNewName('');
    setNewDesc('');
    navigate({ section: 'configs', view: 'detail', objectId: created.id, tab: 'scope' });
  };

  return (
    <div>
      <PageHeader
        title="配置工作台"
        description="组织代理资源与长期策略，自动维护面向客户端的产物。"
        actions={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => setCreateModalOpen(true)}
          >
            新建配置
          </Button>
        }
      />

      {db.configs.length === 0 ? (
        <div className="rl-panel" style={{ padding: '52px 20px', textAlign: 'center' }}>
          <div
            aria-hidden="true"
            style={{
              width: 40,
              height: 40,
              margin: '0 auto 12px',
              borderRadius: 8,
              background: 'var(--brand-selected)',
              color: 'var(--brand-primary)',
              display: 'grid',
              placeItems: 'center',
              fontSize: 20,
            }}
          >
            <AppstoreOutlined />
          </div>
          <Typography.Title level={4} style={{ margin: '0 0 6px' }}>
            暂无配置
          </Typography.Title>
          <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 16 }}>
            创建配置后选择代理资源、分流/DNS 策略并维护独立交付目标。
          </Typography.Text>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreateModalOpen(true)}>
            新建配置
          </Button>
        </div>
      ) : (
        <>
          <div className="rl-panel rl-summary-strip">
            <div className="rl-summary-item">
              <strong>{db.configs.length} 个配置</strong>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                定义已保存
              </Typography.Text>
            </div>
            <div className="rl-summary-item">
              <strong>
                {stats.latestTargets} / {stats.totalTargets} 最新产物
              </strong>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                按实际依赖自动维护
              </Typography.Text>
            </div>
            <div className="rl-summary-item">
              <strong>
                <StatusBadge
                  tone={stats.attentionTargets > 0 ? 'warn' : 'ok'}
                  label={
                    stats.attentionTargets > 0
                      ? `${stats.attentionTargets} 个目标需处理`
                      : '全部目标状态正常'
                  }
                />
              </strong>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                保留最近有效产物（若有）
              </Typography.Text>
            </div>
          </div>

          <div
            style={{
              display: 'flex',
              gap: 8,
              alignItems: 'center',
              flexWrap: 'wrap',
              marginBottom: 12,
            }}
          >
            <Input
              prefix={<SearchOutlined />}
              placeholder="搜索配置名称或说明"
              aria-label="搜索配置"
              value={search}
              onChange={(e) => updateListState({ listSearch: e.target.value })}
              style={{ width: 250 }}
              allowClear
            />
            <Select
              aria-label="按状态筛选配置"
              value={statusFilter}
              onChange={(val) => updateListState({ listFilter: val })}
              style={{ width: 150 }}
              options={[
                { value: 'all', label: '全部状态' },
                { value: 'complete', label: '定义与产物正常' },
                { value: 'attention', label: '待完善或需处理' },
              ]}
            />
          </div>

          <div className="rl-panel">
            <div className="rl-table-scroll">
              <Table<ConfigItem>
                rowKey="id"
                dataSource={filteredConfigs}
                pagination={false}
                size="middle"
                scroll={{ x: 780 }}
                expandable={{
                  expandedRowKeys: route.objectId ? [route.objectId] : [],
                  showExpandColumn: false,
                  expandedRowRender: (cfg) =>
                    route.objectId === cfg.id ? (
                      <div style={{ padding: '2px 0' }}>
                        <ConfigDetailPage />
                      </div>
                    ) : null,
                }}
                columns={[
                  {
                    title: '配置名称',
                    key: 'name',
                    width: 260,
                    render: (_, cfg) => {
                      const nodeCount = countConfigNodes(db, cfg);
                      const srcCount = cfg.scope.filter((s) => s.kind === 'dynamic_source').length;
                      return (
                        <ObjCell
                          icon={<AppstoreOutlined />}
                          title={cfg.name}
                          subtitle={`${srcCount} 个动态来源 · ${nodeCount} 个逻辑节点`}
                        />
                      );
                    },
                  },
                  {
                    title: '定义完整性',
                    key: 'definition',
                    width: 150,
                    render: (_, cfg) => {
                      const comp = getConfigCompleteness(db, cfg);
                      return comp.isComplete ? (
                        <StatusBadge tone="ok" label="完整" />
                      ) : (
                        <StatusBadge tone="warn" label={`待完善 (${comp.issues.length})`} />
                      );
                    },
                  },
                  {
                    title: '目标产物',
                    key: 'targets',
                    width: 190,
                    render: (_, cfg) => {
                      const okCount = cfg.targets.filter(
                        (t) => t.lastAttemptStatus === 'success' && !t.isStale
                      ).length;
                      const staleCount = cfg.targets.filter((t) => t.isStale).length;
                      const noArtifactCount = cfg.targets.filter((t) => !t.hasValidArtifact).length;
                      return (
                        <div>
                          <StatusBadge
                            tone={okCount === cfg.targets.length ? 'ok' : noArtifactCount > 0 ? 'err' : 'warn'}
                            label={`${okCount} / ${cfg.targets.length} 最新`}
                          />
                          {staleCount > 0 && (
                            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                              {staleCount} 个保留旧产物
                            </Typography.Text>
                          )}
                          {noArtifactCount > 0 && (
                            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                              {noArtifactCount} 个尚无产物
                            </Typography.Text>
                          )}
                        </div>
                      );
                    },
                  },
                  {
                    title: '订阅访问',
                    key: 'access',
                    width: 130,
                    render: (_, cfg) => {
                      const enabledCount = cfg.targets.filter((t) => t.accessEnabled).length;
                      return (
                        <Typography.Text type="secondary" style={{ fontSize: 13 }}>
                          {enabledCount > 0 ? `${enabledCount} 个已启用` : '全部停用'}
                        </Typography.Text>
                      );
                    },
                  },
                  {
                    title: '操作',
                    key: 'actions',
                    width: 150,
                    render: (_, cfg) => {
                      const isExpanded = route.objectId === cfg.id;
                      return (
                        <div style={{ display: 'flex', gap: 4, alignItems: 'center' }}>
                          <Button
                            type="link"
                            size="small"
                            icon={isExpanded ? <UpOutlined aria-hidden="true" /> : <DownOutlined aria-hidden="true" />}
                            iconPlacement="end"
                            onClick={() =>
                              isExpanded
                                ? navigate({ section: 'configs', view: 'list', objectId: undefined })
                                : navigate({
                                    section: 'configs',
                                    view: 'detail',
                                    objectId: cfg.id,
                                    tab: 'overview',
                                  })
                            }
                          >
                            {isExpanded ? '收起' : '打开'}
                          </Button>
                          <Dropdown
                          trigger={['click']}
                          menu={{
                            items: [
                              {
                                key: 'dup',
                                icon: <CopyOutlined />,
                                label: '复制配置',
                                onClick: () => duplicateConfig(cfg.id),
                              },
                              { type: 'divider' },
                              {
                                key: 'del',
                                icon: <DeleteOutlined />,
                                danger: true,
                                label: '删除配置',
                                onClick: () => setDeleteTarget(cfg),
                              },
                            ],
                          }}
                        >
                            <Button
                              size="small"
                              icon={<MoreOutlined />}
                              aria-label={`更多操作：${cfg.name}`}
                            />
                          </Dropdown>
                        </div>
                      );
                    },
                  },
                ]}
              />
            </div>
          </div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            共 {filteredConfigs.length} 个配置 · 订阅访问状态不代表客户端运行状态
          </Typography.Text>
        </>
      )}

      <Modal
        open={createModalOpen}
        title="新建配置"
        okText="创建并进入配置"
        cancelText="取消"
        onCancel={() => setCreateModalOpen(false)}
        onOk={handleCreate}
      >
        <div style={{ display: 'grid', gap: 12, marginTop: 12 }}>
          <div>
            <label htmlFor="new-cfg-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
              配置名称
            </label>
            <Input
              id="new-cfg-name"
              placeholder="例如：办公主力配置"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
            />
          </div>
          <div>
            <label htmlFor="new-cfg-desc" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
              说明（可选）
            </label>
            <Input
              id="new-cfg-desc"
              placeholder="用途简述"
              value={newDesc}
              onChange={(e) => setNewDesc(e.target.value)}
            />
          </div>
        </div>
      </Modal>

      <Modal
        open={Boolean(deleteTarget)}
        title={`删除「${deleteTarget?.name || ''}」？`}
        okText="确认删除"
        okButtonProps={{ danger: true }}
        cancelText="取消"
        onCancel={() => setDeleteTarget(null)}
        onOk={() => {
          if (deleteTarget) deleteConfig(deleteTarget.id);
          setDeleteTarget(null);
        }}
      >
        <p style={{ marginTop: 8 }}>
          确认删除后，将撤销该配置下 {deleteTarget?.targets.length || 0} 个目标产物与本地订阅地址，并删除所属{' '}
          {deleteTarget?.privateGroups.length || 0} 个配置私有组。
        </p>
        <StatusBadge
          tone="warn"
          label="独立公共来源、公共代理组与公共策略将保留，不受影响。"
        />
      </Modal>
    </div>
  );
};
