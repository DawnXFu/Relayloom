# Relayloom · Windows x64 候选依赖与许可

2026-11-29 · G4 开发候选。版本来自 [Go 模块锁](../../go.mod) 与 [npm 锁](../../frontend/package-lock.json)。候选目录的 `THIRD_PARTY_LICENSES.md` 在构建时附随相应版本的许可和通知原文。

## Go 宿主

| 依赖 | 固定版本 | 上游许可与范围 |
|---|---|---|
| Go 标准库及运行时 | 1.27.4 | BSD-3-Clause，取自 GOROOT 的 LICENSE、PATENTS |
| Wails v3 | 3.0.0 | MIT，Windows 宿主与 WebView2 桥接 |
| google/uuid | 1.6.0 | BSD-3-Clause |
| go.yaml.in/yaml/v3 | 3.0.4 | MIT 及 Apache-2.0，保留 LICENSE 和 NOTICE |
| golang.org/x/sys、golang.org/x/text | 0.49.0、0.42.0 | BSD-3-Clause，随原文保留 PATENTS |
| modernc.org/sqlite | 1.63.0 | 驱动 BSD-3-Clause，SQLite 上游为公有领域，保留 LICENSE-SQLITE 及组件通知 |
| modernc.org/libc、mathutil、memory | 1.80.1、1.7.1、1.12.1 | BSD-3-Clause 及各模块的第三方通知，含 libc 中的 musl MIT 通知 |
| go-ole/go-ole、adrg/xdg | 1.3.0、0.5.3 | MIT |
| dustin/go-humanize、mattn/go-isatty、ncruces/go-strftime | 1.1.0、0.0.24、1.1.0 | MIT |
| remyoudompheng/bigfft | 0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause |

`go list -mod=readonly -tags production -deps` 从 Windows 构建入口枚举 15 个第三方模块。锁中的 coder/websocket 1.8.14、godbus/dbus/v5 5.2.2 和 mattn/go-colorable 0.1.14 未出现在本次 Windows 链接依赖集合。Wails 绑定生成 CLI 属开发工具。

## 前端嵌入资源

| 依赖 | 固定版本 | 许可 |
|---|---|---|
| React、React DOM | 19.2.7 | MIT |
| Ant Design、Ant Design Icons | 6.6.6、6.3.4 | MIT |
| TanStack React Query、Query Core | 5.108.4 | MIT |
| @wailsio/runtime | 3.0.0 | MIT，与同版本 Go Wails 许可原文一致 |
| @ant-design/icons-svg、@ant-design/cssinjs | 4.6.0、2.2.0 | MIT，图标原文与 @ant-design/icons 包附许可一致 |
| @rc-component 系列、Babel runtime、dayjs、scheduler 等 | 见 npm 锁文件 | MIT，候选按锁文件收录 74 个非 dev 条目及其版本，覆盖运行依赖和其中的类型包 |
| Node、npm、TypeScript、Vite、esbuild | 24.21.0、11.19.0、5.9.3、7.3.8、0.28.1 | 构建期依赖。Node 以 MIT 为主并有第三方通知，npm 为 Artistic-2.0，TypeScript Apache-2.0，Vite 与 esbuild MIT |

`is-mobile` 5.0.0 的 MIT 通知取自锁定包的 README。Wails 和图标 SVG 的来源通过对应 npm 版本的 `gitHead` 复核。 [Wails](https://github.com/wailsapp/wails) · [Ant Design Icons SVG 许可](https://github.com/ant-design/ant-design-icons/blob/7f2516ac91226d2b41f93b35cb5197c8d94f7189/LICENSE) · [is-mobile 许可](https://github.com/juliangruber/is-mobile/blob/2708dd8f07d91f354a46b8dff3053abb6b840067/README.md#license)

## 系统运行时与外部程序

- Windows 11 x64 候选使用系统已安装的 Microsoft Edge WebView2 Runtime。候选未携带运行时或其安装程序。干净系统中的运行时发现、安装路径及显示行为由 G5 复核。
- 按 [0029](../decisions/0029-g5-anytls-bundled-kernel-and-presets.md) 授权，Windows 便携候选包在 `kernels/sing-box.exe` 随包携带经 G5 批次 B 安全签核的官方 `sing-box v1.14.6`（GPL-3.0-or-later，SHA-256 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`），用于可选的主动连通性检测；随包附带 `kernels/SING_BOX_LICENSE.txt`，并在 `THIRD_PARTY_LICENSES.md` 列出许可原文与官方对应源码归档（`https://github.com/SagerNet/sing-box/releases/tag/v1.14.6`）。Git 仓库本身不存放内核二进制；用户仍可在设置页覆盖自定义 `.exe`。Mihomo（GPL-3.0）仍仅作真实客户端验收目标，不随包分发。 [0026](../decisions/0026-single-detection-kernel-and-surface-simplification.md) · [0029](../decisions/0029-g5-anytls-bundled-kernel-and-presets.md) · [版本及许可边界](../technical-design/dependency-baseline.md)
- 产品本身的分发条款、最终通知、包签名和分发由 G6 审核。

## 0037 标准规则包

- **离线版**随程序分发 MIT 域名快照，来源为 [v2fly/domain-list-community 修订 929dd312c5623cffd099c09e3a9b771a8641cbbe](https://github.com/v2fly/domain-list-community/tree/929dd312c5623cffd099c09e3a9b771a8641cbbe/data)。保留 [上游 MIT 许可原文](../../internal/domain/resources/offline_domains.LICENSE)及 `Copyright (c) 2018-2019 V2Ray`，并写入便携包的 `THIRD_PARTY_LICENSES.md`。导出包含该快照条目的规则包时附带同一许可。
- 专项分类从同名数据入口展开无属性过滤的 `include:`，保留可表达的域名后缀、精确域名与关键词，规范为小写并去重，按 Relayloom 原子规则校验。广告、中国大陆域名及境外域名精选自同一修订。离线中国大陆 IP 仅含[阿里公共 DNS](https://alidns.com/)的四个公开地址。LAN 为项目整理的 11 条本地规则。
- **远程版**提供 [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) 的 Mihomo `.mrs` 和 [SagerNet/sing-geosite](https://github.com/SagerNet/sing-geosite) / [SagerNet/sing-geoip](https://github.com/SagerNet/sing-geoip) 的 sing-box `.srs` 文件地址。MetaCubeX 仓库及 SagerNet 转换工具的许可为 GPL-3.0 系列，数据来源和通知见各上游。此候选仅交付 URL 定义，由目标客户端下载。Geo 版同样只交付分类引用。
