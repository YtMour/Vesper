# ARCHITECTURE — Vesper 系统架构设计

> Phase 0 交付物 4/9。系统全景、通信协议、gRPC/REST 契约、任务系统、异步与状态机。

## 1. 全景图

```text
                        ┌──────────────────────────────────────────────────────┐
                        │                 Vesper Central                        │
  Browser               │  ┌─────────┐  ┌──────────┐  ┌──────────────────────┐ │
 ┌─────────────┐  HTTPS │  │ Gin     │  │ gRPC     │  │ Services             │ │
 │ React SPA   │◄──────►│  │ REST    │  │ Server   │  │ auth/rbac  servers   │ │
 │ (xterm.js)  │  + WS  │  │ /api/v1 │  │ :8443    │  │ tasks  monitor alert │ │
 └─────────────┘        │  └────┬────┘  └────▲─────┘  │ audit  credential    │ │
                        │       │            │        │ docker compose file  │ │
                        │  ┌────▼────────────┴─────┐  │ service git db ...   │ │
                        │  │ Dispatcher / Router   │◄─┤                      │ │
                        │  │ (task → agent stream) │  └──────────┬───────────┘ │
                        │  └───────────────────────┘             │            │
                        │  PostgreSQL 16        SSE /events      │            │
                        └─────────────────────────────────────────┼────────────┘
                                                                  │ gRPC 双向流
                                                                  │ mTLS（Agent 外连）
                     ┌────────────────────────────────────────────┼───────────────┐
                     │                 Server A                   ▼               │
                      │  ┌──────────────────────────────────────────────────┐   │
                      │  │ vesper-agent (systemd, user=vesper-agent 低权限)  │   │
                      │  │  transport(stream mgmt) → executor(op registry)  │   │
                      │  │  journal(SQLite)  metrics(collector→buffer)      │   │
                      │  │  ops: sys.* / file 读(jail) / 非特权 op           │   │
                      │  └──────┬───────────────────────────────┬───────────┘   │
                      │         │ UDS /run/vesper/root.sock     │               │
                      │         │ gRPC + SO_PEERCRED            ▼               │
                      │  ┌──────┴───────────────────────────────────────────┐   │
                      │  │ vesper-root (Privileged Helper, systemd, root)   │   │
                      │  │  peer-cred → 二次校验 → root ops → root 审计      │   │
                      │  │  ops: docker compose file systemd nginx ssl git  │   │
                      │  │       db backup pty(终端)                        │   │
                      │  └───┬────────┬────────┬────────┬────────┬──────────┘   │
                     │      ▼        ▼        ▼        ▼        ▼                │
                     │   dockerd  systemd  nginx   mysqld/pg  /proc (gopsutil)   │
                     └────────────────────────────────────────────────────────────┘
                     ┌────────────────────────────────────────────────────────────┐
                     │  Server B ... N（同构；只有 outbound 443 到 Central）      │
                     └────────────────────────────────────────────────────────────┘
```

**数据流三条**：

1. **浏览器 → Central**：REST `/api/v1/*`（CRUD/查询）+ SSE `/api/v1/events`（任务进度/告警/状态推送）+ WebSocket `/api/v1/terminal/*`（终端字节流）。
2. **Central → Agent**：gRPC 双向流（Agent 拨入后长驻）：下行 DispatchTask/CancelTask/RenewCert 指令，上行 Hello/Heartbeat/TaskProgress/TaskResult/MetricsBatch/InventorySnapshot。
3. **Agent → 本机**：typed operation → docker SDK / compose CLI argv / systemctl argv / 文件 API / pty / nginx。非特权 op 主进程内直接执行；root op 由 executor **透明代理给 Helper**（UDS，调用方无感，§2.3）。

## 2. 组件划分

### 2.1 Central（`backend/central/`）

| 组件 | 职责 |
|---|---|
| `cmd/vesper-central` | cobra 入口：`serve`、`migrate`、`user create`、`token`（enrollment）、`backup`、`version` |
| `internal/api`（Gin） | REST handler + 中间件链：recovery → requestID → slog → session/APIKey → rbac → audit → response |
| `internal/grpcserver` | gRPC Server：EnrollmentService（TLS 单向）+ AgentService（mTLS 双向流） |
| `internal/agentmgr` | 在线 agent 注册表：stream 句柄、心跳、离线判定、任务派发路由（agent_id → stream） |
| `internal/auth` | session、CSRF、API Key（HMAC 签名校验）、Passkey（Phase 5）、throttle |
| `internal/rbac` | 角色/权限码/服务器 scope 判定（`Can(user, perm, serverID)`） |
| `internal/task` | 任务创建/调度/状态机/取消；PG 队列（`FOR UPDATE SKIP LOCKED`） |
| `internal/monitor` | 指标入库、rollup 作业、查询 API |
| `internal/alert` | 规则评估（指标流上）、事件、通道推送 |
| `internal/audit` | 审计写入（中间件 + 任务完成回调）、检索 |
| `internal/credential` | 凭据库：AES-256-GCM envelope 加密、按 scope 取用、注入任务参数 |
| `internal/servers` | 服务器/Agent/证书/enrollment 生命周期 |
| `internal/events` | SSE hub：per-user/per-server 频道 fan-out |
| `internal/bridge` | **REST ↔ gRPC 桥**：API 层把"对某服务器的操作"翻译成 DispatchTask 并等结果/流进度 |
| `internal/storage` | Storage Provider（接口 + LocalStorage/S3Compatible 实现）与备份目标管理（ADR-0015） |

