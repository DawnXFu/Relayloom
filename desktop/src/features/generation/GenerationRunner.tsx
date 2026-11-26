"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Card, Checkbox, Empty, Select, Space, Steps, Tag, Typography } from "antd";
import type { Config, GenerationRequest, GenerationTask, Version } from "../../types";
import {
  ApiCallError,
  NetworkError,
  cancelGeneration,
  createGeneration,
  downloadVersionArtifact,
  getGeneration,
  getVersion,
  listConfigs,
  listGenerations,
} from "../../api/client";
import { usePathname, useRouter } from "../../app/router";
import { useStartup } from "../../app/startup";
import { Diagnostics, errorText, PageHeader, Status, useBooted } from "../ui";

const TERMINAL = new Set(["succeeded", "partial", "failed", "cancelled", "interrupted"]);
const STAGES = ["preparing", "rendering", "validating", "publishing"] as const;
const STAGE_LABELS: Record<(typeof STAGES)[number], string> = {
  preparing: "读取配置快照",
  rendering: "生成目标产物",
  validating: "校验目标产物",
  publishing: "发布配置版本",
};
const TARGETS = [
  { id: "mihomo", label: "Mihomo 配置" },
  { id: "node_links", label: "节点链接与二维码" },
  { id: "singbox", label: "sing-box JSON" },
] as const;
type GenerationTarget = (typeof TARGETS)[number]["id"];
const TARGET_LABELS: Record<GenerationTarget, string> = {
  mihomo: "Mihomo",
  node_links: "节点链接",
  singbox: "sing-box",
};
const TARGET_STATE_LABELS: Record<string, string> = {
  queued: "等待执行",
  running: "生成中",
  succeeded: "成功",
  failed: "失败",
  cancelled: "已取消",
  interrupted: "已中断",
};
const ARTIFACT_LABELS: Record<string, string> = {
  mihomo_yaml: "Mihomo YAML",
  nodes_text: "节点链接文本",
  qr_png: "节点二维码 PNG",
  shadowrocket_conf: "Shadowrocket 配置",
  singbox_json: "sing-box JSON",
};
const RETRYABLE_TARGET_STATES = new Set(["failed", "cancelled", "interrupted"]);
const SOURCE_FETCH_LABELS: Record<string, string> = {
  fresh: "本次抓取成功",
  fallback: "使用上次可用快照",
  unavailable: "没有可用快照",
};
const formatTimestamp = (value: string | null) =>
  value ? new Date(value).toLocaleString() : "无可用快照";
const STATE_LABELS: Record<string, string> = {
  queued: "等待执行",
  running: "生成中",
  succeeded: "生成成功",
  partial: "部分目标成功",
  failed: "生成失败",
  cancelled: "已取消",
  interrupted: "已中断",
};

