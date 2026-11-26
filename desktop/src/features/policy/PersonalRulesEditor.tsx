"use client";

/**
 * 个人例外 — the backend's personal-exception table, edited in place.
 *
 * Unlike every other tab on /policy, this one is **not** part of the draft:
 * each row is written through the bridge immediately, because the table is
 * what generation composes between the private preamble and the first rule
 * set. A row therefore takes effect on the next generation without saving the
 * policy, and the panel's own revision (`book.revision`, one per change) is
 * the concurrency guard.
 *
 * Editing surfaces:
 *  - the add form at the top (type + value + target + note);
 *  - per row: enable/disable, retarget, renote, move up/down, delete;
 *  - `conflicts` from `GET /personal-rules`: a blocking conflict (two targets
 *    for the same matcher) is refused by the backend with 422, so it can only
 *    appear here after an external write; warnings are informational.
 *
 * `data-pc-testid` attributes are the self-check's DOM hooks (same convention
 * as the rest of the page).
 */

import { useMemo, useState, type HTMLAttributes } from "react";
import { Alert, Button, Input, Select, Space, Switch, Table, Tag, Typography } from "antd";

import {
  createPersonalRule,
  deletePersonalRule,
  listPersonalRules,
  reorderPersonalRules,
  updatePersonalRule,
} from "../../api/client";
import type { PersonalRule, PersonalRuleList } from "../../types";
import { errorText } from "../ui";

const RULE_TYPES: { value: PersonalRule["type"]; label: string }[] = [
  { value: "domain", label: "domain（精确域名）" },
  { value: "domain_suffix", label: "domain_suffix（域名后缀）" },
  { value: "domain_keyword", label: "domain_keyword（域名关键字）" },
  { value: "process_name", label: "process_name（进程名）" },
  { value: "ip_cidr", label: "ip_cidr（IPv4 段）" },
  { value: "ip_cidr6", label: "ip_cidr6（IPv6 段）" },
];

const BUILTIN_TARGETS = ["DIRECT", "PROXY", "AUTO", "REJECT"];

interface Props {
  list: PersonalRuleList | null;
  /** Live policy group names, offered as extra targets. */
  groups: string[];
  onChange: (next: PersonalRuleList) => void;
}

