# DATABASE_DESIGN — 数据库初步设计

> Phase 0 交付物 5/9。核心实体、字段方向、关联关系。Phase 0 只锁**实体与关系**，字段类型在 Phase 1 随迁移文件定稿。

## 1. 存储分布总览

PostgreSQL（Central）                      SQLite（Agent，每节点）
├── 身份：users/roles/permissions/...      ├── vesper.db   身份、配置、op journal
├── 资产：servers/agents/certificates/     │            （idempotency_key 唯一）、
│        enrollments/credentials           │            locks、settings、inventory 缓存
├── 任务：tasks/task_steps/task_logs/      ├── task.db     任务状态镜像、steps、
│        schedules                         │            恢复检查点、step 日志
├── 监控：metric_samples/rollup_5m/rollup_1h └── metrics.db  指标采样缓冲（环形）
├── 告警：alert_rules/alert_events/channels     + upload_cursor
└── 审计：audit_logs / settings / api_keys / sessions

**原则**（借 RFC-001 §6）：节点是资源真相源，Central 存管理数据 + 带 `observed_at` 的缓存副本；**不双向同步**；Central 库可丢可重建（重建 = 重拉 inventory + 历史监控/审计损失），Agent journal 是任务对账依据。

## 2. 身份与权限

### users
| 字段方向 | 说明 |
|---|---|
| id (uuid pk)、name、display_name | 基础 |
| password_hash | argon2id（替代方案 bcrypt，参考 mini-panel 用 ProtonMail bcrypt）|
| totp_secret_enc | 加密（credential 信封密钥）；nullable |
| status | active/disabled/locked |
| last_login_at、last_login_ip、created_at、updated_at | |

### roles / permissions / user_roles / role_permissions
- `roles`：id、name（owner/admin/operator/viewer + 自定义）、`builtin bool`（内置角色不可删）、description。
- `permissions`：id、code（`servers:update`、`docker:exec`、`terminal:exec`、`files:write`、`tasks:create`、`audit:read`……）、module、description。**权限码是字符串枚举，代码里常量 + DB 种子**，不做运行时自由注册。
- `role_permissions`：role_id ↔ permission_id（M2M）。
- `user_roles`：user_id ↔ role_id（M2M，支持多角色并集）。

### server_grants（服务器级授权）
- user_id/role_id（二选一或都填）、server_id（NULL = 全部）、`role`（该 scope 下的角色：admin/operator/viewer）、granted_by、expires_at。
- 判定：`Can(user, perm, server)` = 全局角色命中 **或** 该服务器 grant 命中（RFC-001 §9：node_grants）。

### sessions
- id（随机 32B，cookie 值 = 其 SHA-256 存储哈希——mini-panel webauth 模式）、user_id、csrf_token、created_at、last_seen_at、expires_at、ip、user_agent、remembered bool。

### api_keys
- id、user_id、name、`key_id`（公开标识）、`secret_enc`（AES-GCM 信封加密，AAD 绑 key_id——1Panel `encrypt/api_key.go` 模式）、scopes[]、ip_allowlist、expires_at、last_used_at、revoked_at。
- 调用签名：`HMAC-SHA256(secret, "vesper:"+unix_ts)` + 时间窗 + nonce 缓存防重放。

## 3. 资产：服务器与 Agent

### servers
| 字段方向 | 说明 |
|---|---|
| id (uuid pk)、name、description | |
| group_id → server_groups、tags jsonb | 分组/标签（灰度与过滤用） |
| os_pretty、arch、kernel、cpu_cores、mem_total_mb、disk_total_gb | enrollment 时上报的硬件快照 |
| status | online/offline/degraded（由心跳推导） |
| last_seen_at、timezone、labels | |
| created_by、created_at、updated_at | |

### server_groups
- id、name、parent_id（树形）、description。用于告警路由与灰度发布。

