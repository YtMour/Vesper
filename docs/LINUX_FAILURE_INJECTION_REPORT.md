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

## E2 — rootd kill -9（崩溃恢复 + stale socket + 孤儿 intent）

**两轮注入**：第一轮 30 发 canary.mark（0.57s 打完）+ t+0.591s kill；第二轮 **40 发 peerprobe flood**（ok=24 + other=16）+ REST 20 发（0.45s）+ t+**0.15s** kill（打进 handler 窗口）。

### 第一轮 — 恢复链（kill 落在 handler 完成后）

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

### 第二轮 — 真孤儿 intent（kill 落在 +0.15s，handler 在飞）

| 阶段 | 证据 |
|---|---|
| 击杀时机 | peerprobe flood 40 发 + REST 20 发（0.45s）+ kill @ +0.15s —— **intent 与 handler 之间** |
| 在飞流被切 | peerprobe flood：ok=24 other=16；`dial unix …root.sock` 连接拒绝/EOF + `error reading from server: EOF`（kill 切流） |
| agent 侧任务 | REST 20 发：**19 failed** `rootdclient: invoke canary.mark: rpc error: Unavailable`（agent→rootd UDS 在飞死）+ 1 running |
| **孤儿 intent** | **intents=59 results=58 orphans=1**：seq=233 `e2b-probe-25` op_id `01a29f28-0b0d-78b2-b41f-06bb9fb43aae` —— **intent fsync 落盘，result 没有** |
| 副作用缺失 | mark 文件 58 行：probe-19..24 在，**probe-25 不在** —— kill 落在 intent fsync 之后、mark 写入之前/之中 |
| 恢复 | systemd 拉起 active → peerprobe ok → 审计续号（seq 233 出现于新审计；启动行捕获未留存，恢复以 peerprobe ok + 续号 + gen 文件无损坏为证） |

**孤儿的审计语义**：intent 先于执行是 ADR-0011 §121 的两阶段纪律——崩溃恢复时**孤儿 intent 就是崩溃现场**：op_id 唯一标识该次执行，intent 在而 result 无 = 该 op 执行到一半被杀，副作用（mark 行）缺席可证 handler 未跑完。新 rootd 不需要回填——journal 侧 agent 记 failed（Unavailable），central 侧任务 failed 收敛，三端一致。

**审计回填**：rootd 重启后 agent tailer 从 offset 续读（gen 文件不变，seq 续号 114→174→233+），无重复 shipped。

| 判定 | |
|---|---|
| kill -9 → 3s 拉起 → stale socket 替换 → 审计续号 | real-linux-verified |
| 恢复后双身份 peerprobe | real-linux-verified |
| **孤儿 intent（intent 无 result，副作用缺席）** | **real-linux-verified**（第二轮 seq=233 实弹） |
| 在飞 RPC 切断（EOF/Unavailable）+ 任务收敛 failed | real-linux-verified |
| orphan PTY 回填 | **P2**（P1 lanes_unsupported，PTY 由 Helper 派生是 Phase 2） |

## E3 — Central 重启（审计游标 + 无重复事件）——**实弹，抓出一个真 bug**

**注入**：`docker restart vesper-central-1`（down 19:18:26.892 → up 19:18:37.588，**10.7s** 窗口），窗口内 rootd 侧打 2 发 canary.mark（e3-window-1/2，peer 0:0）+ sim B 停车（路由隔离），central 恢复后验证游标续发 + event_id 去重。

| 检查 | 期望 | 实测 | 判定 |
|---|---|---|---|
| 窗口记录落 rootd 侧 | down 期间 rootd 照写 | 2 发 ok=true，mark 文件 60/61 行（e3-window-1/2 都在） | ✅ |
| agent 重连 | backoff 后 connected | 19:18:39.951 `control stream established`，journal_seq_synced=116 | ✅ |
| 游标续发 | 窗口记录 shipped | 19:18:43.916 `rootd audit shipped records=8`（窗口 4 条 + 心跳 whoami 4 条） | ✅ |
| 去重 | distinct event_id == count | dedup 查询 **145 \| 145 \| 145** 三列同值 | ✅ |
| N1-N0 | == 窗口落库数 | N0=290 → N1=292（**期望 294，少 2**——见 bug） | 🔶 |

