"use client";

/**
 * /policy — structured editor for the shared policy, ported from the reviewed
 * Next component (`archived web source before #21`) onto the
 * frozen desktop bridge client.
 *
 * The draft is a PolicyDocument held in page memory; nothing reaches the
 * backend until 保存 succeeds. Structured tabs (代理组/规则/规则集/DNS) edit a
 * DocDraft; the JSON tab edits the same document as text — every mutation
 * synchronises both views.
 *
 * Behaviour that must not regress (and is what the self-check drives):
 *
 *  - read → edit → validate → save → re-read: the editor always shows the
 *    revision the backend reports, and a save advances it;
 *  - diagnostics are the **backend's** (`policy.validate`, or the 422 details of
 *    a rejected save) — the renderer never re-implements the capability rules,
 *    it only renders the severity/field/source the backend returned;
 *  - a rejected document is never saved: the backend refuses the write
 *    (422 POLICY_INVALID) and the revision does not move;
 *  - a 409 (`expected_revision` conflict) is surfaced, the draft is kept
 *    **verbatim**, nothing is resubmitted automatically and nothing is
 *    overwritten; the editor re-bases onto the newest revision so the next save
 *    targets a fresh one, and reload-then-save works;
 *  - an unsaved draft survives switching routes, hiding to the tray and a
 *    renderer reload / new app process unless the user explicitly discards it
 *    (「重新读取（丢弃草稿）」) — see ./draftStore.
 *
 * `data-pc-testid` attributes are the acceptance harness's DOM hooks: the
 * self-check clicks and types in the real UI, so the checks assert behaviour,
 * not an internal flag. They carry no logic.
 */

import { useCallback, useMemo, useState, type ReactNode } from "react";
import {
  Alert,
  Button,
  Card,
  Empty,
  Input,
  Modal,
  Space,
  Tabs,
  Tag,
  Typography,
} from "antd";
import {
  deletePolicyVersion,
  getCurrentPolicy,
  getPolicyVersion,
  getSession,
  listPersonalRules,
  listPolicyVersions,
  savePolicy,
  validatePolicy,
} from "../../api/client";
import type { paths } from "../../api/generated/openapi-types";
import type { PersonalRuleList } from "../../types";
import { Diagnostics, errorText, Status, useBooted } from "../ui";
import { useStartup } from "../../app/startup";

import {
  collectWarnings,
  docToDraft,
  draftToDoc,
  type DocDraft,
  type PolicyDoc,
} from "./model";
import { composePolicy, UNIFIED_TEMPLATE } from "./templates";
import {
  isSameDocument,
  readStoredDraft,
  writeStoredDraft,
} from "./draftStore";
import { GroupsEditor } from "./GroupsEditor";
import { PersonalRulesEditor } from "./PersonalRulesEditor";
import { RulesEditor } from "./RulesEditor";
import { SourcesEditor } from "./SourcesEditor";
import { DnsEditor } from "./DnsEditor";

type CurrentPolicy =
  paths["/api/v1/policies/current"]["get"]["responses"]["200"]["content"]["application/json"]["data"];
type ValidationReport =
  paths["/api/v1/policies/validate"]["post"]["responses"]["200"]["content"]["application/json"]["data"];
type VersionSummary =
  paths["/api/v1/policies/versions"]["get"]["responses"]["200"]["content"]["application/json"]["data"]["items"][number];

/** Small amber dot marking tabs that contain draft warnings. */
function WarnDot({ show }: { show: boolean }) {
  if (!show) return null;
  return (
    <span
      style={{
        display: "inline-block",
        width: 6,
        height: 6,
        borderRadius: "50%",
        background: "var(--ant-color-warning)",
        marginInlineStart: 6,
        verticalAlign: "middle",
      }}
      aria-label="有提示"
    />
  );
}

/** Narrow an unknown thrown value to the bridge client's error shape. */
function isApiError(err: unknown): err is { status: number; code: string; details: unknown[] } {
  return (
    typeof err === "object" &&
    err !== null &&
    typeof (err as { status?: unknown }).status === "number" &&
    typeof (err as { code?: unknown }).code === "string"
  );
}

