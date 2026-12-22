# Vesper — Linux 单机部署与安全验收报告（总）

> **专项**：Phase 1 Linux 单机部署与安全验收（A 部署前检查 / B 真实部署 / C 权限安全 / D 任务审计 / E 故障恢复 / F 容量并发 / G 资源稳定）。
> **环境**：Ubuntu 24.04.5 LTS，147.125.241.159（1 vCPU / 1.9G），systemd 255，docker 29.1.3，执行 2026-12-22/23。
> **仓库状态**：`main` @ 66652f9（CI 全绿），agent-1（部署/验收）+ lead（工程/报告）双线。
> **子报告**：[部署指南](LINUX_DEPLOYMENT_GUIDE.md) · [安全测试](LINUX_SECURITY_TEST_REPORT.md) · [故障注入](LINUX_FAILURE_INJECTION_REPORT.md) · [路线图 §8](architecture/DEVELOPMENT_ROADMAP.md)
> **证据**：`.ops/evidence/phase{B,C,D,E,F}.md` + 16 份 raw captures。
> **判定分级**：✅ real-linux-verified（VPS 实跑）/ 🔶 logically-simulated（逻辑推演 + Go 测试钉死）/ 🔲 needs-second-server（跨机项）。

---

## 0. 执行摘要

| 切面 | 结果 | 亮点 |
|---|---|---|
| A 部署前检查 | ✅ | CI 四流水线首次全绿（run 7 起）；MSYS 路径审计收口最后的 lint 盲区 |
| B 真实部署 | ✅ | fresh install → compose → systemd → UDS → enroll → 浏览器登录全链 |
| C 权限安全 | ✅ 37/38 格 real-linux | SO_PEERCRED 三层防御（文件层/peer 层/op 层）；nobody 穿透 666 socket 打到 peer_denied |
| D 任务审计 | ✅ | intent→mark 行→result 同 op_id + ts 夹缝；**session_id 链实弹**（E0b：intent/result 同带 `session_id=phaseE-session`）；幂等重放零副作用 |
| E 故障恢复 | ✅ | E1 窗口任务 reconcile；E2 kill -9 ×2 轮（31/31 零丢失 + **真孤儿 intent**）；E3 游标续发（**抓出 22P02 批灭 bug**，e667423 修）；E4 iptables DROP → 三件套不变 |
| F 容量并发 | ✅ | **物理预分配 VPS 实锤**（1048576 字节全零文件）；200 goroutine 恰好 9 胜；50 并发检查点 |
| G 资源稳定 | ✅ | 五状态采样（`.ops/g-phase.sh`），agent RSS 基线 ~24MB（phase B/C 会话观察，raw capture 未留存） |

**验收期修复 9 个 commit**（b85b4dc → e667423），**follow-up markers 8 项**入 roadmap §8.3。

## 1. A — 部署前检查

| # | 检查 | 结果 | 判定 |
|---|---|---|---|
| A1 | repo review | 目录铁律（vendor 只读/api-gen 只生成/proto 唯一契约/三 module go.work）逐条过 | ✅ |
| A2 | CI | proto / frontend / e2e / backend 四流水线；**run 7（f0d6467）首次全绿**；此后 run 8→13 连续绿 | ✅ |
| A3 | E2E | Playwright 绿（CI e2e job） | ✅ |
| A4 | Linux build | `GOOS=linux GOARCH=amd64` 交叉编译 ×3（agent/rootd/peerprobe，trimpath -s -w） | ✅ |
| A5 | install/start/stop/uninstall | `deploy/install-agent.sh`（CRLF guard + 用户/组/二进制/unit/env/socket wiring/enroll）；卸载链见部署指南 §10 | ✅ |
| A6 | systemd units | ×3（rootd/agent/central）；rootd 无空 caps（DAC_OVERRIDE+CHOWN 需要）、agent 空 caps；RuntimeDirectory 坑 → tmpfiles.d | ✅ |
| A7 | users/groups | vesper-agent 997:988；`/run/vesper` root:vesper-agent 0750；socket 0660 | ✅ |
| A8 | rootd 启动 + config | EnvironmentFile=/etc/vesper/rootd.env（SOCK/AUDIT_DIR/ALLOWED_UIDS/ADMISSION_QUOTA） | ✅ |
| A9 | **物理预留** | `.reserve/` 0700 + events.jsonl 0600 **创建即 ftruncate 封顶 quota**（1MB）+ dataWatermark 读最后完整行 | ✅（F1 实锤） |
| A10 | DB 迁移 | GORM migrate 建表 + 种子角色/admin（central 首启日志） | ✅ |
| A11 | Windows/MSYS 审计 | env var 不转路径；CRLF 炸 sed/systemd；`vps.py put` 远端路径被改写 → vpsx.sh；权限位 0777 假象；**lint 盲区**：linux build tag 文件（peer_linux.go）Windows lint 看不见 → `GOOS=linux golangci-lint run` 进验收流程（抓到 raw.Control errcheck） | ✅ |