分层沿用 1Panel 的 **api → service → repo → model**（`core/app/{api,service,repo,model}` 结构），但 repo 接口隔离以便未来逐包迁 sqlc（TECH_STACK §5）。

### 2.2 Agent（`backend/agent/`）

| 组件 | 职责 |
|---|---|
| `cmd/vesper-agent` | cobra 入口：`serve`（主进程）、`root-serve`（特权 Helper 模式，同一二进制）、`enroll`、`status`、`upgrade`、`uninstall`、`diag` |
| `internal/transport` | gRPC Client：拨号+重连（指数退避+jitter）、stream 复用、Hello/Heartbeat、指令解复用、**reconcile**（重连后上报 journal 差集） |
| `internal/executor` | 任务执行：SubTask 步骤机、锁（per lock-key singleflight）、超时、回滚栈、进度上报 |
| `internal/registry` | **typed operation 注册表**：op 名 → {参数 schema、风险级、锁键、回滚能力、审计模板、**特权级 agent/root**}；启动时自检（重复名/缺失字段 panic）；executor 按特权级把 root op 透明代理给 Helper |
| `internal/helper` | Agent 侧 Helper 客户端：gRPC-over-UDS dial `/run/vesper/root.sock`、deadline、熔断（helper 不可达时 root op 快速失败 `helper-unavailable`）、健康状态进心跳 |
| `internal/rootd` | **Privileged Helper 服务端**（同二进制 `root-serve` 模式，root 运行）：SO_PEERCRED 校验调用方 uid、op 清单二次校验、变更按锁键串行、root 侧审计、pty 会话派生 |
| `internal/ops/*` | 各域 op 实现：`docker/`、`compose/`、`file/`、`systemd/`、`nginx/`、`ssl/`、`git/`、`db/`、`backup/`、`pty/`、`sysinfo/` |
| `internal/journal` | SQLite：op journal（idempotency_key 唯一）、任务记录、日志行 |
| `internal/metrics` | gopsutil 采集环 + SQLite 缓冲 + 批量上报 + 本地保留 |
| `internal/config` | `/etc/vesper/agent.yml` + 证书路径 + 版本信息（ldflags 注入） |

**Agent 内部纪律**（抄 mini-panel `internal/ctl` 的精神，重实现）：

- op 边界校验：参数从 proto 解码后**再过一遍 domain 校验**（路径穿越、用户名正则、端口范围……），校验失败 = 协议错误而非 panic；
- 一切外部命令走 **argv exec**（`exec.CommandContext(name, args...)`），代码里禁止 `sh -c` 拼接；
- 机密（密码/私钥）只出现在 task payload（mTLS 内）与 op 参数结构体里，**不进日志**（journal 存参数时按字段名 redact）；
- 变更类 op 按锁键串行（同 mini-panel Server.mu 的理由：包管理器/nginx/数据库互踩）。

### 2.3 Agent 进程架构：主进程 + Privileged Helper（D11 修订）

> 2026-12-22 评审修订：D11 从「root 单进程 + 注册表」改为「低权限主进程 + root Helper」双进程——mini-panel `mpn web`/`mpn root` 模型的 Vesper 化。安全论证见 SECURITY_DESIGN §1，分阶段计划见 ADR-0011。

**进程拓扑**：

| 进程 | systemd unit | 用户 | 职责 |
|---|---|---|---|
| `vesper-agent serve` | `vesper-agent.service` | `vesper-agent`（系统账户、nologin、home=/var/lib/vesper） | 传输、任务执行、注册表、指标采集、journal、非特权 ops、文件 jail 读 |
| `vesper-agent root-serve` | `vesper-root.service` | `root` | **同一个二进制**；只干四件事：验 peer、二次校验参数、执行 root ops、记审计 |