export function PolicyEditor() {
  const startup = useStartup();
  const [current, setCurrent] = useState<CurrentPolicy | null>(null);
  const [draft, setDraft] = useState<DocDraft | null>(null);
  const [jsonText, setJsonText] = useState("");
  /** Set when the JSON tab holds unparsable text; blocks validate/save. */
  const [jsonError, setJsonError] = useState<string | null>(null);
  const [report, setReport] = useState<ValidationReport | null>(null);
  const [versions, setVersions] = useState<VersionSummary[] | null>(null);
  const [busy, setBusy] = useState(false);
  // false = the draft is still the freshly loaded document
  const [dirty, setDirty] = useState(false);
  /** Set when a draft restored at boot was edited from an older revision. */
  const [restored, setRestored] = useState<{ base: number; current: number } | null>(null);
  /** Set when 「套用统一方案」 would overwrite a dirty draft and awaits confirmation. */
  const [applyAsk, setApplyAsk] = useState(false);
  /**
   * Bumped whenever the whole draft is replaced (unified scheme applied, policy
   * reloaded, a version loaded), so the rules list remounts and its paging and
   * row-local state start over on the new document.
   */
  const [draftEpoch, setDraftEpoch] = useState(0);
  /**
   * The backend's personal-exception table. It is deliberately **not** part of
   * the draft: generation composes it, and every row edit writes through, so
   * the editor only mirrors it (and the unified-scheme draft is composed from
   * it, never from a hardcoded list).
   */
  const [personal, setPersonal] = useState<PersonalRuleList | null>(null);

  /** Load a wire document into both draft views (no dirty flag change). */
  const applyDoc = useCallback((doc: PolicyDoc) => {
    setDraft(docToDraft(doc));
    setJsonText(JSON.stringify(doc, null, 2));
    setJsonError(null);
  }, []);

  const { error, setError, reconnect } = useBooted(
    async () => {
      // Never show a policy read as successful before the backend is verified.
      if (!startup.ready) {
        setCurrent(null);
        return;
      }
      await getSession();
      const resp = await getCurrentPolicy();
      setCurrent(resp.data);
      const personalResp = await listPersonalRules();
      setPersonal(personalResp.data);
      const stored = readStoredDraft();
      if (stored && !isSameDocument(stored, resp.data.document)) {
        // An unsaved draft from an earlier window state (a reload, or a new app
        // process): restore it instead of silently dropping it, and say which
        // revision it was edited from, so a stale base is visible.
        applyDoc(stored.document);
        setDirty(true);
        setRestored({ base: stored.baseRevision, current: resp.data.revision });
      } else {
        applyDoc(resp.data.document);
        setDirty(false);
        setRestored(null);
        writeStoredDraft(null);
      }
    },
    [startup.ready, startup.retryKey],
  );

  /** Keep the draft store in step with the in-memory draft. */
  function persist(next: DocDraft | null) {
    if (!next || current === null) {
      writeStoredDraft(null);
      return;
    }
    writeStoredDraft({
      baseRevision: current.revision,
      document: draftToDoc(next),
      version: next.version,
      savedAt: new Date().toISOString(),
    });
  }

  /** Every structured edit routes here so the JSON view stays in sync. */
  function updateDraft(next: DocDraft) {
    setDraft(next);
    setJsonText(JSON.stringify(draftToDoc(next), null, 2));
    setJsonError(null);
    setDirty(true);
    setRestored(null);
    persist(next);
  }

  /** Explicit discard: the only way a draft goes away without being saved. */
  const refresh = useCallback(async () => {
    const resp = await getCurrentPolicy();
    setCurrent(resp.data);
    applyDoc(resp.data.document);
    setDraftEpoch((n) => n + 1);
    setDirty(false);
    setReport(null);
    setRestored(null);
    writeStoredDraft(null);
  }, [applyDoc]);

  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError(null);
    try {
      await fn();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  /**
   * The document to validate/save: the assembled draft, unless the JSON tab
   * currently holds unparsable text — the bad JSON is never silently dropped,
   * and a document the backend rejects is never saved.
   */
  function parseDoc(): PolicyDoc | null {
    if (!draft) return null;
    if (jsonError) {
      setError(`JSON 语法错误（${jsonError}），未提交。修正 JSON 标签页后再试。`);
      return null;
    }
    return draftToDoc(draft);
  }

  async function onValidate() {
    const body = parseDoc();
    if (!body) return;
    await run(async () => {
      const resp = await validatePolicy(body);
      setReport(resp.data);
    });
  }

  async function onSave() {
    if (!current) return;
    const body = parseDoc();
    if (!body) return;
    await run(async () => {
      try {
        const resp = await savePolicy({
          expected_revision: current.revision,
          document: body,
        });
        setCurrent(resp.data);
        applyDoc(resp.data.document);
        setDirty(false);
        setReport(null);
        setRestored(null);
        writeStoredDraft(null);
        // Keep an open history panel truthful about the new head.
        if (versions !== null) {
          const list = await listPolicyVersions();
          setVersions(list.data.items);
        }
      } catch (err) {
        if (isApiError(err) && err.status === 409) {
          // Re-base onto the newest revision: the
          // user's draft is preserved verbatim, nothing is resubmitted and
          // nothing is overwritten, and the next save targets the fresh
          // expected_revision.
          const before = current.revision;
          const fresh = await getCurrentPolicy()
            .then((resp) => {
              setCurrent(resp.data);
              return resp.data.revision;
            })
            .catch(() => null);
          setError(
            `修订冲突（${err.code}）：策略已被其他操作保存（加载时的修订 ${before}${
              fresh === null ? "" : `，当前修订 ${fresh}`
            }）。已读取最新修订，草稿原样保留，未自动重新提交；核对后再次保存即可。`,
          );
          return;
        }
        if (isApiError(err) && err.status === 422) {
          // The backend's own validator refused the document: show its code and
          // its diagnostics, and leave the revision alone.
          setError(
            `保存被拒绝（${err.code}）：策略未通过后端校验，修订未发生变化。先修正检查结果中的问题，或运行「检查策略」。`,
          );
          setReport({
            valid: false,
            checks: [],
            diagnostics: err.details as ValidationReport["diagnostics"],
          });
          return;
        }
        throw err;
      }
    });
  }

  async function onToggleVersions() {
    if (versions !== null) {
      setVersions(null);
      return;
    }
    await run(async () => {
      const resp = await listPolicyVersions();
      setVersions(resp.data.items);
    });
  }

  async function onLoadVersion(revision: number) {
    await run(async () => {
      const resp = await getPolicyVersion(revision);
      applyDoc(resp.data.document);
      setDirty(true);
      setReport(null);
      setDraftEpoch((n) => n + 1);
      // Loading a version is an edit of the draft: it must survive a reload
      // exactly like a typed one.
      persist(docToDraft(resp.data.document));
    });
  }

  async function onDeleteVersion(revision: number) {
    await run(async () => {
      try {
        await deletePolicyVersion(revision);
        const resp = await listPolicyVersions();
        setVersions(resp.data.items);
      } catch (err) {
        if (isApiError(err) && err.status === 409) {
          setError("当前版本不能删除；改动请用保存覆盖。");
          return;
        }
        throw err;
      }
    });
  }

  /**
   * 「套用统一方案」 is the only way to get the fixed scheme into the editor.
   * It never touches the backend: it resets the draft, and saving is a
   * separate, explicit step.
   */
  function onApplyUnified() {
    if (dirty) setApplyAsk(true);
    else void run(applyUnifiedScheme);
  }

  /**
   * Compose the unified scheme with the **backend's** enabled personal rules,
   * so the draft matches what generation will produce (the hardcoded
   * `personal.json` layer is no longer consulted). The table is re-read first:
   * a row edited in another window must not be composed from stale state.
   */
  async function applyUnifiedScheme() {
    const fresh = await listPersonalRules();
    setPersonal(fresh.data);
    const enabledRules = fresh.data.items
      .filter((rule) => rule.enabled)
      .map((rule) => ({ type: rule.type, value: rule.value, target: rule.target }));
    const doc = JSON.parse(
      JSON.stringify(composePolicy(UNIFIED_TEMPLATE.doc, enabledRules)),
    ) as PolicyDoc;
    doc.version = `custom-r${current?.revision ?? 0}`;
    // Preserve the legacy flag so the retirement notice remains visible.
    doc.ad_block = draft?.ad_block === true;
    applyDoc(doc);
    setDraftEpoch((n) => n + 1);
    setDirty(true);
    setReport(null);
    setRestored(null);
    persist(docToDraft(doc));
  }

  const warnings = useMemo(() => (draft ? collectWarnings(draft) : null), [draft]);

  if (!startup.ready) {
    return (
      <section data-pc-testid="policy-unavailable">
        <PageHead>后端未就绪前不显示策略数据，避免把「读不到」显示成「策略为空」。</PageHead>
        <Card>
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={
              <span data-pc-testid="policy-unavailable-reason">
                {startup.failed
                  ? `后端未就绪（${startup.status?.failure?.code ?? "UNKNOWN"}）：${
                      startup.status?.failure?.message ?? ""
                    }`
                  : "正在等待后端启动与身份校验完成…"}
              </span>
            }
          />
          <Space wrap style={{ marginTop: 12 }}>
            <Button disabled={busy} onClick={startup.retry} data-pc-testid="policy-retry">
              重试
            </Button>
            {current !== null && (
              <Button disabled={busy} onClick={reconnect}>
                重新连接
              </Button>
            )}
          </Space>
        </Card>
      </section>
    );
  }

  return (
    <section data-pc-testid="policy-page">
      <Typography.Paragraph type="secondary">统一策略完整适配 Mihomo；sing-box 会输出可忠实映射的策略，无法表达的规则只会使 sing-box 目标失败。Shadowrocket 只导入节点链接或二维码，使用客户端自己的分流与 DNS 配置。</Typography.Paragraph>
      {error ? (
        <Status tone="error">
          <span data-pc-testid="policy-status-error">{error}</span>{" "}
          {current === null ? (
            <Button disabled={busy} onClick={reconnect}>
              重新连接
            </Button>
          ) : null}
        </Status>
      ) : null}
      {current === null && !error ? (
        <Status tone="pending">正在连接后端…</Status>
      ) : null}

      {current !== null && draft !== null && warnings !== null ? (
        <>
          <div className="pc-workspace-grid">
            <Card
              style={{ marginBottom: 16 }}
              title={
                <Space>
                  策略文档
                  <span data-pc-testid="policy-draft-state">
                    {dirty ? <Tag color="warning">草稿未保存</Tag> : <Tag>已保存</Tag>}
                  </span>
                </Space>
              }
            >
              <Typography.Text
                type="secondary"
                style={{ display: "block", fontSize: 12, marginBottom: 12 }}
              >
                策略修订{" "}
                <span data-pc-testid="policy-revision">{current.revision}</span> · 更新于{" "}
                {current.updated_at}
              </Typography.Text>

              {restored ? (
                <div data-pc-testid="policy-restored-draft">
                  <Alert
                    type={restored.base === restored.current ? "info" : "warning"}
                    showIcon
                    style={{ marginBottom: 12 }}
                    message={
                      restored.base === restored.current
                        ? `已恢复上次未保存的草稿（基于修订 ${restored.base}）；保存会写入当前修订。`
                        : `已恢复上次未保存的草稿：它基于修订 ${restored.base}，当前修订 ${restored.current}。草稿保留、未自动重新提交；保存会写入当前修订。`
                    }
                  />
                </div>
              ) : null}

              <Space wrap size={16} align="end" style={{ marginBottom: 12 }}>
                <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    分流方案
                  </Typography.Text>
                  <Space size={8} data-pc-testid="policy-unified-scheme">
                    <Typography.Text strong>统一分流方案</Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      唯一方案
                    </Typography.Text>
                    <Button
                      disabled={busy}
                      data-pc-testid="policy-unified-apply"
                      onClick={onApplyUnified}
                    >
                      套用统一方案
                    </Button>
                  </Space>
                </div>
                <label style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    策略版本名称
                  </Typography.Text>
                  <Input
                    style={{ width: 240, fontFamily: "monospace", fontSize: 12 }}
                    value={draft.version}
                    maxLength={80}
                    data-pc-testid="policy-version-input"
                    onChange={(e) => updateDraft({ ...draft, version: e.target.value })}
                  />
                </label>
              </Space>

              <Typography.Paragraph
                type="secondary"
                style={{ marginTop: 12 }}
                data-pc-testid="policy-unified-hint"
              >
                {UNIFIED_TEMPLATE.hint}
              </Typography.Paragraph>

              {draft.ad_block && (
                <Alert
                  type="warning"
                  showIcon
                  style={{ marginBottom: 12 }}
                  message="旧版内置广告名单已停用，新生成的配置不会自动加入该名单。"
                />
              )}

              <Typography.Paragraph
                type="secondary"
                style={{ marginTop: 0, fontSize: 12 }}
                data-pc-testid="policy-personal-layer"
              >
                {`个人例外 ${personal?.items.length ?? 0} 条（启用 ${
                  personal?.items.filter((rule) => rule.enabled).length ?? 0
                } 条）：生成时插在私网规则之后、规则集之前；启停与改目标立即影响下次生成。`}
              </Typography.Paragraph>

              {warnings.global.length > 0 ? (
                <Alert
                  type="warning"
                  showIcon
                  style={{ marginBottom: 12 }}
                  message={
                    <span style={{ display: "flex", flexDirection: "column", gap: 2 }}>
                      {warnings.global.map((w, i) => (
                        <span key={i} style={{ fontSize: 12 }}>
                          {w}
                        </span>
                      ))}
                    </span>
                  }
                />
              ) : null}

              <Tabs
                defaultActiveKey="groups"
                items={[
                  {
                    key: "groups",
                    label: (
                      <span data-pc-testid="policy-tab-groups">
                        代理组
                        <WarnDot
                          show={warnings.badMembers.size > 0 || warnings.groups.size > 0}
                        />
                      </span>
                    ),
                    children: (
                      <GroupsEditor
                        draft={draft}
                        warnings={warnings}
                        onChange={(groups) => updateDraft({ ...draft, groups })}
                      />
                    ),
                  },
                  {
                    key: "rules",
                    label: (
                      <span data-pc-testid="policy-tab-rules">
                        规则
                        <WarnDot show={warnings.rules.size > 0} />
                      </span>
                    ),
                    children: (
                      <RulesEditor
                        key={`rules-${draftEpoch}`}
                        draft={draft}
                        warnings={warnings}
                        onChange={(rules) => updateDraft({ ...draft, rules })}
                      />
                    ),
                  },
                  {
                    key: "personal",
                    label: (
                      <span data-pc-testid="personal-rules-tab">
                        个人例外
                        <WarnDot show={(personal?.conflicts.length ?? 0) > 0} />
                      </span>
                    ),
                    children: (
                      <PersonalRulesEditor
                        list={personal}
                        groups={draft.groups.map((group) => group.name)}
                        onChange={setPersonal}
                      />
                    ),
                  },
                  {
                    key: "sources",
                    label: (
                      <span data-pc-testid="policy-tab-sources">
                        规则集
                        <WarnDot show={warnings.sources.size > 0} />
                      </span>
                    ),
                    children: (
                      <SourcesEditor
                        draft={draft}
                        warnings={warnings}
                        onChange={(sources) => updateDraft({ ...draft, sources })}
                      />
                    ),
                  },
                  {
                    key: "dns",
                    label: <span data-pc-testid="policy-tab-dns">DNS</span>,
                    children: (
                      <DnsEditor
                        draft={draft}
                        onChange={(dns) => updateDraft({ ...draft, dns })}
                      />
                    ),
                  },
                  {
                    key: "json",
                    label: (
                      <span data-pc-testid="policy-tab-json">
                        JSON
                        <WarnDot show={jsonError !== null} />
                      </span>
                    ),
                    children: (
                      <>
                        <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
                          高级：直接编辑文档 JSON，解析成功会立即同步到结构化视图；无法识别的字段会被忽略。
                        </Typography.Paragraph>
                        <Input.TextArea
                          style={{
                            fontFamily: "monospace",
                            fontSize: 12,
                            maxHeight: "70vh",
                          }}
                          value={jsonText}
                          data-pc-testid="policy-json-textarea"
                          onChange={(e) => {
                            const text = e.target.value;
                            setJsonText(text);
                            setDirty(true);
                            setRestored(null);
                            try {
                              const parsed = JSON.parse(text) as PolicyDoc;
                              const next = docToDraft(parsed);
                              setDraft(next);
                              setJsonError(null);
                              persist(next);
                            } catch (err) {
                              setJsonError(
                                err instanceof Error ? err.message : String(err),
                              );
                            }
                          }}
                          rows={22}
                        />
                        {jsonError ? (
                          <Typography.Text type="danger" style={{ fontSize: 12 }}>
                            JSON 语法错误：{jsonError}。修正前检查/保存不会提交。
                          </Typography.Text>
                        ) : null}
                      </>
                    ),
                  },
                ]}
              />

              <div className="pc-editor-actions">
                <Button
                  disabled={busy}
                  data-pc-testid="policy-validate"
                  onClick={() => void onValidate()}
                >
                  检查策略
                </Button>
                <Button
                  type="primary"
                  disabled={busy}
                  data-pc-testid="policy-save"
                  onClick={() => void onSave()}
                >
                  保存策略
                </Button>
                <Button
                  disabled={busy}
                  data-pc-testid="policy-versions-toggle"
                  onClick={() => void onToggleVersions()}
                >
                  {versions === null ? "版本历史" : "收起版本"}
                </Button>
                <Button
                  type="text"
                  disabled={busy}
                  data-pc-testid="policy-reload"
                  onClick={() => void run(refresh)}
                >
                  重新读取（丢弃草稿）
                </Button>
                <Typography.Text
                  type="secondary"
                  style={{ fontSize: 12, marginInlineStart: "auto" }}
                >
                  快捷键：Ctrl+Enter 保存
                </Typography.Text>
              </div>
            </Card>
            <aside>
              <Card title="当前策略概览" size="small">
                <div className="pc-policy-summary">
                  <div>
                    <Typography.Text type="secondary">代理组</Typography.Text>
                    <Typography.Text strong>
                      <span data-pc-testid="policy-summary-groups">{draft.groups.length}</span>
                    </Typography.Text>
                  </div>
                  <div>
                    <Typography.Text type="secondary">规则</Typography.Text>
                    <Typography.Text strong>
                      <span data-pc-testid="policy-summary-rules">{draft.rules.length}</span>
                    </Typography.Text>
                  </div>
                  <div>
                    <Typography.Text type="secondary">规则来源</Typography.Text>
                    <Typography.Text strong>
                      <span data-pc-testid="policy-summary-sources">{draft.sources.length}</span>
                    </Typography.Text>
                  </div>
                </div>
                <Typography.Paragraph
                  type="secondary"
                  style={{ fontSize: 12, margin: "20px 0 0" }}
                >
                  检查只校验当前草稿。保存后需重新生成、下载并导入配置，客户端才会使用新策略。
                </Typography.Paragraph>
              </Card>
            </aside>
          </div>

          {report ? (
            <Status tone={report.valid ? "ok" : "error"}>
              <span data-pc-testid="policy-report">
                检查结果：{report.valid ? "通过" : "未通过"} · checks:{" "}
                {report.checks.join(", ") || "（保存被拒绝，详情见下方后端诊断）"}
              </span>
              <Diagnostics items={report.diagnostics} testid="policy-diagnostic" />
            </Status>
          ) : null}

          {versions !== null ? (
            <Card title="策略版本历史" style={{ marginBottom: 16 }}>
              {versions.length === 0 ? (
                <Typography.Text type="secondary">尚无保存的版本。</Typography.Text>
              ) : (
                <ul className="pc-list">
                  {versions.map((v) => (
                    <li key={v.revision} className="pc-row">
                      <Typography.Text strong>rev {v.revision}</Typography.Text>
                      <Typography.Text type="secondary">
                        文档版本 <code>{v.document_version}</code> · {v.created_at}
                      </Typography.Text>
                      {v.is_current ? <Tag color="blue">当前</Tag> : null}
                      <Space style={{ marginInlineStart: "auto" }}>
                        <Button
                          size="small"
                          disabled={busy}
                          onClick={() => void onLoadVersion(v.revision)}
                        >
                          载入为草稿
                        </Button>
                        {!v.is_current ? (
                          <Button
                            danger
                            size="small"
                            disabled={busy}
                            onClick={() => void onDeleteVersion(v.revision)}
                          >
                            删除该版本
                          </Button>
                        ) : null}
                      </Space>
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          ) : null}

          <Modal
            title="套用统一方案"
            open={applyAsk}
            onCancel={() => setApplyAsk(false)}
            okText="套用统一方案"
            cancelText="取消"
            onOk={() => {
              setApplyAsk(false);
              void run(applyUnifiedScheme);
            }}
          >
            当前草稿有未保存的修改，套用「{UNIFIED_TEMPLATE.label}
            」会用统一方案重置整个草稿（已保存的版本仍可在版本历史中找回）。
          </Modal>
        </>
      ) : null}
    </section>
  );
}

/**
 * The /policy header for the not-ready state. A page that cannot read
 * must not look like an empty policy.
 */
function PageHead({ children }: { children: ReactNode }) {
  return (
    <header className="pc-page-header">
      <div>
        <Typography.Title
          level={2}
          style={{
            margin: "0 0 8px",
            fontSize: 26,
            fontWeight: 650,
            letterSpacing: "-0.5px",
          }}
        >
          统一策略
        </Typography.Title>
        <Typography.Paragraph
          type="secondary"
          style={{ maxWidth: "65ch", marginBottom: 0, fontSize: 13 }}
        >
          {children}
        </Typography.Paragraph>
      </div>
    </header>
  );
}
