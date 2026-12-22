# ADR-0003 — 存储与迁移：Central GORM+golang-migrate / Agent 纯 SQL+append-only 三库

- **状态**：Accepted（R1 评审确认 + 三库职责/运维策略补充，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：DATABASE_DESIGN.md §1/§8、TECH_STACK.md §3、REFERENCE_ANALYSIS.md §I.6/§II.7

## 背景

两侧存储诉求相反：Central 是聚合点（多节点写入、JSONB、分区、事务），要的是关系型能力；Agent 要的是**零依赖单文件**（跑在小 VPS 上、跟二进制一起装、坏了能删）。参考：mini-panel 单 SQLite（modernc 纯 Go 驱动保静态编译）+ 手写 append-only 迁移数组（"never edit an entry a release has already used"）；1Panel GORM+glebarez/sqlite + gormigrate 自动迁移 + **5 个 SQLite 文件分域**（agent/task/monitor/gpu_monitor/alert，隔离写锁）。

## 决策

1. **Central = PostgreSQL 16**：GORM 1.31（repo 接口隔离，未来可逐包迁 sqlc）+ **golang-migrate**（SQL 文件进 `backend/migrations/`，可 review 可回滚，不用 gormigrate 自动建表）。
2. **Agent = SQLite × 3**（modernc.org/sqlite 纯 Go 驱动，CGO_ENABLED=0）：
   - `vesper.db`：身份、配置、执行记录（journal）、幂等记录、inventory 缓存；
   - `task.db`：任务状态、步骤、恢复检查点（journal_seq 位点）、step 日志；
   - `metrics.db`：指标缓冲（环形）+ 上报位点（upload_cursor）。
3. **Agent 迁移**：每库 `schema_migrations(version, name, checksum, applied_at)` append-only；库版本高于二进制 → 拒绝启动；checksum 不符 → 拒绝启动。
4. **运行参数**：三库统一 WAL / synchronous=NORMAL / busy_timeout=5s / foreign_keys=ON；单写者纪律（每库一写连接）；每日 `wal_checkpoint(TRUNCATE)`。
5. **磁盘限额**：metrics 50 万行或 256MB；task 日志 10 万行或 7 天；journal 90 天；总量 1GB 告警（心跳上报）。
6. **损坏恢复**：启动 `integrity_check` + 每周 quick_check；按库降级（metrics 删档重建 / task 删档+Central 对账 / vesper 删档+journal_reset 事件+幂等退化到 Central 侧）；损坏档保留 7 天取证。

## 理由

- PG 给 Central 的三样东西不可替代：JSONB（op 参数/审计载荷）、**声明式分区**（metric_samples 日分区 DETACH/DROP）、并发写入（多 agent 批量 COPY）。
- 1Panel 五库分域证明 SQLite 分库有效；Vesper 收敛为三库（身份/任务/指标按写入频率隔离），够覆盖 Phase 0–5。
- modernc 驱动 = 静态二进制（mini-panel 注释原话 "so the binary stays static"），无 CGO 交叉编译痛苦。
- append-only 迁移是跨版本升级的安全绳：旧二进制读新库的兼容规则可写进规范。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| 全 sqlc（Central + Agent） | 开发速度慢（写 SQL + 生成 + review 双份）；repo 接口已隔离，Phase 3 后可逐包迁，不必一步到位 |
| 全 GORM（含 Agent） | Agent 侧 GORM 迁移自动建表不可 review，且多背一个 ORM 依赖；纯 SQL + 迁移数组更瘦 |
| Agent 单库 | 指标高频写与任务突发写互踩锁（1Panel 分库的理由） |
| glebarez/sqlite 替 modernc | 两者皆纯 Go；modernc 社区更大且 mini-panel 已在 30 天监控写入场景验证 |
| Central 也用 SQLite（1Panel 路线） | 聚合点写放大 + 无分区 + 单写者锁；多机场景明显劣 |

## 影响

- `backend/migrations/` 目录 + migrate CLI（`vesper-central migrate up/down/status`）。
- Agent `internal/db/`：三库初始化、迁移执行器、janitor（限额/清理/checkpoint）、损坏检测。
- 备份文档：Central 备份 = PG dump + pki + master.key；Agent 侧三库可丢性分级写入运维手册。

## 实施阶段

- **Phase 1**：PG 迁移基线（identity/servers/tasks/audit/settings）、Agent vesper.db + task.db、迁移执行器、WAL 参数。
- **Phase 1–2**：metrics.db + 采集缓冲（配合 ADR-0006）。
- **Phase 2**：janitor（限额/清理/checkpoint/integrity_check）。
- **Phase 4**：损坏恢复全流程演练（进灾备手册）、inventory_cache。