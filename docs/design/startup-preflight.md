# 启动预检审计

`preflight(run_dir)` 在 `Workspace` 构造前运行，只读、不写任何文件。任一条不满足都拒绝启动，并保留目录原样，便于从备份恢复。实现见 `backend/src/relayloom/storage/workspace.py`，用例见 `backend/tests/test_i01_preflight.py`。

| # | 现场 | 判定 | 拒绝异常 | 为什么不能自动修复 |
|---|---|---|---|---|
| 1 | `state.json` 缺失，目录仍有 `private/` 密钥或 `releases/` | 拒绝 | `StateMissingError` | 空索引启动后，恢复清扫会删除全部已发布产物 |
| 2 | `state.json` 损坏/非 JSON | 隔离重命名后拒绝 | `CorruptStateError` | 重置索引同样会抹掉产物；字节留在 `.corrupt-*` 里可取证 |
| 3 | `state.json` 含密封密钥，`private/master.key` 缺失 | 拒绝 | `SecretKeyUnavailableError` | 生成新密钥会让既有密文永久不可解 |
| 4 | 密封密钥无法由现有 `master.key` 解开 | 拒绝 | `SecretKeyUnavailableError` | 直接覆盖会丢失用户既有订阅凭据 |
| 5 | `state.json` 的 `schema` 不是 2 | 拒绝，不写文件 | `StateSchemaUnsupported` | 本项目不提供升级路径，写入等于猜格式 |
| 6 | 索引为空但 `releases/` 有目录 | 不清扫 | —（`GenerationService` 跳过清扫） | 无索引时的清扫会误删上一代产物 |

预检与加载共用同一把实例锁，因此两个进程不会同时通过检查。通过预检后，密钥盒以“存在即用、缺失才建”的方式打开，绝不在已有密文上重新生成密钥。
