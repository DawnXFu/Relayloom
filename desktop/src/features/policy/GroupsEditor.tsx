"use client";

/**
 * 代理组 tab: one card per group — name, type, member chips (drag to
 * reorder, dropdown to add, × to remove), default member, and the
 * url_test probe fields. Group names feed the rules tab's target list.
 */

import {
  Button,
  Card,
  Input,
  Popconfirm,
  Select,
  Space,
  Tag,
  Typography,
} from "antd";
import {
  DeleteOutlined,
  HolderOutlined,
  PlusOutlined,
  CloseOutlined,
} from "@ant-design/icons";

import {
  BUILTIN_TARGETS,
  SOURCE_NODES,
  GROUP_EMPTY_EXIT_LABEL,
  GROUP_EMPTY_FALLBACK_LABEL,
  GROUP_TYPE_LABELS,
  groupPurpose,
  type DocDraft,
  type DraftWarnings,
  type GroupDraft,
  nextKey,
} from "./model";
import { SortableArea, useRowDnd } from "./dnd";

/** Friendly chip label for the source-node policy placeholder. */
export function memberLabel(v: string): string {
  return v === SOURCE_NODES ? "配置来源节点*" : v;
}

function MemberChip({
  member,
  invalid,
  onRemove,
}: {
  member: { key: string; value: string };
  invalid: boolean;
  onRemove: () => void;
}) {
  const { bind, handle, dragging } = useRowDnd(member.key);
  const cls = [
    "pc-chip",
    invalid
      ? "pc-chip-red"
      : member.value === SOURCE_NODES
        ? "pc-chip-blue"
        : "",
  ]
    .filter(Boolean)
    .join(" ");
  return (
    <span
      {...bind}
      className={cls}
      style={{ opacity: dragging ? 0.5 : 1 }}
    >
      <button
        type="button"
        aria-label={`拖拽排序 ${member.value}`}
        className="pc-grip"
        {...handle}
      >
        <HolderOutlined aria-hidden />
      </button>
      <span className="pc-chip-label">{memberLabel(member.value)}</span>
      <button
        type="button"
        aria-label={`移除 ${memberLabel(member.value)}`}
        className="pc-close"
        onClick={onRemove}
      >
        <CloseOutlined aria-hidden />
      </button>
    </span>
  );
}

