"use client";

/**
 * DNS tab: DoH resolver list, private-domain list, proxy-side resolution
 * behaviour and the IPv6 switch — a straight projection of dns_intent.
 */

import { Button, Input, Select, Switch, Typography } from "antd";
import { CloseOutlined, PlusOutlined } from "@ant-design/icons";

import {
  RESOLUTION_LABELS,
  draftToDoc,
  type DnsDraft,
  type DnsIntent,
  type DocDraft,
  type MemberDraft,
  nextKey,
} from "./model";

import { dnsPreview } from "./dnsPreview";

function StringList({
  items,
  placeholder,
  addLabel,
  onChange,
}: {
  items: MemberDraft[];
  placeholder: string;
  addLabel: string;
  onChange: (items: MemberDraft[]) => void;
}) {
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
      {items.map((item, i) => (
        <div key={item.key} style={{ display: "flex", gap: 8 }}>
          <Input
            style={{ fontFamily: "monospace", fontSize: 12 }}
            value={item.value}
            onChange={(e) =>
              onChange(
                items.map((o, j) =>
                  j === i ? { ...o, value: e.target.value } : o,
                ),
              )
            }
            placeholder={placeholder}
            maxLength={256}
          />
          <Button
            type="text"
            danger
            icon={<CloseOutlined />}
            aria-label="移除"
            onClick={() => onChange(items.filter((_, j) => j !== i))}
          />
        </div>
      ))}
      <div>
        <Button
          size="small"
          icon={<PlusOutlined />}
          onClick={() =>
            onChange([...items, { key: nextKey(), value: "" }])
          }
        >
          {addLabel}
        </Button>
      </div>

    </div>
  );
}

export function DnsEditor({
  draft,
  onChange,
}: {
  draft: DocDraft;
  onChange: (dns: DnsDraft) => void;
}) {
  const dns = draft.dns;
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      <div className="pc-panel">
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          默认解析器（DoH，https）
        </Typography.Text>
        <div style={{ marginTop: 8 }}>
          <StringList
            items={dns.resolvers}
            placeholder="https://dns.alidns.com/dns-query"
            addLabel="添加解析器"
            onChange={(resolvers) => onChange({ ...dns, resolvers })}
          />
        </div>
      </div>
      <div className="pc-panel">
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          私有域名（不走代理解析）
        </Typography.Text>
        <div style={{ marginTop: 8 }}>
          <StringList
            items={dns.private_domains}
            placeholder="*.lan"
            addLabel="添加私有域名"
            onChange={(private_domains) =>
              onChange({ ...dns, private_domains })
            }
          />
        </div>
      </div>
      <div className="pc-panel">
        <Typography.Text>DNS 分流说明（Mihomo）</Typography.Text>
        <Typography.Paragraph type="secondary" style={{ marginTop: 8 }}>
          国内域名集合与显式直连域名使用阿里／腾讯 DoH；私有域名使用系统解析。
          境外及未知域名使用上方解析池。启用代理解析且最终规则指向代理组时，解析池固定通过该组连接。
          节点域名独立直连解析，避免循环依赖。多个解析器提供服务冗余，单节点故障仍会影响代理解析。
        </Typography.Paragraph>
        <Typography.Text type="secondary">
          预览随草稿更新（JSON，兼容 YAML）；完整配置以生成检查后的产物为准。统一方案依赖 DNS 动态解析，访问域名仍需解析。
        </Typography.Text>
        <Typography.Paragraph style={{ marginTop: 12 }}>生成 DNS 配置预览（Mihomo）</Typography.Paragraph>
        <pre style={{ fontSize: 12, overflow: "auto", maxHeight: 400 }}>{JSON.stringify({ dns: dnsPreview(draftToDoc(draft)) }, null, 2)}</pre>
      </div>
      <div
        className="pc-panel"
        style={{ display: "flex", flexWrap: "wrap", gap: 24 }}
      >
        <label style={{ display: "flex", flexDirection: "column", gap: 6 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            代理侧域名解析
          </Typography.Text>
          <Select
            style={{ width: 200 }}
            value={dns.proxy_resolution}
            onChange={(v) =>
              onChange({
                ...dns,
                proxy_resolution:
                  v as DnsIntent["proxy_resolution"],
              })
            }
            options={(
              ["client_supported_proxy", "client_default"] as const
            ).map((r) => ({ value: r, label: RESOLUTION_LABELS[r] }))}
          />
        </label>
        <label
          style={{ display: "flex", alignItems: "center", gap: 8 }}
        >
          <Switch
            checked={dns.ipv6}
            onChange={(checked) =>
              onChange({ ...dns, ipv6: checked })
            }
          />
          启用 IPv6
        </label>
      </div>
    </div>
  );
}
