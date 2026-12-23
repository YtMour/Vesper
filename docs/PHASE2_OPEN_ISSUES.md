# PHASE2_OPEN_ISSUES.md — Open Markers #11–14 处理计划

> Phase 2 规划轮交付物 ②。依据：roadmap §8.3 markers、E3/F2b/F3/E2 实弹证据（phaseE.md/phaseF.md/phaseG.md + `.ops/evidence/`）、当前代码逐行核对（2026-12-23，基线 644a8c5）。
> 每项七要素：当前代码位置 / 问题产生条件 / 影响范围 / 复现方法 / 修复方案 / 自动化测试方案 / 是否阻塞 Phase 2。
> **纪律**：这四项是 P2 早期 quick-win，不借清理 marker 扩大修改范围——每项的修复方案都约束在最小 diff 内。

---

## #11 ack-on-failed-insert（audit ship 失败 ack 照发，静默丢）

### 当前代码位置

- **Central 侧**：`backend/central/internal/controlplane/service.go:291-365` `onRootdAuditBatch`——batch INSERT 失败 → per-record fallback 循环（e667423 加的）→ **无论成败**，:352 起经 `s.reg.Dispatch` 发 `AuditAck{gen, max_seq}`。ack 不携带任何失败信息。
- **Proto**：`api/proto/vesper/v1/agent_service.proto:140-144`——`AuditAck { int64 gen = 1; int64 max_seq = 2; }`。只有水位，没有结果。
- **Agent 侧**：`backend/agent/internal/rootd/tailer.go:96-166` `Poll()`——组 batch → `sender.Send(msg)` **返回 nil 即推进 offset**（:163-165 `MetaSet("rootd_audit_offset", newOffset)`）。`Send` 只是把消息排进控制流发送队列（fire-and-enqueue），**tailer 从不读回 AuditAck**——ack 到达时 offset 早已推进。

### 问题产生条件

batch 成功排进控制流（Send 返回 nil）但 Central 侧落库失败：

1. e667423 之前：单条坏 params（22P02）炸整批——已修（json.Valid wrap），但只覆盖了「params 非法」这一类；
2. 仍存在的路径：per-record fallback 也失败（PG 连接断、磁盘满、未来新增列类型不匹配、约束变化）——:340-350 的 slog.Error 只进 Central 日志，**ack 照发**；
3. Agent 视角零感知：offset 已推进 → 下一轮 poll 从新位置继续 → 丢失的记录**永久消失**，无重试、无指标、无告警。

### 影响范围

- 审计完整性：rootd JSONL 是 root 审计的持久层，Central `audit_logs` 是查询层——两层之间丢记录 = 审计链断裂（E3 实弹丢 8 条就是这类；e667423 修了触发面，没修丢失语义）。
- 只影响 `channel=rootd_jsonl` 的审计转发；任务结果、metrics 各有自己的路径不受影响。
- 触发概率低（需要 insert 层失败），但**失败时静默**——审计系统最坏的失效模式。

### 复现方法

- **单元级（确定性）**：Central 测试里给 `audit_logs` 注册 GORM `Create` 失败 callback（`gorm.Callback().Create().Before("gorm:create").Register(...)` 返回 error）→ 调 `onRootdAuditBatch` → 断言 ack 内容。修复前：ack 只有 gen/max_seq，agent 无从知晓；修复后：ack 携带失败 seq 列表。
- **集成级（E3 同款）**：docker compose 起 central+PG → agent 连上 → 发一批审计 → ship 前后 `docker stop vesper-postgres-1` → 重启 PG → 对照 rootd JSONL 行数与 `audit_logs` 行数。修复前：缺口静默；修复后：agent 重发缺口窗口，dedup（source_event_id 唯一索引）吸收重放。

### 修复方案

**Proto（additive，buf breaking 安全）**：

```proto
message AuditAck {
  int64 gen = 1;
  int64 max_seq = 2;
  // failed_seqs: records that failed BOTH batch and per-record insert
  // (e667423 fallback loop). Agent rewinds the offset to the batch start
  // so the next poll re-ships them; dedup by source_event_id absorbs the
  // records that did land. Empty = full-batch success.
  repeated int64 failed_seqs = 3;
  // dropped: true when the agent should NOT re-ship (park + surface
  // write_failures) — reserved for future park policies; P2 always false.
  bool dropped = 4;
}
```