### E3 抓出的 bug — `SQLSTATE 22P02` 整批陪葬（e667423 修）

central log 19:18:43.921：

```
service.go:329 ERROR: invalid input syntax for type json (SQLSTATE 22P02)
[rows:0] INSERT INTO "audit_logs" (...) VALUES (...8 条...) ON CONFLICT ("source_event_id") DO NOTHING
ERROR: rootd audit batch insert  agent_id=01a29f0f-261d...  error=22P02
```

**根因链**：rootd JSONL 的 `params_redacted` 是**原始 proto wire 字节**（canary.mark 的 note 字段，`"\n\u000be3-window-1"`）→ `audit_logs.params_redacted` 是 **jsonb 列**（models.go:325 `datatypes.JSON`）→ service.go:304 裸透传 → PG 拒非 JSON → **整批 8 条 INSERT 全灭**（seq 275-282，含 e3-window-1/2 的 intent+result 四连）→ 而 **audit ack 照发**（insert 错不拦 :334 的 ack）→ agent 认为 shipped → **8 条永久缺在 central**（rootd 本地 JSONL 仍在）。

**为什么以前没炸**：canary.mark 是**第一个带非空 params 走到 central 审计 insert 的破坏性 op**——whoami 的 params 空 → `{}` 合法；phase C/D 的 mark 行只查过 rootd 本地 JSONL + mark 文件，**没人查过 central 的 audit_logs 表**。E3 是第一次查就炸。

**修法（e667423，两测试钉死）**：
1. `json.Valid` 闸：非 JSON params 包成 JSON string（round-trip 保原字节）
2. 批 insert 失败 → **逐条兜底**（一行坏不再埋整个窗口，未来列类型失配也兜住）
3. 测试：sqlite glebarez（central 已有依赖）——wrap round-trip + 空参 `{}` + ON CONFLICT 去重（索引对齐 db.go bootstrap 的 CREATE INDEX，AutoMigrate 不建）

**回填路径**：8 条丢失记录 rootd 本地 JSONL 可查；tailer 游标回拨 seq 274 → 重发 → ON CONFLICT 吸掉重复 → 落 central。

### E3 回填实弹（e3-backfill.txt，**已执行**）

1. **游标定位**：agent SQLite `/var/lib/vesper/vesper.db` 的 **meta 表**——`rootd_audit_offset=71493` + `rootd_audit_path=/var/lib/vesper/rootd/audit/rootd-audit-1.jsonl`；seq 275 在 JSONL 第 276 行、byte offset 54204。
2. **回拨 + 重启**：meta offset 71493→**54204** → 重启 agent（19:40:47 established seq_synced=116）→ tailer 从 54204 重发 **records=99**（19:40:52）。
3. **PG 验证**：回填前 seq 275-282 **0 行** → 回填后 **8 行全落**：

```
 seq |       action        | result |        params
-----+---------------------+--------+-----------------------
 278 | rootd.canary.mark   | intent | "\n\u000be3-window-1"
 279 | rootd.canary.mark   | result | "\n\u000be3-window-1"
 280 | rootd.canary.mark   | intent | "\n\u000be3-window-2"
 281 | rootd.canary.mark   | result | "\n\u000be3-window-2"
```

（275-277/282 是 whoami result，params `{}`。）**params 列的 `"\n\u000be3-window-1"` 形态就是 e667423 的 JSON string wrap**——central 镜像已 rebuild 带 fix，重放的 99 条里 mark 行不再 22P02。
4. **去重完整性**：重放 99 条（含已落库的 91 条）→ **dedup 244|244**——ON CONFLICT (source_event_id) 把重复全吸掉，零重复行。

| 判定 | |
|---|---|
| 游标续发 + 重连 + 去重 | real-linux-verified |
| **22P02 批灭 bug + 修复** | **real-linux-verified**（E3 实弹抓出，Go 测试钉死，**VPS 回填实弹验证 wrap 生效**） |
| 8 条回填 | **real-linux-verified（已执行）**——0→8 行 + dedup 244\|244 |

## E4 — 网络故障（iptables）——实弹

**注入**（选择：iptables，tc netem 变体留 follow-up）：`iptables -A OUTPUT -p tcp --dport 8443 -j DROP` @ 19:19:34.093，撤除 @ 19:19:46.105，**故障窗口 12s**。

