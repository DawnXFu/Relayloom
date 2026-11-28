# 桌面应用

Electron + React + Vite 工作台，五个页签：配置管理、来源、统一策略、生成检查、配置版本。配置以有序来源和固定策略修订生成 Mihomo YAML、sing-box JSON、节点链接与二维码；默认选择全部三个目标。sing-box JSON 使用 loopback-only `127.0.0.1:2080` mixed inbound，只映射可忠实表达的策略语义，遇到不支持项时仅 sing-box 目标失败并显示诊断。默认 `geo-split` 的三个规则源没有 `singbox_url`，三目标生成因此会是 `partial`；补齐 URL 后仍可能因默认 GeoIP 与解析器失败。

没有设备实体、历史发布页或自动恢复指针。FastAPI 是受主进程管理的内部业务进程，不依赖网页服务或旧 CLI。

- [当前架构与开发入口](../README.md)
- [实现基线](../docs/technical-design/current/implementation-baseline.md)
- [设计基线与原型](../DESIGN.md)

## 开发

仓库根目录运行：

```powershell
uv sync --project backend
npm --prefix desktop ci
```

然后：

```powershell
npm --prefix desktop run typecheck
npm --prefix desktop run build
npm --prefix desktop start
npm --prefix desktop run contract:check
```

解释器默认从 `backend/.venv` 选取，开发时可用 `RL_PYTHON` 覆盖。程序加载本地 `dist` 资源，保存使用原生对话框。

## 模块与数据

| 路径 | 用途 |
|---|---|
| `src/app`、`src/features` | 本地路由、主题、启动状态和五页交互 |
| `src/api/client.ts`、`src/types.ts` | 类型化具名操作；HTTP 类型由契约生成 |
| `electron/main.cjs`、`preload.cjs` | 单实例、窗口/托盘、后端归属、受限 IPC、会话、下载与退出 |
| `scripts/build-portable.py`、`scripts/stamp-exe-version.mjs` | 便携包构建与版本戳 |

业务数据位于 `%LOCALAPPDATA%/Relayloom/` 的 `data`、`logs`、`profile` 三个子目录。首次启动创建空数据，不读取、不导入其它目录的数据；备份必须把状态、密钥和产物视作整体。

## 验证现状

- 静态与契约检查：`backend/tests` 全量用例覆盖 HTTP 契约、生成、策略、来源、启动预检与引用保护。
- 类型检查：`npm --prefix desktop run typecheck`。
- 真实内核、真实客户端导入、便携包安装与强杀恢复的实测记录来自上一代项目的构建，随旧仓库归档，不再作为本项目的验收证据。重新验证需要在当前构建上重跑，结果另行存档。