function GroupCard({
  index,
  group,
  allGroups,
  warnings,
  badMembers,
  onChange,
  onDelete,
}: {
  index: number;
  group: GroupDraft;
  allGroups: GroupDraft[];
  warnings: string[];
  badMembers: DraftWarnings["badMembers"];
  onChange: (g: GroupDraft) => void;
  onDelete: () => void;
}) {
  const patch = (p: Partial<GroupDraft>) => onChange({ ...group, ...p });

  // What the group resolves to: the select group's default member, or the
  // latency winner for a url_test group. Shown on the card so a reader does
  // not have to open the dropdown.
  const empty = group.members.length === 0;
  const exitLabel = empty
    ? GROUP_EMPTY_EXIT_LABEL
    : group.default_member
      ? memberLabel(group.default_member)
      : group.type === "url_test"
        ? "自动选择（延迟最低）"
        : "（未设置）";

  const memberValues = new Set(group.members.map((m) => m.value));
  const memberOptions: { value: string; label: string }[] = [
    ...BUILTIN_TARGETS.map((v) => ({ value: v, label: v })),
    { value: SOURCE_NODES, label: "配置来源节点*" },
    ...allGroups
      .filter((o) => o !== group && o.name.trim())
      .map((o) => ({ value: o.name.trim(), label: o.name.trim() })),
  ].filter((o) => !memberValues.has(o.value));

  return (
    <Card
      size="small"
      style={{ marginBottom: 12 }}
      data-pc-testid="policy-group-card"
      data-group-name={group.name}
      title={
        <Space wrap>
          <Tag color="blue" style={{ marginInlineEnd: 0 }}>
            {index + 1}
          </Tag>
          <Input
            style={{ width: 180 }}
            value={group.name}
            onChange={(e) => patch({ name: e.target.value })}
            maxLength={120}
            placeholder="组名"
            aria-label="组名"
            data-pc-testid="policy-draft-group-name"
          />
          <Select
            style={{ width: 128 }}
            value={group.type}
            onChange={(v) => patch({ type: v as GroupDraft["type"] })}
            options={(["select", "url_test"] as const).map((t) => ({
              value: t,
              label: GROUP_TYPE_LABELS[t],
            }))}
            aria-label="组类型"
          />
          <Tag
            color="geekblue"
            style={{ marginInlineEnd: 0 }}
            data-pc-testid="policy-group-purpose"
          >
            {groupPurpose(group.name)}
          </Tag>
          <Typography.Text
            type="secondary"
            style={{ fontSize: 12 }}
            data-pc-testid="policy-group-exit"
          >
            出口：{exitLabel}
          </Typography.Text>
          {empty && (
            <Tag
              color="red"
              style={{ marginInlineEnd: 0 }}
              data-pc-testid="policy-group-empty-reject"
            >
              空组：命中即拒绝
            </Tag>
          )}
          <Typography.Text
            type="secondary"
            style={{ fontSize: 12 }}
            data-pc-testid="policy-group-empty-fallback"
          >
            {GROUP_EMPTY_FALLBACK_LABEL}
          </Typography.Text>
        </Space>
      }
      extra={
        <Popconfirm
          title="删除代理组"
          description={`删除组「${group.name || "未命名"}」？引用它的规则会出现校验错误。`}
          okText="删除"
          okButtonProps={{ danger: true }}
          cancelText="取消"
          onConfirm={onDelete}
        >
          <Button
            type="text"
            danger
            icon={<DeleteOutlined />}
            aria-label="删除代理组"
          />
        </Popconfirm>
      }
    >
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        成员（可拖拽排序）
      </Typography.Text>
      <div
        style={{
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          gap: 6,
          marginTop: 4,
        }}
      >
        <SortableArea
          horizontal
          keys={group.members.map((m) => m.key)}
          onReorder={(from, to) => {
            const next = [...group.members];
            const [moved] = next.splice(from, 1);
            next.splice(to, 0, moved);
            patch({ members: next });
          }}
        >
          {group.members.map((m) => (
            <MemberChip
              key={m.key}
              member={m}
              invalid={badMembers.has(m.key)}
              onRemove={() =>
                patch({
                  members: group.members.filter((x) => x.key !== m.key),
                  // A removed default member resets rather than dangles.
                  default_member:
                    group.default_member === m.value
                      ? ""
                      : group.default_member,
                })
              }
            />
          ))}
        </SortableArea>
        <Select
          size="small"
          style={{ width: 140 }}
          placeholder="+ 添加成员"
          value={null}
          onChange={(v) => {
            if (typeof v !== "string" || !v) return;
            patch({
              members: [...group.members, { key: nextKey(), value: v }],
              default_member: group.default_member || v,
            });
          }}
          options={memberOptions}
          aria-label="添加成员"
        />
      </div>

      <Space wrap size={16} style={{ marginTop: 12 }}>
        <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            默认成员
          </Typography.Text>
          <Select
            style={{ width: 160 }}
            value={group.default_member || null}
            placeholder="（未设置）"
            onChange={(v) =>
              patch({ default_member: typeof v === "string" ? v : "" })
            }
            options={[
              ...group.members.map((m) => ({
                value: m.value,
                label: memberLabel(m.value),
              })),
              ...(group.default_member &&
              !group.members.some((m) => m.value === group.default_member)
                ? [
                    {
                      value: group.default_member,
                      label: `${memberLabel(group.default_member)}（不在成员中）`,
                      disabled: true,
                    },
                  ]
                : []),
            ]}
          />
        </label>
        {group.type === "url_test" ? (
          <>
            <label
              style={{ display: "flex", flexDirection: "column", gap: 4 }}
            >
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                测速 URL（https）
              </Typography.Text>
              <Input
                style={{ width: 320, maxWidth: "100%" }}
                value={group.test_url}
                onChange={(e) => patch({ test_url: e.target.value })}
                maxLength={512}
                placeholder="https://www.gstatic.com/generate_204"
              />
            </label>
            <label
              style={{ display: "flex", flexDirection: "column", gap: 4 }}
            >
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                间隔（秒）
              </Typography.Text>
              <Input
                style={{ width: 96 }}
                inputMode="numeric"
                value={group.interval_seconds}
                onChange={(e) =>
                  patch({ interval_seconds: e.target.value })
                }
                placeholder="300"
              />
            </label>
            <label
              style={{ display: "flex", flexDirection: "column", gap: 4 }}
            >
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                切换容差（毫秒）
              </Typography.Text>
              <Input
                style={{ width: 96 }}
                inputMode="numeric"
                value={group.tolerance}
                onChange={(e) => patch({ tolerance: e.target.value })}
                placeholder="0"
              />
            </label>
            <label
              style={{ display: "flex", flexDirection: "column", gap: 4 }}
            >
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                探测超时（毫秒）
              </Typography.Text>
              <Input
                style={{ width: 96 }}
                inputMode="numeric"
                value={group.timeout}
                onChange={(e) => patch({ timeout: e.target.value })}
                placeholder="5000"
              />
            </label>
            <label
              style={{ display: "flex", flexDirection: "column", gap: 4 }}
            >
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                最大失败次数
              </Typography.Text>
              <Input
                style={{ width: 96 }}
                inputMode="numeric"
                value={group.max_failed_times}
                onChange={(e) =>
                  patch({ max_failed_times: e.target.value })
                }
                placeholder="5"
              />
            </label>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              断线后需等内核探测确认（最长约等于「间隔」秒）；确认全员不可用后，
              新连接由首位 REJECT 直接拒绝，不再拨号。
            </Typography.Text>
          </>
        ) : null}
      </Space>

      {warnings.length > 0 ? (
        <div style={{ marginTop: 12, display: "flex", flexDirection: "column", gap: 4 }}>
          {warnings.map((w, i) => (
            <Typography.Text
              key={i}
              type="warning"
              style={{ fontSize: 12 }}
            >
              • {w}
            </Typography.Text>
          ))}
        </div>
      ) : null}
    </Card>
  );
}

