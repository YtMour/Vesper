# ADR-0006 — 监控：自研 PG 分区 + 三层 rollup，分阶段实施

- **状态**：Accepted（**R1 修订**：Phase 1 收缩为协议/骨架，优化后置，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：ARCHITECTURE.md §7.1、DATABASE_DESIGN.md §6、MODULE_DESIGN.md M12

## 背景

监控要回答"每台服务器的 CPU/内存/磁盘/网络历史与现状"。R0 原案 Phase 1 就背完整存储体系（raw + 5m/1h rollup + 查询路由 + 清理）。R1 评审：保留总设计，**Phase 1 只定协议与骨架**，性能优化按节点规模后置。参考：mini-panel /proc 直读 30s 采样/30 天保留/5 分钟落盘（极简基线）；1Panel gopsutil + 独立 monitor.db；RFC-001 §11 的 rollup 规格（明细 24h / 5m×7d / 1h×30d）与资源预算（100 节点×30s ≈ 28.8 万行/天——PG 单日分区毫无压力）。

## 决策

**总设计**（不变）：Agent gopsutil 采集（30s）→ metrics.db 环形缓冲 → 控制流 MetricsBatch 批量上报 → Central PG 分区表 → rollup 5m(7d)/1h(90d) → 查询按 range 路由（≤6h raw / ≤7d 5m / 否则 1h）→ 预留 Prometheus exposition 开关。

**Phase 1 定稿六件事**：

1. **采集协议**：`MetricsBatch{server_id, seq, samples[{metric, labels, ts, value}]}`，单条 ≤5000 samples；`upload_cursor` 位点续传；接收端 `(server_id, metric, labels_hash, ts)` 唯一索引 `ON CONFLICT DO NOTHING` 去重——补报天然幂等。
2. **数据模型**：指标名点分层级 + 单位后缀（`cpu.usage`、`mem.used_bytes`、`disk.<mount>.pct`）；labels jsonb + `labels_hash` 生成列。
3. **Agent 缓冲**：metrics.db 环形（**50 万行或 256MB 或 24h 先到先删**，与 DATABASE_DESIGN §8.3 同额）+ 位点；断网续传；超量丢弃（监控容忍空洞）。
4. **Central 接收**：攒批（1k 行或 2s flush）→ `COPY` 进分区父表；单 agent 在途未确认 batch ≤ 8（agent 侧窗口背压）。
5. **保留**：raw 48h，日分区，过期 DETACH/DROP——Phase 1 唯一保留行为。
6. **分区/聚合规格先定**：raw 日分区；rollup 5m×7d、1h×90d；查询路由规则。**Phase 1 只建 raw 分区表 + 48h 清理作业**。

**后置优化（按规模触发）**：>50 节点或写放大告警 → labels_hash 物化、COPY 调优、rollup 独立 worker、极端挂 VictoriaMetrics 兼容端点。

## 理由

- 规模算术站在自研这边：28.8 万行/天对 PG 是零头；上 VM/Prometheus 要多养一个组件 + agent 侧拉取模型与"外连"架构别扭。**口径**（审查明确）：28.8 万 = 100 节点 × 2880 轮/天（30s 采样）× **每节点单序列**；审查场景 100 台 × 10s × 20 指标 = 1728 万行/天 ≈ 200 行/s（2.6–4.3 GB/天），COPY 仍是零头，完整账见 ARCHITECTURE §7.1。
- 协议先行、存储后置：MetricsBatch 信封与去重键定死之后，底层换存储不动协议（exposition 开关是逃生舱）。
- 分阶段让 Phase 1 专注基座（任务/传输/审计），监控只欠"能入库能看图"。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| VictoriaMetrics / Prometheus 直接上 | 多组件运维；拉取模型违背外连原则；单人项目 Phase 2 背不动——留 exposition 兼容出口 |
| TimescaleDB / ClickHouse | 扩展名量级用不上；PG 分区 + rollup 够到数百节点 |
| Agent 拉取 + Central 轮询 | 违背外连/推送模型；延迟差 |
| Phase 1 全量实现（R0 原案） | 基座期分心；rollup 正确性对拍成本高——后置到 P2/P4 按需求上 |

## 影响

- proto：metrics.proto（Phase 1）。
- Agent：metrics 采集环 + metrics.db + 位点管理（ADR-0003 三库之一）。
- Central：批量接收 + 分区 DDL + 清理作业（P1）；5m rollup 作业 + 曲线 API（P2）；1h/p95/容器级（P4）。
- 前端：P2 起 ECharts 曲线 + Dashboard 卡片。

## 实施阶段

- **Phase 1**：协议 + 模型 + 缓冲 + 批量接收 + raw 分区 + 48h 保留 + 基础查询 API。
- **Phase 2**：5m rollup 作业 + Dashboard 曲线 + 查询路由。
- **Phase 4**：1h rollup(90d) + p95 + 进程/容器级指标 + 保留策略 UI + exposition 开关。
- **触发式**：>50 节点压测后决定优化包（labels 物化/独立 worker/VM 出口）。