### agents（Agent 实例）
> 一台服务器可反复 enroll（换证书/重装），**servers 是逻辑主机，agents 是实例历史**；`servers.current_agent_id` 指向当前实例。

- id (uuid pk)、server_id fk、agent_version、capabilities jsonb（op 清单+schema 版本）、protocol_version、status（connected/disconnected/enrolling/revoked）、started_at、last_heartbeat_at、journal_seq_last（对账锚点）、enrollment_id fk、current_cert_id fk。

### agent_certificates
- id、agent_id fk、serial、subject、san_uri、not_before、not_after、fingerprint_sha256、**status**（issued / rotated / superseded / revoked / expired——rotated = 轮换重叠期旧证；superseded = re-enroll 后旧实例证，24h 宽限后自动 revoked；ADR-0002）、revoked_at、revoke_reason、issued_by（enrollment id 或轮换来源）、parent_cert_id（轮换链）。

### enrollments
- id、`token_hash`（一次性，TTL 默认 10min）、server_hint（预期主机名）、scope jsonb（允许授予的初始权限）、created_by、expires_at、consumed_at、consumed_by_agent_id、max_uses（默认 1）。

## 4. 凭据

### credentials
- id、name、type（`ssh_key`/`password`/`api_token`/`db_password`/`registry`/`webhook_secret`/`s3`（ADR-0015，Phase 4）/...）、**scope**：{server_id?/project?/global}、`secret_enc`（envelope：数据密钥加密 secret，主密钥加密数据密钥）、meta jsonb（username、fingerprint 等非密部分）、rotated_at、created_by。
- 使用流：任务派发时 Central 解密 → 只进 **task payload（mTLS 内）** → Agent op 参数 → 用完即弃；journal 按字段名 redact（`password`/`secret`/`key`/`token`/`passphrase` 黑名单 + op 声明追加）。
- 主密钥：`/etc/vesper/pki/master.key`（0600）或 `VESPER_MASTER_KEY` env（KMS 留 Phase 5）。

## 5. 任务

### tasks
- id (uuid pk)、**parent_id**（批量/父子）、type（`docker.container.restart` 等 op 名或任务族）、op、scope_server_id、**idempotency_key**（unique）、params jsonb（redacted 存储版；原文只在派发瞬间）、`status`（pending/dispatched/running/succeeded/failed/cancelled/unknown/rejected/expired——与 ARCHITECTURE §6.1 状态机一致）、deadline、timeout、priority、created_by（user/api_key/cron/system）、schedule_id?、dispatched_at、started_at、finished_at、error_code、error_message、result jsonb、correlation_id（串 audit）。

### task_steps（可选实体，Phase 2 引入）
- task_id fk、seq、alias、name、status、attempts、started/finished、error、rollback_of_step_id?。
> Phase 1 可先只有 task 级 + agent 侧 step 日志；Central 侧 steps 表等批量/回滚可视化需求来了再加（1Panel SubTask 的中央镜像）。

### task_logs
- task_id fk（索引）、seq、ts、level、stream（stdout/stderr/audit）、line。写入量大 → **按月分区** 或保留 30 天后归档删除。

### schedules（计划任务）
- id、name、cron_expr、tz、op、scope_server_id、params jsonb、enabled、concurrency（批量）、next_run_at、last_run_at、last_task_id、created_by。
- Central 侧 robfig/cron 装载，到期 → 生成 task（走同一派发管线）。

### 5b. terminal_sessions（终端会话，D5 修订）

> 终端不进任务管线（无幂等键/无重试/无回滚），是独立会话实体。生命周期与状态机见 ARCHITECTURE §3.4。