- 同一 release 产物（单二进制双模式），安装器放置一次 `/usr/local/bin/vesper-agent`，两个 unit 引用不同子命令——mini-panel 的 `mpn`/`mpn web`/`mpn root` 分发模型。
- **通道**：Unix Domain Socket `/run/vesper/root.sock`（目录 0755，socket 0660 root:vesper-agent），承载 **gRPC-over-UDS**——复用 buf 生成的同一套 op 参数 message，白拿 deadline/status code/流式；不引入新序列化。**socket 归属**：目录由 systemd `RuntimeDirectory=vesper` 创建（0755），rootd 启动时创建 socket 并 chmod **0660 root:vesper-agent**（组 = agent 主组），每次启动重建。
- **身份**：Helper 对每条连接取 **SO_PEERCRED**（`golang.org/x/sys/ucred`，内核保证、不可伪造）→ uid 必须命中 `/etc/vesper/rootd.yml`（0600 root 属主）允许清单（默认仅 vesper-agent uid）。无 token、无 TLS——文件权限 + 内核身份即认证。
- **op 分发**：注册表每个 op 声明 `privilege: agent | root`；executor 对 root op 透明代理（SubTask 语义不变，调用方无感）；**Helper 侧独立二次校验参数**（不信任主进程已校验——mini-panel "every value is checked again" 纪律）。
- **并发模型**：变更类 op 按锁键**串行**（mini-panel Server.mu 同理）；`InvokeStream`（进度/终端字节）走独立并发通道，per-session 上限。
- **审计**：Helper 写 **rootd 本地 append-only 审计**（`/var/log/vesper/rootd/audit-<gen>.jsonl`，文件 0640 root:vesper-agent / 目录 0750——**不写 agent 的 vesper.db**，保住单写者纪律；rootd 写、agent 只读），记录 event_id（uuid v7，去重主键）+ (gen, seq) 位点坐标 + op、peer uid、redacted 参数、argv 级、耗时、结果；agent tail 该文件（游标 (gen,seq) 存 vesper.db meta），经控制流 `RootdAuditBatch` 转发 Central（≤500 条/批，**ack 后才推进游标**），Central 按 `audit_logs.source_event_id` 去重。root 面留痕**不依赖主进程诚实**：Central 不可用时 rootd 只写本地、删除门控靠心跳游标；**破坏性 op 走 Intent（执行前 fsync）/Result（success/failed/unknown）两段式**；**容量保护**：75% 告警 / 90% 破坏性 op fail-closed（**原子容量准入**，预留制防并发绕过）/ 100% **Emergency Audit Reserve（1MB 专用预留）+ 崩溃可恢复六步截断流程**（Intent→fsync→删 gen→Result→fsync→告警，禁静默删除）+ 四指标可观测（ADR-0011 规格补充）。
- **机密**：secret 字段只存在于 UDS 帧内存（socket 0660 + journal redact）；Phase 5 可选 side-channel 强化。
- **故障域**：rootd 挂 → root ops 快速失败 `helper-unavailable`，非特权功能（指标/列表/读取）照常；systemd 各自 `Restart=always`；Helper 健康进心跳，Dashboard 可见。
- **Docker 不进组**：`vesper-agent` 用户**不进 docker 组**（进组 = root 等价）；docker/compose 全部 op 标记 root，经 Helper 调 SDK/CLI。

**分阶段实施**（复杂度：传输层 ~800–1200 LOC + 安装/测试矩阵，Phase 1 约 +1–1.5 周；此后每个 root op 边际成本 ≈ 0——实现只写一份、注册表路由）：

| 阶段 | Helper 内容 |
|---|---|
| Phase 1 | 双进程骨架：UDS gRPC、SO_PEERCRED 白名单、二次校验、串行化、root 审计、systemd×2、安装器建 vesper-agent 用户；Helper 服务 `helper.ping` + 测试专用 canary op（真实 root op Phase 2 迁入）；Phase 1 业务 ops（sysinfo）全部非特权运行，验证代理链路 |
| Phase 2 | docker/compose/systemd/pty(终端)/jail 外文件写 迁入 Helper；终端 pty 由 Helper 派生（run_as 默认 root，Phase 4 支持映射系统用户） |
| Phase 3 | nginx/site/ssl/git/db 域特权 op 迁入（cert 目录、acme webroot、部署属主、mysqldump 等） |
| Phase 4 | backup/restore（受保护目录 tar、S3 凭据注入） |
| Phase 5 | 可选精细化：按能力拆 Helper（AmbientCapabilities 代替全 root）、secret side-channel、per-class socket、资源限额 |

## 3. Central ↔ Agent 通信

### 3.1 传输形态

- **Agent 拨入**：Agent 持 client 证书连 `central:8443`，开一条 **bidi stream**（`AgentService.Connect`）长驻。HTTP/2 多路复用下，终端/文件大流量另开独立 stream，互不阻塞控制面。
- **mTLS**：Central 持 CA（`/etc/vesper/pki/ca.crt`），Agent 持 per-agent 客户端证书（SAN URI = `vesper://agent/<agent_id>`，绑定 agent_id；ADR-0002）。Central 校验链 + 查 `agent_certificates` 吊销表。
- **重连**：指数退避 1s→60s + jitter；重连后先发 `Hello{agent_id, version, capabilities, last_journal_seq}`，Central 回 `HelloAck` + 未完成指令重放清单；Agent 上报 journal 差集 reconcile。
- **心跳**：15s 一次（RFC-001 建议值）；Central 3 次丢失标 `offline`，SSE 广播状态。
- **版本/能力协商**：Hello 带 `vesper_version` + `capabilities[]`（op 清单摘要 + schema 版本）；Central 派发前校验 op 存在，否则任务直接 `rejected`（不是运行失败）。

### 3.2 Proto 服务草图（`api/proto/vesper/v1/`）

