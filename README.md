<div align="center">

<img src="assets/icon.png" width="88" alt="Relayloom">

# Relayloom

**开源、本地优先的 Windows 代理配置管理工作台**

无需自建服务器，也不上传订阅到第三方后端：把订阅、节点、代理组、规则集与分流 / DNS 策略拆成可独立维护的部件，
按配置组合，再为 Mihomo (Clash)、sing-box 与 URI / Base64 客户端编译出可直接导入、并且经过校验的产物。

简体中文 · [English](README_EN.md)

![License](https://img.shields.io/badge/license-MPL--2.0-blue?style=flat-square)
![Platform](https://img.shields.io/badge/platform-Windows%20x64-0078D4?style=flat-square)
![Targets](https://img.shields.io/badge/targets-Mihomo%20%7C%20sing--box%20%7C%20URI-2ea44f?style=flat-square)

</div>

<p align="center">
  <img src="assets/screenshots/zh/config-detail-light.webp" width="100%" alt="配置详情：组成、代理组、分流与 DNS 策略、交付与诊断">
  <br>
  <sub>真实界面截图，由 <code>npm run capture:screenshots --prefix frontend</code> 从内置虚拟工作区生成</sub>
</p>

> **Relayloom 只管理配置。** 它不接管系统代理、TUN、DNS 或实时转发，也不内置内核。
> 生成的订阅交给 Clash Verge Rev、FlClash、mihomo-party、sing-box、Hiddify、Shadowrocket 等客户端拉取使用。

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

- **集中管理来源与节点**：导入订阅链接、节点链接（URI / Base64）以及 Clash / Mihomo、sing-box / Xray 配置，支持 Shadowsocks、VLESS、Trojan、Hysteria2 与 AnyTLS，可定时刷新并保留多连接定义。
- **像搭积木一样组合配置**：把来源、代理组、规则集（支持 `.rlpack.json` 导入导出与内置模板）以及分流 / DNS 策略独立维护、按配置组合，订阅刷新不会冲掉你的本地规则。
- **同源产出多端订阅**：一套配置同时编译出 Mihomo YAML、sing-box JSON（完整规则与策略），以及 URI / Base64（供 Hiddify、Shadowrocket 等同步节点）；不兼容项会直接报错提示，不会悄悄丢规则。
- **自带本机订阅服务**：开启后在本机回环地址提供带令牌校验的订阅链接，客户端直接拉取；有需要也可开启局域网访问。
- **改删有兜底、测速不越权**：删除被引用的规则或节点前会先列出影响范围；可选按需接入 sing-box、mihomo 或 Xray-core 做连通性检测，结果仅供参考，不替你做决定。
- **原生桌面体验**：支持亮 / 暗主题、中英文切换、系统托盘常驻、单实例运行与活动日志。

## 下载与快速上手

当前提供 Windows x64 单文件便携包（需系统已安装 WebView2 运行时，Windows 11 默认自带）：

1. **下载运行**：从 GitHub Releases 下载 `relayloom-v*-windows-x64.zip`，解压出单个 `relayloom.exe` 放到任意目录即可运行。首次启动会自动在开始菜单创建快捷方式，移动 `relayloom.exe` 后也会在启动时自动更新路径；数据统一保存在 `%LOCALAPPDATA%\Relayloom`。可在「设置」里按需开启开机静默自启（`--tray`），不用时点「设置 → 卸载 Relayloom」即可一键移除系统快捷方式与自启项并退出。（未做代码签名，首次运行 SmartScreen 可能会提示。）
2. **导入来源**：在「来源与节点」导入你的订阅链接、节点链接或现有配置文件。
3. **组合并交付**：在「配置」中选好节点、规则与策略，勾选要交付的客户端格式并保存，把底部生成的订阅地址复制到客户端即可拉取使用。

## 从源码构建

<details>
<summary>环境要求与完整命令</summary>

环境要求：

- Windows 10 / 11 x64
- PowerShell 7.4+（`pwsh`，`scripts/*.ps1` 需要；不支持系统自带的 PowerShell 5.1）
- Go（版本见 [go.mod](go.mod)）
- Node.js 24 LTS（CI 锁定 24.21.0 与 npm 11.19.0，见 [frontend/package.json](frontend/package.json)）

```powershell
# 前端依赖与单测
npm ci --prefix frontend
npm test --prefix frontend

# 构建（无发布身份）：输出到 build/out，托盘显示 0.0.0-dev+<commit>
./scripts/build-windows.ps1
./scripts/build-windows.ps1 -Version <x.y.z> -Zip -VerifyBindings

# 发布打包：必须显式版本号、要求工作区干净，输出到 release/
# 只组装产物，不打 tag、不 push、不建 GitHub Release
./scripts/package-windows.ps1 -Version <x.y.z> -Zip

# 同时生成未签名 MSIX（需要 Windows SDK 的 makeappx）
./scripts/package-windows.ps1 -Version <x.y.z> -Zip -Msix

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

# 修改 locales/parts/*.json 文案后重新生成前后端词典（勿手改生成文件）
node locales/merge.mjs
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

- **相比代理客户端**（Clash Verge Rev、FlClash、mihomo-party、sing-box 等）：它们负责跑内核、做系统代理和接管流量；Relayloom 只在它们上游把配置整理好。
- **相比订阅转换工具**（如 Sub-Store、subconverter、sublink-worker）：它们通常需要自建服务或把订阅交给第三方转换后端，并依赖覆写脚本做一次性格式转换；Relayloom 是免部署的本地桌面工作台，不上传明文订阅、不用写脚本，把规则、分组、分流与 DNS 策略作为本地长期资产可视化维护，订阅刷新不会冲掉本地改动，同一套定义也能同时输出给多种客户端。

## 社区与许可

- [变更日志 (CHANGELOG)](CHANGELOG.md)
- [贡献指南 (CONTRIBUTING)](CONTRIBUTING.md)
- [安全策略 (SECURITY)](SECURITY.md)
- [行为准则 (CODE OF CONDUCT)](CODE_OF_CONDUCT.md)
- 开源协议：[MPL-2.0](LICENSE)（`LICENSE` 与 `THIRD_PARTY_LICENSES.md` 已内嵌于 `relayloom.exe`，发行页附 `SHA256SUMS.txt`）