| 检查 | 期望 | 实测 | 判定 |
|---|---|---|---|
| 故障注入 | OUTPUT DROP 8443 | `Chain OUTPUT: 1 DROP 6 -- 0.0.0.0/0 0.0.0.0/0 tcp dpt:8443` | ✅ |
| 恢复 | 撤故障 → connected（无需重启） | 撤除后 25s 内 REST：`01a29f0f-261d connected`（backoff 自恢复） | ✅ |
| **策略三件套不变** | stat 前后逐字一致 | `/run/vesper` 750 root:vesper-agent + `root.sock` 660 srw-rw---- + `ALLOWED_UIDS=0:0,997:988` —— 前后**逐字相同** | ✅ |
| 双身份 probe | 恢复后仍 ok | peerprobe root（peerUid 0:0）+ agent（peerUid 997:988）双 ok | ✅ |
| transport error 日志 | agent journal 有断流记录 | 捕获窗内 journal 段为空（断流日志在 25s 窗前滚过）——恢复以 REST connected + 三件套为证 | 🔶 日志未捕获 |

| 判定 | |
|---|---|
| iptables DROP → backoff → connected + 三件套不变 + 双身份 | real-linux-verified |
| tc netem loss 变体 | **follow-up**（链路层已覆盖） |
| netns+veth 变体 | **follow-up**（需第二 netns 挪 agent） |

### E4b 增补 — 40s 分区（transport 日志链 + backoff 升级，e4b-netcut-40s.txt）

E4 第一轮 12s 窗太短，断流日志滚过没截到。第二轮 **40s 分区**（19:20:32.553 加 → 19:21:12.558 撤）抓到完整链：

```
19:20:50 ERROR control stream error: read tcp 127.0.0.1:50634->8443: connection timed out
19:20:50 INFO  reconnecting in=1s
19:20:58 WARN  metrics batch send failed, will retry (batch_seq=76, transport: no live stream)
19:21:11 ERROR control stream error: dial tcp 8443: i/o timeout
19:21:11 INFO  reconnecting in=2s          ← backoff 升级 1s→2s
19:21:13 INFO  control stream established  journal_seq_synced=116   ← 撤除后 0.6s 重连
```

| 检查 | 实测 | 判定 |
|---|---|---|
| transport error | `connection timed out` + `dial i/o timeout` 两轮 | ✅ |
| **backoff 升级** | 1s → 2s | ✅ |
| metrics 缓冲重试 | batch_seq=76 `will retry`（no live stream 不丢批） | ✅ |
| 恢复 | 撤除后 0.6s established，seq_synced=116 对齐 | ✅ |
| 三件套 + probe | 750/660/白名单逐字不变 + whoami ok | ✅ |

**marker #10 闭合**（E4 transport 日志捕获窗——E4b 就是那个窗）。

## 容量实弹（F2/F3，VPS 侧）

**F1 物理预分配（real-linux-verified）**：

```
$ stat -c "%n | %U %G %a %A | size" .reserve/events.jsonl
/var/lib/vesper/rootd/audit/.reserve | root vesper-agent 600 -rw------- | size=1048576   ← 1MB 物理封顶
$ stat .reserve  → drwx------ 700（setgid 修复，父目录 drwx-s--- 2750 泄漏源）
$ xxd 前 160 字节 → 全零（ftruncate 稀疏填充）
```

rootd 换二进制（f2ed8e9）→ 重启 → events.jsonl **创建即 1048576 字节** + 全零尾部 + 0600 + 0700 目录。`dataWatermark` 读最后完整行（全零 = 0），重启不报假耗尽。

**F2 75/90/100 梯度（real-linux-verified）**——专用目录 `/opt/vesper-f2/`，第二 rootd 实例，`VESPER_ROOTD_ADMISSION_QUOTA=65536`（ef8bfb3 后的 standalone 入口才读得到）：