```proto
// agent_service.proto
service AgentService {
  // Agent 拨入的主控制流（mTLS）
  rpc Connect(stream AgentMessage) returns (stream CentralMessage);

  // 数据面 RPC（同一连接上的独立 bidi stream，ADR-0004/0005）：
  //   rpc TerminalStream(stream TerminalFrame) returns (stream TerminalFrame);
  //   rpc FileTransfer(stream FileChunk) returns (stream FileChunk);
}

message AgentMessage {   // agent → central（oneof 信封）
  string request_id = 1;              // 关联应答/进度
  oneof body {
    Hello hello = 2;
    Heartbeat heartbeat = 3;          // status、disk 占用、helper 健康、版本
    TaskProgress progress = 4;
    TaskResult result = 5;
    TaskAck ack = 9;                  // DispatchTask 必应答：accepted | rejected+reason（§10.3）
    MetricsBatch metrics = 6;
    InventorySnapshot inventory = 7;
    CertRenewalRequest cert_renewal = 8;
  }
}

message CentralMessage { // central → agent
  string request_id = 1;
  oneof body {
    HelloAck hello_ack = 2;
    HeartbeatAck heartbeat_ack = 3;
    DispatchTask task = 4;            // op 名 + per-op proto 参数（ADR-0008）+ idempotency_key + deadline
    CancelTask cancel = 5;
    RenewCertificate cert = 6;
    Ping ping = 7;                    // 应用层保活
  }
}

// enrollment_service.proto（单向 TLS，enroll 时一次性）
service EnrollmentService {
  rpc Enroll(EnrollRequest) returns (EnrollResponse);   // CSR → 签发证书
  rpc Status(EnrollStatusRequest) returns (EnrollStatusResponse); // agent 自检
}
```

消息信封带 `request_id` 做关联；`DispatchTask` 携带 `task_id`、`op`、`params`（bytes，JSON 或 Any）、`idempotency_key`、`deadline`、`audit`（发起人/描述模板参数）。**完整字段定义 Phase 1 随代码落 proto 文件**，本阶段只锁语义（架构级契约）。

### 3.3 数据面（终端 / 文件）

- **Web Terminal**：链路 = 浏览器 WS → Central 桥 → Agent 专属 gRPC stream → **Helper 派生的 pty**。字节流、resize、信号走独立 stream，不占控制流。完整会话模型见 §3.4。
- **File Manager**：小操作（stat/ls/mkdir/rename/chmod/read 小文件）走控制流上 `FileOp` 信封 + request_id 关联（决策点 D4）；大文件走分块 stream（64KB chunk，双向流控）。写类操作与 jail 外路径经 Helper。上传下载经 Central 中转（节点不开端口），进度上报。

### 3.4 Terminal Session 模型（D5 修订：独立会话，不走任务管线）

> 2026-12-22 评审修订：终端**不复用**任务的派发/幂等/重试/回滚语义——交互流没有"重试"可言。终端是一等公民会话实体，有自己的授权、租约、过期、关闭与审计。

**生命周期**：

```text
① 申请租约  POST /api/v1/servers/{id}/terminal/leases
            Central 校验 terminal:exec + server grant + 用户并发上限
            → lease{ id, token(256bit), ttl=60s, single-use, 绑定 user+server }
② 握手      WS /api/v1/servers/{id}/terminal?lease=<token>
            Central：Origin 校验 + lease 原子消费（过期/重放即拒，denied 也审计）
            → 建 terminal_sessions 记录(status=pending)
            → 经控制流发 TerminalOpen{session_id, run_as?, cols, rows}
③ 派生      Agent 转 Helper（root 流式 op）：按 run_as 派生 pty（setuid/credentials）
            → 终端专属 gRPC stream 双向桥接字节
④ 运行      双向字节 + resize/信号控制帧；idle/absolute 双超时计时；字节计数回流
⑤ 关闭      五路收敛（括号内 = close_reason）：
             ① 客户端主动：WS 断开 / 用户点关        (user)
             ② 超时：idle 15min / absolute 4h       (idle / max_age)
             ③ shell 自然退出：Helper EOF           (shell_exit；rootd 重启
                亦表现为 EOF，审计附加 helper_restarted 标记)
             ④ 管理员 kill                          (admin_killed)
             ⑤ agent 离线                           (agent_offline)
             → status=closed + close_reason + 落审计
             （denied = 会话开启前的拒绝审计态，同表同审计流）
```

**会话实体**（Central `terminal_sessions` 表，字段见 DATABASE_DESIGN §5b）：状态机 `pending → active → closing → closed`；close_reason ∈ `user | idle | max_age | shell_exit | admin_killed | agent_offline | denied`。

**超时与并发默认**：租约 TTL 60s；idle 15min 无输入；absolute 4h（均可配）；per-user 5 会话 / per-server 20 会话。

**授权与审计**：租约签发、握手拒绝、会话开启/关闭/kill 全落审计（correlation_id 串联——租约表也带 correlation_id）；命令级录制（Helper ringbuf 抓行）Phase 4 可选开关，默认保留 7 天。

**租约语义与断开行为**（审查明确）：

