# Report review — 2026-12-23

> 审校人：agent-2（DESIGN，独立眼睛）。范围：四份验收报告 × 证据文件 × 代码。只审不改。
> 证据源：`.ops/evidence/{phaseB,phaseC,phaseD}.md` + 16 份 raw txt（59a93f5 时点）+
> `backend/agent/internal/rootd/*`、`backend/agent/cmd/*`、`backend/central/internal/{server,taskengine,authsvc,pki,controlplane}`、
> `deploy/{install-agent.sh,systemd/*,docker/docker-compose.yml}`、git 历史（15 个 hash 逐一 `git log` 验证存在）。
> E3/E4/F2/F3/G 的 VPS 实弹段按 lead 指示**不计为 finding**，单列 §3 待落盘清单。

## Verdict: 24 findings（6 major / 11 minor / 7 nit）

major 集中在两处：**部署指南 §2/§5.2/§9 的审计子树路径与权限表**（4 条，与 installer + phaseB/C/f1 的 stat 原文对不上，
§9 #5 的验证命令在验收机上会 stat 到不存在的路径）；**安全报告 C1.6 的 helper_unavailable 字面断言**（phaseB open issue #1
明说没观察到）与 **指南 §8/§9 的 `Authorization: Bearer`**（backend/central 全仓 grep 零命中，REST 只认 session cookie + CSRF）。

## Findings

