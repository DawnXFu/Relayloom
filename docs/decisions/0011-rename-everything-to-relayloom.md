# 决策 0011：全面弃用旧名称与技术标识

日期：2026-11-26 · 状态：已确认（用户指示“弃用旧名称和代码，按照新的项目来进行”）

## 决定

旧名称不再出现在本项目的任何入口：目录、界面、安装包、数据目录、环境变量、Python 包名一律使用产品名 **Relayloom**。映射如下。

| 旧 | 新 |
|---|---|
| 目录 `2026-11-26_Proxy-Converter-Stack` | `2026-11-26_Relayloom` |
| 界面/窗口/托盘 `Proxy Converter` | `Relayloom` |
| 数据目录 `%LOCALAPPDATA%/ProxyConverterStack/` | `%LOCALAPPDATA%/Relayloom/` |
| 自检数据目录 `ProxyConverterStackSelfcheck` | `RelayloomSelfcheck` |
| 可执行文件 `ProxyConverter.exe`、包标签 `ProxyConverter-<ver>` | `Relayloom.exe`、`Relayloom-<ver>` |
| Python 包 `proxy_converter`、发行名 `proxy-converter-backend` | `relayloom`、`relayloom-backend` |
| 桌面包 `proxy-converter-desktop` | `relayloom-desktop` |
| 环境变量前缀 `PC_`（本项目的） | `RL_` |
| 实验开关 `--pc-experiment` | `--rl-experiment` |

Windows 自身的常量（`PC_PE_IMAGE_DATA_OBJID`、`PC_SP_OPUS_INFO_OBJID`、`PC_INDIVIDUAL_SP_KEY_PURPOSE_OBJID`、`PC_STATEMENT_TYPE_OBJID`、`PC_INDIRECT_DATA_OBJID`）与 `IPC_FAILED` 错误码保持原名。

## 同时弃用的代码

- 旧构建证据 `desktop/evidence/` 与 `desktop/checks.*.manifest.json`：来自上一代构建，无法在当前代码上自证，全部删除。
- 旧自检脚本 `selfcheck*.mjs`、`check-*.py|mjs`、`verify-portable.py`、`scripts/kernel-handshake/`、`seed-issue43-workspace.py`：与已删除的 Issue 与证据绑定。保留 `build-portable.py` 与 `stamp-exe-version.mjs`（便携包构建仍需要）。
- `backend/tests/test_kernel_handshake_report.py`：只为校验已删除的证据而存在。

产品文档中引用旧实测的地方改为“随旧仓库归档”，不删除结论本身；结论的有效性以新旧构建的差异为界，重新验证时另记证据。

## 影响

数据目录改名对新产品没有迁移负担（无存量用户数据）。旧仓库仍是只读归档，历史证据在那里可查。
