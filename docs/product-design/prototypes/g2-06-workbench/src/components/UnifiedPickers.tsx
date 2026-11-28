import React, { useMemo, useState } from 'react';
import { Button, Checkbox, Input, Radio, Tag, Typography } from 'antd';
import { SearchOutlined } from '@ant-design/icons';
import { ContextDrawer } from './ContextDrawer';
import { NoticeBanner, StatusBadge } from './CommonUI';
import type {
  ConfigItem,
  MockDatabase,
  OutboundBinding,
  ScopeItem,
} from '../types/domain';
import {
  getAllNodes,
  getNodeDetectSummary,
  wouldGroupCycle,
  wouldRuleSetCycle,
} from '../utils/domainHelpers';

export const ScopePickerDrawer: React.FC<{
  open: boolean;
  db: MockDatabase;
  currentScope: ScopeItem[];
  onClose: () => void;
  onConfirm: (nextScope: ScopeItem[]) => void;
}> = ({ open, db, currentScope, onClose, onConfirm }) => {
  const [search, setSearch] = useState('');
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(() => {
    const s = new Set<string>();
    currentScope.forEach((item) => {
      if (!item.missing) s.add(`${item.kind}:${item.refId}`);
    });
    return s;
  });

  // Sync when opened
  React.useEffect(() => {
    if (open) {
      const s = new Set<string>();
      currentScope.forEach((item) => {
        if (!item.missing) s.add(`${item.kind}:${item.refId}`);
      });
      setSelectedKeys(s);
      setSearch('');
    }
  }, [open, currentScope]);

  const candidates = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list: {
      key: string;
      kind: ScopeItem['kind'];
      refId: string;
      title: string;
      subtitle: string;
      tone: 'ok' | 'warn' | 'err' | 'neutral';
      statusLabel: string;
      disabled: boolean;
    }[] = [];

    db.sources.forEach((src) => {
      list.push({
        key: `dynamic_source:${src.id}`,
        kind: 'dynamic_source',
        refId: src.id,
        title: src.name,
        subtitle: `整个来源 · 动态引用 (${src.logicalNodes.length} 个逻辑节点)`,
        tone: src.entries.some((e) => e.refreshStatus === 'failed') ? 'warn' : 'ok',
        statusLabel: src.entries.some((e) => e.refreshStatus === 'failed') ? '部分入口失败(有快照)' : '有效',
        disabled: false,
      });
    });

    getAllNodes(db).forEach((node) => {
      const det = getNodeDetectSummary(node);
      const isFailed = det.overall === 'all_fail' || (det.tcp.status === 'failed' && det.udp.status !== 'passed');
      const srcName = db.sources.find((s) => s.id === node.sourceId)?.name || '来源';
      list.push({
        key: `fixed_node:${node.id}`,
        kind: 'fixed_node',
        refId: node.id,
        title: node.name,
        subtitle: `固定节点 · 所属 ${srcName}`,
        tone:
          det.overall === 'all_pass'
            ? 'ok'
            : isFailed
            ? 'err'
            : det.overall === 'untested'
            ? 'neutral'
            : 'warn',
        statusLabel:
          isFailed
            ? '检测失败（仍可选择）'
            : det.overall === 'untested'
            ? '未检测（仍可选择）'
            : det.overall === 'all_pass'
            ? '检测通过'
            : '部分通过/待确认',
        disabled: false,
      });
    });

    db.publicGroups.forEach((grp) => {
      const isEmpty = grp.members.length === 0;
      list.push({
        key: `public_group:${grp.id}`,
        kind: 'public_group',
        refId: grp.id,
        title: grp.name,
        subtitle: `公共代理组 · ${grp.members.length} 个成员`,
        tone: isEmpty ? 'warn' : 'ok',
        statusLabel: isEmpty ? '空组不可新增引用' : '有效',
        disabled: isEmpty,
      });
    });

    if (!q) return list;
    return list.filter(
      (c) => c.title.toLowerCase().includes(q) || c.subtitle.toLowerCase().includes(q)
    );
  }, [db, search]);

  const toggle = (key: string) => {
    setSelectedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const handleConfirm = () => {
    const preservedMissing = currentScope.filter((x) => x.missing);
    const nextItems: ScopeItem[] = [...preservedMissing];
    selectedKeys.forEach((k) => {
      const [kind, refId] = k.split(':') as [ScopeItem['kind'], string];
      nextItems.push({ id: `sc-${kind}-${refId}`, kind, refId });
    });
    onConfirm(nextItems);
    onClose();
  };

  return (
    <ContextDrawer
      open={open}
      title="选择代理资源范围"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button type="primary" onClick={handleConfirm}>
            确认选择 ({selectedKeys.size})
          </Button>
        </>
      }
    >
      <Input
        prefix={<SearchOutlined />}
        placeholder="搜索来源、固定节点或公共组"
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        style={{ marginBottom: 12 }}
        aria-label="搜索候选代理资源"
      />
      <NoticeBanner
        title="配置有效范围规则"
        description="检测失败或未检测的节点仍可选择；空代理组禁止新增引用；固定节点与动态来源语义独立。"
      />
      <div>
        {candidates.map((c) => {
          const checked = selectedKeys.has(c.key);
          return (
            <label
              key={c.key}
              style={{
                display: 'flex',
                alignItems: 'flex-start',
                gap: 10,
                padding: '12px 0',
                borderBottom: '1px solid var(--border-divider)',
                cursor: c.disabled ? 'not-allowed' : 'pointer',
                opacity: c.disabled ? 0.65 : 1,
              }}
            >
              <Checkbox
                checked={checked}
                disabled={c.disabled}
                onChange={() => toggle(c.key)}
                style={{ marginTop: 2 }}
              />
              <div style={{ minWidth: 0, flex: 1 }}>
                <Typography.Text strong style={{ display: 'block' }}>
                  {c.title}
                </Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', margin: '2px 0 4px' }}>
                  {c.subtitle}
                </Typography.Text>
                <StatusBadge tone={c.tone} label={c.statusLabel} />
              </div>
            </label>
          );
        })}
      </div>
    </ContextDrawer>
  );
};