export function GroupsEditor({
  draft,
  warnings,
  onChange,
}: {
  draft: DocDraft;
  warnings: DraftWarnings;
  onChange: (groups: GroupDraft[]) => void;
}) {
  const setGroup = (i: number, g: GroupDraft) =>
    onChange(draft.groups.map((o, j) => (j === i ? g : o)));

  return (
    <div>
      {draft.groups.length === 0 ? (
        <div className="pc-empty" style={{ marginBottom: 12 }}>
          还没有代理组，点击下方「添加代理组」创建。
        </div>
      ) : null}
      {draft.groups.map((g, i) => (
        <GroupCard
          key={g.key}
          index={i}
          group={g}
          allGroups={draft.groups}
          warnings={warnings.groups.get(g.key) ?? []}
          badMembers={warnings.badMembers}
          onChange={(next) => setGroup(i, next)}
          onDelete={() =>
            onChange(draft.groups.filter((_, j) => j !== i))
          }
        />
      ))}
      <Button
        icon={<PlusOutlined />}
        onClick={() =>
          onChange([
            ...draft.groups,
            {
              key: nextKey(),
              name: "",
              type: "select",
              members: [],
              default_member: "",
              test_url: "",
              interval_seconds: "",
              tolerance: "",
              timeout: "",
              max_failed_times: "",
            },
          ])
        }
      >
        添加代理组
      </Button>
    </div>
  );
}
