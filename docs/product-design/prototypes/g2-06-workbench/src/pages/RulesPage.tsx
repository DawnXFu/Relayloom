import React, { useEffect, useMemo, useState } from 'react';
import {
  DeleteOutlined,
  FileTextOutlined,
  PlusOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { Button, Input, Modal, Select, Table, Tabs, Tag, Typography } from 'antd';
import { useAppState, type RuleTab } from '../state/AppStateContext';
import {
  NoticeBanner,
  ObjCell,
  PageHeader,
  SaveBar,
  StatusBadge,
} from '../components/CommonUI';
import { RuleResourcePickerDrawer } from '../components/UnifiedPickers';
import { DetailModal } from '../components/DetailModal';
import type { RuleNode, RuleSet } from '../types/domain';

export const RulesPage: React.FC = () => {
  const {
    db,
    route,
    navigate,
    updateListState,
    saveRuleNode,
    createRuleNode,
    deleteRuleNode,
    savePublicRuleSet,
    createPublicRuleSet,
    deletePublicRuleSet,
    setDirtyGuard,
  } = useAppState();

  const activeTab = (route.tab as RuleTab) || 'nodes';
  const search = route.listSearch ?? '';

  const [createNodeOpen, setCreateNodeOpen] = useState(false);
  const [createSetOpen, setCreateSetOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [pickerOpen, setPickerOpen] = useState(false);

  const origNode =
    route.view === 'detail' && activeTab === 'nodes'
      ? db.ruleNodes.find((n) => n.id === route.objectId) || null
      : null;
  const origSet =
    route.view === 'detail' && activeTab === 'sets'
      ? db.publicRuleSets.find((s) => s.id === route.objectId) || null
      : null;

  const [draftNode, setDraftNode] = useState<RuleNode | null>(null);
  const [draftSet, setDraftSet] = useState<RuleSet | null>(null);
  const [isDirty, setIsDirty] = useState(false);

  useEffect(() => {
    if (origNode) {
      setDraftNode({ ...origNode });
      setDraftSet(null);
      setIsDirty(false);
    } else if (origSet) {
      setDraftSet(JSON.parse(JSON.stringify(origSet)) as RuleSet);
      setDraftNode(null);
      setIsDirty(false);
    } else {
      setDraftNode(null);
      setDraftSet(null);
      setIsDirty(false);
    }
  }, [origNode?.id, origSet?.id]);

  const handleSave = React.useCallback((): boolean => {
    if (draftNode) {
      saveRuleNode(draftNode);
      setIsDirty(false);
      setDirtyGuard({ isDirty: false });
      return true;
    }
    if (draftSet) {
      savePublicRuleSet(draftSet);
      setIsDirty(false);
      setDirtyGuard({ isDirty: false });
      return true;
    }
    return false;
  }, [draftNode, draftSet, saveRuleNode, savePublicRuleSet, setDirtyGuard]);

  const handleDiscard = React.useCallback(() => {
    if (origNode) setDraftNode({ ...origNode });
    if (origSet) setDraftSet(JSON.parse(JSON.stringify(origSet)) as RuleSet);
    setIsDirty(false);
    setDirtyGuard({ isDirty: false });
  }, [origNode, origSet, setDirtyGuard]);

  useEffect(() => {
    setDirtyGuard({
      isDirty: route.view === 'detail' && isDirty,
      label: draftNode?.name || draftSet?.name || '规则资源',
      onSave: handleSave,
      onDiscard: handleDiscard,
    });
    return () => setDirtyGuard({ isDirty: false });
  }, [route.view, isDirty, draftNode?.name, draftSet?.name, handleSave, handleDiscard, setDirtyGuard]);

  const filteredNodes = useMemo(() => {
    const q = search.trim().toLowerCase();
    return q ? db.ruleNodes.filter((n) => n.name.toLowerCase().includes(q)) : db.ruleNodes;
  }, [db.ruleNodes, search]);

  const filteredSets = useMemo(() => {
    const q = search.trim().toLowerCase();
    return q
      ? db.publicRuleSets.filter((s) => s.name.toLowerCase().includes(q))
      : db.publicRuleSets;
  }, [db.publicRuleSets, search]);

  const renderNodeCard = () => {
    if (route.view !== 'detail' || !draftNode) return null;
    return (
      <DetailModal
        open={route.view === 'detail' && Boolean(draftNode)}
        title={`${draftNode.name} · 规则集节点编辑`}
        subtitle="公共规则集节点 · 不包含实际出口动作。"
        width={760}
        onClose={() => navigate({ section: 'rules', view: 'list', tab: 'nodes' })}
      >

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>来源定义</h2>
          </div>
          <div className="rl-panel-pad" style={{ display: 'grid', gap: 14, maxWidth: 580 }}>
            <div>
              <label htmlFor="rn-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                名称
              </label>
              <Input
                id="rn-name"
                value={draftNode.name}
                onChange={(e) => {
                  setDraftNode({ ...draftNode, name: e.target.value });
                  setIsDirty(true);
                }}
              />
            </div>
            <div>
              <label htmlFor="rn-origin" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                来源方式
              </label>
              <Select
                id="rn-origin"
                value={draftNode.originType}
                style={{ width: '100%' }}
                onChange={(originType) => {
                  setDraftNode({ ...draftNode, originType });
                  setIsDirty(true);
                }}
                options={[
                  { value: 'remote', label: '远程 URL（保留客户端更新语义）' },
                  { value: 'manual', label: '手工维护' },
                  { value: 'file', label: '本地文件导入' },
                  { value: 'preset', label: '合法预置（许可核验后）' },
                ]}
              />
            </div>
            {draftNode.originType === 'remote' && (
              <div>
                <label htmlFor="rn-url" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                  远程规则地址
                </label>
                <Input
                  id="rn-url"
                  value={draftNode.remoteUrl || ''}
                  onChange={(e) => {
                    setDraftNode({ ...draftNode, remoteUrl: e.target.value });
                    setIsDirty(true);
                  }}
                />
              </div>
            )}
            <div>
              <label htmlFor="rn-match" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                匹配类型
              </label>
              <Input
                id="rn-match"
                value={draftNode.matchType}
                onChange={(e) => {
                  setDraftNode({ ...draftNode, matchType: e.target.value });
                  setIsDirty(true);
                }}
              />
            </div>
            {draftNode.compatNote && (
              <NoticeBanner
                title="兼容性提示"
                description={draftNode.compatNote}
              />
            )}
          </div>
        </div>

        <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />
      </DetailModal>
    );
  };

  const renderSetCard = () => {
    if (route.view !== 'detail' || !draftSet) return null;
    return (
      <DetailModal
        open={route.view === 'detail' && Boolean(draftSet)}
        title={`${draftSet.name} · 规则集编辑`}
        subtitle="公共规则集 · OR 组合匹配（任一成员命中即匹配），不含实际出口。"
        width={780}
        onClose={() => navigate({ section: 'rules', view: 'list', tab: 'sets' })}
      >

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>基本定义</h2>
          </div>
          <div className="rl-panel-pad" style={{ maxWidth: 460 }}>
            <label htmlFor="rs-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
              规则集名称
            </label>
            <Input
              id="rs-name"
              value={draftSet.name}
              onChange={(e) => {
                setDraftSet({ ...draftSet, name: e.target.value });
                setIsDirty(true);
              }}
            />
          </div>
        </div>

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>组合资源 ({draftSet.items.length})</h2>
            <Button type="primary" size="small" onClick={() => setPickerOpen(true)}>
              ＋ 添加成员
            </Button>
          </div>
          <div className="rl-table-scroll">
            <Table
              rowKey="id"
              pagination={false}
              size="small"
              dataSource={draftSet.items}
              columns={[
                {
                  title: '匹配资源',
                  key: 'name',
                  render: (_, it) => {
                    const name =
                      it.kind === 'rule_node'
                        ? db.ruleNodes.find((n) => n.id === it.refId)?.name ||
                          it.labelFallback ||
                          it.refId
                        : db.publicRuleSets.find((s) => s.id === it.refId)?.name ||
                          it.labelFallback ||
                          it.refId;
                    return (
                      <div>
                        <Typography.Text strong>{name}</Typography.Text>
                        {it.missing && <Tag color="red" style={{ marginLeft: 6 }}>缺失</Tag>}
                      </div>
                    );
                  },
                },
                {
                  title: '类型',
                  key: 'kind',
                  render: (_, it) => (it.kind === 'rule_node' ? '规则集节点' : '子规则集'),
                },
                {
                  title: '状态',
                  key: 'st',
                  render: (_, it) =>
                    it.missing ? (
                      <StatusBadge tone="err" label="引用缺失" />
                    ) : (
                      <StatusBadge tone="ok" label="有效" />
                    ),
                },
                {
                  title: '操作',
                  key: 'op',
                  width: 90,
                  render: (_, it) => (
                    <Button
                      size="small"
                      type="link"
                      danger
                      icon={<DeleteOutlined />}
                      onClick={() => {
                        setDraftSet({
                          ...draftSet,
                          items: draftSet.items.filter((x) => x.id !== it.id),
                        });
                        setIsDirty(true);
                      }}
                    >
                      移除
                    </Button>
                  ),
                },
              ]}
            />
          </div>
        </div>

        <NoticeBanner
          title="组合约束"
          description="规则集成员按 OR 逻辑组合；禁止循环引用自身或子规则集；不在规则集内设置出口。"
        />

        <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />

        <RuleResourcePickerDrawer
          open={pickerOpen}
          db={db}
          currentSetId={draftSet.id}
          onClose={() => setPickerOpen(false)}
          onConfirm={(items) => {
            setDraftSet({
              ...draftSet,
              items: [
                ...draftSet.items,
                ...items.map((it, i) => ({
                  id: `rsi-${Date.now()}-${i}`,
                  kind: it.kind,
                  refId: it.refId,
                })),
              ],
            });
            setIsDirty(true);
          }}
        />
      </DetailModal>
    );
  };

  return (
    <div>
      <PageHeader
        title="规则资源"
        description="独立维护匹配条件与组合；不包含出口动作，策略私有规则集在所属分流策略内维护。"
        actions={
          activeTab === 'nodes' ? (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setCreateNodeOpen(true)}
            >
              新建规则集节点
            </Button>
          ) : (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setCreateSetOpen(true)}
            >
              新建公共规则集
            </Button>
          )
        }
      />

      <Tabs
        activeKey={activeTab}
        onChange={(key) =>
          navigate({ section: 'rules', view: 'list', tab: key }, { replace: true })
        }
        items={[
          { key: 'nodes', label: `规则集节点 (${db.ruleNodes.length})` },
          { key: 'sets', label: `公共规则集 (${db.publicRuleSets.length})` },
        ]}
      />

      <div style={{ marginBottom: 12 }}>
        <Input
          prefix={<SearchOutlined />}
          placeholder="搜索规则资源"
          aria-label="搜索规则资源"
          value={search}
          onChange={(e) => updateListState({ listSearch: e.target.value })}
          style={{ width: 240 }}
          allowClear
        />
      </div>

      {activeTab === 'nodes' ? (
        <div className="rl-panel">
          <div className="rl-table-scroll">
            <Table<RuleNode>
              rowKey="id"
              pagination={false}
              size="middle"
              dataSource={filteredNodes}
              columns={[
                {
                  title: '名称',
                  key: 'name',
                  render: (_, rn) => (
                    <ObjCell
                      icon={<FileTextOutlined />}
                      title={rn.name}
                      subtitle={rn.contentSummary}
                    />
                  ),
                },
                {
                  title: '来源方式',
                  key: 'origin',
                  render: (_, rn) =>
                    rn.originType === 'remote'
                      ? '远程 URL'
                      : rn.originType === 'manual'
                      ? '手工'
                      : rn.originType === 'file'
                      ? '本地文件'
                      : '预置',
                },
                { title: '匹配类型', dataIndex: 'matchType' },
                {
                  title: '操作',
                  key: 'op',
                  width: 140,
                  render: (_, rn) => (
                    <div style={{ display: 'flex', gap: 4 }}>
                      <Button
                        type="link"
                        size="small"
                        onClick={() =>
                          navigate({
                            section: 'rules',
                            view: 'detail',
                            objectId: rn.id,
                            tab: 'nodes',
                          })
                        }
                      >
                        编辑
                      </Button>
                      <Button
                        type="link"
                        size="small"
                        danger
                        onClick={() => deleteRuleNode(rn.id)}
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
      ) : (
        <div className="rl-panel">
          <div className="rl-table-scroll">
            <Table<RuleSet>
              rowKey="id"
              pagination={false}
              size="middle"
              dataSource={filteredSets}
              columns={[
                {
                  title: '规则集',
                  key: 'name',
                  render: (_, rs) => (
                    <ObjCell icon={<FileTextOutlined />} title={rs.name} subtitle="公共规则集" />
                  ),
                },
                {
                  title: '成员数',
                  key: 'cnt',
                  render: (_, rs) => `${rs.items.length} 个成员`,
                },
                { title: '组合方式', key: 'or', render: () => 'OR' },
                {
                  title: '操作',
                  key: 'op',
                  width: 140,
                  render: (_, rs) => (
                    <div style={{ display: 'flex', gap: 4 }}>
                      <Button
                        type="link"
                        size="small"
                        onClick={() =>
                          navigate({
                            section: 'rules',
                            view: 'detail',
                            objectId: rs.id,
                            tab: 'sets',
                          })
                        }
                      >
                        编辑
                      </Button>
                      <Button
                        type="link"
                        size="small"
                        danger
                        onClick={() => deletePublicRuleSet(rs.id)}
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
      )}

      {renderNodeCard()}
      {renderSetCard()}

      <Modal
        open={createNodeOpen}
        title="新建规则集节点"
        okText="创建并编辑"
        cancelText="取消"
        onCancel={() => setCreateNodeOpen(false)}
        onOk={() => {
          const created = createRuleNode({
            name: newName.trim() || '新建规则集节点',
            originType: 'manual',
            matchType: '域名 / 后缀',
            contentSummary: '手工维护',
          });
          setCreateNodeOpen(false);
          setNewName('');
          navigate({ section: 'rules', view: 'detail', objectId: created.id, tab: 'nodes' });
        }}
      >
        <Input
          placeholder="规则集节点名称"
          value={newName}
          onChange={(e) => setNewName(e.target.value)}
        />
      </Modal>

      <Modal
        open={createSetOpen}
        title="新建公共规则集"
        okText="创建并编辑"
        cancelText="取消"
        onCancel={() => setCreateSetOpen(false)}
        onOk={() => {
          const created = createPublicRuleSet({
            name: newName.trim() || '新建公共规则集',
            ownership: 'public',
            items: [],
          });
          setCreateSetOpen(false);
          setNewName('');
          navigate({ section: 'rules', view: 'detail', objectId: created.id, tab: 'sets' });
        }}
      >
        <Input
          placeholder="公共规则集名称"
          value={newName}
          onChange={(e) => setNewName(e.target.value)}
        />
      </Modal>
    </div>
  );
};
