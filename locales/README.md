# 共享词典

`zh-CN.json` 与 `en-US.json` 是 Go 端和前端共用的唯一文案来源，**不要手改**。
两份文件由 `node locales/merge.mjs` 从 `parts/*.json` 生成。

## 工作方式

1. 在 `locales/parts/` 下新建或修改一个分片，结构固定为
   `{ "zh-CN": { "key": "文案" }, "en-US": { "key": "Text" } }`。
2. 运行 `node locales/merge.mjs`。
3. 脚本会校验：两种语言的键集合完全一致、`{占位符}` 集合完全一致、同一键不会被两个分片重复定义。任一项不通过都会失败并列出问题。

## 键的写法

- 全小写、点分、ASCII：`<命名空间>.<区域>.<名称>`，例如 `settings.language.label`。
- 命名空间按功能划分：`app` `nav` `common` `language` `tray` `dialog` `workbench`
  `settings` `logs` `diagnostics` `rules` `groups` `sources` `config` `routing` `dns`
  `pack` `template` `geo` `editor` `presentation` `catalog` `err` `diag` `activity`。
- 后端错误统一用 `err.*`；诊断码统一用 `diag.<CODE>.label|reason|impact|action`。
- 插值写成 `{name}`、`{count}`、`{line}`，两种语言的占位符必须一一对应。

## 文案风格

- 中文：简洁、具体，标签不加句号，完整句子以「。」结尾，使用中文标点。
- 英文：标签用 sentence case，句末不加句号；完整句子以句号结尾。
- 不翻译用户数据、品牌名、协议名（`Mihomo`、`sing-box`、`AnyTLS`、`DOMAIN-SUFFIX` 等）。
- 中文与英文都不拼接句子片段，整句交给词典，避免语序问题。

## Go 端

```go
import "relayloom/locales"

locales.T("tray.open", nil)                                  // 当前语言
locales.T("err.source.limit", map[string]string{"limit": "8 MiB"})
problemKey[Foo]("INVALID_INPUT", "err.source.limit", params) // 带 MessageKey 的结构化错误
```

`locales.Resolve("auto")` 会读取 Windows 显示语言，`locales.SetActive` 在语言偏好变化时由
`WorkspaceService.UpdateSettings` 调用。

## 前端

```ts
import { t } from './i18n';        // 纯模块
import { useI18n } from './i18n';  // 需要切换语言后重渲染的组件

t('common.save')
t('logs.retained', { count: 500 })
```

`t` 的键类型是 `keyof typeof zhCN`，写错键名会在 `tsc --noEmit` 阶段报错；
运行时拼出来的键（如 `diag.${code}.reason`）用 `tk(key, params, fallback)`。