export const OutboundPickerDrawer: React.FC<{
  open: boolean;
  title: string;
  db: MockDatabase;
  config: ConfigItem;
  currentBinding: OutboundBinding | null | undefined;
  onClose: () => void;
  onSelect: (binding: OutboundBinding) => void;
  onAddPublicGroupToScope: (groupId: string) => void;
}> = ({ open, title, db, config, currentBinding, onClose, onSelect, onAddPublicGroupToScope }) => {
  const [search, setSearch] = useState('');
  const [selectedVal, setSelectedVal] = useState<string>('');

  React.useEffect(() => {
    if (open) {
      setSearch('');
      if (currentBinding && !currentBinding.missing) {
        setSelectedVal(`${currentBinding.kind}:${currentBinding.refId}`);
      } else {
        setSelectedVal('');
      }
    }
  }, [open, currentBinding]);

  const { inScopeOptions, outOfScopeGroups } = useMemo(() => {
    const q = search.trim().toLowerCase();
    const options: {
      value: string;
      binding: OutboundBinding;
      label: string;
      subtitle: string;
      tone: 'ok' | 'warn' | 'err' | 'neutral';
      statusLabel: string;
    }[] = [];

    // Private groups owned by this config
    config.privateGroups.forEach((pg) => {
      if (pg.members.length === 0) return;
      options.push({
        value: `group:${pg.id}`,
        binding: { kind: 'group', refId: pg.id },
        label: pg.name,
        subtitle: `配置私有组 · ${pg.members.length} 个成员`,
        tone: 'ok',
        statusLabel: '当前配置可用',
      });
    });

    // Public groups in scope
    const inScopePubIds = new Set(
      config.scope.filter((s) => s.kind === 'public_group' && !s.missing).map((s) => s.refId)
    );
    db.publicGroups.forEach((pg) => {
      if (inScopePubIds.has(pg.id) && pg.members.length > 0) {
        options.push({
          value: `group:${pg.id}`,
          binding: { kind: 'group', refId: pg.id },
          label: pg.name,
          subtitle: `公共代理组 · 已在配置范围`,
          tone: 'ok',
          statusLabel: '有效',
        });
      }
    });

    // Fixed nodes in scope
    config.scope
      .filter((s) => s.kind === 'fixed_node' && !s.missing)
      .forEach((s) => {
        const node = getAllNodes(db).find((n) => n.id === s.refId);
        if (!node) return;
        const det = getNodeDetectSummary(node);
        options.push({
          value: `node:${node.id}`,
          binding: { kind: 'node', refId: node.id },
          label: node.name,
          subtitle: '固定节点 · 已在配置范围',
          tone: det.overall === 'all_fail' ? 'err' : 'ok',
          statusLabel: det.overall === 'all_fail' ? '检测失败（仍可绑定）' : '有效',
        });
      });

    // Builtins
    options.push(
      {
        value: 'builtin:DIRECT',
        binding: { kind: 'builtin', refId: 'DIRECT' },
        label: 'DIRECT',
        subtitle: '系统内置出口 · 直连',
        tone: 'neutral',
        statusLabel: '内置',
      },
      {
        value: 'builtin:REJECT',
        binding: { kind: 'builtin', refId: 'REJECT' },
        label: 'REJECT',
        subtitle: '系统内置出口 · 拒绝',
        tone: 'neutral',
        statusLabel: '内置',
      }
    );

    const outOfScope = db.publicGroups.filter(
      (pg) => !inScopePubIds.has(pg.id) && pg.members.length > 0
    );

    return {
      inScopeOptions: q
        ? options.filter(
            (o) => o.label.toLowerCase().includes(q) || o.subtitle.toLowerCase().includes(q)
          )
        : options,
      outOfScopeGroups: q
        ? outOfScope.filter((g) => g.name.toLowerCase().includes(q))
        : outOfScope,
    };
  }, [db, config, search]);

  const handleConfirm = () => {
    const found = inScopeOptions.find((o) => o.value === selectedVal);
    if (found) {
      onSelect(found.binding);
      onClose();
    }
  };

  return (
    <ContextDrawer
      open={open}
      title={title}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button type="primary" disabled={!selectedVal} onClick={handleConfirm}>
            确认绑定
          </Button>
        </>
      }
    >
      <Input
        prefix={<SearchOutlined />}
        placeholder="搜索当前范围出口"
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        style={{ marginBottom: 12 }}
        aria-label="搜索有效范围内出口"
      />
      <NoticeBanner
        title="仅可绑定有效范围内出口"
        description="检测失败不限制绑定；范围外公共资源需先显式加入配置范围，不自动隐式纳入。"
      />

      <Radio.Group
        value={selectedVal}
        onChange={(e) => setSelectedVal(e.target.value)}
        style={{ width: '100%' }}
      >
        {inScopeOptions.map((opt) => (
          <label
            key={opt.value}
            style={{
              display: 'flex',
              alignItems: 'flex-start',
              gap: 10,
              padding: '10px 0',
              borderBottom: '1px solid var(--border-divider)',
              cursor: 'pointer',
            }}
          >
            <Radio value={opt.value} style={{ marginTop: 2 }} />
            <div style={{ minWidth: 0, flex: 1 }}>
              <Typography.Text strong style={{ display: 'block' }}>
                {opt.label}
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                {opt.subtitle}
              </Typography.Text>
              <StatusBadge tone={opt.tone} label={opt.statusLabel} />
            </div>
          </label>
        ))}
      </Radio.Group>

      {outOfScopeGroups.length > 0 && (
        <div style={{ marginTop: 16 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 8 }}>
            范围外公共代理组（不可直接绑定，可显式加入范围）
          </Typography.Text>
          {outOfScopeGroups.map((g) => (
            <div
              key={g.id}
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 8,
                padding: '8px 10px',
                border: '1px solid var(--border-divider)',
                borderRadius: 6,
                marginBottom: 8,
                background: 'var(--surface-sidebar)',
              }}
            >
              <div>
                <Typography.Text strong>{g.name}</Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                  范围外 · {g.members.length} 个成员
                </Typography.Text>
              </div>
              <Button size="small" onClick={() => onAddPublicGroupToScope(g.id)}>
                加入范围
              </Button>
            </div>
          ))}
        </div>
      )}
    </ContextDrawer>
  );
};

