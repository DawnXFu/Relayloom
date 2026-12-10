# Relayloom · Windows x64 第三方依赖与许可说明

Relayloom 项目本身采用 **Mozilla Public License 2.0（`MPL-2.0`）**，许可原文见仓库根目录 [LICENSE](../LICENSE)。版本来自 [go.mod](../go.mod) 与 [frontend/package-lock.json](../frontend/package-lock.json)。构建发布包时，`LICENSE` 与完整 `THIRD_PARTY_LICENSES.md` 会自动内嵌进 `relayloom.exe`，可在软件「设置 → 查看开源许可」中查看。

## Go 宿主

| 依赖 | 固定版本 | 上游许可与范围 |
|---|---|---|
| Go 标准库及运行时 | 1.27.4 | BSD-3-Clause，取自 GOROOT 的 LICENSE、PATENTS |
| Wails v3 | 3.1.0 | MIT，Windows 宿主与 WebView2 桥接 |
| google/uuid | 1.6.0 | BSD-3-Clause |
| go.yaml.in/yaml/v3 | 3.0.6 | MIT 及 Apache-2.0，保留 LICENSE 和 NOTICE |
| golang.org/x/sys、golang.org/x/text | 0.51.0、0.44.0 | BSD-3-Clause，随原文保留 PATENTS |
| modernc.org/sqlite | 1.64.0 | 驱动 BSD-3-Clause，SQLite 上游为公有领域，保留 LICENSE-SQLITE 及组件通知 |
| modernc.org/libc、mathutil、memory | 1.80.1、1.7.1、1.12.1 | BSD-3-Clause 及各模块的第三方通知，含 libc 中的 musl MIT 通知 |
| go-ole/go-ole | 1.3.0 | MIT |
| dustin/go-humanize、mattn/go-isatty、ncruces/go-strftime | 1.1.0、0.0.24、1.1.0 | MIT |
| remyoudompheng/bigfft | 0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause |

`go list -mod=readonly -tags production -deps` 从 Windows 构建入口枚举 14 个第三方模块。锁中的 coder/websocket 1.8.14、ebitengine/purego 0.11.1、godbus/dbus/v5 5.2.2 与 golang.org/x/term 0.46.0 未出现在本次 Windows 链接依赖集合。Wails 绑定生成 CLI 属开发工具。

## 前端嵌入资源

| 依赖 | 固定版本 | 许可 |
|---|---|---|
| React、React DOM | 19.3.1 | MIT，两包必须同版本，react-dom 仅接受与之完全一致的 react |
| Ant Design、Ant Design Icons | 6.7.2、6.3.4 | MIT |
| TanStack React Query、Query Core | 5.108.6 | MIT |
| @wailsio/runtime | 3.1.0 | MIT，与同版本 Go Wails 许可原文一致（该 npm 包不附许可文件） |
| @ant-design/icons-svg、@ant-design/cssinjs | 4.6.0、2.2.0 | MIT，图标原文与 @ant-design/icons 包附许可一致；antd 6.7.2 子树内另嵌 cssinjs 2.1.2 |
| @rc-component 系列、Babel runtime、dayjs、scheduler 等 | 见 npm 锁文件 | MIT，候选按锁文件收录 77 个非 dev 条目及其版本，覆盖运行依赖和其中的类型包（scheduler 0.28.0、dayjs 1.11.23） |
| Node、npm、TypeScript、Vite、Rolldown、Lightning CSS | 24.21.0、11.19.0、7.0.2、8.4.1、1.3.4、1.33.0 | 构建期依赖。Node 以 MIT 为主并有第三方通知，npm 为 Artistic-2.0，TypeScript 及其平台二进制为 Apache-2.0，Vite 与 Rolldown 为 MIT，Lightning CSS 及其平台绑定为 MPL-2.0 |

本次使用的 Vite 8.4.1 工具链包含 Rolldown 1.3.4 与 Lightning CSS 1.33.0，锁中不再解析 esbuild 与 rollup；TypeScript 7.0.2 为原生编译器，锁中另附 20 个可选平台二进制包（Apache-2.0），Windows 构建机只安装 win32-x64。这些构建期依赖不进入嵌入清单：`Write-ThirdPartyLicenses` 只遍历锁中的非 dev 条目。`is-mobile` 5.0.0 的 MIT 通知取自锁定包的 README。Wails 和图标 SVG 的来源通过对应 npm 版本的 `gitHead` 复核。 [Wails](https://github.com/wailsapp/wails) · [Ant Design Icons SVG 许可](https://github.com/ant-design/ant-design-icons/blob/7f2516ac91226d2b41f93b35cb5197c8d94f7189/LICENSE) · [is-mobile 许可](https://github.com/juliangruber/is-mobile/blob/2708dd8f07d91f354a46b8dff3053abb6b840067/README.md#license)

## 系统运行时与外部程序

- Windows 10 / 11 x64 分发包使用系统已安装的 Microsoft Edge WebView2 Runtime，不随包携带运行时或其安装程序。
- Relayloom 仓库及便携分发包遵循零内核二进制分发原则，**不随包携带任何外部代理内核二进制**（如 `sing-box`、`Mihomo` 或 `Xray-core`）。来源导入、配置编排、三格式导出及本机订阅交付均不依赖外部内核即可运行；如需使用可选的主动连通性检测，用户可在设置页按需下载经清单校验的官方内核或显式信任本地导入的 `.exe`（存放于 `%LOCALAPPDATA%\Relayloom\kernels\`）。

## 内置标准规则包

- **离线版**随程序分发 MIT 域名快照，来源为 [v2fly/domain-list-community 修订 929dd312c5623cffd099c09e3a9b771a8641cbbe](https://github.com/v2fly/domain-list-community/tree/929dd312c5623cffd099c09e3a9b771a8641cbbe/data)。保留 [上游 MIT 许可原文](../internal/domain/resources/offline_domains.LICENSE) 及 `Copyright (c) 2018-2019 V2Ray`，并写入便携包的 `THIRD_PARTY_LICENSES.md`。导出包含该快照条目的规则包时附带同一许可。
- 专项分类从同名数据入口展开无属性过滤的 `include:`，保留可表达的域名后缀、精确域名与关键词，规范为小写并去重，按 Relayloom 原子规则校验。广告、中国大陆域名及境外域名精选自同一修订。离线中国大陆 IP 仅含[阿里公共 DNS](https://alidns.com/)的四个公开地址。LAN 为项目整理的 11 条本地规则。
- **远程版**提供 [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) 的 Mihomo `.mrs` 和 [SagerNet/sing-geosite](https://github.com/SagerNet/sing-geosite) / [SagerNet/sing-geoip](https://github.com/SagerNet/sing-geoip) 的 sing-box `.srs` 文件地址。MetaCubeX 仓库及 SagerNet 转换工具的许可为 GPL-3.0 系列，数据来源和通知见各上游。此候选仅交付 URL 定义，由目标客户端下载。Geo 版同样只交付分类引用。