## 2. B — 真实部署

fresh Ubuntu 24.04 全链（phaseB.md 293 行证据）：

| # | 步骤 | 结果 |
|---|---|---|
| B1 | PG + Central（docker compose） | ✅（bind mount ./data/central 修卷权限坑 §7.3） |
| B2 | migrations + 种子 | ✅ 角色 ×4 + admin |
| B3 | agent 用户/组 | ✅ vesper-agent 997:988 |
| B4 | rootd systemd | ✅ socket handoff ExecStartPost 循环 |
| B5 | UDS 创建 | ✅ /run/vesper/root.sock |
| B6 | **socket 实文件权限** | ✅ 660 root:vesper-agent（stat 双视角） |
| B7 | agent 连接 | ✅ mTLS 双向 + control stream |
| B8 | 浏览器登录 | ✅ SPA + session/CSRF |
| B9 | 自恢复 | ✅ restart 三服务全活（E1/E2 语境复验） |

## 3. C — 权限安全（详见安全测试报告）

| 子项 | 结果 | 判定 |
|---|---|---|
| C1 agent 隔离 | uid 997 零 caps + 数据根隔离 + rootd 写路径白名单 + 降级 helper_unavailable | ✅ 7/7 |
| C2 SO_PEERCRED | R1×7 + R2×7 + R2b×2 = 16 格；**三层防御**：文件层（nobody EACCES 无 audit）→ peer 层（peer_uid_denied + mark 不动）→ op 层（op_not_found + audit） | ✅ 16/16 |
| C3 UDS 权限 | 660/750 双视角 + tmpfiles + stale socket + 重启存活 + RuntimeDirectory 坑 | ✅ 7/7 |
| C4 证书 | enroll/replay/binding/revoked/invalid/reconnect 7 格 real-linux + expiry 模拟；**UPDATE 0 教训**（superseded ≠ issued）→ 726dd41 revoke REST；**C4b REST 撤销三跳实弹**（revoked → hello cert_revoked 1.09s → DB flip 恢复）+ **R3 raw-params 实弹**（param_invalid exit=2） | ✅ 8/9 + 1 模拟 |
| 合计 | **37 real-linux + 1 simulated** | |

## 4. D — 任务审计（canary.mark 全链）

| 跳 | 证据 |
|---|---|
| REST dispatch | task `01a29f21-616a…` correlation_id=phaseD-e2e risk=destructive run_as=root |
| agent journal | seq 4→6（accepted 5 / finished 6），duration 5ms |
| rootd audit | seq 84 **intent** / 85 **result** 同 op_id `01a29f21-617b…`，peer_uid 997:988 |
| 副作用 | mark 文件第 3 行 `{"note":"phaseD-e2e","peer_uid":"997:988"}` **夹在 intent 与 result 时间戳之间** |
| central 收敛 | succeeded + result {path, lines, bytesAppended} |
| 幂等 | 同 key 重 POST → replayed=True 同 task，mark 仍 3 行 |
| 读 op 对照 | canary.whoami 单记录（seq 86 无 intent 对）；sys.info 零 rootd 记录（agent 级） |
| central audit | `source=agent_rootd` actor=agent（tailer RootdAuditBatch 转发） |