**Central**：`onRootdAuditBatch` 的 fallback 循环收集失败 `rec.Seq` → ack 填 `failed_seqs`。batch 全成 = 空列表。

**Agent**：`AuditTailer` 增加 in-flight 跟踪——Poll 发 batch 时记住 `(fromSeq, toSeq, offsetBefore)`；新增 `HandleAuditAck(ack)`（控制流消息分发处已有 AuditAck 路由点，接到 tailer）：`len(failed_seqs) > 0` → offset 回拨到该 batch 的 `offsetBefore`（meta 重写）→ 下一轮 poll 重发窗口 → 已落库的记录被 ON CONFLICT 吸收。重发上限（如 3 次）后置 `write_failures++` + slog.Warn 并放行（防无限循环卡住 offset——坏记录永久失败时不能堵死整条 trail）。

**不做的**：不改 e667423 的 wrap 逻辑；不动 sender.Send 的 enqueue 语义；不引入 per-record ack。

### 自动化测试方案

1. **Central 单元**（`controlplane/service_test.go` 追加）：失败 callback 注入 → 断言 ack.failed_seqs == 注入失败集的 seq；全成 → 空。复用现有 `newAuditTestService`（sqlite in-memory + 手工唯一索引）。
2. **Agent 单元**（`rootd/tailer_test.go` 追加）：fake sender + meta store → Poll 一批 → HandleAuditAck(failed_seqs=[2,3]) → 断言 offset 回拨 → 再 Poll 重发同窗口。
3. **重发上限单元**：3 次失败 ack 后 write_failures++ 且 offset 放行。
4. **集成回归**（tests/integration，testcontainers PG）：E3 同款 stop/start PG 窗口，断言最终 `audit_logs` 行数 == JSONL 行数。

### 是否阻塞 Phase 2

**否**。触发面已被 e667423 收窄到「insert 层失败」，非日常路径。排在 M2.0 quick-win 批（proto additive 改动小、测试全是现有 fixture 追加），不设门槛。

---

## #12 僵尸 running task（sweeper 只认 deadline）

### 当前代码位置

- `backend/central/internal/taskengine/engine.go:254-288` `sweep()`：
  - step 2（:266-269）：`dispatched` 超 60s 无 ack → 回 `pending` 重投——**只管 dispatched**；
  - step 3（:271-287）：`status IN (dispatched, running) AND deadline IS NOT NULL AND deadline < now` → expired——**`deadline IS NOT NULL` 是硬条件**。
- REST 创建侧：`backend/central/internal/server/routes.go:285` `Timeout int json:"timeout"`——缺省 0 → DispatchTask 不带 deadline（tasks.proto:32 `deadline_ts` 语义为「past deadline before execution => expired」，0/缺省 = 无 deadline）。

### 问题产生条件

任务进入 `running`（agent 已 ack）**且无 deadline**（REST 创建未传 timeout）**且结果永不回来**——agent 在执行中死亡/被杀/UDS 断（E2 round 2 实弹：`kill @ +0.15s` 打在 dispatch 与 result 之间，i=20 永远停在 running）。sweeper step 3 因 `deadline IS NOT NULL` 跳过它；step 2 只管 dispatched 不管 running。**永久僵尸**。

### 影响范围

- 任务列表永远显示 running（无终态）；task 统计/延迟口径被污染；
- agent reconcile 重连后会按 journal 补状态吗——journal 里 intent 在但 result 丢了，reconcile 只处理「central 有 pending 未投」方向，**不收割 running 孤儿**（E2 报告已记录孤儿 intent 不 +1 mark-lines 的同族现象）；
- 不泄漏执行资源（进程已死），是**状态机卫生**问题——但它是 Phase 2 docker/compose 长任务（pull 大镜像）的第一道防线：pull 中途 agent 重启 = 同款僵尸。

### 复现方法

