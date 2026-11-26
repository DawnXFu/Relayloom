"use client";

import { useState } from "react";
import { Button, Card, Empty, Modal, Popconfirm, Space, Tag, Typography } from "antd";
import type { Version } from "../../types";
import {
  deleteVersion,
  downloadVersionArtifact,
  downloadVersionBundle,
  getVersion,
  listVersions,
  readVersionQrPreview,
} from "../../api/client";
import { usePathname } from "../../app/router";
import { useStartup } from "../../app/startup";
import { errorText, PageHeader, Status, useBooted } from "../ui";

function saveMessage(status: string, filename?: string): string {
  if (status === "saved") return `已保存 ${filename ?? "配置文件"}。`;
  if (status === "cancelled") return "已取消下载。";
  return "下载失败；已发布版本保持不变。";
}

export function VersionManager() {
  const { ready } = useStartup();
  const pathname = usePathname();
  const [versions, setVersions] = useState<Version[]>([]);
  const [details, setDetails] = useState<Record<string, Version>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  const {
    booted,
    failed: bootFailed,
    error,
    setError,
    reconnect,
  } = useBooted(async () => {
    if (!ready || pathname !== "/versions") return;
    const response = await listVersions({ limit: 100 });
    setVersions(response.data.items);
  }, [ready, pathname]);

  async function openVersion(id: string) {
    setError(null);
    try {
      const response = await getVersion(id);
      setDetails((previous) => ({ ...previous, [id]: response.data }));
    } catch (err) {
      setError(errorText(err));
    }
  }

  async function removeVersion(version: Version) {
    setBusy(version.id);
    setError(null);
    setNotice(null);
    try {
      await deleteVersion(version.id);
      setVersions((previous) => previous.filter((item) => item.id !== version.id));
      setDetails((previous) => {
        const next = { ...previous };
        delete next[version.id];
        return next;
      });
      setNotice(`已删除配置版本 ${version.id}。`);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(null);
    }
  }

  async function saveArtifact(version: Version, artifactId: string) {
    const key = `${version.id}:${artifactId}`;
    setBusy(key);
    setError(null);
    setNotice(null);
    try {
      const response = await downloadVersionArtifact(version.id, artifactId);
      setNotice(saveMessage(response.data.status, response.data.filename));
      if (response.data.status === "failed") {
        setError(response.data.error?.message ?? "下载失败；已发布版本保持不变。");
      }
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(null);
    }
  }

  async function saveBundle(version: Version) {
    setBusy(`${version.id}:bundle`);
    setError(null);
    setNotice(null);
    try {
      const response = await downloadVersionBundle(version.id);
      setNotice(saveMessage(response.data.status, response.data.filename));
      if (response.data.status === "failed") {
        setError(response.data.error?.message ?? "下载失败；已发布版本保持不变。");
      }
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(null);
    }
  }

  async function showQr(version: Version, artifactId: string) {
    setBusy(`${version.id}:${artifactId}:preview`);
    setError(null);
    try {
      const response = await readVersionQrPreview(version.id, artifactId);
      setPreview(response.data.dataUrl);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(null);
    }
  }

  if (!ready) return <Status tone="pending">后端未就绪，版本页等待连接。</Status>;
  if (!booted) return <Status tone="pending">正在读取配置版本…</Status>;
  if (bootFailed) {
    return (
      <div>
        <Status tone="error">{error}</Status>
        <Button onClick={reconnect}>重新连接</Button>
      </div>
    );
  }

  return (
    <div data-pc-testid="versions-page">
      <PageHeader
        title="配置版本"
        extra={<Button data-pc-testid="versions-refresh" onClick={reconnect}>重新读取</Button>}
      >每个配置版本都固定记录生成时的配置、策略与来源修订；下载前后会校验已发布产物。</PageHeader>
      {notice && <Status tone="ok">{notice}</Status>}
      {error && <Status tone="error">{error}</Status>}
      {!versions.length ? (
        <Card><Empty description="还没有配置版本。先保存配置，再到「生成检查」生成 Mihomo YAML。" /></Card>
      ) : (
        <Space direction="vertical" size="middle" style={{ width: "100%" }}>
          {versions.map((version) => {
            const detail = details[version.id] ?? version;
            const mihomo = detail.targets.mihomo;
            return (
              <Card
                key={version.id}
                data-pc-testid="version-row"
                data-version-id={version.id}
                title={
                  <Space wrap>
                    <Typography.Text strong>{version.config_name}</Typography.Text>
                    <Tag color={version.state === "complete" ? "success" : "processing"}>{version.state}</Tag>
                    <Typography.Text type="secondary">{version.id}</Typography.Text>
                  </Space>
                }
                extra={
                  <Space wrap>
                    <Button data-pc-testid="version-open" onClick={() => void openVersion(version.id)}>
                      读取详情
                    </Button>
                    <Popconfirm
                      title="删除此配置版本？"
                      description="产物目录会一并删除；配置记录仍保留。"
                      onConfirm={() => void removeVersion(version)}
                    >
                      <Button data-pc-testid="version-delete" danger disabled={busy === version.id}>
                        删除
                      </Button>
                    </Popconfirm>
                  </Space>
                }
              >
                <Typography.Paragraph type="secondary">
                  配置修订 {version.config_revision} · 策略修订 {version.policy_revision} ·
                  来源簿修订 {version.source_book_revision} · 个人规则修订 {version.personal_rules_revision}
                </Typography.Paragraph>
                {mihomo && (
                  <Space wrap style={{ marginBottom: 12 }}>
                    <Tag color={mihomo.state === "succeeded" ? "success" : "default"}>
                      Mihomo：{mihomo.state}
                    </Tag>
                    <Typography.Text type="secondary">{version.artifacts.length} 个产物</Typography.Text>
                  </Space>
                )}
                {detail.artifacts.length ? (
                  <Space direction="vertical" style={{ width: "100%" }}>
                    {detail.artifacts.map((artifact) => (
                      <Card key={artifact.id} size="small" data-artifact-id={artifact.id}>
                        <Space wrap>
                          <Typography.Text>{artifact.filename}</Typography.Text>
                          <Tag>{artifact.kind}</Tag>
                          <Typography.Text type="secondary">{artifact.size_bytes} 字节</Typography.Text>
                          <Button
                            data-pc-testid="version-download-artifact"
                            type={artifact.kind === "mihomo_yaml" ? "primary" : "default"}
                            loading={busy === `${version.id}:${artifact.id}`}
                            onClick={() => void saveArtifact(detail, artifact.id)}
                          >
                            下载
                          </Button>
                          {artifact.kind === "qr_png" && (
                            <Button
                              loading={busy === `${version.id}:${artifact.id}:preview`}
                              onClick={() => void showQr(detail, artifact.id)}
                            >预览二维码</Button>
                          )}
                        </Space>
                      </Card>
                    ))}
                    <Button
                      data-pc-testid="version-download-bundle"
                      disabled={version.state !== "complete"}
                      loading={busy === `${version.id}:bundle`}
                      onClick={() => void saveBundle(detail)}
                    >
                      下载完整版本 ZIP
                    </Button>
                  </Space>
                ) : (
                  <Typography.Text type="secondary">读取版本详情以查看可下载产物。</Typography.Text>
                )}
              </Card>
            );
          })}
        </Space>
      )}
      <Modal open={preview !== null} footer={null} onCancel={() => setPreview(null)} title="Mihomo 节点二维码">
        {preview && <img src={preview} alt="配置节点二维码" style={{ width: "100%" }} />}
      </Modal>
    </div>
  );
}