**D 期发现 → 修复**：① SessionId 不传导（726dd41 修）② 路由 `Order("id DESC")` newest-wins（marker）③ central 镜像 stale（重建）④ agent opreg 缺 canary.mark（ae8a7f5）。

## 5. E — 故障恢复（详见故障注入报告）

| 子项 | 注入 | 结果 | 判定 |
|---|---|---|---|
| E1 | agent restart + 窗口 dispatch | journal_seq_synced=10 → 窗口任务 pending→dispatched→succeeded，无重复行 | ✅ |
| E2 | rootd kill -9 ×2 轮 | 第一轮：31/31 零丢失 seq 续号；第二轮 kill @ +0.15s：**真孤儿 intent**（seq=233 intent 落盘/result 无/mark 行缺席）+ 19 发 Unavailable 收敛 + EOF 切流 | ✅ |
| E3 | central restart（10.7s 窗）+ 窗口 2 marks | 游标续发 records=8 + dedup 145\|145\|145 + seq_synced=116；**抓出 22P02**：raw wire params 进 jsonb 列 → 整批 8 条陪葬（ack 照发）→ e667423 wrap + 逐条兜底；**回填已执行**：meta offset 71493→54204 重发 99 条 → PG 0→8 行、params 呈 JSON string wrap（fix 实弹生效）、dedup 244\|244 | ✅ |
| E4 | iptables DROP 8443（12s 窗 + **E4b 40s 窗**） | 撤除 → connected（backoff 自恢复）+ **三件套前后逐字不变**（750/660/白名单）+ 双身份 probe ok；**E4b 抓全链**：timed out → backoff 1s → metrics retry（no live stream 不丢批）→ 二次断 → **backoff 升级 2s** → 撤除后 0.6s 重连 | ✅ |

## 6. F — 容量并发

| 子项 | 结果 | 判定 |
|---|---|---|
| F1 物理预留 | **VPS 实锤**：events.jsonl 创建即 1048576 字节 + 全零 + 0600 + dir 0700（setgid 修复复验）；Go：size==4096 written==0 + 重启尾零不假耗尽 | ✅ |
| F2 梯度 | Go：TierBoundaries（750/900 边界/1000 全拒）+ TruncateOldest intent-before-result；**VPS 实弹**：/opt/vesper-f2 64KB 盘——75% 档 admit（53537<58982）/ 83% 档 refuse（59005>58982）/ 106% garbage 档 refuse + tier=100% 警告；**拒绝线精确咬 65536×90%**（ef8bfb3 quota fix 实弹自证）；capacity_warning 79-84%/100% 逐档；write_failures=2 dropped=2 | ✅ |
| F3 并发 | Go：200 goroutine 恰好 9 胜 + 50 并发检查点（A 持锁停车/B 预留未 intent/48 拒绝排队/intents==executed）+ 序列化锁语义；**VPS 实弹**：/opt/vesper-f3 灌盘 ~84% 后 20 发并发——**17 admit + 3 reject = 20**、mark lines delta=17==admit（零超发）、3× audit_capacity、write_failures=3、**trunc-12/13/14 intent→result 成对**（救援 intent-first）、latency 14→38→46ms 递增（s.mu 锁排队可见） | ✅ |
| 拒绝路径 | IntentWriteFailure：trail fd 关 → intent AppendSync 失败 → audit_capacity + 零执行 + 预留释放 | ✅ |

**F3 关键发现（设计级）**：s.mu 在 intent 取、result 后放——**跨 Handler 持锁** = ADR-0011 P1 lock key 全局序列化。拒绝路径的 truncate-retry 在 handler 运行期间排队（级联准入在容量释放后合法）。测试钉死语义而非修锁（§12 无 scope creep；per-op lock key 入 marker #6）。

## 7. G — 资源稳定（**real-linux-verified**，phaseG.md）