E2 round 2 同款：REST 创建 task（**不带 timeout**）→ dispatch 到达 agent、intent 落 journal → agent `kill -9`（result 回传前）→ 重启 agent → 查 `tasks` 表：i=20 status=running 永驻。单元级：造 `db.Task{Status:"running", DispatchedAt: now-25h}`（deadline NULL）→ 跑 sweep → 现状不变（僵尸），修复后 expired。

### 修复方案

sweep() 追加 **step 3b——stale running 收割**：

```
status IN (dispatched, running) AND deadline IS NULL
  AND accepted_at (回退 dispatched_at) < now - sweep_max_age
→ expired, error_code="swept_stale"
```

- `sweep_max_age` 默认 **24h**，config knob（`task.sweep_max_age`）——24h 是有界任务的天然上界（P2 所有 op 都有显式 execution_timeout，24h 只兜「结果永远没回来」的漏网）；
- 有 deadline 的走现有 step 3（deadline 优先，更精确）；
- 收割时 best-effort `CancelTask`（agent 在线则清 journal 侧残留）+ slog.Info；
- **可选增强**（同批做，小 diff）：收割前查 agent 连接状态——agent 离线直接收；agent 在线先走一次 journal reconcile 问询（Phase 2 reconcile 已有通道），问询回来仍无 result 才收。P2 最小版：直接按 24h 收，问询增强留给 marker。

**不做的**：不给 REST timeout 设默认值（改创建语义影响面大）；不给 agent 加「死亡前清账」协议。

### 自动化测试方案

1. **单元**（`taskengine` 新测试文件，sqlite in-memory）：running + deadline NULL + accepted_at 25h 前 → sweep → expired + `swept_stale`；边界 23h59m → 不动；有 deadline 的 → 走 step 3（`deadline_expired`，现有语义不变）。
2. **单元**：sweep_max_age 从 config 读的断言（knob 生效）。
3. **集成回归**（E2 模式浓缩）：dispatch → agent fake 收 ack → 不回 result → 拨 accepted_at → sweep → expired。

### 是否阻塞 Phase 2

**否**，但**优先级最高**——Phase 2 引入 compose up/pull 长任务后僵尸概率上升，M2.0 批修掉最安心。修复是纯 sweep 追加，不碰执行路径。

---

## #13 truncateOldest 救不了单 gen 目录

### 当前代码位置

- `backend/agent/internal/rootd/server.go:154-208` `truncateOldestLocked()`：扫 `rootd-audit-<gen>.jsonl`，:177 `if gen < curGen && ...` 只挑**严格老于当前 gen** 的文件 → :181 `oldestGen < 0 → return false`（没有更老的可截）。
- 调用点 :263-270：100% last resort——admission `TryAcquire` 失败 → `s.mu.Lock(); truncateOldestLocked(); Unlock()` → **重试一次** `TryAcquire` → 仍失败 → `audit-capacity-exhausted:admission` 拒绝 + `writeFailures++`。
- rotation：`backend/agent/internal/rootd/audit.go:122-141` `Rotate()/rotateLocked()`——32MB 触发（`DefaultRotationBytes`），gen++ 开新文件。

### 问题产生条件

**quota < rotation 阈值**（或运行早期从未 rotate 过）——目录里只有 gen=1 一个文件：quota 打满 → `truncateOldestLocked` 扫不到 `gen < 1` 的文件 → return false → 重试 admission 仍失败 → **拒绝，且每轮都拒绝**。F2b 实弹场景就是 64KB quota（rotation 32MB 永不触发）——F2b run 1 的 rescue 之所以成功是因为**跑了多轮已有 rotate**（truncated_gens_total=14 是 F3 多 gen 场景）；单 gen + 打满 = last-resort 路径完全死掉，这个组合**没有实弹覆盖**。

### 影响范围

- 小 quota 部署（测试环境、边缘小节点、故意收紧 admission 的场景）：审计容量一旦 100%，**所有 destructive op 永久拒绝**，只能人工删文件；
- 主链 32MB rotation 的生产部署几乎不触发（quota 默认远大于单 gen）——是**配置组合缺口**，不是主路径 bug。

### 复现方法

