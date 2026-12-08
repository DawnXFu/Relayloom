# Relayloom

简体中文 | [English](README_EN.md)

开源、本地优先的代理配置管理工作台。

如果你同时持有多个订阅、自建节点和多个代理客户端，Relayloom 帮你把代理来源、规则、分流策略和 DNS 策略解耦维护，再按配置自动生成并校验各客户端可直接使用的产物。

> 状态：基础版开发中，尚未发布正式版本。当前仅支持 Windows x64。

## 功能

- **来源与节点**：导入订阅链接、节点分享链接和完整的 Clash / Mihomo 配置，识别并保留多个连接定义，支持刷新与独立检测。
- **配置**：配置是组合与交付单位，决定使用哪些来源和节点、哪些代理组、规则集、分流策略和 DNS 策略，并为每个目标格式生成稳定的订阅地址。
- **代理组与规则集**：可视化编辑代理组和规则集，支持规则包导入导出（`.rlpack.json`）和内置地区分流模板。
- **分流与 DNS 策略**：按配置私有维护，支持本地规则、订阅叠加与显式覆盖，并与公共规则集联动。
- **多格式产物**：Mihomo YAML、sing-box JSON、URI / Base64 节点订阅。不支持的语义会明确报错，不会静默降级。
- **独立检测**：可选接入本地 sing-box、Mihomo 或 Xray-core 内核，对节点做连通性检测。检测仅供参考，不会替你做决定。
- **活动日志、中英文界面、托盘常驻、单实例运行。**

Relayloom 只管理配置，不接管系统代理、TUN、DNS 或实时转发。客户端自行导入并更新订阅。

## 下载与运行

正式版发布前请从源码构建，见下文。构建产物 `relayloom.exe` 是免安装单文件，数据保存在当前用户目录，不会改动系统设置。

## 从源码构建

环境要求：

- Windows 10 / 11 x64
- Go（版本见 [go.mod](go.mod)）
- Node.js 24.21.0 与 npm 11.19.0（见 [frontend/package.json](frontend/package.json)）
- WebView2 运行时（Windows 11 自带）

```powershell
# 前端依赖与测试
npm ci --prefix frontend
npm test --prefix frontend

# 构建（无发布身份）：输出到 build/out，托盘显示 0.0.0-dev+<commit>
./scripts/build-windows.ps1
./scripts/build-windows.ps1 -Version 0.2.0 -Zip -VerifyBindings

# 发布打包（必须显式版本号、要求工作区干净，输出到 release/）
# 只组装产物：不打 tag、不 push、不建 GitHub Release
# VERSION 是唯一版本源，-Version 必须与它一致，frontend/package.json 也需同步
./scripts/package-windows.ps1 -Version 0.2.0 -Zip

# 同时生成未签名 MSIX（需要 Windows SDK 的 makeappx）
./scripts/package-windows.ps1 -Version 0.2.0 -Zip -Msix

# 仓库卫生门禁：gofmt、go mod tidy、词典生成、版本一致性与未跟踪产物
./scripts/lint.ps1

# 一键门禁：后端、桌面集成、前端单测、构建与 E2E
./scripts/test.ps1 -All

# 或直接运行 Go 命令
./scripts/test.ps1 -Backend
go test -mod=readonly -tags production ./cmd/... ./internal/domain/... ./internal/application/... ./internal/adapters/... ./internal/infrastructure/... ./internal/architecture/... ./locales
go vet -mod=readonly -tags production ./cmd/... ./internal/...
```

**构建与发布是两条独立流程**：`build-windows.ps1` 永远不写 `release/`、不要求干净工作区、不声明发布版本；`package-windows.ps1` 必须给定版本号、要求工作区干净，注入 PE 资源后会把跟踪文件还原，因此结束后仓库仍然干净。版本号只有一个来源（`VERSION`），tag 与发布动作由人决定。

前端的类型检查与构建：`npm run build --prefix frontend`。

如需在不启动 Go/Wails 后端的情况下预览界面或运行全量浏览器回归：

```powershell
# 启动内置虚拟工作区数据的可交互前端
npm run dev:mock --prefix frontend

# 运行无头 Edge/Chrome 全量前端 E2E 回归
npm run test:e2e --prefix frontend
```

## 项目结构

| 目录 | 内容 |
|---|---|
| `cmd/relayloom/` | Wails 桌面宿主、托盘与单实例 |
| `internal/domain/` | 领域模型与规则 |
| `internal/application/` | 应用服务 |
| `internal/adapters/` | 来源解析、连通性检测与目标格式编译器（`target/{shared,mihomo,singbox,uri}`） |
| `internal/infrastructure/` | 存储、网络、内核管理与 Windows 平台封装 |
| `internal/desktop/` | 前端绑定的 Wails 服务层 |
| `internal/architecture/` | Go 分层依赖边界门禁测试 |
| `frontend/` | React 19 + Vite + Ant Design 前端 |
| `locales/` | 前后端共用的中英文词典，见 [locales/README.md](locales/README.md) |
| `scripts/` | 测试、Windows PE 资源生成与打包脚本 |
| `licenses/` | 第三方许可声明 |

## 国际化

文案统一维护在 `locales/parts/*.json`，运行 `node locales/merge.mjs` 生成 `zh-CN.json` 和 `en-US.json`，请勿手改生成文件。

## 文档与社区

- [变更日志 (CHANGELOG)](CHANGELOG.md)
- [贡献指南 (CONTRIBUTING)](CONTRIBUTING.md)
- [安全策略 (SECURITY)](SECURITY.md)
- [行为准则 (CODE OF CONDUCT)](CODE_OF_CONDUCT.md)

## 许可

[MPL-2.0](LICENSE)。第三方依赖的许可声明随发布包以 `THIRD_PARTY_LICENSES.md` 提供。
</Content>