| # | 文件:行 | 报告说 | 证据说 | 级别 | 建议改法 |
|---|---|---|---|---|---|
| 1 | GUIDE:36,37,119,126,224-225 | 审计目录 `/var/lib/vesper/agent/rootd-audit/`（§2 表、§5.2 两份 env 样例、§9 #5 stat 命令） | 实际 = **`/var/lib/vesper/rootd/audit`**：install-agent.sh:91/99（`install -d -m 2750 … /var/lib/vesper/rootd/audit`）、phaseB.md:149-156、phaseC.md:30/85、f1-reserve.txt:5-6、e2-crash.txt:2 | **major** | 全串替换为 `/var/lib/vesper/rootd/audit`；§9 #5 两条 stat 命令同步改（现路径在验收机上不存在，命令直接失败） |
| 2 | GUIDE:36-38 | audit dir `vesper-agent:vesper-agent 0750`；`.reserve/` `vesper-agent:vesper-agent 0700`；canary-marks `vesper-agent:vesper-agent 0640` | rootd 写子树全为 **root 属主**：audit dir `root:vesper-agent 2750`（installer:99、phaseB:154）、`.reserve` `root vesper-agent 700`（phaseC:37、f1:5）、canary-marks `root vesper-agent 640`（phaseC:76 `-rw-r----- 1 root vesper-agent`） | **major** | §2 表三行 owner 改 `root:vesper-agent`，audit dir mode 改 2750（setgid 是 tailer 组可读的设计，见 installer:96-98 注释） |
| 3 | GUIDE:29-30 | agent.env / rootd.env 均 `root:root 0644` | agent.env = **`root:vesper-agent 0640`**（installer:86-87 chmod 0640+chown；phaseB:264 `-rw-r----- 1 root vesper-agent 292`）；rootd.env = **`root:root 0600`**（installer:94；phaseB:265 `-rw------- 118`） | **major** | §2 表按 installer 实际写：0640 root:vesper-agent / 0600 root:root |
| 4 | GUIDE:116,119 | §5.2 agent.env 样例 `VESPER_AGENT_DATA_DIR=/var/lib/vesper/agent` + `ROOTD_AUDIT_DIR=/var/lib/vesper/agent/rootd-audit`，共 4 个变量 | installer:78-84 写 **`/var/lib/vesper`** + **`/var/lib/vesper/rootd/audit`**，且共 **7 个变量**（多 `HEARTBEAT_INTERVAL=15s` / `METRICS_INTERVAL=15s` / `METRICS_BATCH_INTERVAL=30s`）；DATA_DIR 写错会复现 phaseB issue #1（enroll 落错目录 → "not enrolled"） | **major** | 样例照抄 installer heredoc（7 行全量）；与指南自己 §2 表「agent 数据根 = /var/lib/vesper」消除自相矛盾 |
| 5 | SEC:19（C1.6） | 「rootd 停掉 → agent 起：`helper_unavailable` reject + `helper_healthy=false` 心跳，agent 不崩 — **real-linux（phase B）**」 | phaseB.md:219-245 [6] + open issue #1（:274-279）：观察到的是**任务级** `rootdclient: invoke …: Unavailable` + failed task；**字面 `helper_unavailable` 未出现**（helper client lazy dial，无空闲健康探测）；`helper_healthy` 翻转**未在窗口内观察到**。机制存在（transport.go 心跳字段、main.go:201 root-serve 守卫）但 cited 证据明说没看到 | **major** | C1.6 结果列改为 phaseB [6] 原语义（task-level Unavailable 收敛 + agent 不崩），helper_unavailable/helper_healthy 标注「代码机制在、VPS 未观察（phaseB open issue #1）」；判定降半格或保留 real-linux 但改述 |
| 6 | GUIDE:202,216 | §8 revoke curl `-H "Authorization: Bearer <token>"`；§9 #2 `curl -H "Authorization: Bearer $T"` | `grep -rn "Bearer\|Authorization" backend/central --include=*.go`（非测试）**零命中**；authsvc/middleware.go:29-57 = session cookie → CSRF；实跑全用 cookie jar + CSRF（phaseD `.ops/d_chain.py`、phaseB mint_token.py `csrf=…`） | **major** | 两处 curl 改 `-b cookie.txt -H "X-CSRF-Token: …"`（照 d_chain.py 形态），或注明「需先 login 拿 session cookie」 |
| 7 | FAIL:35,54 | 「第二轮 **20 发 peerprobe flood** + t+0.15s kill」；表内「flood 20 发（0.45s）」 | e2-crash2b:27 flood = **40 发 peerprobe**（`ok=24 ok_false=0 other=16`）；「20 发 / 0.45s」是 **REST 任务 flood**（e2-crash2:33 `fired 20 REST tasks in 0.45s`）。第 54 行把 REST 的发数与时长安到 peerprobe flood 上（同报告 :55 的 ok=24/other=16 倒是对的） | minor | 改「40 发 peerprobe flood + 20 发 REST 任务（0.45s 打完）+ kill @ +0.15s」；孤儿数学不受影响（34+24=58 行仍闭合） |
| 8 | SEC:24（C2 节标题） | 「C2 — SO_PEERCRED 身份矩阵（**8 格** + 穿透格）」 | 正文与自家判定汇总都是 R1×7 + R2×7 + R2b×2 = **16**（SEC:152）；「8」对不上任何数法（每轮 7 个场景 ×2 轮） | minor | 标题改「14 格 + 穿透 2 格」或直接「16 格」 |
| 9 | SEC:15（C1.2） | 「rootd 审计目录**同 owner**」（承上句 vesper-agent:vesper-agent） | phaseB:154 `/var/lib/vesper/rootd/audit | root vesper-agent 2750` —— **owner 是 root**，组才同 vesper-agent；root 属主正是 single-writer 纪律的一部分（phaseB:159-161） | minor | 改「同组 vesper-agent（owner root，2750 setgid 让文件继承组）」 |
| 10 | FAIL:59 | 「恢复：systemd 拉起 active → peerprobe ok → **新 rootd 从 seq 233+ 续号，gen 文件无损坏**」 | e2-crash2/2b 只有孤儿 seq=233（2b:42）与恢复后 peerprobe ok（crash2:37）；**没有新 rootd 启动行**（无 seq=234 类记录）、**无 gen 完整性检查输出**。第一轮有启动行（e2-crash:19 seq=174），第二轮缺同款 | minor | 补一条新 rootd 启动 journalctl 行（phaseE.md 落盘时带上），或把该子句降级为「peerprobe ok 即恢复」 |
| 11 | MASTER:7 | 「14 份 raw captures」 | 59a93f5 时点 `.ops/evidence/*.txt` = **16** 份（git ls-tree 计数）；当前工作区 22 份 | minor | 改「16+ 份」或去掉数字 |
| 12 | MASTER:31 vs 155 | A2「此后 run **8/9/10** 连续绿」 vs §11「CI 四流水线连续绿（run **7→12**）」 | 报告内部两处口径不一（本地证据无法裁决，CI 在 GH 侧） | minor | 统一成一个区间（建议 §11 跟随 A2 或都写「run 7 起」） |
| 13 | MASTER:22,115 + GUIDE:260 | 「agent RSS 基线 **24.4MB**（idle，**phase B 实测**）」 | 全部 evidence txt+md `grep 24.4/RSS/rss` **零命中**；a1cee51 只落了采样器 `.ops/g-phase.sh`，无输出捕获。24.4 出处不在库内 | minor | 标「phaseG 实测待填」或把 g-phase idle 那行 JSON 落进 evidence 再引 |
| 14 | MASTER:19（§0 D 行） | 「**correlation_id 三跳串联**」 | phaseD.md D3（:75-88）：验收当时 rootd audit 对**只有 op_id+ts+params** 可联（journal 日志行不打 correlation_id、rootd 记录无关联键）；键传导是 726dd41 的 executor.go:176-180（corrID→SessionId，空则 fallback task_id），**VPS 未实弹**（SEC C4b/R3 自标待实弹）。§4 明细表本身是准的 | minor | §0 改「op_id 两阶段配对 + mark 行 ts 夹缝；correlation_id 键链由 726dd41 落定（executor corrID→SessionId）」 |
| 15 | GUIDE:127-128 | rootd.env 样例：`ALLOWED_UIDS=0:0,997:988`（似安装器产物）；`# VESPER_ROOTD_ADMISSION_QUOTA=… 默认 512MB` | installer:91-94 写 **`VESPER_ROOTD_ALLOWED_UIDS=`（空 = any 全放行）**，验收机值是 phase C Round 2 手填（phaseC:50-52）；ADMISSION_QUOTA **只有 `vesper-agent root-serve` 路径读**（vesper-agent/main.go:212-220），独立 `cmd/vesper-rootd`（main.go:28-56，unit 的 ExecStart）**不读该 env** → 文档路径下是 no-op | minor | ALLOWED_UIDS 注明「安装器默认空=any，部署时手填」；QUOTA 行注明仅 root-serve 模式生效（独立 rootd 用 flag/默认 512MB，admission.go:26） |
| 16 | GUIDE:153（§6.2 Wants 行） | 「rootd 缺席时 agent 优雅降级：helper_unavailable reject + helper_healthy=false 心跳上报」 | 同 #5：phaseB open issue #1 字面未观察到（lazy dial）。unit 表描述的是设计意图，缺 phaseB 告诫 | minor | 加半句「P1 实测为任务级 Unavailable 收敛（lazy dial），字面 reject 见 phaseB issue #1」 |
| 17 | SEC:17（C1.4） | 「agent 进程读 `/proc/<pid>/status` CapEff → 0」 real-linux | evidence 全目录 `grep CapEff` **零命中**——方法与结果都没有捕获支撑（空 bounding set 可由 unit 文件推出，但「读过 CapEff」没有凭证） | minor | 补一次 CapEff 捕获，或改述为「unit 空 CapabilityBoundingSet ⇒ CapEff 0（推导自 unit 文件）」 |
| 18 | FAIL:19,21（E1 表） | 「19:06:33.730 central dispatch…（证据：central 日志）」「19:06:33.739 task finished…（证据：journal）」 | e1-restart.txt: central 日志行 = **.732024**（.730 是任务记录的 dispatched_at）；journal 行 = **.737122**（.739 是任务记录 finished_at）。两行的时刻取自相邻记录、证据列标错了源 | nit | 时刻对齐所标证据源（.732/.737），或证据列改「central 日志 + 任务记录」 |
| 19 | FAIL:108-109（F1 代码块） | `$ stat … .reserve/events.jsonl` 输出行路径写 `/var/lib/vesper/rootd/audit/.reserve | root vesper-agent 600 … size=1048576` | f1-reserve.txt:5-6 是**两行**：目录 `.reserve | … 700 … size=4096` + 文件 `.reserve/events.jsonl | … 600 … size=1048576`；报告把文件行的数据接在了目录路径上（丢了 `/events.jsonl` 后缀） | 补全路径后缀或两行都贴 |
| 20 | MASTER:98 vs FAIL:135 | MASTER「A 持锁停车/B 预留未 intent/**48 排队**」 vs FAIL「48 **拒绝**排队」 | 测试（admission_test.go:331-421）：n=50、wantAdmit=2 → 48 个是**将被拒绝**的请求在检查点排队等 s.mu（checkpoint 时 refused==0，drain 后 executed+refused==50）。FAIL 措辞更准 | nit | MASTER 补「拒绝」二字对齐 |
| 21 | GUIDE:32,105 | 「vesper-rootd 是 vesper-agent 的**别名副本**——同一二进制双进程（D11）」 | 两种形态并存：installer:71-74 在 ROOTD_BIN≠AGENT_BIN 时才单独装（phaseB 传的就是同内容副本，:181-182 两文件同 size 24066574）；但 GUIDE 自己 §3.1 从 `cmd/vesper-rootd` 独立构建，phaseC 换装后 sizes 分叉（rootd 10784930 vs agent 16384162），cmd/vesper-rootd/main.go:6-7 自述「standalone entry」 | nit | 加一句「安装器默认 = 别名副本；独立构建 cmd/vesper-rootd 亦 supported（phase C 起验收用后者）」 |
| 22 | GUIDE:177（§7.3） | 「宿主 chown **100:100**」 | phaseB:72 `chown -R 100:101`（容器 USER vesper uid=100 **gid=101**；:64-65）；GUIDE §2:39 行也只写 uid 100 | nit | 改 100:101 |
| 23 | GUIDE:102-109（§5.1 顺序表） | 安装器顺序：…4 units → 5 env → 6 /run/vesper+tmpfiles → 7 enroll | 脚本实际：CRLF(37) → user(53-56) → /run/vesper+tmpfiles(66-68) → binaries(71-73) → env(77-95) → audit dir(99) → units(102-105) → restart rootd(106) → enroll(115)。units 实际在 env **之后**、tmpfiles 在 binaries **之前** | nit | 按脚本行号重排列表（语义无害，纯准确度） |
| 24 | FAIL:5（头部） | 证据源「{e1-restart,e2-crash,**e3-\*,e4-\***,f1-reserve}.txt + **phaseE.md**」 | e3-*/e4-*/phaseE.md 尚不在盘（agent-1 在跑）；正文 E3/E4 节已自标「实弹（phaseE.md）」待填 | nit | phaseE/F 落盘后自动消解；或头部先标「(e3/e4 待落盘)」 |