F2b 同款但掐掉 rotate：独立 rootd 实例（`--sock /opt/vesper-f2/root.sock`）+ `admission.quota=65536` + **rotation 强制 ≥ quota**（新 flag 或临时改 `DefaultRotationBytes`）→ 灌 canary.mark 到 100% → 观察：`trunc-<gen>` intent 不出现（truncateOldestLocked 直接 false）、`audit_state.json write_failures` 递增、op 全拒。单元级：单文件目录 + 满 quota → 调 Invoke 路径 → 断言现状拒绝（红），修复后 rotate+truncate 放行（绿）。

### 修复方案

100% last-resort 路径追加**单 gen 兜底**（`truncateOldestLocked` 调用点，:263-270）：

```
s.mu.Lock()
freed := s.truncateOldestLocked()
if !freed && s.audit.Gen() == 1 {
    // Single-generation directory (quota < rotation threshold): the
    // current gen IS the only file. Rotate first so gen 1 becomes an
    // older generation, then truncate it. The rotated-out content is
    // exactly what the 100% last resort is allowed to sacrifice —
    // the truncation intent/result pair still audits the sacrifice.
    _ = s.audit.Rotate()
    freed = s.truncateOldestLocked()
}
s.mu.Unlock()
```

- Rotate 后 gen 1 文件成为「老 gen」→ 现有 truncateOldestLocked 原样命中 → intent/result 审计对（`trunc-1`）照常落 → `truncatedGens++`；
- **语义代价**：牺牲当前 gen 内容换准入——这正是 ADR-0011「100% last resort」的定义域（F3 实弹已证明多 gen 时同样牺牲最老 gen，这里只是把牺牲对象换成单 gen 自己）；
- 更宽的兜底（`Gen() > 1` 但 truncate 仍 false 的病态组合）不做——扫目录逻辑已覆盖，留 marker 不扩 scope。

**不做的**：不改 admission 语义；不动 rotation 阈值；不引入 in-place 文件尾部截断（重写 JSONL 是更大的坑）。

### 自动化测试方案

1. **单元**（`rootd/server_test.go` 或新 `truncate_test.go`）：临时目录单 gen 文件 + 满 quota admission → Invoke destructive op → 断言：op 成功、`truncated_gens_total==1`、reserve 里 `trunc-1` intent+result 对、目录里 gen 1 被删（rotate 后 gen=2 新文件为空或含本条）。
2. **单元**：多 gen 场景回归——现状路径不变（不触发 rotate 兜底，`freed=true` 直接命中）。
3. **集成**（F2b 浓缩）：独立 rootd 实例小 quota 单 gen 灌满 → 断言放行 + audit_state 指标。

### 是否阻塞 Phase 2

**否**。生产默认 quota/rotation 组合不触发；是配置缺口。M2.0 批修（diff ~10 行 + 2 个单测）。

---

## #14 rotation 保留窗口静默封顶 usage（监控盲点）

### 当前代码位置

- `backend/agent/internal/rootd/audit.go:225-253` `Usage()`——**只数目录里现存的 `rootd-audit-*.jsonl`**；被 truncateOldest 删掉的老 gen 不再计入；
- `audit.go:255-267` `StateSnapshot`——已有 `TruncatedGensTotal int64 json:"truncated_gens_total"` 字段（f2ed8e9 加的），heartbeat 上报；
- `server.go:204` `s.truncatedGens++`（truncate 成功计数）；
- 实弹证据：F3 第一跑——目标 56000 打满后 rotation+truncate 持续腾空间，**usage 永不超 quota**（保留窗口 ≈14 gen ≈ 56.7KB 饱和），32908 发才被发现。

### 问题产生条件

持续写入压力 + rotation + truncate 腾空间形成**平衡态**：写入速率 = 腾空间速率 → usage 稳定在 quota 之下 → capacity_warning 永不触发（tier < 75）→ 监控视角「容量健康」，实际累计写入量巨大且老 gen 被持续牺牲。没有任何信号把「truncate 在活跃发生」推到监控面。

### 影响范围