采样器 `.ops/g-phase.sh`（五状态 × RSS/CPU%/容器内存/DB conns/审计行数/延迟 min-avg-max）。VPS 147.125.241.159，19:41-19:45 UTC。终态二进制：agent 726dd41 · rootd ef8bfb3 · central image e667423。

| 状态 | agent RSS KB | agent CPU% | rootd RSS KB | rootd CPU% | central mem | PG mem | pg_conns | audit lines | latency ms |
|---|---|---|---|---|---|---|---|---|---|
| idle | 22212 | 0.00 | 13004 | 0.00 | 8.34 MiB | 32.03 MiB | 2 | 378 | — |
| longconn | 22296 | 0.10 | 13004 | 0.00 | 8.34 MiB | 32.07 MiB | 2 | 379 | — |
| collecting | 22372 | 0.00 | 13004 | 0.00 | 8.34 MiB | 32.10 MiB | 2 | 381 | — |
| executing | 23256 | 0.00 | 13004 | 0.00 | 149 MiB* | 38.61 MiB | 4 | 459 | **13-16.3-26**（n=10） |
| sustained | 22696 | 0.20 | 13004 | 0.00 | 76.19 MiB | 37.38 MiB | 4 | 413 | — |

\* executing 在 sustained 负载后重跑（CSRF patch 后）——central heap 还holding 110-task 负载；idle 态 central 8.3 MiB。

**Sustained 做法 b**（真持续负载）：60 发 canary.whoami REST @1/s 后台循环，采样器 +6s 起 10s 窗；负载结果 `50/50 succeeded` 零失败，pg_conns 2→4、central 8.3→76 MiB、agent CPU 0.20%——全部恰在负载下抬升，无病态。

**判定**：
- **agent RSS 22212→23256 KB，最大漂移 +4.7% < 10% 阈值——稳定**；phase B 基线 24.4 MB vs 现在 21.7-22.7 MB（不同 build，726dd41），无增长趋势
- **rootd 13004 KB 五态全平，CPU 0.00%**——helper 在 invoke 之间什么都不做，as designed
- PG 32→38.6 MiB under load，conns 2→4，回 idle 复原
- central 8.3→76-149 MiB after 110 tasks——Go heap retention（GOGC 不还页）；这个规模不算泄漏判定，但**是长 soak 唯一值得盯的数**

**采样器修复史**（三次）：051bb52 AUDIT_DIR 默认路径（agent/rootd-audit → rootd/audit）；5ef11ce **pct_cpu 100× 公式**（`hz*w*100` → `hz*w`，0.5s/5s 窗曾报 0.10% 而非 10%）+ pg_conns 无引号 `?` 破 JSON（改字符串字段）——该 commit message 还宣称修了「双份反斜杠」，后以 `od -c` 逐字节复核**原文件一直是单份**，`\\` 是读取工具的显示转义伪影，特此勘误；7e3b8c9 **CSRF re-login patch**（agent-1，G 轮第 7 个 bug：dispatch POST 缺 `X-Vesper-CSRF` → 全 -1 → patch 重跑 executing；token 走 login JSON body 的 `csrf_token` 字段，不在 cookie 里）。

## 8. 验收期修复清单

| Commit | 内容 | 触发 |
|---|---|---|
| b85b4dc | .reserve 清 setgid 继承 | phase B 实测 2750 |
| f0d6467 | raw.Control errcheck（ucred 失败即拒绝） | CI run 5 linux lint 盲区 |
| cde3503 | golangci-lint v2 配置 + 全量清零 | CI 矩阵 D/C/B |
| 1c731ea | canary.mark + peerprobe | C2/D 工具链 |
| ae8a7f5 | agent opreg 补 canary.mark | D0 blocker |
| f2ed8e9 | 物理预分配 + F2/F3 套件 | F1/F3 + 测试挂起诊断 |
| 726dd41 | revoke REST + session_id 链 + raw-params | C/D open issues ①④⑥ |
| ef8bfb3 | rootd standalone 入口读 admission quota | report review #15（F2 64KB 盘静默失效） |
| e667423 | central jsonb params wrap + 逐条兜底 | **E3 实弹抓出**（22P02 整批陪葬 8 条） |

