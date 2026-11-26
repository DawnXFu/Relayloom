"use client";

import { useState } from "react";
import {
  Button,
  Card,
  Checkbox,
  Empty,
  Input,
  Popconfirm,
  Select,
  Space,
  Typography,
} from "antd";
import type { components } from "../../api/generated/openapi-types";
import {
  createConfig,
  deleteConfig,
  getConfig,
  getCurrentPolicy,
  listConfigs,
  listPolicyVersions,
  listSources,
  updateConfig,
} from "../../api/client";
import { usePathname } from "../../app/router";
import { useStartup } from "../../app/startup";
import { errorText, PageHeader, Status, useBooted } from "../ui";

type Config = components["schemas"]["Config"];
type ConfigSourceRef = components["schemas"]["ConfigSourceRef"];
type Source = components["schemas"]["Source"];
type PolicyRevision = components["schemas"]["PolicyVersionSummary"];

function parseList(value: string): string[] {
  return [...new Set(value.split(",").map((part) => part.trim()).filter(Boolean))];
}

function csv(values: string[] | undefined): string {
  return (values ?? []).join(", ");
}

export function ConfigManager() {
  const { ready } = useStartup();
  const pathname = usePathname();
  const [configs, setConfigs] = useState<Config[]>([]);
  const [sources, setSources] = useState<Source[]>([]);
  const [policyRevisions, setPolicyRevisions] = useState<PolicyRevision[]>([]);
  const [currentPolicyRevision, setCurrentPolicyRevision] = useState<number>(1);
  const [active, setActive] = useState<Config | null>(null);
  const [name, setName] = useState("");
  const [policyRevision, setPolicyRevision] = useState<number>(1);
  const [sourceRefs, setSourceRefs] = useState<ConfigSourceRef[]>([]);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const {
    booted,
    failed: bootFailed,
    error,
    setError,
    reconnect,
  } = useBooted(async () => {
    if (!ready || pathname !== "/configs") return;
    const [configResponse, sourceResponse, currentPolicy, policyResponse] = await Promise.all([
      listConfigs(),
      listSources(),
      getCurrentPolicy(),
      listPolicyVersions(),
    ]);
    setConfigs(configResponse.data.items);
    setSources(sourceResponse.data.items);
    setCurrentPolicyRevision(currentPolicy.data.revision);
    setPolicyRevisions(policyResponse.data.items);
    setPolicyRevision(currentPolicy.data.revision);
    const first = configResponse.data.items[0];
    if (first) {
      const detail = await getConfig(first.id);
      setActive(detail.data);
      setName(detail.data.name);
      setPolicyRevision(detail.data.policy_revision);
      setSourceRefs(detail.data.sources.map((source) => ({ ...source })));
    } else {
      setActive(null);
      setName("");
      setSourceRefs([]);
    }
  }, [ready, pathname]);

  async function openConfig(id: string) {
    setError(null);
    setNotice(null);
    try {
      const response = await getConfig(id);
      setActive(response.data);
      setName(response.data.name);
      setPolicyRevision(response.data.policy_revision);
      setSourceRefs(response.data.sources.map((source) => ({ ...source })));
    } catch (err) {
      setError(errorText(err));
    }
  }

  function newConfig() {
    setActive(null);
    setName("");
    setPolicyRevision(currentPolicyRevision);
    setSourceRefs([]);
    setError(null);
    setNotice(null);
  }

  function chooseSources(ids: string[]) {
    setSourceRefs((previous) =>
      ids.map((id) => previous.find((item) => item.source_id === id) ?? { source_id: id }),
    );
  }

  function updateSourceRef(
    id: string,
    field: "regions" | "excluded",
    values: string[] | undefined,
  ) {
    setSourceRefs((previous) =>
      previous.map((source) => {
        if (source.source_id !== id) return source;
        const next = { ...source };
        if (values === undefined) delete next[field];
        else next[field] = values;
        return next;
      }),
    );
  }

  function moveSource(index: number, delta: -1 | 1) {
    setSourceRefs((previous) => {
      const next = [...previous];
      const target = index + delta;
      if (target < 0 || target >= next.length) return previous;
      [next[index], next[target]] = [next[target], next[index]];
      return next;
    });
  }

  async function save() {
    if (!name.trim() || policyRevision < 1) {
      setError("请输入配置名称，并选择一个已保存的策略修订。");
      return;
    }
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const body = {
        name: name.trim(),
        policy_revision: policyRevision,
        sources: sourceRefs.map((source) => ({ ...source })),
      };
      const response = active
        ? await updateConfig(active.id, { ...body, expected_revision: active.revision })
        : await createConfig(body);
      setActive(response.data);
      setName(response.data.name);
      setPolicyRevision(response.data.policy_revision);
      setSourceRefs(response.data.sources.map((source) => ({ ...source })));
      const updated = await listConfigs();
      setConfigs(updated.data.items);
      setNotice(`已保存配置「${response.data.name}」修订 ${response.data.revision}。`);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!active) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await deleteConfig(active.id);
      const updated = await listConfigs();
      setConfigs(updated.data.items);
      setActive(null);
      setName("");
      setSourceRefs([]);
      setPolicyRevision(currentPolicyRevision);
      setNotice("配置已删除。");
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  if (!ready) return <Status tone="pending">后端未就绪，配置页等待连接。</Status>;
  if (!booted) return <Status tone="pending">正在读取配置、来源与策略…</Status>;
  if (bootFailed) {
    return (
      <div>
        <Status tone="error">{error}</Status>
        <Button onClick={reconnect}>重新连接</Button>
      </div>
    );
  }

  const selectedIds = sourceRefs.map((source) => source.source_id);
  const sourceNames = new Map(sources.map((source) => [source.id, source.name]));

  return (
    <div data-pc-testid="configs-page">
      <PageHeader
        title="配置管理"
        extra={
          <Space>
            <Select
              aria-label="打开已保存配置"
              data-pc-testid="config-picker"
              allowClear
              placeholder="选择已保存配置"
              value={active?.id}
              options={configs.map((config) => ({
                value: config.id,
                label: `${config.name} · 修订 ${config.revision}`,
              }))}
              onChange={(id) => (id ? void openConfig(id) : newConfig())}
              style={{ minWidth: 220 }}
            />
            <Button data-pc-testid="config-new" onClick={newConfig} disabled={busy}>
              新建配置
            </Button>
            <Button data-pc-testid="config-refresh" onClick={reconnect} disabled={busy}>
              重新读取
            </Button>
          </Space>
        }
      >保存有序来源、地区/排除覆盖和固定策略修订；配置可在重启后重新打开。</PageHeader>

      {notice && <Status tone="ok">{notice}</Status>}
      {error && <Status tone="error">{error}</Status>}

      <Card
        title={active ? `配置修订 ${active.revision}` : "新配置"}
        extra={active ? <Typography.Text type="secondary">{active.version_count} 个版本</Typography.Text> : null}
      >
        {!sources.length && (
          <Empty description="还没有来源。先到「来源」添加订阅或内联节点，再保存配置。" />
        )}
        <Space direction="vertical" size="middle" style={{ width: "100%" }}>
          <label>
            <Typography.Text strong>配置名称</Typography.Text>
            <Input
              data-pc-testid="config-name"
              value={name}
              maxLength={80}
              onChange={(event) => setName(event.target.value)}
              placeholder="例如：家庭 Mihomo"
            />
          </label>
          <label>
            <Typography.Text strong>固定策略修订</Typography.Text>
            <Select
              data-pc-testid="config-policy"
              value={policyRevision}
              onChange={setPolicyRevision}
              options={policyRevisions.map((version) => ({
                value: version.revision,
                label: `修订 ${version.revision}${version.revision === currentPolicyRevision ? " · 当前" : ""}`,
              }))}
              style={{ width: "100%" }}
            />
          </label>
          <label>
            <Typography.Text strong>来源（按选择顺序）</Typography.Text>
            <Select
              data-pc-testid="config-source-picker"
              mode="multiple"
              value={selectedIds}
              options={sources.map((source) => ({
                value: source.id,
                label: `${source.name}${source.enabled ? "" : "（已停用）"}`,
              }))}
              onChange={chooseSources}
              placeholder="添加配置来源"
              style={{ width: "100%" }}
            />
          </label>
          {sourceRefs.map((source, index) => (
            <Card
              key={source.source_id}
              size="small"
              title={`${index + 1}. ${sourceNames.get(source.source_id) ?? source.source_id}`}
              extra={
                <Space>
                  <Button size="small" aria-label="上移来源" disabled={index === 0} onClick={() => moveSource(index, -1)}>上移</Button>
                  <Button size="small" aria-label="下移来源" disabled={index === sourceRefs.length - 1} onClick={() => moveSource(index, 1)}>下移</Button>
                </Space>
              }
            >
              <Space direction="vertical" style={{ width: "100%" }}>
                <div>
                  <Checkbox
                    checked={source.regions !== undefined}
                    onChange={(event) => updateSourceRef(source.source_id, "regions", event.target.checked ? source.regions ?? [] : undefined)}
                  >覆盖地区筛选</Checkbox>
                  <Input
                    data-pc-testid={`config-regions-${source.source_id}`}
                    disabled={source.regions === undefined}
                    value={csv(source.regions ?? undefined)}
                    placeholder="留空表示不按地区过滤；用逗号分隔"
                    onChange={(event) => updateSourceRef(source.source_id, "regions", parseList(event.target.value))}
                  />
                </div>
                <div>
                  <Checkbox
                    checked={source.excluded !== undefined}
                    onChange={(event) => updateSourceRef(source.source_id, "excluded", event.target.checked ? source.excluded ?? [] : undefined)}
                  >覆盖排除节点</Checkbox>
                  <Input
                    data-pc-testid={`config-excluded-${source.source_id}`}
                    disabled={source.excluded === undefined}
                    value={csv(source.excluded ?? undefined)}
                    placeholder="留空表示不排除节点；用逗号分隔"
                    onChange={(event) => updateSourceRef(source.source_id, "excluded", parseList(event.target.value))}
                  />
                </div>
              </Space>
            </Card>
          ))}
          <Space>
            <Button data-pc-testid="config-save" type="primary" onClick={() => void save()} disabled={busy}>
              {busy ? "保存中…" : active ? "保存修改" : "创建配置"}
            </Button>
            {active && (
              <Popconfirm
                title="删除配置？"
                description={active.version_count ? "配置已有版本，后端会拒绝删除。" : "此操作不可撤销。"}
                onConfirm={() => void remove()}
              >
                <Button data-pc-testid="config-delete" danger disabled={busy}>删除配置</Button>
              </Popconfirm>
            )}
          </Space>
        </Space>
      </Card>
    </div>
  );
}