| 字段方向 | 说明 |
|---|---|
| id (uuid v7 pk)、server_id fk、user_id fk | 基础 |
| lease_id fk | 签发它的租约（单次消费） |
| status | pending / active / closing / closed / denied |
| run_as | pty 运行用户（默认 root——由 Helper 派生；Phase 4 映射系统用户） |
| opened_at、last_activity_at、expires_at | idle 15min / absolute 4h 双超时的计算依据 |
| close_reason | user / idle / max_age / shell_exit / admin_killed / agent_offline（**denied 不在此**——它是 status=denied + 独立审计事件 `terminal.session.denied`，ADR-0005 规格补充） |
| deny_reason | lease_expired / lease_replayed / lease_consumed / origin_mismatch / perm_denied / grant_denied / rate_limited（status=denied 时落库） |
| closed_by | user:id / admin kill 操作者（系统关闭为 null） |
| bytes_up、bytes_down | 字节计数（审计与异常检测） |
| cols、rows、capture_enabled | 终端尺寸；命令级录制开关（Phase 4） |
| correlation_id | 串审计（租约签发/握手/开启/关闭/kill 同一 correlation） |

配套 `terminal_leases`：id、server_id、user_id、token_hash、ttl（默认 60s）、consumed_at、consumed_by_session_id?、correlation_id（与会话审计同流）、created_at。租约原子消费（`UPDATE ... WHERE consumed_at IS NULL` 判影响行数）；**单次消费、无续期**；**Disconnect Grace = 0**（DP-1 决议：断开即收敛，重连 = 新租约 + 新 session_id + 新 PTY）。

## 6. 监控与告警

### metric_samples（原始，热数据）
- server_id、metric（`cpu.usage`/`mem.used_bytes`/`disk.<mount>.pct`/`net.<nic>.rx_bytes`...；点分层级 + **单位后缀** `_bytes`/`_pct`/`_seconds`，ARCHITECTURE §7.1）、labels jsonb（nic/mount/container?）、**labels_hash 生成列**、ts、value double。
- **分区**：按 ts 日分区，保留 48h（可配）；`CREATE INDEX (server_id, metric, ts DESC)`；**唯一索引** `(server_id, metric, labels_hash, ts)` + `ON CONFLICT DO NOTHING`——MetricsBatch 重传天然幂等。
- 写入：批量 COPY（agent MetricsBatch 一次几百行）。

### metric_rollup_5m / metric_rollup_1h
- server_id、metric、labels、bucket ts、avg/min/max/p95?、count。保留 7d / 90d。rollup 作业（Central ticker）从原始/上一层聚合。
- 查询路由：range ≤ 6h → 原始；≤ 7d → 5m；否则 1h。
- **分阶段**（ADR-0006）：**P1** 只建 raw 日分区 + 48h 清理（rollup 表不建）；**P2** 5m rollup（随 Dashboard 曲线）；**P4** 1h rollup + p95。

### alert_rules
- id、name、severity（info/warn/critical）、condition jsonb（metric/op/阈值/窗口/持续）、scope（server_id?/group_id?/global）、enabled、silence_until、created_by。

### alert_events
- rule_id fk、server_id、fingerprint（去重键）、status（firing/resolved/ack）、first_at、last_at、resolved_at、value_snapshot jsonb、ack_by/ack_at。

### alert_channels（Phase 4）
- id、type（email/telegram/webhook/...）、name、config jsonb（**secret 走 credentials 引用**）、verified_at。
- 事件 → 通道路由（scope 匹配 + 静默 + 聚合窗口）。

## 7. 审计与设置

### audit_logs
- id（uuid v7，D14 全表统一）、ts、**actor**：{type: user/api_key/agent/system, id, name}、actor_ip、source（web/api/cron/agent/agent_rootd）、server_id?、action（op 名或 `container.restart` 风格）、target jsonb（资源 id/路径）、**params_redacted jsonb**、result（success/denied/error）、error?、duration_ms、correlation_id（= task correlation）、**source_event_id**（agent_rootd 来源的去重键，部分唯一索引——ADR-0011 审计管道）、prev_hash/hash（**可选哈希链**，防篡改，Phase 5 评估）。agent_rootd 来源含三类特殊事件：`audit.capacity_warning` / `audit.truncated`（预留通道转发）/ `audit_loss_report`（Central 恢复后的丢失报告：游标缺口 + 时间范围 + truncated_gens[]）。
- 按月分区；保留策略可配（默认 180d 热 + 导出归档）。