export function GenerationRunner() {
  const { ready } = useStartup();
  const pathname = usePathname();
  const { navigate } = useRouter();
  const [configs, setConfigs] = useState<Config[]>([]);
  const [configId, setConfigId] = useState<string | undefined>();
  const [selectedTargets, setSelectedTargets] = useState<GenerationTarget[]>([
    "mihomo",
    "node_links",
    "singbox",
  ]);
  const [task, setTask] = useState<GenerationTask | null>(null);
  const [version, setVersion] = useState<Version | null>(null);
  const [busy, setBusy] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [offline, setOffline] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [saveNotice, setSaveNotice] = useState<string | null>(null);
  const [saveStatus, setSaveStatus] = useState<"saved" | "cancelled" | "failed" | null>(null);
  const timer = useRef<number | null>(null);
  const polling = useRef(false);
  const pending = useRef<{ key: string; body: GenerationRequest } | null>(null);

  const selectedConfig = configs.find((item) => item.id === configId) ?? null;
  const running = task !== null && !TERMINAL.has(task.state);

  const stopPolling = useCallback(() => {
    if (timer.current !== null) {
      window.clearInterval(timer.current);
      timer.current = null;
    }
  }, []);

  const attachVersion = useCallback(async (next: GenerationTask) => {
    if (!next.version_id) return;
    try {
      const response = await getVersion(next.version_id);
      setVersion(response.data);
    } catch (err) {
      setError(errorText(err));
    }
  }, []);

  const startPolling = useCallback((taskId: string) => {
    stopPolling();
    timer.current = window.setInterval(async () => {
      if (polling.current) return;
      polling.current = true;
      try {
        const response = await getGeneration(taskId);
        setTask(response.data);
        setOffline(false);
        await attachVersion(response.data);
        if (TERMINAL.has(response.data.state)) stopPolling();
      } catch (err) {
        if (err instanceof ApiCallError && err.status === 404) {
          stopPolling();
          setNotice("任务记录已不存在，停止观察。");
        } else {
          setOffline(true);
        }
      } finally {
        polling.current = false;
      }
    }, 1000);
  }, [attachVersion, stopPolling]);

  const { booted, failed: bootFailed, error: bootError, reconnect } = useBooted(async () => {
    if (!ready || pathname !== "/generation") return;
    const [configResponse, taskResponse] = await Promise.all([
      listConfigs(),
      listGenerations({ limit: 10 }),
    ]);
    const items = configResponse.data.items;
    setConfigs(items);
    setConfigId((current) => (current && items.some((item) => item.id === current) ? current : items[0]?.id));
    const recent = taskResponse.data.items.find((item) => !TERMINAL.has(item.state))
      ?? taskResponse.data.items[0]
      ?? null;
    setTask(recent);
    setVersion(null);
    if (recent) {
      await attachVersion(recent);
      if (!TERMINAL.has(recent.state)) startPolling(recent.id);
    }
  }, [attachVersion, pathname, ready, startPolling]);

  useEffect(() => stopPolling, [stopPolling]);

  async function submitGeneration(body: GenerationRequest) {
    setBusy(true);
    setError(null);
    setNotice(null);
    setSaveNotice(null);
    setSaveStatus(null);
    if (!pending.current) pending.current = { key: crypto.randomUUID(), body };
    try {
      const response = await createGeneration(pending.current.body, pending.current.key);
      pending.current = null;
      setTask(response.data);
      setVersion(null);
        await attachVersion(response.data);
      if (!TERMINAL.has(response.data.state)) startPolling(response.data.id);
      else stopPolling();
    } catch (err) {
      setError(errorText(err, { notFound: "配置不存在或已被删除，请重新读取配置。" }));
      if (!(err instanceof NetworkError)) pending.current = null;
    } finally {
      setBusy(false);
    }
  }

  async function start() {
    if (!selectedConfig || selectedTargets.length === 0) return;
    await submitGeneration({
      config_id: selectedConfig.id,
      config_revision: selectedConfig.revision,
      targets: selectedTargets,
      retry_of: null,
    });
  }

  async function retryFailedTargets() {
    if (!task || !selectedConfig) return;
    const retryTargets = task.targets
      .filter((target) => RETRYABLE_TARGET_STATES.has(target.state))
      .map((target) => target.target)
      .filter((target): target is GenerationTarget =>
        TARGETS.some((supported) => supported.id === target),
      );
    if (retryTargets.length === 0) return;
    if (
      selectedConfig.id !== task.snapshot_revisions.config_id ||
      selectedConfig.revision !== task.snapshot_revisions.config_revision
    ) {
      setError("重试要求使用原任务固定的配置修订；请重新选择该配置。 ");
      return;
    }
    pending.current = null;
    await submitGeneration({
      config_id: task.snapshot_revisions.config_id,
      config_revision: task.snapshot_revisions.config_revision,
      targets: retryTargets,
      retry_of: task.id,
    });
  }

  async function cancel() {
    if (!task) return;
    setCancelling(true);
    setError(null);
    try {
      const response = await cancelGeneration(task.id);
      setTask(response.data);
      setNotice("已请求取消；任务会在当前阶段结束时停止。");
    } catch (err) {
      setError(errorText(err));
    } finally {
      setCancelling(false);
    }
  }

  async function downloadArtifact(artifact: Version["artifacts"][number]) {
    if (!version) return;
    setSaveNotice(null);
    setSaveStatus(null);
    setError(null);
    try {
      const response = await downloadVersionArtifact(version.id, artifact.id);
      const result = response.data;
      setSaveStatus(result.status);
      setSaveNotice(result.status === "saved"
        ? `已保存 ${result.filename ?? artifact.filename}。`
        : result.status === "cancelled"
          ? "已取消下载。"
          : `下载失败：${result.error?.message ?? "发布产物校验未通过。"}`);
    } catch (err) {
      setError(errorText(err));
    }
  }

  if (!ready) return <Status tone="pending">后端未就绪，生成页面等待连接。</Status>;
  if (!booted) return <Status tone="pending">正在读取保存的配置和生成任务…</Status>;
  if (bootFailed) {
    return <div><Status tone="error">{bootError}</Status><Button onClick={reconnect}>重新连接</Button></div>;
  }

  const stageIndex = task?.stage ? STAGES.indexOf(task.stage as (typeof STAGES)[number]) : -1;
  const retryableTargets = task?.targets.filter((item) => RETRYABLE_TARGET_STATES.has(item.state)) ?? [];
  const originalConfigMatches = Boolean(
    task && selectedConfig &&
    selectedConfig.id === task.snapshot_revisions.config_id &&
    selectedConfig.revision === task.snapshot_revisions.config_revision,
  );

  return (
    <div data-pc-testid="generation-page">
      <PageHeader title="生成检查">选择已保存配置与输出目标；生成过程固定配置和策略修订，不读取设备状态。</PageHeader>
      {offline && <Status tone="pending">后端连接中断，正在等待恢复后继续观察任务；不会重复提交。</Status>}
      {notice && <Status tone="ok">{notice}</Status>}
      {error && <Status tone="error">{error}</Status>}
      {saveNotice && (
        <div data-pc-testid="generation-download-result" data-save-status={saveStatus}>
          <Status tone={saveStatus === "failed" ? "error" : "ok"}>{saveNotice}</Status>
        </div>
      )}

      <Card title="配置输入">
        {!configs.length ? (
          <Empty description="还没有保存配置。先到「配置管理」选择有序来源并保存，再回来生成。" />
        ) : (
          <Space direction="vertical" size="middle" style={{ width: "100%" }}>
            <label>
              <Typography.Text strong>选择配置</Typography.Text>
              <Select
                data-pc-testid="generation-config-picker"
                value={selectedConfig?.id}
                options={configs.map((item) => ({
                  value: item.id,
                  label: `${item.name} · 配置修订 ${item.revision} · 策略修订 ${item.policy_revision}`,
                }))}
                onChange={setConfigId}
                style={{ width: "100%" }}
              />
            </label>
            {selectedConfig && (
              <div data-pc-testid="generation-config-summary">
                <Typography.Text>
                  {selectedConfig.sources.length} 个有序来源 · 配置修订 {selectedConfig.revision} · 固定策略修订 {selectedConfig.policy_revision}
                </Typography.Text>
                <div style={{ marginTop: 8 }}>
                  {selectedConfig.sources.map((source, index) => (
                    <Tag key={source.source_id}>{index + 1}. {source.source_id}</Tag>
                  ))}
                </div>
              </div>
            )}
            <div data-pc-testid="generation-target-selector">
              <Typography.Text strong>输出目标</Typography.Text>
              <Checkbox.Group
                value={selectedTargets}
                disabled={busy || running}
                onChange={(values) => setSelectedTargets(values.filter(
                  (value): value is GenerationTarget => TARGETS.some((target) => target.id === value),
                ))}
                style={{ display: "flex", flexWrap: "wrap", gap: 16, marginTop: 8 }}
              >
                {TARGETS.map((target) => (
                  <Checkbox key={target.id} value={target.id} data-pc-testid={`generation-target-${target.id}`}>
                    {target.label}
                  </Checkbox>
                ))}
              </Checkbox.Group>
            </div>
            <Space wrap>
              <Button data-pc-testid="generation-refresh" onClick={reconnect} disabled={busy}>重新读取</Button>
              <Button
                data-pc-testid="generation-start"
                type="primary"
                onClick={() => void start()}
                disabled={busy || running || !selectedConfig || selectedConfig.sources.length === 0 || selectedTargets.length === 0}
              >
                {busy ? "提交中…" : "生成所选目标"}
              </Button>
              {running && <Button data-pc-testid="generation-cancel" danger onClick={() => void cancel()} disabled={cancelling}>
                {cancelling ? "请求中…" : "取消任务"}
              </Button>}
            </Space>
          </Space>
        )}
      </Card>

      {task ? (
        <Card
          data-pc-testid="generation-task"
          data-task-id={task.id}
          data-task-state={task.state}
          data-task-stage={task.stage ?? ""}
          title={<Space wrap>生成过程<Tag color={task.state === "succeeded" ? "success" : task.state === "failed" || task.state === "partial" ? "error" : "processing"}>{STATE_LABELS[task.state] ?? task.state}</Tag></Space>}
          style={{ marginTop: 16 }}
        >
          <Steps
            size="small"
            current={Math.max(stageIndex, 0)}
            status={task.state === "failed" || task.state === "interrupted" || task.state === "partial" ? "error" : task.state === "succeeded" ? "finish" : "process"}
            items={STAGES.map((stage, index) => ({
              title: STAGE_LABELS[stage],
              status: index < stageIndex || task.state === "succeeded" ? "finish" : index === stageIndex && task.state === "running" ? "process" : "wait",
            }))}
          />
          <Typography.Paragraph type="secondary" style={{ marginTop: 12 }}>
            任务 {task.id} · {task.version_id ? `版本 ${task.version_id} · ${version?.state === "building" ? "已有目标可逐项下载" : version?.state === "complete" ? "版本已完成" : "正在读取版本"}` : "尚无已发布目标"}
          </Typography.Paragraph>
          {task.diagnostics.filter((item) => !item.target).length > 0 && (
            <Diagnostics items={task.diagnostics.filter((item) => !item.target)} testid="generation-diagnostic" />
          )}
          {task.source_fetches.length > 0 && (
            <div data-pc-testid="generation-source-fetches" style={{ marginTop: 12 }}>
              <Typography.Text strong>订阅刷新与快照</Typography.Text>
              <Space direction="vertical" size="small" style={{ width: "100%", marginTop: 8 }}>
                {task.source_fetches.map((source) => (
                  <div
                    key={source.source_id}
                    data-pc-testid="generation-source-fetch"
                    data-source-id={source.source_id}
                    data-source-status={source.status}
                    style={{ border: "1px solid #e5e7eb", borderRadius: 8, padding: 12 }}
                  >
                    <Space wrap>
                      <Typography.Text strong>{source.source_name}</Typography.Text>
                      <Tag color={source.status === "fresh" ? "success" : source.status === "fallback" ? "warning" : "error"}>
                        {SOURCE_FETCH_LABELS[source.status] ?? source.status}
                      </Tag>
                    </Space>
                    <Typography.Paragraph type="secondary" style={{ margin: "8px 0" }}>
                      快照时间：{formatTimestamp(source.fetched_at)} · 本次尝试：{formatTimestamp(source.attempted_at)} · VLESS 节点：{source.node_count}
                    </Typography.Paragraph>
                    {source.fallback_reason && (
                      <Status tone={source.status === "fallback" ? "pending" : "error"}>
                        {source.status === "fallback" ? "回退原因：" : "刷新失败："}{source.fallback_reason.message}
                      </Status>
                    )}
                  </div>
                ))}
              </Space>
            </div>
          )}
          <Space direction="vertical" size="middle" style={{ width: "100%", marginTop: 12 }}>
            {task.targets.map((target) => {
              const targetLabel = TARGET_LABELS[target.target as GenerationTarget] ?? target.target;
              const artifacts = version?.artifacts.filter((item) => item.target === target.target) ?? [];
              return (
                <div
                  key={target.target}
                  data-pc-testid="generation-target-run"
                  data-target-id={target.target}
                  data-target-state={target.state}
                  style={{ border: "1px solid #e5e7eb", borderRadius: 8, padding: 12 }}
                >
                  <Space wrap>
                    <Typography.Text strong>{targetLabel}</Typography.Text>
                    <Tag color={target.state === "succeeded" ? "success" : target.state === "failed" ? "error" : "processing"}>
                      {TARGET_STATE_LABELS[target.state] ?? target.state}
                    </Tag>
                    {target.stage && <Typography.Text type="secondary">{STAGE_LABELS[target.stage]}</Typography.Text>}
                  </Space>
                  {target.diagnostics.length > 0 && (
                    <Diagnostics items={target.diagnostics} testid={`generation-diagnostic-${target.target}`} />
                  )}
                  {artifacts.length > 0 && (
                    <Space wrap style={{ marginTop: 8 }}>
                      {artifacts.map((artifact) => (
                        <Button
                          key={artifact.id}
                          data-pc-testid={artifact.kind === "mihomo_yaml" ? "generation-download-yaml" : "generation-download-artifact"}
                          data-target={artifact.target}
                          data-artifact-id={artifact.id}
                          type={artifact.kind === "mihomo_yaml" ? "primary" : "default"}
                          onClick={() => void downloadArtifact(artifact)}
                        >
                          下载 {ARTIFACT_LABELS[artifact.kind] ?? artifact.kind}
                        </Button>
                      ))}
                    </Space>
                  )}
                </div>
              );
            })}
          </Space>
          {retryableTargets.length > 0 && TERMINAL.has(task.state) && (
            <Space direction="vertical" style={{ marginTop: 12 }}>
              <Button
                data-pc-testid="generation-retry-failed"
                onClick={() => void retryFailedTargets()}
                disabled={busy || running || !originalConfigMatches}
              >
                重试失败目标：{retryableTargets.map((item) => TARGET_LABELS[item.target as GenerationTarget] ?? item.target).join("、")}
              </Button>
              {!originalConfigMatches && (
                <Typography.Text type="secondary">请先选择原任务使用的相同配置修订，再重试失败目标。</Typography.Text>
              )}
            </Space>
          )}
          {task.version_id && (
            <Status tone={version?.state === "building" ? "pending" : "ok"}>
              {version?.state === "building" ? `配置版本 ${version.id} 正在构建；已发布目标的产物可以下载。` : `配置版本 ${version?.id ?? task.version_id}。`}
              <Button data-pc-testid="generation-open-versions" style={{ marginInlineStart: 8 }} onClick={() => navigate("/versions")}>查看配置版本</Button>
            </Status>
          )}
          {task.rehearsal && (
            <details className="pc-technical" data-pc-testid="rehearsal-scenarios">
              <summary>导出前场景预演（{task.rehearsal.scenarios.length} 个场景）</summary>
              {task.rehearsal.scenarios.map((scenario) => (
                <Typography.Paragraph key={scenario.scenario} data-rehearsal-verdict={scenario.verdict}>
                  {scenario.label}：{scenario.reason} {scenario.matched_rule ? `（${scenario.matched_rule}）` : ""}
                </Typography.Paragraph>
              ))}
            </details>
          )}
        </Card>
      ) : (
        <Card title="生成过程" style={{ marginTop: 16 }}>
          <Typography.Paragraph type="secondary">开始生成后，这里会显示每个目标的进度、诊断和已发布产物。关闭应用或刷新页面后，仍可重新读取并继续观察任务。</Typography.Paragraph>
        </Card>
      )}
    </div>
  );
}