export const GroupMemberPickerDrawer: React.FC<{
  open: boolean;
  db: MockDatabase;
  currentGroupId: string;
  ownership: 'public' | 'private';
  existingMemberKeys: Set<string>;
  onClose: () => void;
  onConfirm: (selected: { kind: 'dynamic_source' | 'fixed_node' | 'subgroup' | 'builtin'; refId: string }[]) => void;
}> = ({ open, db, currentGroupId, ownership, existingMemberKeys, onClose, onConfirm }) => {
  const [search, setSearch] = useState('');
  const [checkedKeys, setCheckedKeys] = useState<Set<string>>(new Set());

  React.useEffect(() => {
    if (open) {
      setSearch('');
      setCheckedKeys(new Set());
    }
  }, [open]);

  const candidates = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list: {
      key: string;
      kind: 'dynamic_source' | 'fixed_node' | 'subgroup' | 'builtin';
      refId: string;
      title: string;
      subtitle: string;
      tone: 'ok' | 'warn' | 'err' | 'neutral';
      statusLabel: string;
      disabled: boolean;
    }[] = [];

    db.sources.forEach((s) => {
      const k = `dynamic_source:${s.id}`;
      if (existingMemberKeys.has(k)) return;
      list.push({
        key: k,
        kind: 'dynamic_source',
        refId: s.id,
        title: s.name,
        subtitle: '整个来源 · 动态引用',
        tone: 'ok',
        statusLabel: '有效',
        disabled: false,
      });
    });

    getAllNodes(db).forEach((n) => {
      const k = `fixed_node:${n.id}`;
      if (existingMemberKeys.has(k)) return;
      const det = getNodeDetectSummary(n);
      const isFailed = det.overall === 'all_fail' || (det.tcp.status === 'failed' && det.udp.status !== 'passed');
      list.push({
        key: k,
        kind: 'fixed_node',
        refId: n.id,
        title: n.name,
        subtitle: '固定节点',
        tone: isFailed ? 'err' : 'ok',
        statusLabel: isFailed ? '检测失败（仍可选择）' : '有效',
        disabled: false,
      });
    });

    db.publicGroups.forEach((g) => {
      const k = `subgroup:${g.id}`;
      if (existingMemberKeys.has(k)) return;
      const isCycle = wouldGroupCycle(db.publicGroups, currentGroupId, g.id);
      const isEmpty = g.members.length === 0;
      const disabled = isCycle || isEmpty;
      list.push({
        key: k,
        kind: 'subgroup',
        refId: g.id,
        title: g.name,
        subtitle: `公共子组 · ${g.members.length} 个成员`,
        tone: disabled ? 'warn' : 'ok',
        statusLabel: isCycle
          ? g.id === currentGroupId
            ? '当前组 · 禁止自引用'
            : '禁止循环引用'
          : isEmpty
          ? '空组不可新增引用'
          : '有效',
        disabled,
      });
    });

    ['DIRECT', 'REJECT'].forEach((b) => {
      const k = `builtin:${b}`;
      if (existingMemberKeys.has(k)) return;
      list.push({
        key: k,
        kind: 'builtin',
        refId: b,
        title: b,
        subtitle: '系统内置出口',
        tone: 'neutral',
        statusLabel: ownership === 'public' ? '需目标兼容性验证' : '内置出口',
        disabled: false,
      });
    });

    return q ? list.filter((c) => c.title.toLowerCase().includes(q) || c.subtitle.toLowerCase().includes(q)) : list;
  }, [db, currentGroupId, existingMemberKeys, ownership, search]);

  return (
    <ContextDrawer
      open={open}
      title="添加代理组成员"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button
            type="primary"
            disabled={checkedKeys.size === 0}
            onClick={() => {
              const items = Array.from(checkedKeys).map((k) => {
                const [kind, refId] = k.split(':') as [
                  'dynamic_source' | 'fixed_node' | 'subgroup' | 'builtin',
                  string,
                ];
                return { kind, refId };
              });
              onConfirm(items);
              onClose();
            }}
          >
            添加选中 ({checkedKeys.size})
          </Button>
        </>
      }
    >
      <Input
        prefix={<SearchOutlined />}
        placeholder="搜索来源、节点或子组"
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        style={{ marginBottom: 12 }}
      />
      {candidates.map((c) => (
        <label
          key={c.key}
          style={{
            display: 'flex',
            alignItems: 'flex-start',
            gap: 10,
            padding: '10px 0',
            borderBottom: '1px solid var(--border-divider)',
            cursor: c.disabled ? 'not-allowed' : 'pointer',
            opacity: c.disabled ? 0.65 : 1,
          }}
        >
          <Checkbox
            checked={checkedKeys.has(c.key)}
            disabled={c.disabled}
            onChange={() => {
              setCheckedKeys((prev) => {
                const n = new Set(prev);
                if (n.has(c.key)) n.delete(c.key);
                else n.add(c.key);
                return n;
              });
            }}
            style={{ marginTop: 2 }}
          />
          <div style={{ minWidth: 0, flex: 1 }}>
            <Typography.Text strong style={{ display: 'block' }}>
              {c.title}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              {c.subtitle}
            </Typography.Text>
            <StatusBadge tone={c.tone} label={c.statusLabel} />
          </div>
        </label>
      ))}
    </ContextDrawer>
  );
};

