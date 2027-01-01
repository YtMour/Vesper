# PHASE2_TERMINAL_DESIGN.md — Phase 2-C Terminal D5 独立会话模型

> **实施状态（M2.11，2027-01-01）**：✅ T-a→T-e 全链落地 + 前端 dock。与本文的三处偏差：
> ① `terminal.open` **不进 rootd 注册表**——骨架时代 lane 帧就直读 SessionId/Kind/Data，OPEN 的 cols/rows/shell/run_as 走 JSON data，注册表零新增（iron rule 的"流式 op"语义由 lane 帧承载）；
> ② proto 字段号 frames=13/status=14（T.4 写的 8/9 被 audit_batch/journal_batch 占了）；
> ③ central 重启的 lane 孤儿由 rootd 启动清扫兜底（T.6 收割 ticker 只标 DB，不下行 CLOSE——live map 没了）。
> 坑账见 PHASE2_IMPLEMENTATION_PLAN M2.11 段。

> Phase 2 规划轮交付物 ④。依据：**ADR-0005（Accepted，R1 修订 + DP-1 决议，owner 签署）**——本文件是其实施蓝图，不重开决策；DATABASE_DESIGN §5b、SECURITY_DESIGN §6/§7、ARCHITECTURE §3.3/§3.4、MODULE_DESIGN M11、privileged.proto InvokeStream + FrameKind 七帧词表（**已在契约里**）。
> **铁律**：terminal 不进任务状态机——无幂等键、无重试、无回滚、无 task 包装。`terminal.open` 是 root **流式 op**（注册表内）但走独立会话实体。

---

## T.1 全链路

```text
Browser (xterm.js dock)
  │ ① POST /api/v1/servers/{id}/terminal/leases     签发租约
  │ ② WS   /api/v1/servers/{id}/terminal?lease=<token>
  ▼
Central ── ③ Origin 校验 + lease 原子消费 + terminal:exec + server grant
  │          + 并发上限（per-user 5 / per-server 20）→ terminal_sessions(pending)
  │ ④ 控制流 TerminalOpen{session_id, cols, rows}（gRPC bidi，mTLS）
  ▼
Agent ── ⑤ 转 rootd InvokeStream（UDS，SO_PEERCRED）
  ▼
rootd ── ⑥ FRAME_KIND_OPEN → creack/pty 派生（run_as root，P2）
  │          session→pty fd/pid 映射 + /run/vesper/rootd-sessions/<sid>.pid
  ▼          SHELL=/bin/bash（P2 固定；login shell -l 可选）
pty ←── ⑦ 双向字节：STDIN/STDOUT/STDERR 帧 + RESIZE/EXIT/CLOSE 控制帧
```

- **节点不开端口**：唯一入口是 Central WS——没有绕过 Central 审计的直连路径（ADR-0005 理由节原文）；
- **帧词表已存在**：privileged.proto `FrameKind{OPEN,STDIN,STDOUT,STDERR,RESIZE,EXIT,CLOSE}` + `PrivilegedFrame{session_id, kind, data, ts}`——rootd↔agent 段零新契约；
- **新增契约只在控制流段**（central↔agent）：见 T.4。

## T.2 数据模型（GORM models，字段直译 DATABASE_DESIGN §5b）

```go
type TerminalSession struct {
    ID             string  `gorm:"primaryKey"`           // uuid v7
    ServerID       string
    UserID         string
    LeaseID        *string                              // 签发租约
    Status         string   // pending/active/closing/closed/denied
    RunAs          string   // "root"（P2 固定；P4 映射系统用户）
    OpenedAt       time.Time
    LastActivityAt time.Time // 只被 client→pty 输入字节刷新
    ExpiresAt      time.Time // OpenedAt + absolute（4h 默认，config）
    CloseReason    *string   // user/idle/max_age/shell_exit/admin_killed/agent_offline
    DenyReason     *string   // lease_expired/lease_replayed/lease_consumed/
                             // origin_mismatch/perm_denied/grant_denied/rate_limited
    ClosedBy       *string   // "user:<id>" / admin kill 操作者；系统关闭 null
    BytesUp        int64     // client→pty 累计
    BytesDown      int64     // pty→client 累计
    Cols, Rows     int
    CaptureEnabled bool      // P4 命令级录制开关（P2 恒 false）
    CorrelationID  string    // 租约签发/握手/开启/关闭/kill 同流串联
    HelperRestarted bool     // shell_exit 时 rootd 重启标记（ADR-0005 规格补充）
}

type TerminalLease struct {
    ID                 string `gorm:"primaryKey"`
    ServerID, UserID   string
    TokenHash          string // sha256(token)——明文 token 只活在响应体一次
    TTLSeconds         int    // 60
    ExpiresAt          time.Time
    ConsumedAt         *time.Time
    ConsumedBySessionID *string
    CorrelationID      string
    CreatedAt          time.Time
}
```

