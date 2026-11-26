"use client";

/**
 * 规则 tab: ordered rule rows — drag to reorder, type selector, value
 * input (hidden for match), target dropdown (groups + built-ins),
 * no_resolve for ip types, delete. The final match row is locked:
 * fixed at the bottom, not draggable, not deletable — only its target
 * can change. New rules always insert before it.
 */

import {
  Button,
  Checkbox,
  Input,
  Pagination,
  Select,
  Tag,
  Typography,
} from "antd";
import { useState } from "react";
import {
  HolderOutlined,
  LockOutlined,
  PlusOutlined,
  CloseOutlined,
} from "@ant-design/icons";

import {
  BUILTIN_TARGETS,
  IP_RULE_TYPES,
  RULE_TYPES,
  RULE_TYPE_LABELS,
  type DocDraft,
  type DraftWarnings,
  type OrderedRule,
  type RuleDraft,
  nextKey,
} from "./model";
import { SortableArea, useRowDnd } from "./dnd";

/** Type-colored left bar class (defined in globals.css). */
const RULE_BAR: Record<string, string> = {
  domain: "pc-bar-info",
  domain_suffix: "pc-bar-info",
  ip_cidr: "pc-bar-warning",
  ip_cidr6: "pc-bar-warning",
  rule_set: "pc-bar-success",
  match: "pc-bar-neutral",
};

function TargetSelect({
  rule,
  groupNames,
  onChange,
}: {
  rule: RuleDraft;
  groupNames: string[];
  onChange: (target: string) => void;
}) {
  const options = [...groupNames, ...BUILTIN_TARGETS];
  const missing =
    rule.target.trim() !== "" && !options.includes(rule.target.trim());
  return (
    <Select
      style={{ width: 140 }}
      status={missing ? "error" : undefined}
      value={rule.target || null}
      placeholder="目标"
      onChange={(v) => onChange(v === null ? "" : String(v))}
      aria-label="规则目标"
      options={[
        ...(missing
          ? [{ value: rule.target, label: `${rule.target}（不存在）`, disabled: true }]
          : []),
        ...groupNames.map((n) => ({ value: n, label: n })),
        ...BUILTIN_TARGETS.map((t) => ({ value: t, label: t })),
      ]}
    />
  );
}

function RuleRow({
  rule,
  locked,
  groupNames,
  sourceIds,
  warnings,
  onChange,
  onDelete,
}: {
  rule: RuleDraft;
  /** Final match row: no drag, no delete, no type change. */
  locked: boolean;
  groupNames: string[];
  sourceIds: string[];
  warnings: string[];
  onChange: (r: RuleDraft) => void;
  onDelete: () => void;
}) {
  const { bind, handle, dragging } = useRowDnd(rule.key);
  const patch = (p: Partial<RuleDraft>) => onChange({ ...rule, ...p });

  const valueIsSourceRef =
    rule.type === "rule_set" && sourceIds.includes(rule.value.trim());

  return (
    <li {...bind} data-pc-testid="policy-rule-row">
      <div
        className={[
          "pc-row",
          "pc-rule",
          RULE_BAR[rule.type] ?? "",
          locked ? "pc-rule-locked" : "",
        ]
          .filter(Boolean)
          .join(" ")}
        style={{
          opacity: dragging ? 0.9 : 1,
          boxShadow: dragging ? "0 4px 12px rgba(0,0,0,0.15)" : undefined,
          background: locked ? undefined : undefined,
        }}
      >
        {locked ? (
          <LockOutlined
            style={{ color: "var(--ant-color-text-tertiary)" }}
            aria-label="锁定在最后"
          />
        ) : (
          <button
            type="button"
            aria-label="拖拽排序"
            className="pc-grip"
            style={{
              display: "inline-flex",
              border: 0,
              background: "none",
              padding: 0,
              cursor: "grab",
              touchAction: "none",
              color: "var(--ant-color-text-tertiary)",
            }}
            {...handle}
          >
            <HolderOutlined />
          </button>
        )}

        {locked ? (
          <Tag color="blue" style={{ marginInlineEnd: 0 }}>
            match
          </Tag>
        ) : (
          <Select
            size="small"
            style={{ width: 110 }}
            value={rule.type}
            onChange={(v) => patch({ type: v as OrderedRule["type"] })}
            aria-label="规则类型"
            options={RULE_TYPES.map((t) => ({
              value: t,
              label: RULE_TYPE_LABELS[t],
            }))}
          />
        )}

        {rule.type !== "match" ? (
          rule.type === "rule_set" ? (
            <Select
              size="small"
              style={{ minWidth: 170 }}
              status={
                rule.value.trim() !== "" && !valueIsSourceRef
                  ? "error"
                  : undefined
              }
              value={rule.value || null}
              placeholder="选择规则集"
              onChange={(v) =>
                patch({ value: v === null ? "" : String(v) })
              }
              aria-label="规则集"
              options={[
                ...(rule.value.trim() !== "" && !valueIsSourceRef
                  ? [
                      {
                        value: rule.value,
                        label: `${rule.value}（未定义）`,
                        disabled: true,
                      },
                    ]
                  : []),
                ...sourceIds.map((id) => ({ value: id, label: id })),
              ]}
            />
          ) : (
            <Input
              size="small"
              style={{ minWidth: 160, flex: 1, fontFamily: "monospace", fontSize: 12 }}
              value={rule.value}
              onChange={(e) => patch({ value: e.target.value })}
              maxLength={1024}
              placeholder="匹配值"
              aria-label="匹配值"
            />
          )
        ) : (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            所有未命中流量
          </Typography.Text>
        )}

        <TargetSelect
          rule={rule}
          groupNames={groupNames}
          onChange={(target) => patch({ target })}
        />

        {IP_RULE_TYPES.has(rule.type) ? (
          <Checkbox
            checked={rule.no_resolve}
            onChange={(e) => patch({ no_resolve: e.target.checked })}
          >
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              no_resolve
            </Typography.Text>
          </Checkbox>
        ) : null}

        {!locked ? (
          <Button
            type="text"
            danger
            size="small"
            icon={<CloseOutlined />}
            aria-label="删除规则"
            style={{ marginInlineStart: "auto" }}
            onClick={onDelete}
          />
        ) : null}
      </div>
      {warnings.length > 0 ? (
        <div
          style={{
            padding: "4px 12px 6px 36px",
            borderBottom: "1px solid var(--ant-color-border-secondary)",
          }}
        >
          {warnings.map((w, i) => (
            <Typography.Text
              key={i}
              type="warning"
              style={{ fontSize: 12, display: "block" }}
            >
              • {w}
            </Typography.Text>
          ))}
        </div>
      ) : null}
    </li>
  );
}