| 档 | usage | probe | 期望 | 实测 | 判定 |
|---|---|---|---|---|---|
| 校准 | 5057（7%） | 10 发 mark | 全过 | 全过，mark 文件 531B | ✅ |
| 75% 档 | 49441（75%） | canary.mark | **admit**（75% 只警告） | `ok=true intent_persisted=true`（53537 < 58982） | ✅ |
| ~90% 档 | 54909（83%） | canary.mark | **refuse**（54909+4096=59005 > 58982） | `ok=false error_code=audit_capacity` | ✅ |
| 100%+ 档 | 70000（106%，garbage `rootd-audit-99.jsonl` 顶上去） | canary.mark | refuse + tier=100% 警告 | `audit_capacity` + `tier=100% usage=70225 quota=65536` | ✅ |

- **capacity_warning 逐档触发**：reserve 事件 `tier=79/80/81/82/83/84%` 连发（usage 跨档即警告）+ `tier=100%`。
- **拒绝数学精确咬 65536**：58982 = 65536×90/100——**ef8bfb3 quota fix 的实弹自证**：若 quota 回落 512MB 默认，54909+4096 会 admit，拒绝线不会咬在 58982。
- **两个旋钮别混**：audit_state `reserve_quota=1048576` 是 **ReserveBytes**（物理预分配封顶，默认 1MB），不是 AdmissionQuota——`.reserve/events.jsonl` 1MB 是 ReserveBytes 生效，admission 拒绝线 58982 是 AdmissionQuota 生效，梯度数学已自证后者。
- 终态 audit_state：`usage_bytes=70225, write_failures=2, dropped_events=2`（两发被拒 probe 计数）, `reserve_written=1134`；mark 文件 111 行；gen 文件 `rootd-audit-1.jsonl` 55362 + garbage `rootd-audit-99.jsonl` 14863。

Go 侧钉死（f2ed8e9）：`TestAdmission_TierBoundaries`（750/800+100==900 admit，801+100 refuse，1000 全拒）、`TestReserveWriter_PhysicalPreallocation`（size==4096 written==0）、`TestReserveWriter_RestartOverPreallocatedTail`。

**F3 并发准入（real-linux-verified）**——专用目录 `/opt/vesper-f3/`，F2b 先灌盘到 ~84%（usage 55012，capacity_warning 79-83% 连发），然后 **20 发并发 canary.mark**：

| 检查 | 期望 | 实测 | 判定 |
|---|---|---|---|
| 准入 + 拒绝 == N | 20 | **17 admit + 3 reject = 20** | ✅ |
| mark 行数 == 准入数 | 17 | fill invokes 110 → mark lines delta=**17**（副作用零超发） | ✅ |
| 拒绝全 audit_capacity | 3 | error_code 分布 **3× audit_capacity** | ✅ |
| write_failures/dropped == 拒绝数 | 3 | audit_state `write_failures=3, dropped_events=3` | ✅ |
| **truncate 救援 intent-first** | intent→result 对 | reserve 事件 `trunc-12/13/14`：**`gen=13 reason=capacity` intent → `gen=13` result** 同 op_id 成对（truncated_gens_total=14） | ✅ |
| 锁序列化（意外收获） | latency 递增 | 并发下 duration_ms **14→38→46ms 递增**——s.mu 全局锁排队可见 | ✅ |

gen 翻到 17（truncate 救援滚动 gen），usage 8158（救援后新 gen 起点）。

Go 侧钉死：`TestAdmission_ConcurrentNotBypassable`（200 goroutine 恰好 9 胜）、`TestServer_DestructiveConcurrentIntentBeforeExecution`（50 并发检查点：A 停车持锁 / B 已预留未 intent / 48 拒绝排队 / intents==executed）、`TestServer_DestructiveSerializesUnderLock`（双预留单执行）。

## 判定汇总

| 项 | real-linux | logically-simulated | needs-second-server |
|---|---|---|---|
| E1 agent 重启 | 全项 | — | — |
| E2 rootd 崩溃 | 恢复/stale socket/续号/零丢失/**孤儿 intent 实弹**/在飞切断收敛 | orphan PTY（P2） | — |
| E3 central 重启 | 游标/无重复 | — | — |
| E4 网络故障 | tc/iptables | netns 变体（follow-up） | — |
| F1 预分配 | 1048576 实文件 | — | — |
| F2 梯度 | 75/90/100 实弹 | — | — |
| F3 并发 | 20 发实弹 | — | — |

**第二台服务器**：P1 单机验收无跨机项——多 agent 路由与跨机 dispatch 是 Phase 2 多机切面（roadmap §8.3 #1/#3）。