## 已核干净（重点抽验清单）

- **计数**：C2 = R1×7+R2×7+R2b×2 = 16 ✅（phaseC:56-97 逐格）；C4 = 8 格（7 real + C4.6 sim）✅；合计 37+1=38 ✅（SEC:149-155 算术自洽）；C1 7/7、C3 7/7 ✅。
- **seq 时间线**：47（R1.4 evil.op，c2-round1:33）/ 48-49（R1.5 对，同 op_id `01a29f1b-4dbc…`）/ 53-55（R2，op_id `01a29f1b-9cad…`）/ 56-57（R2b 拒绝记录，`peer_uid_denied:65534:65534`，无 intent kind）/ 84-86（D 链，d-chain-evidence:21-23，intent ts …715 < mark ts …094 < result ts …719 夹缝成立）/ 174（E2R1 新 rootd 启动，e2-crash:19）/ 233（E2R2 孤儿，e2-crash2b:42，op_id `01a29f28-0b0d-78b2-b41f-06bb9fb43aae` 逐字符对）✅。
- **E2 算术**：R1 = 基线 114 + 30 任务×2 = 174 ✅；marks 3 基线+31 = 34 ✅（e2-crash:59）；R2 = 34+24 ok = 58 行 ✅、intents 59/results 58/orphans 1 ✅、REST 19 failed + 1 running ✅（e2-crash2b:4-5）。
- **E1**：REST 前后各 3 agents 无重复行、journal_seq_synced=10、journal_seq 11/12、duration_ms=1、idempotency e1-window-1 ✅（e1-restart.txt 全文）。
- **代码断言**：server.go `s.mu.Lock`（intent 前，≈:287）→ `Unlock`（result 后，≈:337，`spec.Destructive` 分支）✅ 跨 Handler 持锁成立；admission.go:56-57 `reserved+used+estimate > quota*hardPct/100`（**严格大于**，hardPct=90，默认 512MB admission.go:26）✅；reserve.go MkdirAll+无条件 Chmod 0o700（:63-69，b85b4dc）+ O_RDWR|O_CREATE|**O_EXCL** 0o600（:76）+ Truncate(quota)（:92）+ dataWatermark 读最后完整行（:107-110）✅；routes.go:209 revoke `WHERE id=? AND status IN (issued,rotated,superseded)` + 409 分支 ✅；executor.go:176-180 corrID 空 fallback task_id → SessionId ✅；peer_linux.go:82 `unix.GetsockoptUcred` ✅；peerprobe `-raw-params` hex 绕过 protojson ✅；engine.go:209 `Order("id DESC").First` + :225 CorrelationId 上线 ✅；pki LeafValidity 90d / CAValidity 10y / RenewAfterSeconds 30d / SAN `vesper://agent/` ✅。
- **测试钉死**：TierBoundaries（850≤900 admit、**900==limit admit（not >）**、901 refuse、usage 1000 tier=100 且 TryAcquire(1) refuse）✅；ConcurrentNotBypassable（n=200、wantWin=**9**，10×100=1000>900）✅；DestructiveConcurrentIntentBeforeExecution（n=50、wantAdmit=2、检查点 executed==1 且 refused==0 且 intents==1、终态 executed+refused==50 且 **intents==executed** 且 reserved 归零）✅；SerializesUnderLock（双预留单执行）✅；PhysicalPreallocation（size==4096 且 written==0）✅；RestartOverPreallocatedTail ✅；TruncateOldest ✅。
- **unit 文件 vs 指南 §6**：rootd（User=root、EnvironmentFile、Restart/RestartSec=3、ProtectSystem=strict + ReadWritePaths 双路径、无 RuntimeDirectory+注释同 phaseB #4、ExecStartPost 30×0.2s=**≤6s** socket 等待循环 + chgrp/chmod 0660、无空 caps + DAC_OVERRIDE/CHOWN 注释同 phaseB #3）✅；agent（空 CapabilityBoundingSet、`Wants=`（非 Requires）、After=vesper-rootd、ReadWritePaths=/var/lib/vesper）✅；tmpfiles 行逐字符 ✅（phaseC:151）。
- **其它**：C4 DB 终态三行逐字符对（phaseC:196-199）✅；leaf fp `44b7c038…`（c4-part1:4）✅；C4.3 ee65/ef52 交叉 ✅；15 个 commit hash 全部存在（b85b4dc…726dd41 七连 + f450d1e/9291462/66652f9/a1cee51 evidence 组 + 66caa9b/8fd2c14/1633dd8/9f78caa deploy 组）✅；phaseC.md 241 行 ✅；`VESPER_ROOTD_ALLOW_NONROOT` 真实存在（vesper-agent/main.go:201-206，root-serve uid 守卫）✅；compose env/ports/image/volumes 与 §4 表全对 ✅（repo compose = named volume、VPS = bind mount 的分歧指南已如实标注）✅。

## 3. 待落盘证据（不计 finding，phaseE/F/G 到后回填复核）

| 段 | 报告断言 | 缺的证据 |
|---|---|---|
| E3 | 游标续发 + event_id 唯一 + N1-N0 == 窗口记录数（FAIL:73-86 全标「实弹」） | phaseE.md + e3-*.txt |
| E4 | transport error → backoff → connected + 策略三件套不变（FAIL:88-101 标「实弹」） | e4-*.txt |
| F2 | 75/90/100 梯度 VPS 实弹 + /opt/vesper-f2 64KB 盘（FAIL:116-124 四行全标「实弹」） | phaseF.md（注意 #15：64KB quota 若是独立 rootd 实例跑的，说明用了 root-serve 或 flag——落盘时写明跑法） |
| F3 | 20 发并发实弹（FAIL:127-133 标「实弹」） | phaseF.md |
| G | 五状态数据表（MASTER:105-115 自标待填）+ 24.4MB RSS 出处（#13） | phaseG 采样输出 |

> 注：FAIL:118-133 的「实弹」状态列在 phaseF.md 落盘前是**先行的断言**——若 phaseF 数字对不上，这几行要回炉。