# G1 上下游调研综合与产品决策交接

日期：2026-11-27。资料依据为主会话中用户上传的两份完整正文：《Relayloom G1-UPSTREAM 上游订阅服务与输入兼容性专项调研》《Relayloom G1-DOWNSTREAM 下游客户端市场与内核兼容性专项调研》，公开资料截止 2026-11-27。本文是综合摘记而非原报告或实测证据包。两个原报告提及的 ZIP、详细矩阵和复现文件本轮未取得，不声称已归档或执行。仓库 results/ 当时仅见 upstream/fixtures/collect-repos.ps1、repo-snapshot.json 与 downstream/fixtures/market-snapshot.csv。产品已确认结论以 [0016](../decisions/0016-source-entry-node-and-compatibility.md) 为准。

## 上游
- 商业面板按 V2Board/Xboard 和 SSPanel-UIM 等技术谱系研究，自建面板包括 S-UI、3X-UI、Marzban、Hiddify Manager；Sub-Store/subconverter 作为转换能力参考。不能以开源 stars 或门户技术分布推断实际订阅市场份额。
- 请求身份与响应格式有关：V2Board 先 flag 后 UA；Xboard 有 clientName/clientVersion/userAgent；S-UI 的 format 参数与 UA，3X-UI 的格式参数和 UA，Marzban 的路径/Accept/UA，Hiddify Manager dev 的多入口及 /auto。开发线设计不等于稳定版本保证。真实商业服务不同请求是否有节点数量/参数差异尚未采样。
- 输入可为 YAML/JSON、标准及 URL-safe Base64、单/多 URI 等；不能丢弃 transport/security/未知字段。服务元信息（Subscription-Userinfo 等）独立于节点数据；字段缺失、零值、不合法值不同，具体含义需按证据判断。
- 区分检查成功、有效获取、节点数据变化、元信息变化及请求身份变化；HTTP 200 不等于成功，304 需有对应缓存；正常减少不等于失效。完整响应的部分解析失败保留原始记录及诊断，整份坏响应保护旧数据。
- 输入抓取需考虑不可信响应体、压缩/重定向、超时与敏感信息；具体安全策略需兼顾用户合法自建及本地来源，不在此冻结。

## 下游
| 路线 | 代表 | 边界 |
|---|---|---|
| Mihomo/Clash | Clash Verge Rev、FlClash、Clash Party | 完整 YAML 候选，GUI 可能覆写 |
| 原生 sing-box | sing-box 客户端 | 完整 JSON，版本/schema 演进 |
| Xray/多内核 | v2rayN、v2rayNG | 节点订阅和各自核心配置；记录实际选核 |
| Hiddify | Hiddify App | 多格式节点解析不等于完整策略导入；fork 非原生 sing-box |
| Apple 独立引擎 | Stash、Shadowrocket、Surge、Loon、Quantumult X | 独立语义，闭源需黑盒实测 |
| 路由器壳层 | OpenClash、Nikki、HomeProxy | 系统网络/覆写会改变行为，不能继承桌面 PASS |

- 报告记录 Mihomo 1.19.34、sing-box 1.14.4（1.15 alpha）、Hiddify 5.9.15、Clash Verge Rev 2.5.10、FlClash 0.9.5 为观察版本，并非 Relayloom 承诺版本。报告中的 stars、下载量、评分只作采用度代理。
- 下游报告推荐 P0 Mihomo YAML + 通用节点订阅、P1 sing-box JSON；主会话考虑长期策略管理提出完整 YAML 和 JSON 并列，并获用户确认纯节点订阅亦纳入 MVP。三种格式均为已确认产品目标，不能等同实测通过。
- 兼容声明区分格式识别、节点连接、策略表达、运行语义；完整产物目标需验证真实执行。不把 Hiddify 默认节点提取或 GUI 导入成功当完整策略生效。

## 验证缺口（未通过/未执行不得混为失败）
| 验证项 | 状态及后续证据 |
|---|---|
| 上游授权样本 | 未实测同源 UA/query/Accept 差异、设备限制、真实异常/套餐信息；仅用合法授权样本，脱敏 |
| 版本封印 | SSPanel-UIM HEAD、Xboard 完整 SHA、部分 renderer/router 不可变链接待补；稳定/开发线分开 |
| 解析及更新 | 合成 fixture 尚未运行 Relayloom；验证标准/URL-safe Base64、混合行、YAML/JSON、HTML/空/截断、元信息变化、入口独立和归并冲突 |
| 目标静态校验 | 固定版本对当前生成物执行内核检查，记录输入摘要、版本、实际输出 |
| UDP 安全 | 旧项目 Mihomo UDP 命中 TCP-only 组可能继续匹配 DIRECT 为历史风险，不是本项目 PASS；P0 实测首匹配、禁止意外直连、日志/实际出口 |
| 远程规则/provider | 初次加载、定时/主动刷新、缓存重启、404/超时/坏内容、旧缓存保护需复现 |
| GUI/系统运行 | 比较原产物、GUI 生效配置、日志/实际 TCP UDP DNS；Windows 首发优先，其他系统与闭源/路由器按批准范围另验 |
| 检测 | 开源内核/工具复用方案、许可、协议覆盖、真实 TCP/UDP 测试、出口 IP/地理位置、目标故障分类、隔离、并发/超时待技术验证 |

## 阶段结论
公开生态调研正文已汇合并支持 PP-06/07 产品审核；原始报告全文及完整成果包的本地归档仍待补，详细矩阵与运行验证未验收。G1 下一轮从 PP-09 引用与复制边界开始，不重复已确认的 PP-01~08 核心需求。实际兼容性声明待验证；整体 PRD/MVP 冻结仍待用户批准。

## 0018 冻结后状态

G1 已于 2026-11-27 获用户整体批准；上文 PP-09 及待冻结描述为历史。原始证据包与真实兼容实测仍待补，归 G3；不启动 G2/G3。
