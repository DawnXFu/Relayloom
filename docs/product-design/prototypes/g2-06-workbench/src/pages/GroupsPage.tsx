import React, { useEffect, useMemo, useState } from 'react';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  ClusterOutlined,
  DeleteOutlined,
  HolderOutlined,
  PlusOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import {
  DndContext,
  closestCenter,
  KeyboardSensor,
  PointerSensor,
  useSensor,
  useSensors,
  type DragEndEvent,
} from '@dnd-kit/core';
import {
  SortableContext,
  arrayMove,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from '@dnd-kit/sortable';
import { CSS } from '@dnd-kit/utilities';
import { Button, Input, Modal, Select, Table, Tag, Typography } from 'antd';
import { useAppState } from '../state/AppStateContext';
import {
  ObjCell,
  PageHeader,
  SaveBar,
  StatusBadge,
} from '../components/CommonUI';
import { GroupMemberPickerDrawer } from '../components/UnifiedPickers';
import { DetailModal } from '../components/DetailModal';
import type { GroupMember, ProxyGroup } from '../types/domain';
import {
  findGroupById,
  findNodeById,
  findSourceById,
  getNodeDetectSummary,
  getPublicGroupUsageCount,
} from '../utils/domainHelpers';

const SortableMemberRow: React.FC<{
  member: GroupMember;
  index: number;
  total: number;
  title: string;
  subtitle: string;
  statusTone: 'ok' | 'warn' | 'err' | 'neutral';
  statusLabel: string;
  onMoveUp: () => void;
  onMoveDown: () => void;
  onRemove: () => void;
}> = ({
  member,
  index,
  total,
  title,
  subtitle,
  statusTone,
  statusLabel,
  onMoveUp,
  onMoveDown,
  onRemove,
}) => {
  const { attributes, listeners, setNodeRef, transform, transition } = useSortable({
    id: member.id,
  });

  const style: React.CSSProperties = {
    transform: CSS.Transform.toString(transform),
    transition,
    display: 'grid',
    gridTemplateColumns: '32px 44px minmax(0, 1.5fr) 140px 150px 120px',
    gap: 10,
    alignItems: 'center',
    padding: '10px 16px',
    borderTop: '1px solid var(--border-divider)',
    background: 'var(--surface-content)',
  };

  return (
    <div ref={setNodeRef} style={style}>
      <button
        type="button"
        aria-label={`拖拽排序 ${title}`}
        style={{
          border: 0,
          background: 'transparent',
          cursor: 'grab',
          color: 'var(--text-secondary)',
          padding: 4,
        }}
        {...attributes}
        {...listeners}
      >
        <HolderOutlined />
      </button>
      <span>{String(index + 1).padStart(2, '0')}</span>
      <div style={{ minWidth: 0 }}>
        <Typography.Text strong style={{ display: 'block' }}>
          {title}
        </Typography.Text>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {subtitle}
        </Typography.Text>
      </div>
      <span style={{ fontSize: 13 }}>
        {member.kind === 'dynamic_source'
          ? '整个来源 · 动态'
          : member.kind === 'fixed_node'
          ? '固定节点'
          : member.kind === 'subgroup'
          ? '子组'
          : '系统内置'}
      </span>
      <StatusBadge tone={statusTone} label={statusLabel} />
      <div style={{ display: 'flex', gap: 4 }}>
        <Button
          size="small"
          icon={<ArrowUpOutlined />}
          disabled={index === 0}
          aria-label={`上移 ${title}`}
          onClick={onMoveUp}
        />
        <Button
          size="small"
          icon={<ArrowDownOutlined />}
          disabled={index === total - 1}
          aria-label={`下移 ${title}`}
          onClick={onMoveDown}
        />
        <Button
          size="small"
          danger
          type="text"
          icon={<DeleteOutlined />}
          aria-label={`移除 ${title}`}
          onClick={onRemove}
        />
      </div>
    </div>
  );
};

export const GroupsPage: React.FC = () => {
  const {
    db,
    route,
    navigate,
    updateListState,
    savePublicGroup,
    createPublicGroup,
    deletePublicGroup,
    setDirtyGuard,
  } = useAppState();

  const search = route.listSearch ?? '';
  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [deleteTarget, setDeleteTarget] = useState<ProxyGroup | null>(null);
  const [pickerOpen, setPickerOpen] = useState(false);

  const editingOrig =
    route.view === 'detail' && route.objectId
      ? db.publicGroups.find((g) => g.id === route.objectId) || null
      : null;

  const [draft, setDraft] = useState<ProxyGroup | null>(null);
  const [isDirty, setIsDirty] = useState(false);

  useEffect(() => {
    if (editingOrig) {
      setDraft(JSON.parse(JSON.stringify(editingOrig)) as ProxyGroup);
      setIsDirty(false);
    } else {
      setDraft(null);
      setIsDirty(false);
    }
  }, [editingOrig?.id]);

  const handleSave = React.useCallback((): boolean => {
    if (!draft) return false;
    savePublicGroup(draft);
    setIsDirty(false);
    setDirtyGuard({ isDirty: false });
    return true;
  }, [draft, savePublicGroup, setDirtyGuard]);

  const handleDiscard = React.useCallback(() => {
    if (editingOrig) {
      setDraft(JSON.parse(JSON.stringify(editingOrig)) as ProxyGroup);
    }
    setIsDirty(false);
    setDirtyGuard({ isDirty: false });
  }, [editingOrig, setDirtyGuard]);

  useEffect(() => {
    setDirtyGuard({
      isDirty: route.view === 'detail' && isDirty,
      label: draft?.name || '公共代理组',
      onSave: handleSave,
      onDiscard: handleDiscard,
    });
    return () => setDirtyGuard({ isDirty: false });
  }, [route.view, isDirty, draft?.name, handleSave, handleDiscard, setDirtyGuard]);

  const sensors = useSensors(
    useSensor(PointerSensor),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates })
  );

  const filteredGroups = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return db.publicGroups;
    return db.publicGroups.filter((g) => g.name.toLowerCase().includes(q));
  }, [db.publicGroups, search]);

  const renderDetailCard = () => {
    if (route.view !== 'detail' || !draft) return null;
    const existingKeys = new Set(draft.members.map((m) => `${m.kind}:${m.refId}`));

    const handleDragEnd = (event: DragEndEvent) => {
      const { active, over } = event;
      if (!over || active.id === over.id) return;
      const oldIndex = draft.members.findIndex((m) => m.id === active.id);
      const newIndex = draft.members.findIndex((m) => m.id === over.id);
      if (oldIndex < 0 || newIndex < 0) return;
      setDraft({ ...draft, members: arrayMove(draft.members, oldIndex, newIndex) });
      setIsDirty(true);
    };

    const moveMember = (idx: number, delta: number) => {
      const targetIdx = idx + delta;
      if (targetIdx < 0 || targetIdx >= draft.members.length) return;
      setDraft({ ...draft, members: arrayMove(draft.members, idx, targetIdx) });
      setIsDirty(true);
    };

    return (
      <DetailModal
        open={route.view === 'detail' && Boolean(draft)}
        title={`${draft.name} · 代理组编辑`}
        subtitle="公共代理组 · 独立保存；使用者引用最新有效定义。"
        width={820}
        onClose={() => navigate({ section: 'groups', view: 'list' })}
      >

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>基本定义</h2>
          </div>
          <div className="rl-panel-pad" style={{ display: 'grid', gap: 14, maxWidth: 540 }}>
            <div>
              <label htmlFor="grp-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                名称
              </label>
              <Input
                id="grp-name"
                value={draft.name}
                onChange={(e) => {
                  setDraft({ ...draft, name: e.target.value });
                  setIsDirty(true);
                }}
              />
            </div>
            <div>
              <label htmlFor="grp-mode" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
                选择方式
              </label>
              <Select
                id="grp-mode"
                value={draft.mode}
                style={{ width: '100%' }}
                onChange={(mode) => {
                  setDraft({ ...draft, mode });
                  setIsDirty(true);
                }}
                options={[
                  { value: 'urltest', label: '自动测速 (urltest)' },
                  { value: 'select', label: '手动选择 (select)' },
                  { value: 'fallback', label: '故障转移 (fallback)' },
                  { value: 'fixed', label: '固定出口' },
                ]}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
                实际选择和测速由客户端执行；支持保存空组但空组不可被新增引用。
              </Typography.Text>
            </div>
          </div>
        </div>

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>成员顺序 ({draft.members.length})</h2>
            <Button type="primary" size="small" onClick={() => setPickerOpen(true)}>
              ＋ 添加成员
            </Button>
          </div>
          <div className="rl-table-scroll">
            <div style={{ minWidth: 640 }}>
              <div
                style={{
                  display: 'grid',
                  gridTemplateColumns: '32px 44px minmax(0, 1.5fr) 140px 150px 120px',
                  gap: 10,
                  padding: '8px 16px',
                  background: 'var(--surface-sidebar)',
                  fontSize: 12,
                  color: 'var(--text-secondary)',
                  fontWeight: 500,
                }}
              >
                <span />
                <span>顺序</span>
                <span>成员</span>
                <span>引用方式</span>
                <span>状态</span>
                <span>操作</span>
              </div>

              {draft.members.length === 0 ? (
                <div style={{ padding: 24, textAlign: 'center', color: 'var(--text-secondary)' }}>
                  暂无成员（空组可保存，但在资源选择器中禁止新增引用）
                </div>
              ) : (
                <DndContext
                  sensors={sensors}
                  collisionDetection={closestCenter}
                  onDragEnd={handleDragEnd}
                >
                  <SortableContext
                    items={draft.members.map((m) => m.id)}
                    strategy={verticalListSortingStrategy}
                  >
                    {draft.members.map((m, idx) => {
                      let title = m.labelFallback || m.refId;
                      let subtitle = '公共资源';
                      let tone: 'ok' | 'warn' | 'err' | 'neutral' = 'ok';
                      let statusLabel = '有效';

                      if (m.missing) {
                        tone = 'err';
                        statusLabel = '引用缺失';
                      } else if (m.kind === 'dynamic_source') {
                        const s = findSourceById(db, m.refId);
                        title = s?.name || title;
                        subtitle = `公共来源 · ${s?.logicalNodes.length || 0} 个节点`;
                      } else if (m.kind === 'fixed_node') {
                        const n = findNodeById(db, m.refId);
                        title = n?.name || title;
                        subtitle = '固定节点';
                        if (n) {
                          const det = getNodeDetectSummary(n);
                          if (det.overall === 'all_fail') {
                            tone = 'err';
                            statusLabel = '检测失败（仍有效）';
                          } else if (det.overall === 'untested') {
                            tone = 'neutral';
                            statusLabel = '未检测';
                          }
                        }
                      } else if (m.kind === 'subgroup') {
                        const g = findGroupById(db, m.refId);
                        title = g?.name || title;
                        subtitle = '公共子组';
                        if (!g) {
                          tone = 'err';
                          statusLabel = '引用缺失';
                        } else if (g.members.length === 0) {
                          tone = 'warn';
                          statusLabel = '子组为空';
                        }
                      } else {
                        subtitle = '系统内置出口';
                        tone = 'neutral';
                        statusLabel = '内置';
                      }

                      return (
                        <SortableMemberRow
                          key={m.id}
                          member={m}
                          index={idx}
                          total={draft.members.length}
                          title={title}
                          subtitle={subtitle}
                          statusTone={tone}
                          statusLabel={statusLabel}
                          onMoveUp={() => moveMember(idx, -1)}
                          onMoveDown={() => moveMember(idx, 1)}
                          onRemove={() => {
                            setDraft({
                              ...draft,
                              members: draft.members.filter((x) => x.id !== m.id),
                            });
                            setIsDirty(true);
                          }}
                        />
                      );
                    })}
                  </SortableContext>
                </DndContext>
              )}
            </div>
          </div>
        </div>

        <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />

        <GroupMemberPickerDrawer
          open={pickerOpen}
          db={db}
          currentGroupId={draft.id}
          ownership="public"
          existingMemberKeys={existingKeys}
          onClose={() => setPickerOpen(false)}
          onConfirm={(items) => {
            setDraft({
              ...draft,
              members: [
                ...draft.members,
                ...items.map((it, i) => ({
                  id: `gm-${Date.now()}-${i}`,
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
        title="代理组"
        description="组合固定节点、动态来源和子组；配置私有组在所属配置内维护。"
        actions={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => setCreateOpen(true)}
          >
            新建代理组
          </Button>
        }
      />

      <div style={{ marginBottom: 12 }}>
        <Input
          prefix={<SearchOutlined />}
          placeholder="搜索公共代理组"
          aria-label="搜索公共代理组"
          value={search}
          onChange={(e) => updateListState({ listSearch: e.target.value })}
          style={{ width: 240 }}
          allowClear
        />
      </div>

      <div className="rl-panel">
        <div className="rl-table-scroll">
          <Table<ProxyGroup>
            rowKey="id"
            pagination={false}
            size="middle"
            dataSource={filteredGroups}
            columns={[
              {
                title: '名称',
                key: 'name',
                render: (_, g) => (
                  <ObjCell
                    icon={<ClusterOutlined />}
                    title={g.name}
                    subtitle="公共代理组"
                  />
                ),
              },
              {
                title: '模式',
                key: 'mode',
                render: (_, g) =>
                  g.mode === 'urltest'
                    ? '自动测速'
                    : g.mode === 'select'
                    ? '手动选择'
                    : g.mode === 'fallback'
                    ? '故障转移'
                    : '固定出口',
              },
              {
                title: '成员',
                key: 'members',
                render: (_, g) => `${g.members.length} 个成员`,
              },
              {
                title: '定义',
                key: 'def',
                render: (_, g) =>
                  g.members.length === 0 ? (
                    <StatusBadge tone="warn" label="未完成（空组）" />
                  ) : (
                    <StatusBadge tone="ok" label="完整" />
                  ),
              },
              {
                title: '引用情况',
                key: 'usage',
                render: (_, g) => {
                  const u = getPublicGroupUsageCount(db, g.id);
                  return (
                    <Typography.Text type="secondary" style={{ fontSize: 13 }}>
                      {u.configNames.length} 个配置 · {u.parentGroupNames.length} 个父组
                    </Typography.Text>
                  );
                },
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
                        navigate({ section: 'groups', view: 'detail', objectId: g.id })
                      }
                    >
                      编辑
                    </Button>
                    <Button
                      type="link"
                      size="small"
                      danger
                      onClick={() => setDeleteTarget(g)}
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
        title="新建公共代理组"
        okText="创建并编辑"
        cancelText="取消"
        onCancel={() => setCreateOpen(false)}
        onOk={() => {
          const created = createPublicGroup({
            name: newName.trim() || '新建代理组',
            ownership: 'public',
            mode: 'select',
            members: [],
          });
          setCreateOpen(false);
          setNewName('');
          navigate({ section: 'groups', view: 'detail', objectId: created.id });
        }}
      >
        <div style={{ marginTop: 12 }}>
          <label htmlFor="new-grp-name" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
            代理组名称
          </label>
          <Input
            id="new-grp-name"
            placeholder="例如：流媒体优选"
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
          />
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
          if (deleteTarget) deletePublicGroup(deleteTarget.id);
          setDeleteTarget(null);
        }}
      >
        {deleteTarget && (() => {
          const u = getPublicGroupUsageCount(db, deleteTarget.id);
          const total = u.configNames.length + u.parentGroupNames.length;
          return (
            <div style={{ marginTop: 8 }}>
              <p>
                {total > 0
                  ? `${u.configNames.length} 个配置与 ${u.parentGroupNames.length} 个父代理组引用该公共组。确认删除后将保留缺失引用，不自动替换出口；受影响配置的旧有效产物可能继续包含相关出口。`
                  : '当前暂无配置或代理组引用该组，可直接删除。'}
              </p>
              {total > 0 && (
                <Tag color="warning">
                  影响范围：{[...u.configNames, ...u.parentGroupNames].join('、')}
                </Tag>
              )}
            </div>
          );
        })()}
      </Modal>
    </div>
  );
};