- 租约是**一次性引导凭证**：只认证 WS 握手这一次，**无续期**（renewal 不存在）；握手消费后，会话的存续权威归 `terminal_sessions` 记录本身（双超时 + 并发上限管生命周期），租约行只剩审计价值。**三层时间模型**：L1 Lease TTL 60s（握手窗）/ L2 Disconnect Grace = **0（DP-1 决议）**：断开即收敛 + 杀 PTY 进程树，重连 = 新 session_id + 新 PTY / L3 Session Lifetime（idle 15min + absolute 4h）——租约只在 L1 存在，**不会在 60 秒后带走正常会话**；idle 只被客户端→pty 实际输入字节刷新。规格见 ADR-0005 规格补充。
- **浏览器 WS 断开/重连**：重连 = 新租约 + 新会话；旧会话按断开时机以 `user`（主动关）或 `agent_offline` 收敛——**无接管**（Phase 5 tmux 式 resume 候选）。
- **Agent 控制流断开**：终端 stream 随连接死亡 → Helper 检测 EOF 杀 pty → Central 按 `agent_offline` 关会话；无会话内续传。
- **rootd 重启**：全部会话 stream EOF → agent 逐会话关闭（close_reason=shell_exit + 审计标记 helper_restarted）；无 schema 变化。

**PTY 生命周期与清理**（Helper 侧）：

- 每会话一个 pty；Helper 维护 session_id → pty fd / 子进程 pid 映射，并在 `/run/vesper/rootd-sessions/` 落 pid 记录。
- 关闭触发（TerminalClose 控制帧 / stream EOF / TTL 回收）→ 对子进程 SIGHUP，10s 宽限未退 → SIGKILL；pty fd 关闭。
- rootd 正常关机：遍历 live 会话逐个发 EOF；**rootd 启动时清扫孤儿**（读 pid 记录，残留 pty 子进程 kill——防 rootd 崩溃后 shell 孤儿常驻）。

**与任务系统的边界**：终端 = 会话流（无幂等键/无重试/无回滚）；`terminal.open` 在注册表里是 **root 流式 op**（Helper 派生 pty）但**不进任务状态机**；终端的唯一任务化入口是 Phase 4 的"命令录制策略下发"这类配置任务。

**明确不做（Phase 2–4）**：会话重连/接管（pty 死了就是死了；tmux 式 resume 是 Phase 5 候选）、会话内多路复用、录音回放 UI。

## 4. REST API（浏览器 ↔ Central）

- 前缀 `/api/v1`；风格：**资源化 + 动作混合**（列表/CRUD 资源化，运行动作 `POST /tasks` 或 `POST /servers/{id}/docker/containers/{name}/restart` 后者内部生成 task）。
- 响应包装：`{code, message, data}`（1Panel helper 模式）或纯 REST + 错误对象——**建议纯 REST**（`data` + `error{code,message,details}`），SPA 配 TanStack Query 更顺。
- 认证：session cookie（HttpOnly + SameSite=Lax + CSRF 双提交头 `X-Vesper-CSRF`）或 API Key 签名头（`X-Vesper-Key-Id` + `X-Vesper-Signature: hex(HMAC-SHA256(key, "vesper:"+ts))` + `X-Vesper-Timestamp`，±300s 窗口 + nonce 防重放——1Panel `1Panel-Token/1Panel-Timestamp` 方案的强化版）。
- 分页/过滤/排序统一 `?page=&per_page=&sort=&filter[...]`；SSE `/api/v1/events?channels=tasks,alerts,servers`。
- 权限：每 handler 声明权限码（中间件表驱动，参考 1Panel `@x-panel-log` 审计元数据的思路——Vesper 用 Go struct tag 声明 `vesper:"perm=servers:update,audit=..."`）。

**API 面示例**（Phase 1–2 骨架）：

```text
POST   /api/v1/auth/login | logout | refresh
GET    /api/v1/auth/me
GET    /api/v1/servers                      POST /api/v1/servers
GET    /api/v1/servers/{id}                 PATCH/DELETE
POST   /api/v1/servers/enrollments          （生成 enrollment token/命令）
GET    /api/v1/servers/{id}/capabilities
POST   /api/v1/servers/{id}/tasks           （通用任务派发：op+params）
GET    /api/v1/tasks  GET /api/v1/tasks/{id}  POST /api/v1/tasks/{id}/cancel
GET    /api/v1/tasks/{id}/logs
GET    /api/v1/servers/{id}/docker/containers  ...（Docker 域）
GET    /api/v1/servers/{id}/files?path=     PUT/DELETE/POST（File 域）
POST   /api/v1/servers/{id}/terminal/leases （终端租约签发，D5）
WS     /api/v1/servers/{id}/terminal?lease= （终端字节流）
GET    /api/v1/terminal/sessions            （在线终端会话列表）
DELETE /api/v1/terminal/sessions/{id}       （管理员 kill）
GET    /api/v1/servers/{id}/metrics?range=  （监控域）
GET    /api/v1/audit  GET /api/v1/alerts  ...
```

## 5. 前端架构