**租约原子消费**（§5b 原文语义）：

```sql
UPDATE terminal_leases
   SET consumed_at = now(), consumed_by_session_id = ?
 WHERE id = ? AND consumed_at IS NULL AND expires_at > now();
-- RowsAffected == 1 → 消费成功；0 → denied（lease_consumed / lease_expired 区分查原行）
```

PG 单语句原子——并发双 WS 抢同一 lease 只有一个赢。

## T.3 租约服务（Central）

`POST /api/v1/servers/{id}/terminal/leases`：

1. **判定链**（任一失败 → 403/404/429 + **denied 审计**）：session/APIKey 认证 → `terminal:exec` 权限码（**独立权限码，不进任何默认角色**——§6.1，Owner 显式授予）→ server grant → 并发上限：`count(terminal_sessions where user_id=? and status in (pending,active)) < 5` 且 per-server `< 20`（超限 → 429 + `rate_limited` denied 审计）；
2. **签发**：token = 32 随机字节 hex（256bit）；DB 存 `sha256(token)`；TTL 60s；`correlation_id` 生成（会话全程同流）；响应 `{lease_id, token, expires_at}`——**明文 token 仅此一次**；
3. 过期未消费：无清理 job 需求——消费判定含 `expires_at > now()`，过期行自然失效（收割 ticker 顺手删 24h 前过期行，防表膨胀）。

## T.4 控制流契约（agent_service.proto additive）

```proto
// CentralMessage 新增三个 payload：
message CentralMessage {
  // ... 现有 1-6 ...
  TerminalControl terminal = 7;
}
message TerminalControl {
  oneof action {
    TerminalOpenSpec  open  = 1;   // Central→Agent：开会话
    TerminalCloseSpec close = 2;   // Central→Agent：关会话（五路收敛任一触发）
    TerminalInput     input = 3;   // Central→Agent：client→pty 字节（批量化）
  }
}
message TerminalOpenSpec  { string session_id = 1; int32 cols = 2; int32 rows = 3;
                            string shell = 4;      // P2 "/bin/bash"，validator 白名单
                            string run_as = 5; }   // P2 "root"
message TerminalCloseSpec { string session_id = 1; string close_reason = 2; }
message TerminalInput     { string session_id = 1; bytes data = 2; }  // ≤16KB/帧

// AgentMessage 新增：
message AgentMessage {
  // ... 现有 ...
  TerminalFrames frames = 8;       // Agent→Central：pty 输出帧批
  TerminalStatus status  = 9;      // Agent→Central：会话状态回流
}
message TerminalFrames {
  string session_id = 1;
  repeated vesper.v1.PrivilegedFrame frames = 2;  // 复用 rootd 帧词表（STDOUT/STDERR/EXIT）
}
message TerminalStatus {
  string session_id = 1;
  enum State { PENDING=0; ACTIVE=1; CLOSED=2; } State state = 2;
  int64 exit_code = 3;             // CLOSED 时
  int64 bytes_down = 4;            // 回流字节计数（会话记录累加）
  bool  helper_restarted = 5;      // rootd 重启标记（shell_exit 附加）
}
```

**批量化纪律**（防按键风暴）：agent→central 方向 STDOUT 帧**攒批**——16KB 或 50ms 先到者触发发送；central→agent 方向 input 同规。resize/signal 控制帧立即发（不攒）。

**帧路由**：central 侧 `TerminalBridge` 按 session_id 维护 `ws ↔ gRPC` 双工——WS 读循环 → TerminalInput 批量下行；TerminalFrames 上行 → 解帧写 WS。

## T.5 rootd Helper 面（pty 派生 + 清理）

**注册**：`terminal.open` RootSpec（`Params: TerminalOpenRequest{session_id, cols, rows, shell, run_as}`，Result 空）+ InvokeStream 帧处理——rootd 现有 `InvokeStream` rpc 骨架已在，补 session 管理：

