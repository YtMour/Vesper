# ADR-0005 — Web Terminal：WS 桥接链路 + 独立会话模型

- **状态**：Proposed（**R1 修订**：从"任务管线复用"改为独立会话模型，待最终签署）
- **日期**：2026-12-22
- **相关**：ARCHITECTURE.md §3.3/§3.4、DATABASE_DESIGN.md §5b、SECURITY_DESIGN.md §6、MODULE_DESIGN.md M11

## 背景

终端是权限模型里最高危的按钮（授权 shell）。两个问题：① 链路怎么走（节点不开端口）；② 终端要不要复用普通任务的执行/重试机制。R0 原案把终端挂在任务管线上；R1 评审指出：**交互流没有"重试"可言**——任务的幂等/回滚/重放语义对 pty 字节流毫无意义，且会话需要自己的授权租约、过期与关闭机制。参考：1Panel `agent/utils/terminal/`（auth_lease 授权租约、ringbuf 命令录制、ws_local_session、ssh/local 双后端）；mini-panel web terminal（经 root helper 起站点用户 shell）。

## 决策

**链路**：浏览器 WS `/api/v1/servers/{id}/terminal?lease=<token>` → Central（Origin 校验 + lease 消费 + 权限判定）→ 控制流 `TerminalOpen` → Agent → **root Helper 派生 pty** → 终端专属 gRPC stream 双向桥接字节（resize/信号为控制帧）→ Central 桥回 WS。

**会话模型（独立实体 `terminal_sessions`，不进任务状态机）**：

1. **租约**：`POST /terminal/leases` 签发（校验 `terminal:exec` + server grant + 并发上限 per-user 5/per-server 20）→ token 256bit、TTL 60s、单次原子消费、绑定 user+server。
2. **状态机**：`pending → active → closing → closed`（+ denied 审计态）。
3. **双超时**：idle 15min 无输入 / absolute 4h（可配），Central ticker 收割。
4. **五路关闭收敛**（close_reason 映射）：① 客户端主动：WS 断/用户点关（`user`）② 超时：idle 15min / absolute 4h（`idle`/`max_age`）③ shell 自然退出：Helper EOF（`shell_exit`；rootd 重启亦表现为 EOF，审计附加 helper_restarted 标记）④ 管理员 kill（`admin_killed`）⑤ agent 离线（`agent_offline`）→ `close_reason` 枚举落库（denied = 会话前拒绝审计态）。
5. **审计**：租约签发、握手拒绝、开启、关闭、kill 全审（correlation_id 串联——租约表同带 correlation_id）；字节计数入会话记录；命令级录制（Helper ringbuf）Phase 4 可选，默认保留 7 天。
6. **注册表定位**：`terminal.open` 是 root **流式 op**（Helper 派生 pty，run_as 默认 root、Phase 4 映射系统用户）但**不进任务状态机**；Helper 并发通道独立于变更串行通道。
7. **明确不做（P2–4）**：会话重连/接管（tmux 式 resume 为 Phase 5 候选）、多路复用、录音回放 UI。
8. **租约语义**（审查明确）：租约 = 一次性引导凭证，只认证 WS 握手，**无续期**；握手后会话存续权威归 `terminal_sessions` 记录（双超时 + 并发上限）。浏览器重连 = 新租约新会话；agent 控制流断开 → 终端 stream EOF → Helper 杀 pty → Central 按 agent_offline 关会话；无会话内续传。
9. **PTY 清理**（审查明确）：Helper 维护 session→pty fd/子进程 pid 映射并落 `/run/vesper/rootd-sessions/` pid 记录；关闭触发（TerminalClose/EOF/TTL）→ SIGHUP → 10s 宽限 → SIGKILL；rootd 正常关机遍历发 EOF，**rootd 启动时清扫孤儿 pty**（防崩溃后 shell 孤儿常驻）。

## 理由

- 会话语义与任务语义正交：任务要"最终执行一次"，会话要"持续双向 + 有界授权"；混在管线里会让 reconcile/幂等逻辑长出终端特判。
- 租约把"授权"与"会话"解耦：握手前可失效、单次消费、可审计拒绝——1Panel auth_lease 的验证过的模式。
- pty 放 Helper：run_as 用户映射需要 root（setuid/credentials）；且终端字节流天然属于"特权 op 的流式形态"。
- Central 集中授权/审计点：节点不开端口 → 没有绕过 Central 直连终端的路径。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| 复用任务管线（R0 原案） | 重试/回滚/幂等语义无意义；取消/超时表达别扭；会话元数据挤进 task params |
| Agent 直连（WS 透传到节点） | 节点开端口 + 终端认证下沉到 Agent，绕过 Central 审计点 |
| SSH 代理模式（Central 持节点 SSH 凭据跳板） | 凭据管理重、审计粒度粗（只到连接不到会话策略）、延迟多一跳 |
| gRPC stream 直达浏览器（WebTransport/gRPC-Web） | 浏览器 gRPC 支持参差；WS 是最稳的公共分母 |

## 影响

- DB：`terminal_sessions` + `terminal_leases` 两表（DATABASE_DESIGN §5b）。
- Central：lease 服务、WS 桥、会话收割 ticker、admin kill API、SSE 会话事件。
- Agent/Helper：pty 派生（run_as）、ringbuf 录制、流式 op 并发通道、PTY 清理与孤儿回收（pid 记录 + 启动清扫）。
- 前端：终端 dock（Zustand 多会话、路由切换不死）、lease 获取逻辑。
- 安全：SECURITY_DESIGN §6 第 7 条 + STRIDE 终端行。

## 实施阶段

- **Phase 2**：租约 + 会话实体 + WS 桥 + Helper pty 派生 + 双超时 + 五路关闭 + 全量审计 + dock。
- **Phase 4**：run_as 用户映射、命令级录制开关、会话管理 UI（在线会话列表 + kill）。
- **Phase 5**：会话 resume（tmux 式）评估、录屏回放。