export function PersonalRulesEditor({ list, groups, onChange }: Props) {
  const [draftType, setDraftType] = useState<PersonalRule["type"]>("domain_suffix");
  const [draftValue, setDraftValue] = useState("");
  const [draftTarget, setDraftTarget] = useState("DIRECT");
  const [draftNote, setDraftNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  /** Per-row failure (retarget/note) so one bad row does not hide the table. */
  const [rowError, setRowError] = useState<Record<string, string>>({});

  const targets = useMemo(
    () => [...BUILTIN_TARGETS, ...groups.filter((name) => !BUILTIN_TARGETS.includes(name))],
    [groups],
  );

  async function act(fn: () => Promise<void>, ruleId?: string) {
    setBusy(true);
    setError(null);
    try {
      await fn();
      if (ruleId) setRowError((prev) => ({ ...prev, [ruleId]: "" }));
    } catch (err) {
      const text = errorText(err);
      if (ruleId) setRowError((prev) => ({ ...prev, [ruleId]: text }));
      else setError(text);
    } finally {
      setBusy(false);
    }
  }

  async function onAdd() {
    const value = draftValue.trim();
    if (value === "") {
      setError("请先填写要例外匹配的值。");
      return;
    }
    await act(async () => {
      await createPersonalRule({
        type: draftType,
        value,
        target: draftTarget,
        note: draftNote.trim(),
      });
      setDraftValue("");
      setDraftNote("");
      // Re-read so the conflict list reflects the new set.
      const fresh = await listPersonalRules();
      onChange(fresh.data);
    });
  }

  async function onToggle(rule: PersonalRule, enabled: boolean) {
    await act(async () => {
      const resp = await updatePersonalRule(rule.id, {
        expected_revision: rule.revision,
        enabled,
      });
      replace(rule.id, resp.data);
    }, rule.id);
  }

  async function onRetarget(rule: PersonalRule, target: string) {
    if (target === rule.target) return;
    await act(async () => {
      const resp = await updatePersonalRule(rule.id, {
        expected_revision: rule.revision,
        target,
      });
      replace(rule.id, resp.data);
    }, rule.id);
  }

  async function onNote(rule: PersonalRule, note: string) {
    if (note === rule.note) return;
    await act(async () => {
      const resp = await updatePersonalRule(rule.id, {
        expected_revision: rule.revision,
        note,
      });
      replace(rule.id, resp.data);
    }, rule.id);
  }

  async function onDelete(rule: PersonalRule) {
    await act(async () => {
      await deletePersonalRule(rule.id, rule.revision);
      const fresh = await listPersonalRules();
      onChange(fresh.data);
    }, rule.id);
  }

  async function onMove(rule: PersonalRule, delta: -1 | 1) {
    if (!list) return;
    const ids = list.items.map((item) => item.id);
    const from = ids.indexOf(rule.id);
    const to = from + delta;
    if (from < 0 || to < 0 || to >= ids.length) return;
    [ids[from], ids[to]] = [ids[to], ids[from]];
    await act(async () => {
      const resp = await reorderPersonalRules({ expected_revision: list.revision, ids });
      onChange({ ...list, revision: resp.data.revision, items: resp.data.items });
    });
  }

  function replace(id: string, rule: PersonalRule) {
    if (!list) return;
    onChange({
      ...list,
      items: list.items.map((item) => (item.id === id ? rule : item)),
    });
  }

  const items = list?.items ?? [];
  const enabledCount = items.filter((item) => item.enabled).length;
  const conflicts = list?.conflicts ?? [];

  return (
    <div data-pc-testid="personal-rules-panel">
      {conflicts.length > 0 ? (
        <div data-pc-testid="personal-conflicts" style={{ marginBottom: 12 }}>
          <Alert
            type={conflicts.some((c) => c.severity === "error") ? "error" : "warning"}
            showIcon
            message="个人例外存在冲突"
            description={
              <span style={{ display: "flex", flexDirection: "column", gap: 2 }}>
                {conflicts.map((conflict, index) => (
                  <span key={index} style={{ fontSize: 12 }}>
                    {conflict.code}：{conflict.message}
                  </span>
                ))}
              </span>
            }
          />
        </div>
      ) : null}

      {error ? (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 12 }}
          message={<span data-pc-testid="personal-rules-error">{error}</span>}
        />
      ) : null}

      <Space wrap size={8} align="end" style={{ marginBottom: 12 }}>
        <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            类型
          </Typography.Text>
          <Select
            style={{ width: 220 }}
            value={draftType}
            data-pc-testid="personal-add-type"
            options={RULE_TYPES}
            onChange={(value) => setDraftType(value)}
          />
        </label>
        <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            值
          </Typography.Text>
          <Input
            style={{ width: 240, fontFamily: "monospace", fontSize: 12 }}
            value={draftValue}
            maxLength={1024}
            placeholder="例如 example.com"
            data-pc-testid="personal-add-value"
            onChange={(e) => setDraftValue(e.target.value)}
          />
        </label>
        <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            目标
          </Typography.Text>
          <Select
            style={{ width: 160 }}
            value={draftTarget}
            data-pc-testid="personal-add-target"
            options={targets.map((name) => ({ value: name, label: name }))}
            onChange={(value) => setDraftTarget(value)}
          />
        </label>
        <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            备注
          </Typography.Text>
          <Input
            style={{ width: 240, fontSize: 12 }}
            value={draftNote}
            maxLength={256}
            data-pc-testid="personal-add-note"
            onChange={(e) => setDraftNote(e.target.value)}
          />
        </label>
        <Button
          type="primary"
          disabled={busy}
          data-pc-testid="personal-add-submit"
          onClick={() => void onAdd()}
        >
          新增规则
        </Button>
      </Space>

      <Table<PersonalRule>
        size="small"
        rowKey="id"
        dataSource={items}
        pagination={false}
        scroll={{ y: 420 }}
        onRow={(rule) =>
          ({ "data-pc-testid": `personal-row-${rule.id}` }) as unknown as HTMLAttributes<HTMLElement>
        }
        locale={{ emptyText: "还没有个人例外规则。" }}
        columns={[
          {
            title: "启用",
            width: 64,
            render: (_, rule) => (
              <Switch
                size="small"
                checked={rule.enabled}
                disabled={busy}
                data-pc-testid={`personal-toggle-${rule.id}`}
                onChange={(checked) => void onToggle(rule, checked)}
              />
            ),
          },
          {
            title: "类型",
            width: 130,
            render: (_, rule) => <code style={{ fontSize: 12 }}>{rule.type}</code>,
          },
          {
            title: "值",
            width: 240,
            render: (_, rule) => (
              <code style={{ fontSize: 12 }} data-pc-testid={`personal-value-${rule.id}`}>
                {rule.value}
              </code>
            ),
          },
          {
            title: "目标",
            width: 150,
            render: (_, rule) => (
              <Select
                size="small"
                style={{ width: 130 }}
                value={rule.target}
                disabled={busy}
                data-pc-testid={`personal-target-${rule.id}`}
                options={targets.map((name) => ({ value: name, label: name }))}
                onChange={(value) => void onRetarget(rule, value)}
              />
            ),
          },
          {
            title: "备注",
            render: (_, rule) => (
              <Input
                size="small"
                style={{ fontSize: 12 }}
                defaultValue={rule.note}
                maxLength={256}
                disabled={busy}
                data-pc-testid={`personal-note-${rule.id}`}
                onBlur={(e) => void onNote(rule, e.target.value)}
                onPressEnter={(e) => void onNote(rule, e.currentTarget.value)}
              />
            ),
          },
          {
            title: "来源",
            width: 72,
            render: (_, rule) =>
              rule.source === "builtin" ? <Tag>内建</Tag> : <Tag color="blue">用户</Tag>,
          },
          {
            title: "修订",
            width: 64,
            render: (_, rule) => (
              <span style={{ fontSize: 12 }} data-pc-testid={`personal-revision-${rule.id}`}>
                {rule.revision}
              </span>
            ),
          },
          {
            title: "操作",
            width: 190,
            render: (_, rule, index) => (
              <Space size={4}>
                <Button
                  size="small"
                  type="text"
                  disabled={busy || index === 0}
                  data-pc-testid={`personal-up-${rule.id}`}
                  onClick={() => void onMove(rule, -1)}
                >
                  上移
                </Button>
                <Button
                  size="small"
                  type="text"
                  disabled={busy || index === items.length - 1}
                  data-pc-testid={`personal-down-${rule.id}`}
                  onClick={() => void onMove(rule, 1)}
                >
                  下移
                </Button>
                <Button
                  size="small"
                  type="text"
                  danger
                  disabled={busy}
                  data-pc-testid={`personal-delete-${rule.id}`}
                  onClick={() => void onDelete(rule)}
                >
                  删除
                </Button>
              </Space>
            ),
          },
        ]}
      />

      <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: 12 }}>
        <span data-pc-testid="personal-summary">
          共 {items.length} 条，启用 {enabledCount} 条。
        </span>{" "}
        这张表直接写入后端：每一行改动都立即生效，不需要「保存策略」。同一匹配规则给出不同目标会被后端拒绝（422），只给出相同目标的重复项只会得到提示。
        {Object.entries(rowError).map(([id, text]) =>
          text ? (
            <span key={id} style={{ display: "block", color: "var(--ant-color-error)" }}>
              {id}：{text}
            </span>
          ) : null,
        )}
      </Typography.Paragraph>
    </div>
  );
}
