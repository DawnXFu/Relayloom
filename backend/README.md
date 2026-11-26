# 内部业务后端

FastAPI 由桌面主进程启动和回收，管理来源、配置、策略、生成和不可变配置版本；节点解析、适配器与受控存储仍在后端。节点链接输出支持 VLESS、VMess、Shadowsocks（包括 Shadowsocks 2022）、Trojan 和 Hysteria 2；内联节点输入仍仅支持 VLESS。用户入口见 [根 README](../README.md)，桌面启动协议见 [launch.py](../desktop/backend/launch.py)。本目录不提供另一套网页产品。

开发依赖与检查：

```powershell
uv sync --project backend
uv run --project backend pytest -q backend/tests
```

HTTP 契约为 [contracts/openapi.yaml](../contracts/openapi.yaml)，渲染端类型输出在 desktop/src/api/generated/。PC_RUN_DIR、PC_RUNTIME_TOKEN、PC_INSTANCE_ID、PC_CONTRACT_PATH 和 app://desktop Origin 由拥有进程传入，端口由操作系统分配。HTTP 层仍检查授权、会话/CSRF、Host/Origin、修订与幂等键；不因 loopback 而取消安全门槛。

| 模块 | 用途 |
|---|---|
| src/proxy_converter/web | 协议、路由、DTO、授权/会话和错误映射 |
| application | 来源、配置 CRUD、固定策略修订、逐目标生成、不可变版本及退出闸门 |
| core | 节点解析、策略编译与语义校验 |
| adapters | Mihomo 完整配置 / sing-box 完整配置 / 节点链接与二维码 |
| storage | 状态事务、密钥、实例锁与产物 |
| tests | 仅合成输入的契约、业务、安全与恢复检查 |

不读取真实节点或订阅，不访问 VPS。旧 backend/runtime 作为用户既有数据保留；桌面始终显式传入自己的独立数据目录。

配置以有序来源引用和已保存的策略修订为生成输入；配置级 `regions`、`excluded` 设置整体覆盖来源设置。`POST /generations` 只接受 `config_id`、`config_revision`、可选 `targets`/`retry_of`，当前支持 Mihomo、节点链接/二维码和 sing-box 三个目标。只有选择 `node_links` 或 `singbox` 时才在任务开始时抓取订阅；只生成 `mihomo` 时不取数，订阅仍写成由客户端运行期拉取的 `proxy-providers`。抓取失败或订阅容器无效时，才回退到在所选目标间共享的加密最新可用快照。结构有效的混合 URI 列表即使个别节点无法无损表示，也会保存为新的可用快照。节点链接/二维码输出支持 VLESS、VMess、Shadowsocks（包括 Shadowsocks 2022）、Trojan 和 Hysteria 2；sing-box 输出保留可忠实表达的策略组、路由、DNS、节点传输与安全设置，活动规则集接受源 JSON 或 `.srs`。无法表达的节点逐项跳过并附带脱敏诊断，兼容节点继续导出；节点链接诊断来源与节点名，sing-box 诊断来源标识与节点序号。缺少必要出口或关键行为无法表达时，只有 sing-box 目标失败。快照失败状态、快照时间和脱敏原因保存在任务记录中；无可用快照只会让依赖订阅的节点链接和 sing-box 目标失败。提交时固定配置、策略版本、来源簿、个人规则和能力修订；逐目标发布 `/versions` 中的不可变产物，下载按索引与 SHA-256 复验。`GET /session` 返回 `api_version: "2"` 与目标能力和限制；设备、旧发布、来源迁移、独立能力端点和内联节点 PUT 已移除。新工作区采用 `schema: 2`；已有 `schema: 1` 工作区启动时会先备份，再迁移并保留历史版本产物。