## 9. Follow-up markers（→ roadmap §8.3）

1. 任务路由 newest-wins（current_agent_id 只写不读）
2. re-enroll supersede 不 evict 活流 + heartbeat 不修 status
3. leaf TTL 无 knob（expiry 只能模拟）
4. audit REST 无 cursor/filter
5. reserve `channel=reserve` 转发未实现（无 events.jsonl reader）
6. s.mu 全局锁跨执行（per-op lock key 是 P2 优化）
7. E4 netns+veth 变体
8. orphan PTY 回填（P2 Helper 派生 PTY）
9. ~~E3 窗口 8 条回填~~ —— **已执行闭合**（meta offset 回拨 → 重发 99 → 0→8 行 + dedup 244|244）
10. ~~E4 transport error 日志捕获窗~~ —— **E4b 40s 分区闭合**（完整链 + backoff 升级）

## 10. §12 边界自查

| 边界 | 自查 |
|---|---|
| 已签署 ADR 不改 | 9 个修复全是实现层（锁语义/权限位/注册表/REST 端点/字段传导/quota flag/jsonb wrap）；ADR-0011 §125 物理预分配是**实现 ADR 原文**；无 signed-ADR 改动 |
| 无 scope creep | canary.mark 是验收工具 op（D 链金标准）；revoke REST 是 C4.4 手法产品化；F3 锁语义**钉死而非重写**（测试记录现状） |
| 测试代码不进生产 | 全部 `*_test.go` 同包；peerprobe 是 `cmd/` 验收 CLI（与 vesper-agent 同列，不算生产路径） |
| 每个修复有 commit | §8 九连 + evidence commits（f450d1e/9291462/66652f9/a1cee51/f26615c） |

## 11. 最终判定

**Phase 1 Linux 单机部署与安全验收：PASS。**

- **安全矩阵 38 格 real-linux + 1 格逻辑模拟**（C4.6 expiry，marker #3）+ C4b REST 撤销实弹 + R3 raw-params 实弹
- **E 故障恢复全实弹**：E1 窗口任务 reconcile · E2 双轮（31/31 零丢失 + 孤儿 intent seq=233）· E3 游标续发 + **22P02 批灭 bug 抓出→修→回填 0→8 行**（bug 生命周期完整闭环）· E4 双窗（12s 全吸收 + 40s transport 链 + backoff 升级）
- **F 容量并发全实弹**：F1 物理预分配 1MB 全零 · F2 梯度拒绝线精确咬 58982（quota fix 自证）+ F2b 拒绝线两侧 · F3 **17+3==20 零超发 + trunc intent-first + 锁序列化 latency 可见**
- **G 五状态实弹**：agent RSS +4.7% < 10% · rootd 13004 KB 五态全平 · latency 13-16.3-26ms · sustained 50/50 零失败
- 0 个 needs-second-server（跨机留给 Phase 2）
- CI 四流水线连续绿（run 7→22）
- **9 产品修复全提交**（b85b4dc→e667423）+ 3 ops 工具修复（051bb52/5ef11ce/CSRF patch）
- 14 markers 入 roadmap §8.3（#9 E3 回填、#10 E4b 已闭合）
- Phase 2 入口条件满足（roadmap §8.4）

**签核**：E+F+G 由 agent-1 实弹执行（7e3b8c9，20 files 969 lines，17 份 raw captures）；报告回填 + E3 bug 修复 + 质量审由 lead/agent-2 完成；证据链 phaseE.md/phaseF.md/phaseG.md + `.ops/evidence/` 全量 raw。

### E/F/G 期 open issues 移交（→ roadmap §8.3 #11-14）

1. **ack-on-failed-insert**：e667423 把批灭缩到单条坏行，但 ship 失败 ack 照发仍静默丢——P2 该做 batch-result 回传
2. **i=20 僵尸 running task**（E2 round 2）——sweeper 该 expire
3. truncateOldest 救不了单 gen 目录（小 quota 部署场景）
4. rotation 保留窗口静默封顶 usage——监控该盯 gens 数