# Relayloom 前端浏览器回归

在仓库根目录执行以下命令。使用项目指定的 Node 和 npm，先安装 `frontend` 的锁定依赖。

```powershell
npm --prefix frontend run dev:mock
npm --prefix frontend run test:e2e
```

`dev:mock` 在 `http://127.0.0.1:5173` 打开可交互工作区，传入 `-- --open` 可自动打开默认浏览器。页面刷新会还原数据。虚拟来源、探测和交付地址用于展示，浏览器测试无需安装 Wails、运行 Go 服务或访问实际订阅。

工作区包含生产全量配置、失效引用测试配置和空白草稿。生产配置包含受管及手动来源、五种节点协议、嵌套代理组、分流和 DNS 策略、两种交付目标，以及可恢复与不可恢复的抑制记录。失效配置在组成员、固定出口、分流和 DNS 中保留失效引用。公共列表包含独立来源、探测结果、规则集、任务、日志和设置。

`test:e2e` 启动独立 Vite 服务和临时浏览器配置文件，通过本地 DevTools 协议驱动已安装的 Edge 或 Chrome。可将 `RELAYLOOM_E2E_BROWSER` 指向指定浏览器的可执行文件。测试退出时关闭浏览器和服务。用例覆盖八个导航页、配置组成与交付、批量和行内修复、抑制记录清除、引用资源删除选项、减弱动态效果下的下拉框、两个视口的溢出及提示层，以及中英文往返切换。控制台错误、页面异常或未处理的 RPC 会令测试失败。

桥接仅在 Vite 开发服务器收到 `VITE_E2E_MOCK=1` 时启用。生产构建使用真实的 Wails 绑定。浏览器数据为内存模拟，文件选择会返回取消，安装、备份、探测、交付状态及导入使用本地模拟结果。

## 打包桌面真机冒烟（CI 专用）

`npm --prefix frontend run test:desktop-smoke` 用于在干净的 GitHub Actions `windows-latest` 环境中启动构建流程产出的 `build/out/relayloom.exe`（也可用 `RELAYLOOM_DESKTOP_EXE` 指定其他路径），通过 WebView2 DevTools 协议验证核心链路：真实启动渲染 → 切换并保存语言设置写入真实 SQLite → 正常退出 → 重启确认设置持久化，且无控制台/页面异常。该脚本默认拒绝在非 CI 本机运行，避免污染本机真实数据目录。
