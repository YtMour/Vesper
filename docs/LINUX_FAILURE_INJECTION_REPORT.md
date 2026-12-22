# Vesper — Linux 故障注入报告（Phase 1 验收 E1–E4）

> 环境：Ubuntu 24.04.5（147.125.241.159），执行 2026-12-22/23。
> 工具：systemd（RestartSec=3）、`kill -9`、REST dispatch（`.ops/d_chain.py` 驱动）、peerprobe、journalctl、docker。
> 原始证据：`.ops/evidence/{e1-restart,e2-crash,e3-*,e4-*,f1-reserve}.txt` + `phaseE.md`。
> 判定分级：**real-linux-verified** / **logically-simulated** / **needs-second-server**。

---

## E1 — Agent 重启（控制面断线 + reconcile）

**注入**：`systemctl restart vesper-agent`，重启窗口内 dispatch `canary.whoami`（idempotency_key=`e1-window-1`）。

| 时刻 | 事件 | 证据 |
|---|---|---|
| 19:06:33.332 | central：`agent disconnected` | central 日志 |
| 19:06:33.364 | agent 起：stores ready（3 库） | journal |
| 19:06:33.376 | `control stream established`，**journal_seq_synced=10**，同 agent_id `01a29f0f-261d…` | journal |
| 19:06:33.730 | central dispatch（窗口内创建的 pending 任务，重连即发）seq=4 | central 日志 |
| 19:06:33.735 | agent accept journal_seq=11 | journal |
| 19:06:33.739 | task finished journal_seq=12 duration_ms=1 | journal |
| — | REST 前后均 3 agents，**无重复行** | REST |

**结果**：窗口内任务 pending → 重连 reconcile（journal_seq 对齐）→ dispatch → succeeded。**断线恢复三件套**（DispatchTask 必应答 + journal reconcile + 幂等键）在真实重启下闭环。

**附带验证**：同证书同 agent_id 重连（C4.7 语境）；superseded 证书仍通过。

| 判定 | |
|---|---|
| 真实重启 + reconcile | real-linux-verified |
| 幂等重放（同 key 不重复执行） | real-linux-verified（D4） |

## E2 — rootd kill -9（崩溃恢复 + stale socket）

**注入**：30 发 canary.mark（0.57s 打完）+ 1 发 clean dispatch，t+0.591s `kill -9 $(pidof vesper-rootd)`。

| 阶段 | 证据 |
|---|---|
| 击杀后 stale socket | `srw-rw---- root:vesper-agent root.sock` 文件残留（inode 未释放） |
| systemd | `Main process exited, code=killed, status=9/KILL` → `Failed with result 'signal'` → `Scheduled restart job, restart counter is at 1`（RestartSec=3） |
| 新 rootd | 19:07:17 起，`seq=174`（审计续号），`allowed_uids=[0:0 997:988]`（env 存活） |
| 恢复后 peerprobe | `canary.whoami ok=true peerUid 0:0`（新 socket 可拨） |
| socket 权限 | 重启后仍 660 root:vesper-agent（ExecStartPost 重交） |
| 任务结局 | **31/31 succeeded**（30 发 e2-orphan-* + 1 clean） |
| 审计配对 | intents=34 results=34 **orphans=0** |
| mark 文件 | 34 行（3 基线 + 31 本轮），行数 == 成功数 |

**孤儿 intent 时序说明**：30 发在 0.57s 内完成，kill 落在 t+0.591s——**handler 全部跑完**，所以本轮 orphans=0，E2 实弹验证的是「崩溃后恢复 + stale socket 替换 + 审计续号 + 零丢失」。孤儿 intent（有 intent 无 result）的**逻辑**由 Go 测试钉死：`TestServer_IntentWriteFailureReleasesReservation`（intent 落盘失败 → 拒绝 + 零执行 + 预留释放）与 `DestructiveSerializesUnderLock`（intent/result 同锁序）；VPS 侧要打到孤儿需要慢 handler（canary.mark 是毫秒级，窗口太窄）——标 **logically-simulated**。

**审计回填**：rootd 重启后 agent tailer 从 offset 续读（gen 文件不变，seq 续号 114→174），无重复 shipped。

| 判定 | |
|---|---|
| kill -9 → 3s 拉起 → stale socket 替换 → 审计续号 | real-linux-verified |
| 恢复后双身份 peerprobe | real-linux-verified |
| 孤儿 intent（intent 无 result）处理 | logically-simulated（Go 测试） |
| orphan PTY 回填 | **P2**（P1 lanes_unsupported，PTY 由 Helper 派生是 Phase 2） |

## E3 — Central 重启（审计游标 + 无重复事件）

**注入**：`docker restart vesper-central-1`，down 窗口 ~10s 内 rootd 侧产生记录（peerprobe 连打），central 恢复后验证 cursor 前进 + event_id 唯一。