```text
rootd/internal/rootd/terminals.go（新文件）：
- sessions map[string]*termSession   // sid → {pty master fd, cmd pid, counters}
- 并发通道独立于变更串行通道（s.mu 不锁帧路径——M11 原文纪律；
  sessions 表用自带 sync.Mutex，与 admission/audit 锁分离）
- OPEN 帧（或 Open 请求）：
    1.pty.StartWithSize(&pty.Setsize{Cols, Rows}, os.Environ())
       shell = validator 白名单（/bin/bash /bin/sh /bin/ash）
       run_as root（P2）：rootd 本身 root，无需 setuid；P4 映射时
       exec.Cmd.Credential{UID,GID}（creack/pty + SysProcAttr）
    2.io.Copy 双向：pty→帧队列（STDOUT）；帧队列→pty（STDIN）
    3.pid 落盘 /run/vesper/rootd-sessions/<sid>.pid（run tmpfs，重启自净）
- EXIT：cmd.Wait() 返回 → EXIT 帧（exit code）→ 清映射 + 删 pid 文件
- CLOSE：SIGHUP → 10s 宽限 → SIGKILL（ADR-0005 §9 原文）→ 删 pid 文件
- 启动清扫：rootd init 扫 rootd-sessions/ 下残留 pid → 逐 pid
    （读 /proc/<pid> 确认是自家 pty 子进程）→ SIGHUP/KILL → 清文件
    ——防崩溃后 shell 孤儿常驻（E2 orphan 教训的终端版）
- 正常关机：遍历发 EXIT/EOF（agent 侧表现为 shell_exit）
```

**rootd 重启语义**（ADR-0005 规格）：pty 子进程成孤儿但 pid 文件残留 → rootd 重启 → 启动清扫杀孤儿 → agent 侧 stream EOF → `shell_exit` + `helper_restarted=true` 审计标记。**E2 的 orphan PTY 回填**（marker #8）在此闭合。

## T.6 Central 会话生命周期

**状态机**：`pending →（TerminalStatus ACTIVE 回流）→ active →（五路任一）→ closing →（rootd EXIT 确认/宽限到期）→ closed`；denied 是握手期拒绝态（无关闭过程）。

**五路关闭 → close_reason 映射**（ADR-0005 规格补充 6 值枚举）：

| 路 | 触发 | close_reason | 检测点 |
|---|---|---|---|
| ① 客户端主动 | WS 断 / 用户点关 | `user` | WS 读循环 error / close 消息（**DP-1 grace=0：立即** TerminalClose） |
| ② 超时 | idle 15min / absolute 4h | `idle` / `max_age` | 收割 ticker（15s 周期）扫 active 行 |
| ③ shell 退出 | Helper EOF | `shell_exit`（rootd 重启附 helper_restarted） | TerminalStatus CLOSED 回流 |
| ④ 管理员 kill | `DELETE /terminal/sessions/{sid}`（admin） | `admin_killed` | kill API → TerminalClose + ClosedBy |
| ⑤ agent 离线 | 控制流断 | `agent_offline` | Registry 注销回调：该 agent 全部 active 会话 |

**收割 ticker**（15s）：`WHERE status='active' AND (last_activity_at < now()-15min OR expires_at < now())` → 分别 close_reason=idle/max_age → closing → TerminalClose 下行 → EXIT 确认（或 10s 宽限到期强制 closed）。

**idle 计时纪律**（ADR-0005 原文）：`last_activity_at` **只被 client→pty 输入字节刷新**——resize/信号/心跳控制帧不算活动；absolute 从 OpenedAt 起算不受刷新。

**bytes_up/down**：input 帧累计 up；TerminalFrames 累计 down——会话关闭落库。

## T.7 审计（全量，correlation_id 同流）

| 事件 | 时机 | 字段 |
|---|---|---|
| `terminal.lease.issued` | 租约签发 | lease_id, server, user, correlation_id |
| `terminal.session.denied` | 握手拒绝（status=denied 落库） | **deny_reason 7 值枚举** + correlation_id |
| `terminal.session.opened` | pending→active | session_id, cols/rows, run_as, shell, correlation_id |
| `terminal.session.closed` | →closed | session_id, **close_reason**, bytes_up/down, duration, closed_by, helper_restarted? |
| `terminal.session.killed` | admin kill | session_id, operator, correlation_id |

落 `audit_logs` 表（source=terminal，与 rootd 审计同流不同 source）——REST audit 查询零改动可查。

## T.8 WS 端点与加固（SECURITY_DESIGN §6.3）