```text
frontend/src/
├── app/            # 入口、provider 组合、router 配置
├── layouts/        # AppLayout（侧栏+顶栏+服务器切换器）、AuthLayout
├── features/       # 按 18 模块切：servers/ docker/ compose/ websites/ ssl/
│   │               #   files/ services/ git/ databases/ terminal/ monitoring/
│   │               #   alerts/ backups/ tasks/ users/ audit/ settings/ dashboard/
│   │   └── <feat>/{api/ components/ hooks/ types/ index.ts}
├── components/ui/  # shadcn/ui 生成物（进仓库）
├── lib/            # api client、queryClient、sse、ws、utils
├── stores/         # Zustand：theme、sidebar、terminal-dock、server-scope
└── styles/         # Tailwind 4 @theme：vesper-midnight CSS 变量
```

- **服务器 scope 是全局状态**：URL 携带 `/s/:serverId/...`（RFC-001 §10："每页的 scope 在 URL 里，不只存 session"）；切服务器 = 取消 in-flight query、清 selection、destructive 表单不复用。
- 任务进度：SSE → `queryClient.invalidateQueries` + 任务详情页乐观订阅。
- 终端：独立 Zustand dock store（多标签终端会话，参考 1Panel `TerminalDockSessionStore`），xterm 实例挂在 dock，路由切换不杀会话。

## 6. 异步任务系统

### 6.1 状态机（融合 RFC-001 §7 与 1Panel task 引擎）

```text
Central 侧:  pending ──(TTL 过期未派发)──→ expired
                 │
                 └→ dispatched ──(TaskAck)──→ accepted? ─→ running → succeeded
                          │                      │           │    → failed
                          │(ack rejected /        │           │    → cancelled
                          │ op 不存在 / 锁拒绝)    │           └→ unknown（stream 断/
                          ▼                       │                超时）→ reconcile → 终态
                       rejected ←─────────────────┘
Agent 侧:   received → journal(persist idempotency) → running
                steps: [sub1 → sub2 → ...]  每个 {retry, timeout, rollback, ignoreErr}
                → succeeded | failed(含 rollback 结果) | cancelled
```

> **TaskAck 必应答**（§10.3）：每条 dispatched 必有 `accepted`（→ running）或 `rejected`（终态 + reason）；unknown 任务重连后按 journal 差集 reconcile 校正。status 枚举全集 = `pending/dispatched/running/succeeded/failed/cancelled/unknown/rejected/expired`（与 DATABASE_DESIGN §5 tasks.status 一致）。

### 6.2 关键语义

| 语义 | 规则 |
|---|---|
| 幂等 | `idempotency_key`（客户端生成或 Central 派生）在 Agent journal 唯一约束；重复 DispatchTask 返回已有任务状态，不二次执行 |
| 超时 | Central 派发带 `deadline`；Agent 每 SubTask 独立 timeout；到期 cancel context 并走回滚/标记 |
| 重试 | **仅** `retryable=true` 的 op 或显式 `IgnoreErr` 步骤；破坏性 op 重放需人工确认（RFC-001："不自动重放危险命令"） |
| 取消 | best-effort：Central 发 CancelTask → Agent cancel context → SubTask 尽量回滚；已完成的不可逆步骤记入结果 |
| unknown 恢复 | stream 断线时 running 任务标 unknown；重连后 Agent 按 `last_journal_seq` 上报差集（成功/失败/仍在跑），Central 校正——**断连 ≠ 失败** |
| 锁 | Agent 按 op 声明的 lock-key 串行（`docker:<container>`、`nginx:reload`、`apt:*` 全局……），冲突任务排队或 `locked` 拒绝 |
| 日志 | Agent 侧 step 日志落 `task.db`（环形保留），Central 拉取/流式追加到 `task_logs`（PG，按 task 分区或按月） |
| 计划任务 | cron 表达式 → Central `schedules` 表 → 到期生成任务走同一派发管线（robfig/cron 在 Central 侧触发） |
| 批量 | 一个父任务 N 个子任务（per server），`ParentID` 关联（1Panel ParentID 模式）；canary/并发度/stop-on-failure 在父任务参数 |

### 6.3 派发管线

```text
REST POST → task service（校验 op 存在+权限+参数 schema）
          → PG INSERT tasks(pending) + 事务 OUTBOX
          → dispatcher（SKIP LOCKED 取 pending）
          → agentmgr 查 stream → DispatchTask 写入流
          → （agent 侧）journal → executor → 进度/结果回流
          → task service 更新状态 → SSE 广播 → 审计落一条
```

OUTBOX 用 PG 事务保证"任务入库"与"派发意图"原子；dispatcher 崩溃重启后 pending 任务自然重捞。

## 7. 日志与监控体系