- **不是数据丢失**（truncate 有 intent/result 审计对，reserve 链完整）——是**容量遥测失真**：「usage 60%」与「已牺牲 14 个 gen」并存而无人知晓；
- 排查成本高：F3 第一跑烧了 32908 发才发现窗口在封顶；
- Phase 2 关联：docker logs/stats 流式 op 上量后审计写入速率上升，这个平衡态更容易常驻。

### 复现方法

F3 模式有界循环：quota 56000 独立实例 → 60 发 canary.mark @1/s → 观察 `audit_state.json`：usage 始终 < quota、`truncated_gens_total` 持续 climbs、journal capacity_warning 缺席。修复后：snapshot 新增 gens_on_disk + tier<75 时 truncate 活跃 → slog.Warn + 指标可见。

### 修复方案

**监控面补齐（代码 delta 极小）**：

1. **StateSnapshot 增加 `GensOnDisk int64`**（`json:"gens_on_disk"`）——Usage()/scan 时顺手计数；agent heartbeat 上报（现有快照通道零改动）；
2. **rootd 侧活跃 truncate 告警**：`truncateOldestLocked` 成功时，若当前 `admission.Tier() < 75`（容量告警线以下却在牺牲 gen = 异常平衡态信号）→ `slog.Warn("rootd audit truncated below warning tier", gen, tier, truncated_gens)`——一行日志，进 journal 可查；
3. **Runbook**：LINUX_DEPLOYMENT_GUIDE 监控段追加一节——「truncate 活跃度监控」：告警规则建议 `truncated_gens_total` 增量 > 5/小时 且 tier < 75 → warn（Prometheus/脚本两种写法都给）；
4. **Central 侧（可选，同批）**：audit REST 已有 rootd 审计记录（`ReserveEventTruncated` intent/result 落 reserve JSONL → tailer ship → central audit_logs）——查询 `action='rootd.reserve.truncated'` 的时间分布即活跃度曲线，**无新代码**，runbook 给查询语句即可。

**不做的**：不加新告警系统；不改 admission/rotation 语义；不做 gens 保留窗口 knob（那是行为变更，不是监控）。

### 自动化测试方案

1. **单元**（`rootd/audit_test.go`）：3 gen 目录 → `SaveSnapshot` → 断言 `GensOnDisk==3`；删一个再存 → 2。
2. **单元**（server 级）：tier mock < 75 + truncate 成功 → 断言 warn 日志路径被走（slog test handler 或导出 counter）。
3. **集成**（F3 浓缩有界版，10 发）：小 quota 实例灌到 truncate 发生 → 断言 snapshot `gens_on_disk` 下降 + `truncated_gens_total>0` 同时 usage < quota——即「平衡态可观测」。

### 是否阻塞 Phase 2

**否**，纯监控补齐。M2.0 批尾做（快照字段 + 一行 warn + runbook 段落）。

---

## 汇总

| # | 一句话 | 主修复点 | diff 量级 | 阻塞 P2 |
|---|---|---|---|---|
| 11 | ship 失败 ack 照发静默丢 | AuditAck +failed_seqs；tailer 回拨重发 | proto 2 行 + central ~15 行 + agent ~40 行 | 否（M2.0） |
| 12 | 僵尸 running 永驻 | sweep step 3b stale 收割（24h knob） | ~30 行 + config | 否（M2.0，**优先级最高**） |
| 13 | 单 gen 目录 last-resort 死掉 | truncate 失败 + gen==1 → Rotate 再 truncate | ~10 行 | 否（M2.0） |
| 14 | truncate 平衡态监控盲 | snapshot +gens_on_disk；tier<75 warn；runbook | ~15 行 + 文档 | 否（M2.0） |

四项全不阻塞 Phase 2 门槛，统一编入 **M2.0 quick-win 批**（见 PHASE2_IMPLEMENTATION_PLAN.md §3），先于 docker/terminal 主链路合入——#12 尤其要在长任务（compose pull）进场前修好。

> 交叉引用：#11 依赖 e667423 的 fallback 循环结构；#13/#14 共享 truncateOldestLocked 代码面（同文件相邻改动，一次 PR 提交避免冲突）；#12 独立。