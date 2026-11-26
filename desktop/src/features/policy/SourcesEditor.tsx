"use client";

/**
 * 规则集 tab: one row per remote rule source — id (referenced by
 * rule_set rules), behavior, update interval, Mihomo/sing-box URLs and the
 * bookkeeping source_ref. No reordering: rule_sets reference by id.
 */

import type { CSSProperties } from "react";
import { Button, Input, Select, Typography } from "antd";
import { CloseOutlined, PlusOutlined } from "@ant-design/icons";

import {
  BEHAVIOR_LABELS,
  type DocDraft,
  type DraftWarnings,
  type RuleSource,
  type SourceDraft,
  nextKey,
} from "./model";

const FIELD_LABEL: CSSProperties = {
  fontSize: 12,
  color: "var(--ant-color-text-tertiary)",
  display: "block",
  marginBottom: 4,
};

export function SourcesEditor({
  draft,
  warnings,
  onChange,
}: {
  draft: DocDraft;
  warnings: DraftWarnings;
  onChange: (sources: SourceDraft[]) => void;
}) {
  const setSource = (i: number, s: SourceDraft) =>
    onChange(draft.sources.map((o, j) => (j === i ? s : o)));
  const patch = (i: number, p: Partial<SourceDraft>) =>
    setSource(i, { ...draft.sources[i], ...p });

  return (
    <div>
      {draft.sources.length === 0 ? (
        <div className="pc-empty" style={{ marginBottom: 12 }}>
          没有远程规则集 —— 全部为本地字面量规则。
        </div>
      ) : (
        <ul className="pc-list">
          {draft.sources.map((s, i) => {
            const rowWarnings = warnings.sources.get(s.key) ?? [];
            return (
              <li
                key={s.key}
                className="pc-row pc-rule pc-bar-success"
                style={{ alignItems: "flex-end", paddingBlock: 10 }}
              >
                <div
                  style={{
                    display: "flex",
                    flexWrap: "wrap",
                    gap: "8px 12px",
                    alignItems: "flex-end",
                    flex: 1,
                  }}
                >
                  <label style={{ width: 140 }}>
                    <span style={FIELD_LABEL}>id</span>
                    <Input
                      size="small"
                      style={{ fontFamily: "monospace", fontSize: 12 }}
                      value={s.id}
                      onChange={(e) => patch(i, { id: e.target.value })}
                      maxLength={80}
                      placeholder="china"
                    />
                  </label>
                  <label>
                    <span style={FIELD_LABEL}>行为</span>
                    <Select
                      size="small"
                      style={{ width: 110 }}
                      value={s.behavior}
                      onChange={(v) =>
                        patch(i, {
                          behavior: v as RuleSource["behavior"],
                        })
                      }
                      options={(
                        ["classical", "domain", "ipcidr"] as const
                      ).map((b) => ({
                        value: b,
                        label: BEHAVIOR_LABELS[b],
                      }))}
                    />
                  </label>
                  <label style={{ width: 96 }}>
                    <span style={FIELD_LABEL}>更新（秒）</span>
                    <Input
                      size="small"
                      inputMode="numeric"
                      value={s.update_seconds}
                      onChange={(e) =>
                        patch(i, { update_seconds: e.target.value })
                      }
                      placeholder="86400"
                    />
                  </label>
                  <label style={{ minWidth: 180, flex: 1 }}>
                    <span style={FIELD_LABEL}>source_ref</span>
                    <Input
                      size="small"
                      style={{ fontFamily: "monospace", fontSize: 12 }}
                      value={s.source_ref}
                      onChange={(e) =>
                        patch(i, { source_ref: e.target.value })
                      }
                      placeholder="ios-rule-script/China"
                    />
                  </label>
                  <label style={{ minWidth: 220, flex: 1 }}>
                    <span style={FIELD_LABEL}>mihomo URL</span>
                    <Input
                      size="small"
                      style={{ fontFamily: "monospace", fontSize: 12 }}
                      value={s.mihomo_url}
                      onChange={(e) =>
                        patch(i, { mihomo_url: e.target.value })
                      }
                      placeholder="https://…/X.yaml"
                    />
                  </label>
                  <label style={{ minWidth: 220, flex: 1 }}>
                    <span style={FIELD_LABEL}>sing-box rule-set URL</span>
                    <Input
                      size="small"
                      style={{ fontFamily: "monospace", fontSize: 12 }}
                      value={s.singbox_url}
                      onChange={(e) =>
                        patch(i, { singbox_url: e.target.value })
                      }
                      placeholder="https://…/rule-set.json"
                    />
                  </label>
                </div>
                <Button
                  type="text"
                  danger
                  size="small"
                  icon={<CloseOutlined />}
                  aria-label="删除规则集"
                  onClick={() =>
                    onChange(draft.sources.filter((_, j) => j !== i))
                  }
                />
                {rowWarnings.length > 0 ? (
                  <div style={{ flexBasis: "100%", marginTop: 4 }}>
                    {rowWarnings.map((w, k) => (
                      <Typography.Text
                        key={k}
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
          })}
        </ul>
      )}
      <div style={{ marginTop: 12 }}>
        <Button
          icon={<PlusOutlined />}
          onClick={() =>
            onChange([
              ...draft.sources,
              {
                key: nextKey(),
                id: "",
                behavior: "classical",
                mihomo_url: "",
                shadowrocket_url: "",
                singbox_url: "",
                update_seconds: "86400",
                source_ref: "",
              },
            ])
          }
        >
          添加规则集
        </Button>
      </div>
    </div>
  );
}