`GET /api/v1/servers/{id}/terminal?lease=<token>`（gin + **coder/websocket**——TECH_STACK §45 建议，ADR-0010 已定 WS 桥）：

1. **Origin 校验**：白名单（Central 自身 host + config 追加）——同款 Origin 校验中间件；
2. **CSRF**：WS 握手是 HTTP 请求——session cookie（SameSite=Lax）+ Origin 校验双保险（cookie 路径已是 HttpOnly）；
3. **lease 消费**（T.2 原子 SQL）+ denied 审计；
4. **帧上限**：入站单帧 ≤ 16KB（超大拒/分片由 xterm 侧保证——写入前切片）；出站无硬限（pty 输出天然块状）但 1MB/s 会话级软限速（超限打日志不杀——P2 观察值）；
5. **每会话速率**：输入 256KB/s 突发桶——防失控脚本刷（超限 close_reason=user + warn 审计附加）；
6. WS 库选择：coder/websocket（MIT/BSD-3 双授权注意核对——TECH_STACK §101 已列）；

## T.9 前端（终端 dock）

- **依赖**：`@xterm/xterm ^6` + `@xterm/addon-fit`（TECH_STACK §19 已定）；
- **Zustand session store**（UI 状态——与 TanStack Query 服务器状态严格分家，AGENTS.md 纪律）：`sessions: Map<sessionId, {ws, term, lease}>`；
- **dock 组件**：底部/侧边 dock，多会话 tab，**路由切换不死**（dock 挂 App 层非页面层——M11 原文）；
- **lease 流程**：打开 tab → POST leases → WS 连接（带 token）→ onmessage 解帧写 xterm → xterm.onData → WS 发送；fit addon 监听 resize → 发 RESIZE 控制帧；
- **关闭**：点 X → WS close → central `user` 路；会话被动关闭（WS error close code）→ toast + tab 标记关闭态；
- **P2 不做**：会话重连/接管（DP-1：重连 = 新租约新会话）、多路复用、录制回放 UI、在线会话列表 + kill UI（P4——但 kill API + 审计 P2 就位，P4 只补 UI）。

## T.10 明确不做（ADR-0005 §7 原文 + 本文纪律）

| 项 | 归属 |
|---|---|
| 会话 resume / 接管 / 重挂（tmux 式） | Phase 5 候选 |
| 多路复用（单 WS 多会话——P2 每会话一条 WS，简单优先） | 未排期 |
| 命令级录制 UI + 开关 | Phase 4（ringbuf 字段 capture_enabled 已预留） |
| run_as 系统用户映射 | Phase 4（P2 恒 root——rootd 本身 root，零 setuid 代码） |
| 在线会话列表 + kill 管理 UI | Phase 4（API + 审计 P2 就位） |
| **任务管线复用** | **永远不做**（ADR-0005 决策本身） |

## T.11 新代码资产清单

| 资产 | 位置 |
|---|---|
| terminal_sessions / terminal_leases models + 迁移 | `backend/central/internal/db/` |
| lease 服务 + WS handler + bridge + 收割 ticker + kill API | `backend/central/internal/terminal/`（新包） |
| proto：TerminalControl/TerminalFrames/TerminalStatus | agent_service.proto additive |
| rootd 会话管理 + pty 派生 + pid 落盘 + 启动清扫 | `backend/agent/internal/rootd/terminals.go` |
| agent 侧帧桥（控制流 ↔ rootd InvokeStream） | `backend/agent/internal/transport/` 追加 |
| 权限码 terminal:exec（不进默认角色） | central RBAC 种子 |
| xterm dock + Zustand store | `frontend/src/components/terminal/` + `stores/` |
| creack/pty 依赖 | agent go.mod（TECH_STACK §97 license 已核 MIT） |

## T.12 实施顺序（M2.3 内部）

1. **T-a**：models + 迁移 + lease 服务 + 单元测（原子消费 SQL 并发抢 lease）；
2. **T-b**：rootd terminals.go——pty 派生/帧桥/pid 清扫（**先不接 central**：rootd 单测 + peerprobe 式 CLI 手工验证 pty 起停）；
3. **T-c**：proto TerminalControl/Frames/Status + agent 帧桥 + central bridge（打通「REST lease → WS → pty → echo」最小环）；
4. **T-d**：收割 ticker + 五路关闭 + denied 审计 + kill API；
5. **T-e**：WS 加固（Origin/帧限/速率）+ 前端 dock。

每步独立可测，T-c 是集成里程碑（最小环打通）。