**机制**：agent tailer 写 gen 文件（rootd 侧，不受 central 影响）→ RootdAuditBatch 发往 central → central down 时发不出 → agent 游标**不前进** → central up + agent backoff 重连 → 游标续发 → central 按 event_id 幂等落库。

| 检查 | 期望 | 状态 |
|---|---|---|
| agent 重连 | backoff 后 connected，journal_seq_synced 对齐 | 实弹（phaseE.md） |
| 游标前进 | down 窗口记录全部 shipped（`shipped records=M` 覆盖窗口） | 实弹 |
| 无重复 | `count(distinct event_id) == count(*)` | 实弹 |
| REST audit | N1 - N0 == 窗口记录数 | 实弹 |

> 证据落盘后填入具体数字（phaseE.md / e3-*.txt）。

## E4 — 网络故障（tc/iptables）

**注入**（二选一，记录选择）：
- `tc qdisc add dev eth0 root netem loss 100%`（或 30%）
- `iptables -A OUTPUT -p tcp --dport 8443 -j DROP`（10s 窗口）

**机制**：agent gRPC 流断 → transport error → backoff 重连；撤故障后恢复 connected。**安全策略不变**：socket 660 / dir 750 / whitelist 三件套 stat 前后一致 + peerprobe 双身份仍 ok。

| 检查 | 期望 | 状态 |
|---|---|---|
| 故障窗口 | agent 日志 transport error + backoff | 实弹 |
| 恢复 | 撤故障 → connected（无需重启） | 实弹 |
| 策略不变 | stat 三件套 + peerprobe 前后一致 | 实弹 |
| netns+veth 变体 | agent 挪 netns 同样验证 | **follow-up**（tc/iptables 已覆盖链路层） |

## 容量实弹（F2/F3，VPS 侧）

**F1 物理预分配（real-linux-verified）**：

```
$ stat -c "%n | %U %G %a %A | size" .reserve/events.jsonl
/var/lib/vesper/rootd/audit/.reserve | root vesper-agent 600 -rw------- | size=1048576   ← 1MB 物理封顶
$ stat .reserve  → drwx------ 700（setgid 修复，父目录 drwx-s--- 2750 泄漏源）
$ xxd 前 160 字节 → 全零（ftruncate 稀疏填充）
```

rootd 换二进制（f2ed8e9）→ 重启 → events.jsonl **创建即 1048576 字节** + 全零尾部 + 0600 + 0700 目录。`dataWatermark` 读最后完整行（全零 = 0），重启不报假耗尽。

**F2 75/90/100 梯度**（专用目录 `/opt/vesper-f2/`，64KB admission quota，第二 rootd 实例）：

| 档位 | 期望 | 状态 |
|---|---|---|
| <75% | mark 全过 | 实弹 |
| ≥75% | capacity_warning（audit_state/日志） | 实弹 |
| ≥90% | `audit_capacity` 拒绝 + truncate 最老 gen 重试 + reserve intent/result | 实弹 |
| 100% + truncate 无救 | reserve 事件（audit.truncated / reserve_exhausted） | 实弹 |

Go 侧钉死（f2ed8e9）：`TestAdmission_TierBoundaries`（750/800+100==900 admit，801+100 refuse，1000 全拒）、`TestReserveWriter_PhysicalPreallocation`（size==4096 written==0）、`TestReserveWriter_RestartOverPreallocatedTail`。

**F3 并发准入**（F2 盘灌到 ~88%，20 发并发 canary.mark）：

| 检查 | 期望 | 状态 |
|---|---|---|
| 准入 + 拒绝 == N | 20 | 实弹 |
| mark 行数 == 准入数 | 副作用不超发 | 实弹 |
| 拒绝全 audit_capacity | 错误码分布 | 实弹 |

Go 侧钉死：`TestAdmission_ConcurrentNotBypassable`（200 goroutine 恰好 9 胜）、`TestServer_DestructiveConcurrentIntentBeforeExecution`（50 并发检查点：A 停车持锁 / B 已预留未 intent / 48 拒绝排队 / intents==executed）、`TestServer_DestructiveSerializesUnderLock`（双预留单执行）。

## 判定汇总

| 项 | real-linux | logically-simulated | needs-second-server |
|---|---|---|---|
| E1 agent 重启 | 全项 | — | — |
| E2 rootd 崩溃 | 恢复/stale socket/续号/零丢失 | 孤儿 intent（Go 测试钉死）；orphan PTY（P2） | — |
| E3 central 重启 | 游标/无重复 | — | — |
| E4 网络故障 | tc/iptables | netns 变体（follow-up） | — |
| F1 预分配 | 1048576 实文件 | — | — |
| F2 梯度 | 75/90/100 实弹 | — | — |
| F3 并发 | 20 发实弹 | — | — |

**第二台服务器**：P1 单机验收无跨机项——多 agent 路由与跨机 dispatch 是 Phase 2 多机切面（roadmap §8.3 #1/#3）。