export const RuleResourcePickerDrawer: React.FC<{
  open: boolean;
  db: MockDatabase;
  currentSetId?: string;
  policyPrivateSets?: { id: string; name: string }[];
  onClose: () => void;
  onConfirm: (selected: { kind: 'rule_node' | 'rule_set'; refId: string }[]) => void;
}> = ({ open, db, currentSetId, policyPrivateSets = [], onClose, onConfirm }) => {
  const [search, setSearch] = useState('');
  const [checkedKeys, setCheckedKeys] = useState<Set<string>>(new Set());

  React.useEffect(() => {
    if (open) {
      setSearch('');
      setCheckedKeys(new Set());
    }
  }, [open]);

  const candidates = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list: {
      key: string;
      kind: 'rule_node' | 'rule_set';
      refId: string;
      title: string;
      subtitle: string;
      disabled: boolean;
      reason?: string;
    }[] = [];

    db.ruleNodes.forEach((rn) => {
      list.push({
        key: `rule_node:${rn.id}`,
        kind: 'rule_node',
        refId: rn.id,
        title: rn.name,
        subtitle: `规则集节点 · ${rn.matchType}`,
        disabled: false,
      });
    });

    const allSets = [...db.publicRuleSets, ...db.privateRuleSets];
    db.publicRuleSets.forEach((rs) => {
      const cycle = currentSetId ? wouldRuleSetCycle(allSets, currentSetId, rs.id) : false;
      list.push({
        key: `rule_set:${rs.id}`,
        kind: 'rule_set',
        refId: rs.id,
        title: rs.name,
        subtitle: `公共规则集 · ${rs.items.length} 个成员`,
        disabled: cycle,
        reason: cycle ? '禁止循环引用' : undefined,
      });
    });

    policyPrivateSets.forEach((prs) => {
      list.push({
        key: `rule_set:${prs.id}`,
        kind: 'rule_set',
        refId: prs.id,
        title: prs.name,
        subtitle: '当前策略私有规则集',
        disabled: false,
      });
    });

    return q ? list.filter((c) => c.title.toLowerCase().includes(q) || c.subtitle.toLowerCase().includes(q)) : list;
  }, [db, currentSetId, policyPrivateSets, search]);

  return (
    <ContextDrawer
      open={open}
      title="选择规则资源"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button
            type="primary"
            disabled={checkedKeys.size === 0}
            onClick={() => {
              const items = Array.from(checkedKeys).map((k) => {
                const [kind, refId] = k.split(':') as ['rule_node' | 'rule_set', string];
                return { kind, refId };
              });
              onConfirm(items);
              onClose();
            }}
          >
            确认添加 ({checkedKeys.size})
          </Button>
        </>
      }
    >
      <Input
        prefix={<SearchOutlined />}
        placeholder="搜索规则集节点或规则集"
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        style={{ marginBottom: 12 }}
      />
      {candidates.map((c) => (
        <label
          key={c.key}
          style={{
            display: 'flex',
            alignItems: 'flex-start',
            gap: 10,
            padding: '10px 0',
            borderBottom: '1px solid var(--border-divider)',
            cursor: c.disabled ? 'not-allowed' : 'pointer',
            opacity: c.disabled ? 0.65 : 1,
          }}
        >
          <Checkbox
            checked={checkedKeys.has(c.key)}
            disabled={c.disabled}
            onChange={() => {
              setCheckedKeys((prev) => {
                const n = new Set(prev);
                if (n.has(c.key)) n.delete(c.key);
                else n.add(c.key);
                return n;
              });
            }}
            style={{ marginTop: 2 }}
          />
          <div style={{ minWidth: 0, flex: 1 }}>
            <Typography.Text strong style={{ display: 'block' }}>
              {c.title}{' '}
              {c.subtitle.includes('私有') && (
                <Tag color="blue" style={{ marginLeft: 4 }}>
                  私有
                </Tag>
              )}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              {c.subtitle}
            </Typography.Text>
            <StatusBadge tone={c.disabled ? 'warn' : 'ok'} label={c.reason || '有效'} />
          </div>
        </label>
      ))}
    </ContextDrawer>
  );
};