| 面 | 方案 |
|---|---|
| Central 运行日志 | slog JSON → stdout（systemd journal）；请求日志带 request_id/user/server |
| Agent 运行日志 | slog JSON → journald；`vesper-agent diag` 打包最近日志+配置+证书元数据（脱敏） |
| 审计 | `audit_logs`（PG）：actor、server、op、params(redacted)、result、duration、correlation_id、source(web/api/agent/cron) |
| Agent 操作日志 | journal 表（SQLite）：每次 op 执行记录，断网也不丢，重连对账 |
| 指标 | 见 DATABASE_DESIGN §6：agent 30s 采样 → metrics.db 缓冲 → 批量上报 → PG 原始 48h → rollup 5m(7d)/1h(90d)；查询 API 按粒度路由 |
| 健康 | Agent `/healthz`（本机回环，可选）+ Central `GET /healthz` + gRPC health service；Dashboard 显示 last_seen/agent 版本/证书剩余天数 |
| 告警 | Phase 4：规则（metric 阈值/证书到期/离线/磁盘）→ alert 引擎评估（Central 内存滚动窗口）→ 事件 → 通道（邮件/Telegram/Webhook/自定义）→ 静默与维护窗口 |

### 7.1 监控分阶段实施（D6 修订）

> 2026-12-22 评审修订：保留 PG 分区 + 原始 + rollup 的总设计，但 **Phase 1 只落"协议与骨架"**，性能优化按节点规模后置。

**Phase 1 必须定稿的六件事**：

1. **采集协议**：`MetricsBatch{server_id, seq, samples[{metric, labels(json), ts, value}]}` 走控制流上行；单条上限 5000 samples；重传按 `upload_cursor` 位点续传；接收端按 `(server_id, metric, labels_hash, ts)` 唯一索引去重（`ON CONFLICT DO NOTHING`）——重连补报天然幂等。
2. **数据模型**：指标名点分层级（`cpu.usage`、`mem.used_bytes`、`disk.<mount>.pct`、`net.<nic>.rx_bytes`）；labels 进 jsonb + `labels_hash` 生成列做唯一键；单位进指标名（`_bytes`/`_pct`/`_seconds`）。
3. **Agent 本地缓冲**：metrics.db 环形（**50 万行或 256MB 或 24h，先到先删**，与 DATABASE_DESIGN §8.3 同一限额）+ `upload_cursor`；断网续传；超保留量的旧数据丢弃（监控可容忍空洞）。
4. **Central 批量接收**：控制流内 MetricsBatch → 攒批（1k 行或 2s flush）→ PG `COPY` 进分区父表；背压：单 agent 在途未确认 batch ≤ 8（agent 侧窗口，超出延后到下一次 flush）。
5. **保留策略**：raw 48h（日分区，过期 `DETACH/DROP`）——Phase 1 唯一保留行为。
6. **分区与聚合策略（先定规格后实现）**：raw 按 ts 日分区；rollup 5m 保留 7d、rollup 1h 保留 90d；查询按 range 路由（≤6h raw、≤7d 5m、否则 1h）。**Phase 1 只建 raw 分区表 + 48h 清理作业**；5m rollup 作业 Phase 2 随 Dashboard 曲线上线；1h rollup、p95、进程/容器级指标 Phase 4。

**后置优化（按规模触发，不预支）**：>50 节点或写放大告警时：labels_hash 物化、COPY 调优、rollup 拆独立 worker、极端情况挂 VictoriaMetrics 兼容端点（预留 exposition 开关）。

**预算口径与容量账**（审查明确——"28.8 万行/天"的算法基础）：

- **口径定义**：1 **指标点**（sample）= 1 个 (metric × labels × ts) 三元组；归一化后 **1 指标点 = 1 DB 行**（labels_hash 物化）。RFC-001 的"100 节点 × 30s ≈ 28.8 万行/天"是**每节点单序列**口径：100 × 2880 采样轮/天 × 1 序列 = 28.8 万行/天。
- **审查场景：100 台服务器 × 10s 采集 × 每台 20 指标**：
  - 行数：86400/10 = 8640 轮/天/台 × 20 指标 = **17.28 万行/天/台** → 全网 **1728 万行/天**，均值 ≈ **200 行/s**；
  - 采集批次：agent 每 60s flush 一次 ≈ 120 samples/批（远低于 5000 上限），全网 ≈ 14.4 万批/天 ≈ 1.7 批/s；
  - 存储：按 150–250 B/行 → **2.6–4.3 GB/天**；raw 48h 保留 ≈ **5–9 GB**（索引另加 30–50%）；
  - 写入压力：COPY 200 行/s 对 PG 是零头；单日分区 1728 万行无压力，真正成本在 `(server_id, metric, labels_hash, ts)` 唯一索引——正好落进 >50 节点的优化触发线；
  - agent 缓冲：17.28 万行/天 × 24h 保留 ≈ 17.3 万行 ≪ 50 万行上限（2.9 倍余量）。
- **结论**：PG 日分区 + COPY 在 1728 万行/天量级仍从容——Phase 1 不为性能牺牲协议，rollup 与优化按规模后置。

## 8. 部署形态

| 形态 | 说明 |
|---|---|
| Central 裸机 | 单二进制 + `/etc/vesper/`（config + pki + master.key）+ systemd；PG 本机或远端 |
| Central Docker | `deployments/docker/`：compose = central + postgres + caddy(可选)；证书卷持久化 |
| Agent | 单二进制**双模式** + systemd unit×2（`vesper-agent.service` 用户=vesper-agent 低权限 / `vesper-root.service` root Helper；均 `Restart=always`，root unit 带 `RuntimeDirectory=vesper`）；安装脚本 `deployments/installer/install-agent.sh`（下载 → 校验签名 → 放置 → 建用户 → 双 unit → enroll） |
| 升级 | Central：`vesper-central migrate` 先行（备份 DB）；Agent：`vesper-agent upgrade`（下载签名产物 → 校验 → 替换 → **双 unit 同版本原子替换：rootd 先起、agent 后起**（`helper_version_mismatch` 保护，SECURITY_DESIGN §12.8）→ 新版本 Hello 上报）；分组灰度（Phase 5） |