### settings
- key pk、value（jsonb 或 text）、about、updated_at、updated_by。系统级键值（Central 地址、采样间隔、保留天数、注册策略……）。

## 8. Agent 侧（SQLite）

### vesper.db
| 表 | 说明 |
|---|---|
| meta | schema_version、agent_id、server_fingerprint、journal_seq 游标 |
| journal | id、**idempotency_key UNIQUE**、op、params_redacted、task_id、state（received/running/succeeded/failed/cancelled）、steps jsonb、started/finished、error |
| locks | 运行期锁表（进程内 map 为主，崩溃恢复参考） |
| settings | 本地覆盖（采样间隔等） |
| inventory_cache | 资源快照缓存（容器/站点列表等，带 observed_at）——Phase 3 起 |

### task.db
| 表 | 说明 |
|---|---|
| task_records | 任务状态本地镜像（Central 下发 + 本地触发；task_id、status、idempotency_key、started/finished、error） |
| task_steps | SubTask 步骤记录（task_id、seq、status、attempts、rollback_of?） |
| recovery_checkpoint | journal_seq 对账位点、reconcile 状态 |
| task_log_lines | task_id、seq、line，环形清理：总量上限 + TTL |

> **与 journal 的边界**：journal（vesper.db）是 **op 级**执行/幂等记录（idempotency_key 唯一锚点）；task.db 是**任务级**状态镜像、步骤与恢复检查点。task.db 损坏 → 向 Central 全量任务对账（§8.4）。

### metrics.db
- samples（metric、labels、ts、value；**环形保留**：默认 50 万行或 256MB 或 24h 先到先删）、upload_cursor（已上报位点，断网续传）。

> Agent 三库各开独立连接，写锁互不干扰——1Panel `agent/init/db/db.go` 五库分域的收敛版。

### 8.1 三库职责边界（2026-12-22 R1 评审明确）

| 库 | 内容 | 写入频率 |
|---|---|---|
| `vesper.db` | **身份**（agent_id、server_fingerprint、证书元数据指针）、**配置**、**执行记录**（op journal）、**幂等记录**（idempotency_key 唯一索引）、inventory 缓存 | 低（每 op 一次） |
| `task.db` | **任务状态**（本地镜像）、**步骤**（SubTask 记录）、**恢复检查点**（journal_seq 对账位点、reconcile 状态、step 日志） | 中（任务期突发） |
| `metrics.db` | **指标缓冲**（环形）+ **上报位点**（upload_cursor） | 高（30s 批量） |

> 身份为什么在 vesper.db 而非单独文件：证书本体在 `/etc/vesper/pki/`（文件系统属主即权限），DB 只存元数据指针——vesper.db 损坏不丢身份（见 8.4）。

### 8.2 运行参数（三库统一）

- `journal_mode=WAL`、`synchronous=NORMAL`、`busy_timeout=5000`、`foreign_keys=ON`；
- **单写者纪律**：每库一条写连接（进程内串行化），读连接 ≤2——WAL 允许 1 writer + N reader，超配无益；
- `wal_checkpoint(TRUNCATE)` 每日低峰一次（janitor 作业），防 WAL 无限增长。

### 8.3 迁移版本与磁盘限额

- **迁移版本**：每库 `schema_migrations(version, name, checksum, applied_at)`，append-only（mini-panel 纪律："never edit an entry a release has already used"）；启动时：库版本 > 二进制支持版本 → **拒绝启动**（降级保护）；< → 顺序升级；checksum 不符 → 拒绝启动（防手改）。
- **磁盘限额与清理**（janitor 每日）：

