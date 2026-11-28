# G3-03 · 数据与持久化规格（候选）
2026-11-28 · 依据 PRD §3/4、G2-01/03。SQLite + database/sql + modernc.org/sqlite 候选；待 T02、C-01/C-03/C-05。以下为逻辑关系模型，正式 DDL 留获批 G4。
## 数据模型
所有可引用对象用随机 UUID，不以显示名、内容 hash 或行号作为业务 ID；UTC 时间、整数 revision、稳定顺序 position。用户定义、外部输入、计算结果、任务及访问状态独立。
| 表/聚合 | 主键与关键关系/字段 |
|---|---|
| workspace_meta/object_identity | schema_version、workspace_id、change_seq；identity(id,kind,owner_id,tombstone)，跨对象引用统一指向身份登记；已删除保留最小身份与脱敏名称，不含连接秘密 |
| source/entry | source(id,name,revision)；entry(id,source_id,type,definition_encrypted,request_identity,refresh_interval,enabled,last_attempt,last_success,active_snapshot_id)；地址修改保留 ID |
| entry_snapshot/raw_record | snapshot(id,entry_id,request_fingerprint,digest,fetch_time,metadata,encrypted_raw)；记录完整响应、原始顺序、解析状态、诊断及关联；每入口最近有效快照，当前异常尝试独立保存有界记录 |
| proxy_node/connection_definition/entry_record_link | node(id,source_id,name,revision,present)；definition(id,node_id,protocol,canonical_fingerprint,encrypted_params,present)；多对多 link(record_id,definition_id)；用户自建定义单独标记；消失定义标缺失，不换绑 |
| proxy_group/group_member | group(id,owner_config_id nullable,mode,name,revision,selected_member_id,probe_options)；成员有序、kind=node/source/group/builtin、ref_id；固定模式明确唯一选择，实际客户端表达待 C-04 |
| rule_node/rule_atom | node(id,source_kind,remote_definition,license,revision,declared_match_kind)；本地条目(atom_id,node_id,kind,value,position)，远程不持久化客户端运行态；预置许可未验不分发 |
| rule_set/rule_set_member | set(id,owner_policy_id nullable,owner_kind,name,revision)；member(set_id,position,kind=node/set,ref_id)；同所有者或公共依赖、OR |
| routing_policy/classification/classification_rule_set | policy(id,name,revision)；class(id,policy_id,position,name,is_final,copy_origin_id)；class → rule set 有序引用；唯一末尾兜底不可删除 |
| dns_policy/dns_resolver/dns_match/dns_outbound_requirement | policy(id,revision,default_resolver_id)；resolver(id,protocol,address,bootstrap,requirement_id)；match(id,position,rule_set_id/resolver_id)；逻辑出口需求独立身份，不直接指向配置资源 |
| config/config_scope/routing_binding/dns_binding/connection_preference | config(id,revision,routing_policy_id,dns_policy_id)；scope(kind/ref_id,position)；分类/逻辑出口身份 → kind/ref_id；连接手选按 config+target+node；未绑定/失效有独立状态 |
| target/artifact | target(id,config_id,format,options,desired_epoch,applied_epoch,dependency_hash,enabled,credential_digest,encrypted_token,diagnostic_state)；每格式唯一目标候选，移除后新建 ID；artifact(target_id,epoch,dependency_hash,encrypted_bytes,digest,created_at,media_type)，唯一最新有效行 |
| task/diagnostic/detection_result | task(id,kind,subject_id,input_revision,state,started,finished,cancel_reason)；diagnostic(code,severity,subject_id,target_id,field_path,details_redacted,observed_at)；result(definition_id,params_fingerprint,endpoint_id,tcp,udp,latency,ip,geo,time,reason)，旧参数结果不冒充当前 |
## 持久化不变量
- 外键强制所有权与内部关系；引用指向 identity（包括 tombstone）而非硬删业务实体；只允许显式确认后删除业务记录并设置 tombstone。公共资源不得引用私有；私有只引用公共/同所有者；复制/公共化/删除在同一事务校验整图，失败全部回滚。
- 用户定义 revision 使用乐观并发 expectedRevision；事务内校验并更新 change_seq、反向依赖、dirty target/outbox。客户端读取同一快照。生成任务不持长写事务；提交时核对 target 存在及 desired_epoch/依赖 hash。
- 入口刷新失败只写尝试与诊断，原 active_snapshot 不动；成功一次事务替换入口有效指针、原始记录关联、重算逻辑节点及受影响目标。每入口请求串行或按 epoch 拒绝旧返回。
- 最近有效产物采用 SQLite 单行加密 BLOB + hash 候选，原子更新产物及状态。文件导出/HTTP 先读取完整事务快照，再解密输出；持久化不存半成品。旧 BLOB 不保留用户历史。
- SQLite WAL 候选、外键每连接启用、busy_timeout、单写入队列/短事务、read-only 查询连接；未知 schema_version 启动拒绝且不得初始化覆盖；打开前实例锁、文件路径权限检查。具体 PRAGMA、并发及崩溃恢复待 T02。
- Windows 每工作区随机密钥、DPAPI 用户范围封装；敏感 payload 用 AEAD、AAD 含 workspace/object/type/version；禁止明文 URL、节点秘密、产物及 token 入日志。订阅 token 32 字节 CSPRNG，查询 digest，恢复 URL 的原 token 加密。备份用 SQLite 一致性快照、密钥封装及校验清单整体保护；同用户/设备恢复候选，跨设备恢复非 MVP 承诺；待 C-05。
- 初始资源预算候选而非承诺：原始响应解压后 16 MiB、单入口 10000 条、嵌套展开工作量 100000 边、生成 64 MiB、诊断有限留存；以实测修订，不设产品固定嵌套深度；超限明确失败保留旧数据。
## 验证追溯
SRC-01～09、LIFE-01～06、CFG-01～08、GEN-08～10、PUB-01～08、WS-01/02/04/08；M-AC-01/02/06～13/16～24。

SQLite 候选保留 WAL、`synchronous=FULL`、每连接外键和短事务单写。T02 采用 `VACUUM INTO` 验证了一致性快照。合成备份实验支持 SQLite 快照、封装密钥及校验清单在隔离路径一起验证，再读取密文。DPAPI `CurrentUser`、AES-256-GCM、同用户恢复及损坏拒绝通过。实际工作区恢复事务、其他用户隔离及 Windows 文件 ACL 待 C-05。C-03 尚须冻结连接指纹与稳定身份约束，对外 schema 保持候选。[证据](G3-02-validation-results.md)
