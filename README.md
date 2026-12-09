<div align="center">

<img src="assets/icon.png" width="88" alt="Relayloom">

# Relayloom

**开源、本地优先的代理配置管理工作台**

把订阅、节点、代理组、规则集与分流 / DNS 策略拆成可独立维护的部件，按配置组合，
再为每个客户端编译出可直接导入、并且经过校验的产物。

简体中文 · [English](README_EN.md)

![License](https://img.shields.io/badge/license-MPL--2.0-blue?style=flat-square)
![Platform](https://img.shields.io/badge/platform-Windows%20x64-0078D4?style=flat-square)
![Targets](https://img.shields.io/badge/targets-Mihomo%20%7C%20sing--box%20%7C%20URI-2ea44f?style=flat-square)
![Status](https://img.shields.io/badge/status-0.1.0%20preview-orange?style=flat-square)

</div>

<p align="center">
  <img src="assets/screenshots/zh/config-detail-light.webp" width="100%" alt="配置详情：组成、代理组、分流与 DNS 策略、交付与诊断">
  <br>
  <sub>真实界面截图，由 <code>npm run capture:screenshots --prefix frontend</code> 从内置虚拟工作区生成</sub>
</p>

> **Relayloom 只管理配置。** 它不接管系统代理、TUN、DNS 或实时转发，也不内置内核。
> 生成的订阅交给 Clash Verge Rev、FlClash、mihomo-party、sing-box 等客户端拉取使用。

## 为什么需要它

| 常见做法 | 代价 |
| --- | --- |
| 每个客户端各存一份订阅，规则写死在客户端里 | 换客户端等于重做一遍，规则无法复用 |
| 订阅一刷新，本地改过的规则和分组被覆盖 | 每次更新都要手工修补，且难以复盘 |
| 想同时用多个客户端，就得各自维护一份配置 | 几份配置逐渐分叉，同一份策略行为不一致 |

Relayloom 把这两件事分开：**来源、代理组、规则集、分流策略、DNS 策略各自独立维护，
由「配置」决定如何组合，再按目标格式编译。** 订阅更新只影响来源层，不会冲掉你的规则与分组；
同一个组合可以同时产出多个客户端格式，行为来自同一份定义。

## 功能

- **来源与节点**：导入订阅链接、节点分享链接和完整的 Clash / Mihomo 配置；保留多个连接定义，支持定时刷新、逐节点检测与单源检测。
- **配置**：配置是组合与交付单位，决定使用哪些来源与节点、绑定哪些代理组、规则集、分流策略和 DNS 策略，并为每个目标格式生成稳定的订阅地址。
- **代理组与规则集**：可视化编辑，支持规则包导入导出（`.rlpack.json`）、内置地区分流模板与规则集排序。
- **分流与 DNS 策略**：按配置私有维护，支持本地规则优先、订阅上游叠加、显式覆盖，并提供生效顺序预览。
- **多格式产物**：Mihomo YAML、sing-box JSON、URI / Base64 节点订阅。不支持的语义会明确报错，不会静默降级。
- **引用完整性**：删除被引用的对象前先给出影响范围，可选择保留失效标记、批量替换为其他对象，或清理可安全移除项。
- **本机订阅服务**：在回环地址上提供带 Bearer token 的订阅端点，客户端直接拉取；可开启局域网访问。
- **独立检测**：可选接入 sing-box、mihomo 或 Xray-core 内核做连通性检测（应用内按固定版本下载，或导入并显式信任本地可执行文件）。检测仅供参考，不替你做决定。
- **桌面体验**：活动日志、中英文界面、亮色 / 暗色主题、托盘常驻、单实例运行。

## 下载与运行

0.1.0 是预览版，仅提供 Windows x64 免安装单文件：

1. 解压 `relayloom-v0.1.0-windows-x64.zip`，运行其中的 `relayloom.exe`。
2. 数据保存在 `%LOCALAPPDATA%\Relayloom-v2`，不改动系统设置，不写注册表。
3. 包内 `SHA256SUMS.txt` 覆盖便携目录中的每个文件；`THIRD_PARTY_LICENSES.md` 是第三方许可声明。

> 二进制未做代码签名，Windows SmartScreen 首次运行可能提示风险。

需要 WebView2 运行时（Windows 11 自带，Windows 10 通常已随 Edge 安装）。

## 从源码构建

<details>
<summary>环境要求与完整命令</summary>

环境要求：

- Windows 10 / 11 x64
- Go（版本见 [go.mod](go.mod)）
- Node.js 24.21.0 与 npm 11.19.0（见 [frontend/package.json](frontend/package.json)）

```powershell
# 前端依赖与单测
npm ci --prefix frontend
npm test --prefix frontend

# 构建（无发布身份）：输出到 build/out，托盘显示 0.0.0-dev+<commit>
./scripts/build-windows.ps1
./scripts/build-windows.ps1 -Version 0.1.0 -Zip -VerifyBindings

# 发布打包：必须显式版本号、要求工作区干净，输出到 release/
# 只组装产物，不打 tag、不 push、不建 GitHub Release
./scripts/package-windows.ps1 -Version 0.1.0 -Zip

# 同时生成未签名 MSIX（需要 Windows SDK 的 makeappx）
./scripts/package-windows.ps1 -Version 0.1.0 -Zip -Msix

# 仓库卫生门禁：gofmt、go mod tidy、词典生成、版本一致性与未跟踪产物
./scripts/lint.ps1

# 一键门禁：后端、桌面集成、前端单测、构建与 E2E
./scripts/test.ps1 -All
```

**构建与发布是两条独立流程。** `build-windows.ps1` 永远不写 `release/`、不要求干净工作区、不声明发布版本；
`package-windows.ps1` 必须给定版本号、要求工作区干净，注入 PE 资源后会把跟踪文件还原，因此结束后仓库仍然干净。
版本号只有一个来源（`VERSION`），`frontend/package.json` 必须与之同步；tag 与发布动作由人决定。

前端类型检查与构建：`npm run build --prefix frontend`。不启动 Go / Wails 后端时也可以预览界面或跑浏览器回归：

```powershell
# 使用内置虚拟工作区数据启动可交互前端
npm run dev:mock --prefix frontend

# 运行无头 Edge / Chrome 全量前端 E2E 回归
npm run test:e2e --prefix frontend

# 重新生成 README 截图（中英文 × 明暗）
npm run capture:screenshots --prefix frontend
```

</details>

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
| `assets/screenshots/` | README 截图，由前端 E2E 虚拟工作区生成 |
| `scripts/` | 测试、Windows PE 资源生成与打包脚本 |
| `licenses/` | 第三方许可声明 |

## 与这类工具的关系

Relayloom 不是代理客户端的替代品，而是它们的上游：

- **客户端**（Clash Verge Rev、FlClash、mihomo-party、sing-box）负责接管流量、跑内核、做系统代理和 TUN。Relayloom 不碰这些。
- **订阅转换服务**（例如 Sub-Store）把一份订阅转成另一种格式。Relayloom 更进一步：规则、分组、分流与 DNS 都是本地可长期维护的对象，不依附于某次订阅刷新。
- 你可以让 Relayloom 同时为多种客户端产出各自格式的订阅，行为都来自同一份定义。

## 状态

0.1.0 预览版，仅 Windows x64。已知边界：

- 只做配置管理与产物编译，不做转发、不内置内核。
- 未签名；发布产物由 `scripts/package-windows.ps1` 从 `VERSION` 组装，`SHA256SUMS.txt` 覆盖全部文件。
- 变更历史见 [CHANGELOG](CHANGELOG.md)；计划与验收口径见 [docs/](docs/README.md)。

## 文档与社区

- [变更日志 (CHANGELOG)](CHANGELOG.md)
- [贡献指南 (CONTRIBUTING)](CONTRIBUTING.md)
- [安全策略 (SECURITY)](SECURITY.md)
- [行为准则 (CODE OF CONDUCT)](CODE_OF_CONDUCT.md)
- [项目文档 (docs/)](docs/README.md)

## 国际化

文案统一维护在 `locales/parts/*.json`，运行 `node locales/merge.mjs` 生成 `zh-CN.json` 和 `en-US.json`，请勿手改生成文件。

## 许可

[MPL-2.0](LICENSE)。第三方依赖的许可声明随发布包以 `THIRD_PARTY_LICENSES.md` 提供。
