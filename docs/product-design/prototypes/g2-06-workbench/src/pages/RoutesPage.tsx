import React, { useEffect, useMemo, useState } from 'react';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  BranchesOutlined,
  CopyOutlined,
  DeleteOutlined,
  MergeCellsOutlined,
  PlusOutlined,
  SearchOutlined,
  SplitCellsOutlined,
} from '@ant-design/icons';
import { App as AntdApp, Button, Input, Modal, Table, Tag, Typography } from 'antd';
import { useAppState } from '../state/AppStateContext';
import {
  ObjCell,
  PageHeader,
  SaveBar,
  StatusBadge,
} from '../components/CommonUI';
import { RuleResourcePickerDrawer } from '../components/UnifiedPickers';
import { DetailModal } from '../components/DetailModal';
import type { RouteCategory, RoutingPolicy, RuleSet } from '../types/domain';

export const RoutesPage: React.FC = () => {
  const { message } = AntdApp.useApp();
  const {
    db,
    route,
    navigate,
    updateListState,
    saveRoutingPolicy,
    createRoutingPolicy,
    duplicateRoutingPolicy,
    deleteRoutingPolicy,
    promotePrivateRuleSet,
    setDirtyGuard,
  } = useAppState();

  const search = route.listSearch ?? '';
  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState('');

  const origPolicy =
    route.view === 'detail' && route.objectId
      ? db.routingPolicies.find((p) => p.id === route.objectId) || null
      : null;

  const [draft, setDraft] = useState<RoutingPolicy | null>(null);
  const [draftPrivateSets, setDraftPrivateSets] = useState<RuleSet[]>([]);
  const [isDirty, setIsDirty] = useState(false);

  // Sub-editor for category rules or private rule set
  const [pickerCategoryId, setPickerCategoryId] = useState<string | null>(null);
  const [editingPrivateSetId, setEditingPrivateSetId] = useState<string | null>(null);
  const [privateSetPickerOpen, setPrivateSetPickerOpen] = useState(false);
  const [renameModalCat, setRenameModalCat] = useState<RouteCategory | null>(null);
  const [renameText, setRenameText] = useState('');
  const [promoteSetModal, setPromoteSetModal] = useState<{
    rs: RuleSet;
    mode: 'copy' | 'convert';
  } | null>(null);

  useEffect(() => {
    if (origPolicy) {
      setDraft(JSON.parse(JSON.stringify(origPolicy)) as RoutingPolicy);
      setDraftPrivateSets(
        JSON.parse(
          JSON.stringify(db.privateRuleSets.filter((s) => s.ownerPolicyId === origPolicy.id))
        ) as RuleSet[]
      );
      setIsDirty(false);
      setEditingPrivateSetId(null);
    } else {
      setDraft(null);
      setDraftPrivateSets([]);
      setIsDirty(false);
      setEditingPrivateSetId(null);
    }
  }, [origPolicy?.id]);

  const handleSave = React.useCallback((): boolean => {
    if (!draft) return false;
    saveRoutingPolicy(draft, draftPrivateSets);
    setIsDirty(false);
    setDirtyGuard({ isDirty: false });
    return true;
  }, [draft, draftPrivateSets, saveRoutingPolicy, setDirtyGuard]);

  const handleDiscard = React.useCallback(() => {
    if (origPolicy) {
      setDraft(JSON.parse(JSON.stringify(origPolicy)) as RoutingPolicy);
      setDraftPrivateSets(
        JSON.parse(
          JSON.stringify(db.privateRuleSets.filter((s) => s.ownerPolicyId === origPolicy.id))
        ) as RuleSet[]
      );
    }
    setIsDirty(false);
    setEditingPrivateSetId(null);
    setDirtyGuard({ isDirty: false });
  }, [origPolicy, db.privateRuleSets, setDirtyGuard]);

  useEffect(() => {
    setDirtyGuard({
      isDirty: route.view === 'detail' && isDirty,
      label: draft?.name || '分流策略',
      onSave: handleSave,
      onDiscard: handleDiscard,
    });
    return () => setDirtyGuard({ isDirty: false });
  }, [route.view, isDirty, draft?.name, handleSave, handleDiscard, setDirtyGuard]);

  const filteredPolicies = useMemo(() => {
    const q = search.trim().toLowerCase();
    return q
      ? db.routingPolicies.filter((p) => p.name.toLowerCase().includes(q))
      : db.routingPolicies;
  }, [db.routingPolicies, search]);

  const renderDetailCard = () => {
    if (route.view !== 'detail' || !draft) return null;
    const nonFallback = draft.categories.filter((c) => !c.isFallback);
    const fallback = draft.categories.find((c) => c.isFallback);

    const moveCategory = (idx: number, delta: number) => {
      const target = idx + delta;
      if (target < 0 || target >= nonFallback.length) return;
      const copy = [...nonFallback];
      const [moved] = copy.splice(idx, 1);
      copy.splice(target, 0, moved);
      setDraft({
        ...draft,
        categories: fallback ? [...copy, fallback] : copy,
      });
      setIsDirty(true);
    };

    const addCategory = () => {
      const newCat: RouteCategory = {
        id: `cat-${Date.now()}`,
        name: `新分类 ${nonFallback.length + 1}`,
        ruleRefs: [],
      };
      setDraft({
        ...draft,
        categories: fallback ? [...nonFallback, newCat, fallback] : [...nonFallback, newCat],
      });
      setIsDirty(true);
    };

    const splitCategory = (cat: RouteCategory) => {
      const idx = nonFallback.findIndex((c) => c.id === cat.id);
      if (idx < 0) return;
      const firstHalf = cat.ruleRefs.slice(0, Math.ceil(cat.ruleRefs.length / 2));
      const secondHalf = cat.ruleRefs.slice(Math.ceil(cat.ruleRefs.length / 2));
      const updatedOrig: RouteCategory = { ...cat, ruleRefs: firstHalf };
      const splitNew: RouteCategory = {
        id: `cat-split-${Date.now()}`,
        name: `${cat.name}（拆分）`,
        ruleRefs: secondHalf,
      };
      const copy = [...nonFallback];
      copy.splice(idx, 1, updatedOrig, splitNew);
      setDraft({
        ...draft,
        categories: fallback ? [...copy, fallback] : copy,
      });
      setIsDirty(true);
      message.info(`已拆分「${cat.name}」，原分类身份保留以维持配置绑定。`);
    };

    const mergeWithNext = (catIdx: number) => {
      if (catIdx >= nonFallback.length - 1) return;
      const a = nonFallback[catIdx];
      const b = nonFallback[catIdx + 1];
      const merged: RouteCategory = {
        ...a,
        ruleRefs: [...a.ruleRefs, ...b.ruleRefs],
      };
      const copy = [...nonFallback];
      copy.splice(catIdx, 2, merged);
      setDraft({
        ...draft,
        categories: fallback ? [...copy, fallback] : copy,
      });
      setIsDirty(true);
      message.info(`已将「${b.name}」合并入「${a.name}」。`);
    };

    return (
      <DetailModal
        open={route.view === 'detail' && Boolean(draft)}
        title={`${draft.name} · 分流策略编辑`}
        subtitle="按顺序首匹配；分类身份稳定，实际出口不在策略内设置。"
        width={900}
        onClose={() => navigate({ section: 'routes', view: 'list' })}
      >

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>有序分类 ({draft.categories.length})</h2>
            <Button type="primary" size="small" icon={<PlusOutlined />} onClick={addCategory}>
              新建分类
            </Button>
          </div>
          <div className="rl-table-scroll">
            <Table<RouteCategory>
              rowKey="id"
              pagination={false}
              size="small"
              dataSource={draft.categories}
              columns={[
                {
                  title: '顺序',
                  key: 'ord',
                  width: 65,
                  render: (_, __, idx) => String(idx + 1).padStart(2, '0'),
                },
                {
                  title: '分类',
                  key: 'name',
                  render: (_, cat) => (
                    <div>
                      <Typography.Text strong>{cat.name}</Typography.Text>
                      {cat.isFallback && <Tag style={{ marginLeft: 8 }}>唯一兜底</Tag>}
                    </div>
                  ),
                },
                {
                  title: '匹配条件',
                  key: 'rules',
                  render: (_, cat) =>
                    cat.isFallback ? (
                      <Typography.Text type="secondary">始终位于末尾 · 兜底匹配</Typography.Text>
                    ) : (
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                        <span>
                          {cat.ruleRefs
                            .map((r) => {
                              if (r.kind === 'rule_node') {
                                return db.ruleNodes.find((n) => n.id === r.refId)?.name || r.refId;
                              }
                              return (
                                db.publicRuleSets.find((s) => s.id === r.refId)?.name ||
                                draftPrivateSets.find((s) => s.id === r.refId)?.name ||
                                r.refId
                              );
                            })
                            .join(' / ') || '未指定条件'}
                        </span>
                        <Button
                          size="small"
                          type="link"
                          onClick={() => setPickerCategoryId(cat.id)}
                        >
                          选择规则
                        </Button>
                      </div>
                    ),
                },
                {
                  title: '操作',
                  key: 'op',
                  width: 260,
                  render: (_, cat, idx) =>
                    cat.isFallback ? (
                      <Button
                        size="small"
                        onClick={() => {
                          setRenameModalCat(cat);
                          setRenameText(cat.name);
                        }}
                      >
                        改名
                      </Button>
                    ) : (
                      <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
                        <Button
                          size="small"
                          icon={<ArrowUpOutlined />}
                          disabled={idx === 0}
                          aria-label={`上移 ${cat.name}`}
                          onClick={() => moveCategory(idx, -1)}
                        />
                        <Button
                          size="small"
                          icon={<ArrowDownOutlined />}
                          disabled={idx >= nonFallback.length - 1}
                          aria-label={`下移 ${cat.name}`}
                          onClick={() => moveCategory(idx, 1)}
                        />
                        <Button
                          size="small"
                          onClick={() => {
                            setRenameModalCat(cat);
                            setRenameText(cat.name);
                          }}
                        >
                          改名
                        </Button>
                        <Button
                          size="small"
                          icon={<SplitCellsOutlined />}
                          title="拆分分类"
                          onClick={() => splitCategory(cat)}
                        />
                        <Button
                          size="small"
                          icon={<MergeCellsOutlined />}
                          title="与下一分类合并"
                          disabled={idx >= nonFallback.length - 1}
                          onClick={() => mergeWithNext(idx)}
                        />
                        <Button
                          size="small"
                          danger
                          icon={<DeleteOutlined />}
                          aria-label={`删除 ${cat.name}`}
                          onClick={() => {
                            setDraft({
                              ...draft,
                              categories: draft.categories.filter((x) => x.id !== cat.id),
                            });
                            setIsDirty(true);
                          }}
                        />
                      </div>
                    ),
                },
              ]}
            />
          </div>
        </div>

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>所属私有规则集 ({draftPrivateSets.length})</h2>
            <Button
              size="small"
              icon={<PlusOutlined />}
              onClick={() => {
                const prs: RuleSet = {
                  id: `prs-${Date.now()}`,
                  name: `策略私有规则集 ${draftPrivateSets.length + 1}`,
                  ownership: 'private',
                  ownerPolicyId: draft.id,
                  items: [],
                };
                setDraftPrivateSets((prev) => [...prev, prs]);
                setIsDirty(true);
                setEditingPrivateSetId(prs.id);
              }}
            >
              新建私有规则集
            </Button>
          </div>
          <div className="rl-table-scroll">
            <Table<RuleSet>
              rowKey="id"
              pagination={false}
              size="small"
              dataSource={draftPrivateSets}
              locale={{ emptyText: '暂无所属私有规则集' }}
              columns={[
                { title: '名称', dataIndex: 'name' },
                {
                  title: '成员数',
                  key: 'cnt',
                  render: (_, rs) => `${rs.items.length} 个成员`,
                },
                {
                  title: '归属',
                  key: 'own',
                  render: () => <Tag color="blue">随当前策略保存</Tag>,
                },
                {
                  title: '操作',
                  key: 'op',
                  width: 130,
                  render: (_, rs) => (
                    <div style={{ display: 'flex', gap: 4 }}>
                      <Button
                        type="link"
                        size="small"
                        onClick={() =>
                          setEditingPrivateSetId((prev) => (prev === rs.id ? null : rs.id))
                        }
                      >
                        {editingPrivateSetId === rs.id ? '收起卡片' : '编辑'}
                      </Button>
                      <Button
                        type="link"
                        size="small"
                        danger
                        onClick={() => {
                          setDraftPrivateSets((prev) => prev.filter((x) => x.id !== rs.id));
                          setIsDirty(true);
                        }}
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

        {editingPrivateSetId && (() => {
          const prs = draftPrivateSets.find((s) => s.id === editingPrivateSetId);
          if (!prs) return null;
          const updatePrs = (patch: Partial<RuleSet>) => {
            setDraftPrivateSets((prev) =>
              prev.map((x) => (x.id === prs.id ? { ...x, ...patch } : x))
            );
            setIsDirty(true);
          };
          return (
            <DetailModal
              open={Boolean(editingPrivateSetId)}
              title={`策略私有规则集 · ${prs.name}`}
              subtitle={`所属分流策略：${draft.name}（随策略草稿保存或放弃）`}
              width={720}
              onClose={() => setEditingPrivateSetId(null)}
            >
              <div style={{ display: 'grid', gap: 14 }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    规则集为 OR 组合，不含出口；随当前分流策略一起保存或放弃。
                  </Typography.Text>
                  <Button size="small" type="primary" onClick={() => setPrivateSetPickerOpen(true)}>
                    ＋ 添加成员
                  </Button>
                </div>
                <div style={{ maxWidth: 440 }}>
                  <label htmlFor="prs-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                    名称
                  </label>
                  <Input
                    id="prs-name"
                    value={prs.name}
                    onChange={(e) => updatePrs({ name: e.target.value })}
                  />
                </div>
                <div className="rl-table-scroll">
                  <Table
                    rowKey="id"
                    pagination={false}
                    size="small"
                    dataSource={prs.items}
                    columns={[
                      {
                        title: '成员',
                        key: 'name',
                        render: (_, it) =>
                          it.kind === 'rule_node'
                            ? db.ruleNodes.find((n) => n.id === it.refId)?.name || it.refId
                            : db.publicRuleSets.find((s) => s.id === it.refId)?.name || it.refId,
                      },
                      {
                        title: '类型',
                        key: 'kind',
                        render: (_, it) => (it.kind === 'rule_node' ? '规则集节点' : '公共规则集'),
                      },
                      {
                        title: '操作',
                        key: 'op',
                        width: 80,
                        render: (_, it) => (
                          <Button
                            size="small"
                            type="link"
                            danger
                            onClick={() =>
                              updatePrs({ items: prs.items.filter((x) => x.id !== it.id) })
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
                    onClick={() => setPromoteSetModal({ rs: prs, mode: 'copy' })}
                  >
                    复制为公共规则集
                  </Button>
                  <Button
                    size="small"
                    disabled={isDirty}
                    onClick={() => setPromoteSetModal({ rs: prs, mode: 'convert' })}
                  >
                    转换为公共规则集
                  </Button>
                  {isDirty && (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      请先保存分流策略草稿后再执行公共化
                    </Typography.Text>
                  )}
                </div>
              </div>
              <RuleResourcePickerDrawer
                open={privateSetPickerOpen}
                db={db}
                currentSetId={prs.id}
                onClose={() => setPrivateSetPickerOpen(false)}
                onConfirm={(items) => {
                  updatePrs({
                    items: [
                      ...prs.items,
                      ...items.map((it, i) => ({
                        id: `prsi-${Date.now()}-${i}`,
                        kind: it.kind,
                        refId: it.refId,
                      })),
                    ],
                  });
                }}
              />
              <Modal
                open={Boolean(promoteSetModal)}
                zIndex={1100}
                title={promoteSetModal?.mode === 'copy' ? '复制为公共规则集' : '转换为公共规则集'}
                okText="确认"
                cancelText="取消"
                onCancel={() => setPromoteSetModal(null)}
                onOk={() => {
                  if (promoteSetModal) {
                    promotePrivateRuleSet(draft.id, promoteSetModal.rs.id, promoteSetModal.mode);
                    if (promoteSetModal.mode === 'convert') {
                      setDraftPrivateSets((prev) =>
                        prev.filter((x) => x.id !== promoteSetModal.rs.id)
                      );
                      setEditingPrivateSetId(null);
                    }
                    setPromoteSetModal(null);
                  }
                }}
              >
                <p style={{ marginTop: 8 }}>
                  {promoteSetModal?.mode === 'copy'
                    ? '复制：生成新的公共规则集，原策略私有规则集保留。'
                    : '转换：保留身份并将所有权移至公共规则集库。'}
                </p>
              </Modal>
            </DetailModal>
          );
        })()}

        <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />

        <RuleResourcePickerDrawer
          open={Boolean(pickerCategoryId)}
          db={db}
          policyPrivateSets={draftPrivateSets.map((s) => ({ id: s.id, name: s.name }))}
          onClose={() => setPickerCategoryId(null)}
          onConfirm={(items) => {
            if (!pickerCategoryId) return;
            setDraft({
              ...draft,
              categories: draft.categories.map((c) =>
                c.id === pickerCategoryId ? { ...c, ruleRefs: items } : c
              ),
            });
            setIsDirty(true);
          }}
        />

        <Modal
          open={Boolean(renameModalCat)}
          title="重命名分类（保留稳定身份）"
          okText="确认"
          cancelText="取消"
          onCancel={() => setRenameModalCat(null)}
          onOk={() => {
            if (renameModalCat) {
              setDraft({
                ...draft,
                categories: draft.categories.map((c) =>
                  c.id === renameModalCat.id ? { ...c, name: renameText.trim() || c.name } : c
                ),
              });
              setIsDirty(true);
            }
            setRenameModalCat(null);
          }}
        >
          <Input value={renameText} onChange={(e) => setRenameText(e.target.value)} />
        </Modal>
      </DetailModal>
    );
  };

  return (
    <div>
      <PageHeader
        title="分流策略"
        description="维护长期分类、匹配条件和顺序；实际出口由配置绑定，不在策略内设置。"
        actions={
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
            新建策略
          </Button>
        }
      />

      <div style={{ marginBottom: 12 }}>
        <Input
          prefix={<SearchOutlined />}
          placeholder="搜索分流策略"
          aria-label="搜索分流策略"
          value={search}
          onChange={(e) => updateListState({ listSearch: e.target.value })}
          style={{ width: 240 }}
          allowClear
        />
      </div>

      <div className="rl-panel">
        <div className="rl-table-scroll">
          <Table<RoutingPolicy>
            rowKey="id"
            pagination={false}
            size="middle"
            dataSource={filteredPolicies}
            columns={[
              {
                title: '名称',
                key: 'name',
                render: (_, p) => (
                  <ObjCell icon={<BranchesOutlined />} title={p.name} subtitle="公共分流策略" />
                ),
              },
              {
                title: '分类',
                key: 'cats',
                render: (_, p) => `${p.categories.length} 个`,
              },
              {
                title: '引用情况',
                key: 'usage',
                render: (_, p) => {
                  const cnt = db.configs.filter((c) => c.routingPolicyId === p.id).length;
                  return `${cnt} 个配置`;
                },
              },
              {
                title: '定义',
                key: 'def',
                render: () => <StatusBadge tone="ok" label="完整" />,
              },
              {
                title: '操作',
                key: 'op',
                width: 190,
                render: (_, p) => (
                  <div style={{ display: 'flex', gap: 4 }}>
                    <Button
                      type="link"
                      size="small"
                      onClick={() =>
                        navigate({ section: 'routes', view: 'detail', objectId: p.id })
                      }
                    >
                      编辑
                    </Button>
                    <Button
                      type="link"
                      size="small"
                      icon={<CopyOutlined />}
                      onClick={() => duplicateRoutingPolicy(p.id)}
                    >
                      复制
                    </Button>
                    <Button
                      type="link"
                      size="small"
                      danger
                      onClick={() => deleteRoutingPolicy(p.id)}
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

      {renderDetailCard()}

      <Modal
        open={createOpen}
        title="新建分流策略"
        okText="创建并编辑"
        cancelText="取消"
        onCancel={() => setCreateOpen(false)}
        onOk={() => {
          const created = createRoutingPolicy(newName);
          setCreateOpen(false);
          setNewName('');
          navigate({ section: 'routes', view: 'detail', objectId: created.id });
        }}
      >
        <Input
          placeholder="策略名称"
          value={newName}
          onChange={(e) => setNewName(e.target.value)}
        />
      </Modal>
    </div>
  );
};