export function RulesEditor({
  draft,
  warnings,
  onChange,
}: {
  draft: DocDraft;
  warnings: DraftWarnings;
  onChange: (rules: RuleDraft[]) => void;
}) {
  const groupNames = draft.groups.map((g) => g.name.trim()).filter(Boolean);
  const sourceIds = draft.sources.map((s) => s.id.trim()).filter(Boolean);
  const [page, setPage] = useState(1);
  const pageSize = 50;
  const currentPage = Math.min(page, Math.max(1, Math.ceil(draft.rules.length / pageSize)));
  const offset = (currentPage - 1) * pageSize;
  const visibleRules = draft.rules.slice(offset, offset + pageSize);
  const lastIndex = draft.rules.length - 1;
  const lastIsMatch =
    lastIndex >= 0 && draft.rules[lastIndex].type === "match";

  const setRule = (i: number, r: RuleDraft) =>
    onChange(draft.rules.map((o, j) => (j === i ? r : o)));

  // Only the final match row is locked; any other rows are sortable.
  const sortableKeys = visibleRules
    .filter((_, i) => !(lastIsMatch && offset + i === lastIndex))
    .map((r) => r.key);

  return (
    <div>
      {draft.rules.length === 0 ? (
        <div className="pc-empty" style={{ marginBottom: 12 }}>
          没有规则。建议至少保留一条兜底 match 规则。
        </div>
      ) : (
        <ul className="pc-list">
          <SortableArea
            keys={sortableKeys}
            onReorder={(from, to) => {
              const next = [...draft.rules];
              const [moved] = next.splice(from + offset, 1);
              next.splice(to + offset, 0, moved);
              onChange(next);
            }}
          >
            {visibleRules.map((r, localIndex) => {
              const i = offset + localIndex;
              return (
              <RuleRow
                key={r.key}
                rule={r}
                locked={i === lastIndex && lastIsMatch}
                groupNames={groupNames}
                sourceIds={sourceIds}
                warnings={warnings.rules.get(r.key) ?? []}
                onChange={(next) => setRule(i, next)}
                onDelete={() =>
                  onChange(draft.rules.filter((_, j) => j !== i))
                }
              />
              );
            })}
          </SortableArea>
        </ul>
      )}
      {draft.rules.length > pageSize && (
        <Pagination
          current={currentPage}
          pageSize={pageSize}
          total={draft.rules.length}
          showSizeChanger={false}
          showQuickJumper
          showTotal={(total, range) => `共 ${total} 条，当前 ${range[0]}–${range[1]} 条；可在当前页拖动排序`}
          onChange={setPage}
          style={{ marginTop: 12 }}
        />
      )}
      <div style={{ marginTop: 12 }}>
        <Button
          icon={<PlusOutlined />}
          onClick={() => {
            const row: RuleDraft = {
              key: nextKey(),
              type: "domain_suffix",
              value: "",
              target: "DIRECT",
              no_resolve: false,
            };
            const next = [...draft.rules];
            // New rules always insert before the final match row.
            const insertIndex = lastIsMatch ? lastIndex : next.length;
            next.splice(insertIndex, 0, row);
            setPage(Math.floor(insertIndex / pageSize) + 1);
            onChange(next);
          }}
        >
          添加规则
        </Button>
      </div>
    </div>
  );
}
