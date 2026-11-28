import React, { useEffect, useState } from 'react';
import { ApiOutlined, DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { Button, Input, Modal, Select, Table, Tag } from 'antd';
import { useAppState } from '../state/AppStateContext';
import {
  NoticeBanner,
  ObjCell,
  PageHeader,
  SaveBar,
} from '../components/CommonUI';
import { DetailModal } from '../components/DetailModal';
import type { DnsPolicy, DnsResolver, DnsRule } from '../types/domain';

export const DnsPage: React.FC = () => {
  const {
    db,
    route,
    navigate,
    saveDnsPolicy,
    createDnsPolicy,
    deleteDnsPolicy,
    setDirtyGuard,
  } = useAppState();

  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState('');

  const orig =
    route.view === 'detail' && route.objectId
      ? db.dnsPolicies.find((p) => p.id === route.objectId) || null
      : null;

  const [draft, setDraft] = useState<DnsPolicy | null>(null);
  const [isDirty, setIsDirty] = useState(false);

  useEffect(() => {
    if (orig) {
      setDraft(JSON.parse(JSON.stringify(orig)) as DnsPolicy);
      setIsDirty(false);
    } else {
      setDraft(null);
      setIsDirty(false);
    }
  }, [orig?.id]);

  const handleSave = React.useCallback((): boolean => {
    if (!draft) return false;
    saveDnsPolicy(draft);
    setIsDirty(false);
    setDirtyGuard({ isDirty: false });
    return true;
  }, [draft, saveDnsPolicy, setDirtyGuard]);

  const handleDiscard = React.useCallback(() => {
    if (orig) setDraft(JSON.parse(JSON.stringify(orig)) as DnsPolicy);
    setIsDirty(false);
    setDirtyGuard({ isDirty: false });
  }, [orig, setDirtyGuard]);

  useEffect(() => {
    setDirtyGuard({
      isDirty: route.view === 'detail' && isDirty,
      label: draft?.name || 'DNS 策略',
      onSave: handleSave,
      onDiscard: handleDiscard,
    });
    return () => setDirtyGuard({ isDirty: false });
  }, [route.view, isDirty, draft?.name, handleSave, handleDiscard, setDirtyGuard]);

  const renderDetailCard = () => {
    if (route.view !== 'detail' || !draft) return null;
    return (
      <DetailModal
        open={route.view === 'detail' && Boolean(draft)}
        title={`${draft.name} · DNS 策略编辑`}
        subtitle="维护解析器与匹配顺序，不接管系统 DNS；真实出口在配置侧绑定。"
        width={840}
        onClose={() => navigate({ section: 'dns', view: 'list' })}
      >

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>解析器 ({draft.resolvers.length})</h2>
            <Button
              size="small"
              icon={<PlusOutlined />}
              onClick={() => {
                const n = draft.resolvers.length + 1;
                const newRes: DnsResolver = {
                  id: `res-${Date.now()}`,
                  name: `自定义解析器 ${n}`,
                  protocol: 'doh',
                  address: 'https://dns.example.invalid/dns-query',
                  logicalOutboundNeedId: `need-${Date.now()}`,
                  logicalOutboundNeedLabel: `逻辑出口需求 ${n}`,
                };
                setDraft({ ...draft, resolvers: [...draft.resolvers, newRes] });
                setIsDirty(true);
              }}
            >
              新建解析器
            </Button>
          </div>
          <div className="rl-table-scroll">
            <Table<DnsResolver>
              rowKey="id"
              pagination={false}
              size="small"
              dataSource={draft.resolvers}
              columns={[
                {
                  title: '名称',
                  key: 'name',
                  render: (_, r) => (
                    <Input
                      size="small"
                      value={r.name}
                      onChange={(e) => {
                        setDraft({
                          ...draft,
                          resolvers: draft.resolvers.map((x) =>
                            x.id === r.id ? { ...x, name: e.target.value } : x
                          ),
                        });
                        setIsDirty(true);
                      }}
                    />
                  ),
                },
                {
                  title: '协议',
                  key: 'proto',
                  width: 120,
                  render: (_, r) => (
                    <Select
                      size="small"
                      value={r.protocol}
                      style={{ width: 100 }}
                      onChange={(protocol) => {
                        setDraft({
                          ...draft,
                          resolvers: draft.resolvers.map((x) =>
                            x.id === r.id ? { ...x, protocol } : x
                          ),
                        });
                        setIsDirty(true);
                      }}
                      options={[
                        { value: 'system', label: '系统' },
                        { value: 'doh', label: 'DoH' },
                        { value: 'dot', label: 'DoT' },
                        { value: 'udp', label: 'UDP' },
                      ]}
                    />
                  ),
                },
                {
                  title: '地址',
                  key: 'addr',
                  render: (_, r) => <code>{r.address}</code>,
                },
                {
                  title: '逻辑出口需求',
                  key: 'need',
                  render: (_, r) => (
                    <Input
                      size="small"
                      value={r.logicalOutboundNeedLabel}
                      onChange={(e) => {
                        setDraft({
                          ...draft,
                          resolvers: draft.resolvers.map((x) =>
                            x.id === r.id
                              ? { ...x, logicalOutboundNeedLabel: e.target.value }
                              : x
                          ),
                        });
                        setIsDirty(true);
                      }}
                    />
                  ),
                },
              ]}
            />
          </div>
        </div>

        <div className="rl-panel">
          <div className="rl-panel-head">
            <h2>匹配规则与默认解析器</h2>
            <Button
              size="small"
              icon={<PlusOutlined />}
              onClick={() => {
                const newRule: DnsRule = {
                  id: `dr-${Date.now()}`,
                  matchLabel: '新增规则条件',
                  resolverId: draft.resolvers[0]?.id || '',
                };
                const nonDef = draft.rules.filter((x) => !x.isDefault);
                const def = draft.rules.filter((x) => x.isDefault);
                setDraft({ ...draft, rules: [...nonDef, newRule, ...def] });
                setIsDirty(true);
              }}
            >
              新建规则
            </Button>
          </div>
          <div className="rl-table-scroll">
            <Table<DnsRule>
              rowKey="id"
              pagination={false}
              size="small"
              dataSource={draft.rules}
              columns={[
                {
                  title: '顺序',
                  key: 'ord',
                  width: 75,
                  render: (_, r, idx) =>
                    r.isDefault ? <Tag>默认</Tag> : String(idx + 1).padStart(2, '0'),
                },
                {
                  title: '匹配条件',
                  key: 'match',
                  render: (_, r) =>
                    r.isDefault ? '未命中时使用默认解析器' : r.matchLabel,
                },
                {
                  title: '解析器',
                  key: 'res',
                  render: (_, r) => (
                    <Select
                      size="small"
                      style={{ width: 180 }}
                      value={r.resolverId}
                      onChange={(resolverId) => {
                        setDraft({
                          ...draft,
                          rules: draft.rules.map((x) =>
                            x.id === r.id ? { ...x, resolverId } : x
                          ),
                        });
                        setIsDirty(true);
                      }}
                      options={draft.resolvers.map((res) => ({
                        value: res.id,
                        label: res.name,
                      }))}
                    />
                  ),
                },
                {
                  title: '操作',
                  key: 'op',
                  width: 80,
                  render: (_, r) =>
                    !r.isDefault && (
                      <Button
                        size="small"
                        type="link"
                        danger
                        icon={<DeleteOutlined />}
                        onClick={() => {
                          setDraft({
                            ...draft,
                            rules: draft.rules.filter((x) => x.id !== r.id),
                          });
                          setIsDirty(true);
                        }}
                      />
                    ),
                },
              ]}
            />
          </div>
        </div>

        <NoticeBanner
          title="逻辑出口需求说明"
          description="DNS 策略仅声明逻辑出口需求（如「本地解析」「远端解析」），真实出口绑定与循环检查在配置工作台完成。"
        />

        <SaveBar dirty={isDirty} onSave={handleSave} onCancel={handleDiscard} />
      </DetailModal>
    );
  };

  return (
    <div>
      <PageHeader
        title="DNS 策略"
        description="可选的独立解析策略，真实出口由配置绑定。"
        actions={
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
            新建 DNS 策略
          </Button>
        }
      />

      <div className="rl-panel">
        <div className="rl-table-scroll">
          <Table<DnsPolicy>
            rowKey="id"
            pagination={false}
            size="middle"
            dataSource={db.dnsPolicies}
            columns={[
              {
                title: '名称',
                key: 'name',
                render: (_, p) => (
                  <ObjCell icon={<ApiOutlined />} title={p.name} subtitle="公共 DNS 策略" />
                ),
              },
              {
                title: '解析器 / 规则',
                key: 'cnt',
                render: (_, p) => `${p.resolvers.length} / ${p.rules.length}`,
              },
              {
                title: '逻辑出口需求',
                key: 'needs',
                render: (_, p) =>
                  p.resolvers.map((r) => r.logicalOutboundNeedLabel).join('、'),
              },
              {
                title: '引用情况',
                key: 'usage',
                render: (_, p) =>
                  `${db.configs.filter((c) => c.dnsPolicyId === p.id).length} 个配置`,
              },
              {
                title: '操作',
                key: 'op',
                width: 140,
                render: (_, p) => (
                  <div style={{ display: 'flex', gap: 4 }}>
                    <Button
                      type="link"
                      size="small"
                      onClick={() =>
                        navigate({ section: 'dns', view: 'detail', objectId: p.id })
                      }
                    >
                      编辑
                    </Button>
                    <Button
                      type="link"
                      size="small"
                      danger
                      onClick={() => deleteDnsPolicy(p.id)}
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
        title="新建 DNS 策略"
        okText="创建并编辑"
        cancelText="取消"
        onCancel={() => setCreateOpen(false)}
        onOk={() => {
          const created = createDnsPolicy(newName);
          setCreateOpen(false);
          setNewName('');
          navigate({ section: 'dns', view: 'detail', objectId: created.id });
        }}
      >
        <Input
          placeholder="DNS 策略名称"
          value={newName}
          onChange={(e) => setNewName(e.target.value)}
        />
      </Modal>
    </div>
  );
};