## 9. 架构级决策索引

> 2026-12-22 评审（R1）：总体方案认可；**D5/D6/D11/D15 修订**，其余按默认确认。全部落 `docs/decisions/ADR-0001..0015`。

| # | 决策 | 本设计取值的理由摘要 |
|---|---|---|
| D1 | gRPC 双向流（Agent 外连）作控制面 | 契约免费、mTLS 原生、流控/多路复用；对比 WS+JSON 要手搓信封 |
| D2 | Agent 身份 = per-agent 客户端证书（SAN 绑定 agent_id）+ enrollment token 引导 | RFC-001 §5 流程 + 1Panel Proxy-Id 绑定思想的证书化 |
| D3 | Central GORM+migrate / Agent 纯 SQL+append-only 迁移 | 开发速度 vs 节点纪律，各取所长 |
| D4 | 文件小操作走控制流关联、大文件走独立 stream | 少一个端口/连接语义；分块流控 |
| D5 | 终端：浏览器 WS ↔ Central 桥 ↔ Agent stream + **独立会话模型**（租约/双超时/五路关闭/审计，不走任务管线）——**R1 修订** | 节点不开端口；交互流无重试语义；§3.4、SECURITY_DESIGN §6、ADR-0005 |
| D6 | 指标自研（PG 分区+rollup）**分阶段**：P1 协议+缓冲+接收+保留，P2 rollup 5m+曲线，P4 rollup 完整——**R1 修订** | ≤100 节点规模论证；不预支运维成本；§7.1、ADR-0006 |
| D7 | React Router 库模式 | 已定栈内最稳 |
| D8 | op 参数校验：proto 为准，Zod 仅 UI 层 | 单一契约源 |
| D9 | slog 替代 logrus | 标准库、零依赖 |
| D10 | coder/websocket（浏览器侧 WS） | 维护活跃度 |
| D11 | **低权限主进程 + root Helper 双进程**（UDS + SO_PEERCRED + 固定 typed op + Helper 侧二次校验 + root 审计）——**R1 修订** | mini-panel mpn web/root 模型 Vesper 化；§2.3、SECURITY_DESIGN §1、ADR-0011 |
| D12 | Monorepo：go.work 聚合 central/agent/api-gen 三 module | 1Panel 双 module 先例 + buf 生成共享 |
| D13 | MVP = Phase 1+2（Docker/Compose/Files/Services/Terminal/Monitoring/Dashboard） | 首版交付时间 |
| D14 | 全表 UUIDv7 主键 | 时间有序、索引友好、可离线生成 |
| D15 | 备份远端：**Storage Provider 接口先行**（LocalStorage + S3Compatible 双实现），S3 SDK 首选实现，业务 Phase 4——**R1 修订** | 接口隔离依赖树；ADR-0015 |

## 10. 工程规范（2026-12-22 评审补充）

1. **Protobuf 是服务间契约唯一真源**：Central↔Agent、Agent↔Helper、全部 op 参数以 `api/proto/` 为准；REST DTO 由 proto 派生（代码生成或严格对齐 review）；禁止 handler 里私造第三种参数形态。
2. **Buf 管理 schema**：`buf lint` + `buf breaking`（对比 main）进 CI；生成只经 `scripts/gen-proto.sh`；`api/gen/` 只读；字段编号遵守 reserved 规则，proto 变更必须带 breaking 说明。
3. **断线恢复三件套**（Agent transport 验收标准）：① **消息确认**——每条 DispatchTask 必有 TaskAccepted/TaskRejected 应答，心跳必有 HeartbeatAck；② **状态 reconcile**——重连后按 journal_seq 差集对账，Central 以 Agent journal 校正 unknown 任务；③ **幂等执行**——幂等键两端唯一约束，重复派发回放不重跑。语义定级：**传输 at-least-once + 执行 effective exactly-once**，不宣称网络层 exactly-once。
4. **UUIDv7 统一主键**：所有新表（PG + SQLite）主键一律 UUIDv7（时间有序、索引友好、可离线生成）；Go 侧 `google/uuid` NewV7（精确版本 Phase 1 锁定）；proto 里以 string 传输。
5. **Go 版本与依赖统一**：三 module（central/agent/api-gen）`go.mod` 同 `go` + `toolchain` 指令；go.work 聚合；`scripts/check-versions.sh` 进 CI；依赖升级单点（renovate/Dependabot）+ go-licenses 扫描。
6. **vendor 只读**：`vendor/` 仅参考源码——不修改、不格式化、不复制代码进主干；引用写路径；PR 出现与 vendor 高相似代码块即打回（AGENTS.md §4 制度化）。