# ADR-0014 — 主键策略：全表 UUIDv7

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：DATABASE_DESIGN.md §10、ARCHITECTURE.md §10.4、AGENTS.md §3

## 背景

Vesper 所有表（PG + Agent 三 SQLite）需要统一主键策略。R0 留了"D14：uuid v7 vs bigint"待定。约束：① Central 生成任务/会话/审计，Agent 侧 journal 也生成 id（离线、无协调）；② 索引写放大要可控（metrics 高频表）；③ 主键会出现在 URL、API、proto、日志里；④ 未来多 Central（Phase 5）不能有 id 冲突。

## 决策

- **全部新表主键 = UUIDv7**（PG 与 SQLite 同）：时间有序（前 48bit 毫秒戳）→ B-tree 索引近似顺序追加；可离线生成（Agent 无需协调）；全局无冲突。
- **Go 实现**：`github.com/google/uuid` `uuid.NewV7()`（精确版本 Phase 1 锁定；备选 `oklog/ulid` 仅当 NewV7 API 不满足时启用，进 TECH_STACK 替代方案表）。
- **传输形态**：proto 里一律 string（36 字符小写）；REST/URL 同；日志同。
- **存储形态**：PG 用 `uuid` 类型列（或 text + check，Phase 1 定一个）；SQLite 用 TEXT（B-tree 对 v7 的有序性友好）；**不用 binary(16)**（可读性损失不值）。
- **外键/幂等键/关联 id 同规格**；`idempotency_key` 保持业务语义（不强制 uuid，由调用方生成但建议 uuid v7）。
- **既有表**：Phase 1 起所有表一次到位，无历史迁移包袱。

## 理由

- 时间有序解决 v4 的索引痛点（随机插入页分裂），写入热点对 metrics/audit/task 三张高频表关键。
- 离线生成：Agent 断网也能发任务记录/reconcile，无需向 Central 要 id。
- 多 Central / 数据合并（Phase 5 远景）天然无冲突。
- string 传输的可读性（日志 grep、URL、审计）对运维面板价值大；16 字节 binary 的收益在 Vesper 量级无感。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| bigint 自增（1Panel/GORM 默认） | Agent 离线生成要号段服务或双写协调；多 Central 冲突；跨表 join 时类型统一但仍要 string 化暴露 |
| UUIDv4 | 索引随机插入页分裂；高频表写放大 |
| ULID / KSUID | 可用但 google/uuid NewV7 已够标准（RFC 9562）；少一个生态 |
| Snowflake | 要 worker id 分配与时钟回拨处理；单人项目过重 |

## 影响

- DATABASE_DESIGN 全表 id 字段默认 uuid v7；ER 图不变。
- Agent SQLite 三库同规格；journal 幂等键/恢复检查点 id 同。
- proto：id 字段全 string；生成层无特殊处理。
- 前端：id 即字符串，无 BigInt 序列化坑（uuid string 的附带红利）。

## 实施阶段

- **Phase 1**：基线锁定（google/uuid 版本 + PG 列类型选型）+ 全表落地。
- **持续**：CI 无特殊检查；code review 规则"新表 id 必 uuid v7"。