"use client";

/**
 * Shared page scaffolding for the feature components: error text, diagnostic
 * lists, status banners and the mount-time boot/reconnect cycle.
 *
 * Ported verbatim in behaviour from the reviewed Next app
 * (`archived web source before #21`): the semantics are unified here so pages
 * cannot drift apart (e.g. one page auto-retrying a write while another
 * correctly refuses to). Only the error types come from the desktop bridge
 * client instead of the Next API client — `ApiCallError` and `NetworkError`
 * keep the same meaning, and a 401 is still "session expired, retrying is
 * safe, drafts are kept".
 */

import { useEffect, useRef, useState, type ReactNode } from "react";
import { Alert, Tag, Typography } from "antd";

import { ApiCallError, NetworkError } from "../api/client";

export interface DiagnosticLike {
  code: string;
  message: string;
  severity: string;
  source_id?: string | null;
  target?: string | null;
  node_id?: string | null;
  field?: string | null;
  line?: number | null;
}

/** Friendly per-error text; the raw code stays visible for reporting. */
export function errorText(
  err: unknown,
  opts?: { notFound?: string },
): string {
  if (err instanceof ApiCallError) {
    if (err.status === 401) {
      return `会话已失效（${err.code}）：应用会自动重建会话，稍后重试即可；页面草稿保留。`;
    }
    if (err.status === 404 && opts?.notFound) {
      return opts.notFound;
    }
    return `${err.status} ${err.code} — ${err.message}`;
  }
  if (err instanceof NetworkError) {
    return "后端离线：无法连接本机服务。内容已保留在本页，恢复后手动重试，不会自动重新提交。";
  }
  return String(err);
}

type AntdAlertType = "error" | "warning" | "info" | "success";

function severityType(severity: string): AntdAlertType {
  if (severity === "error") return "error";
  if (severity === "warning" || severity === "warn") return "warning";
  if (severity === "info") return "info";
  return "info";
}

export function Diagnostics({
  items,
  testid,
}: {
  items: readonly DiagnosticLike[];
  /**
   * When given, each rendered diagnostic is wrapped in an element carrying that
   * `data-pc-testid` plus `data-diagnostic-code` / `data-diagnostic-severity`,
   * so the acceptance harness can assert *which* backend diagnostic is on
   * screen (code and message) instead of matching a sentence. Without it the
   * markup is unchanged.
   */
  testid?: string;
}) {
  if (items.length === 0) return null;
  return (
    <div style={{ marginTop: 8, display: "flex", flexDirection: "column", gap: 6, width: "100%" }}>
      {items.map((d, i) => {
        const meta = [
          d.field ? `字段 ${d.field}` : null,
          d.line ? `第 ${d.line} 条规则` : null,
          d.node_id ? `节点 ${d.node_id}` : null,
          d.source_id ? `来源 ${d.source_id}` : null,
          d.target ? `目标 ${d.target}` : null,
        ]
          .filter(Boolean)
          .join(" · ");
        const alert = (
          <Alert
            key={i}
            type={severityType(d.severity)}
            showIcon
            message={
              <span>
                <Tag>{d.code}</Tag>
                <Tag>{d.severity}</Tag>
                <Typography.Text>{d.message}</Typography.Text>
                {meta ? (
                  <Typography.Text type="secondary" style={{ marginInlineStart: 8, fontSize: 12 }}>
                    {meta}
                  </Typography.Text>
                ) : null}
              </span>
            }
          />
        );
        if (!testid) return alert;
        return (
          <div
            key={i}
            data-pc-testid={testid}
            data-diagnostic-code={d.code}
            data-diagnostic-severity={d.severity}
          >
            {alert}
          </div>
        );
      })}
    </div>
  );
}

const STATUS_TONE: Record<string, AntdAlertType> = {
  error: "error",
  ok: "success",
  pending: "info",
  muted: "info",
};

export type StatusTone = keyof typeof STATUS_TONE;

/** Status banner; callers may append buttons inside the message. */
export function Status({
  tone,
  children,
}: {
  tone: StatusTone;
  children: ReactNode;
}) {
  return (
    <Alert
      type={STATUS_TONE[tone] ?? "info"}
      showIcon
      style={{ marginBlock: 12 }}
      message={
        <span style={{ display: "inline-flex", flexWrap: "wrap", alignItems: "center", gap: "4px 8px" }}>
          {children}
        </span>
      }
      description={null}
    />
  );
}

/** Uniform page header: title + one-line description. */
export function PageHeader({
  title,
  children,
  extra,
}: {
  title: string;
  children: ReactNode;
  extra?: ReactNode;
}) {
  return (
    <header className="pc-page-header">
      <div>
        <Typography.Title level={2} style={{ margin: "0 0 8px", fontSize: 26, fontWeight: 650, letterSpacing: "-0.5px" }}>
          {title}
        </Typography.Title>
        <Typography.Paragraph type="secondary" style={{ maxWidth: "65ch", marginBottom: 0, fontSize: 13 }}>
          {children}
        </Typography.Paragraph>
      </div>
      {extra && <div className="pc-page-actions">{extra}</div>}
    </header>
  );
}

export interface Booted {
  /** True once the first boot attempt settled (success or failure). */
  booted: boolean;
  /** True when the last boot attempt failed. */
  failed: boolean;
  /** Human-readable boot/action error, or null. */
  error: string | null;
  /** Set an action-level error (same line as boot errors). */
  setError: (msg: string | null) => void;
  /** Re-run the boot callback (重新连接). */
  reconnect: () => void;
}

/**
 * Run `boot` on mount and on `reconnect()`/deps change. `boot` sets the
 * page's own data state; this hook owns the booted/failed/error lifecycle
 * and the cancellation flag so a stale response cannot land after unmount.
 */
export function useBooted(
  boot: () => Promise<void>,
  deps: readonly unknown[] = [],
): Booted {
  const [booted, setBooted] = useState(false);
  const [failed, setFailed] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [retryKey, setRetryKey] = useState(0);
  const bootRef = useRef(boot);
  useEffect(() => {
    bootRef.current = boot;
  });

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        await bootRef.current();
        if (cancelled) return;
        setError(null);
        setFailed(false);
      } catch (err) {
        if (cancelled) return;
        setError(errorText(err));
        setFailed(true);
      } finally {
        if (!cancelled) setBooted(true);
      }
    })();
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [retryKey, ...deps]);

  return {
    booted,
    failed,
    error,
    setError,
    reconnect: () => setRetryKey((k) => k + 1),
  };
}