| 库/表 | 限额 | 清理 |
|---|---|---|
| metrics.db samples | 50 万行或 256MB（先到先删） | 按 ts 环形淘汰 + 每月 VACUUM |
| task.db task_log_lines | 10 万行或 7 天 | 环形淘汰 |
| vesper.db journal | 90 天 | TTL 删除（对账已完成的行优先） |
| vesper.db inventory_cache | TTL 24h | 过期删 |
| 三库文件总量 | 告警阈值 1GB（心跳上报占用） | 触发即清理 + 告警 |

### 8.4 损坏恢复策略

- **检测**：启动时 `PRAGMA integrity_check`（小库毫秒级）；janitor 每周一次 `quick_check`。
- **恢复流程（按库降级）**：
  1. **metrics.db**：删档重建——指标空洞可容忍，upload_cursor 重置从当前时间续。
  2. **task.db**：删档重建 + 向 Central 请求任务全量对账（Central tasks 表是协调者；本地步骤日志丢失记入任务备注）。
  3. **vesper.db**：身份无损（证书在文件系统）→ 重建后上报 `journal_reset` 事件 → **降级规则**：幂等去重退化为依赖 Central 侧幂等键（PG unique 仍在），inventory 重拉，全量对账。
  4. 三库同坏（极端）：等同重装——`vesper-agent enroll --rejoin`（同 server 新实例，旧证书 superseded）。
- 损坏档保留为 `<name>.corrupt-<ts>` 供取证，7 天后删。

## 9. 实体关系图（核心）

```mermaid
erDiagram
    users ||--o{ user_roles : ""
    roles ||--o{ user_roles : ""
    roles ||--o{ role_permissions : ""
    permissions ||--o{ role_permissions : ""
    users ||--o{ server_grants : ""
    server_grants }o--|| servers : "scope"
    users ||--o{ sessions : ""
    users ||--o{ api_keys : ""

    servers ||--o{ agents : "实例历史"
    servers ||--o{ server_grants : ""
    servers }o--o| server_groups : ""
    agents ||--o{ agent_certificates : ""
    agents }o--|| enrollments : "引导"
    servers ||--o{ credentials : "scope（可全局）"

    servers ||--o{ tasks : ""
    tasks ||--o{ tasks : "parent_id"
    tasks ||--o{ task_logs : ""
    tasks ||--o{ task_steps : ""
    schedules ||--o{ tasks : "生成"

    servers ||--o{ metric_samples : ""
    metric_samples ||--o{ metric_rollup_5m : "聚合"
    metric_rollup_5m ||--o{ metric_rollup_1h : "聚合"
    alert_rules ||--o{ alert_events : ""
    servers ||--o{ alert_events : ""
    alert_rules }o--o| alert_channels : "路由"

    users ||--o{ audit_logs : "actor"
    servers ||--o{ audit_logs : "target"
    tasks ||--o| audit_logs : "correlation_id"

    users ||--o{ terminal_sessions : ""
    servers ||--o{ terminal_sessions : ""
    terminal_leases ||--o| terminal_sessions : "单次消费"
```

## 10. 待确认项

| # | 事项 | 倾向 |
|---|---|---|
| 1 | ~~id 策略~~ | **已确认 UUIDv7**（D14/ADR-0014，R1 评审）：PG + SQLite 全表统一，时间有序、可离线生成，proto 以 string 传输 |
| 2 | task_steps 是否 Phase 1 就进 Central | 倾向 Phase 2（先 agent 侧日志） |
| 3 | 指标 labels 建模：宽表 metric+labels jsonb vs 每指标列 | jsonb（灵活；查询模式固定可加生成列） |
| 4 | audit 哈希链 | Phase 5 评估（写放大 + 实现成本 vs 合规价值） |
| 5 | Agent 侧 inventory_cache 范围 | Phase 3（Websites/Databases 模块上线时才需要） |