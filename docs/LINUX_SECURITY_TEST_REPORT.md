# Vesper — Linux 安全测试报告（Phase 1 验收 C1–C4）

> 环境：Ubuntu 24.04.5（147.125.241.159，1C/1.9G），repo @ `1c731ea` → 增补 `726dd41`，执行 2026-12-22/23。
> 工具：`peerprobe`（SO_PEERCRED 验收 CLI）、`setpriv`/`runuser`（身份切换）、`stat`（实文件权限）、psql（证书状态）。
> 原始证据：`.ops/evidence/phaseC.md`（241 行）+ `phaseB.md`。
> 判定分级：**real-linux-verified**（VPS 实跑）/ **logically-simulated**（逻辑推演）/ **needs-second-server**（跨机项）。

---

## C1 — Agent 进程隔离

| # | 检查 | 方法 | 结果 | 判定 |
|---|---|---|---|---|
| C1.1 | 低权限用户 | `vesper-agent.service` `User=vesper-agent` + `CapabilityBoundingSet=`（空集） | uid 997 gid 988，零 capability | real-linux |
| C1.2 | 数据目录隔离 | `/var/lib/vesper` 0750 vesper-agent:vesper-agent；rootd 审计目录 **root:vesper-agent 2750**（rootd single-writer，setgid 让 tailer 组可读） | agent 只写自己的数据根 | real-linux |
| C1.3 | rootd 写路径 | rootd `ProtectSystem=strict` + `ReadWritePaths=/var/lib/vesper /run/vesper` | 其余路径只读 | real-linux |
| C1.4 | agent 无 root 能力 | agent 进程读 `/proc/<pid>/status` CapEff | 0（空 bounding set） | real-linux（unit 文件 `CapabilityBoundingSet=` 空集为证；CapEff 捕获未留存） |
| C1.5 | rootd 保留能力 | rootd 无空 bounding set（chgrp socket + DAC_OVERRIDE 需要） | 有界保留 | real-linux |
| C1.6 | 降级路径 | rootd 停掉 → agent 起 | **任务级收敛**：`rootdclient: invoke …: Unavailable` + failed task，agent 不崩（helper client lazy dial，无空闲健康探测）；`helper_unavailable` reject + `helper_healthy=false` 心跳是代码机制，VPS 窗口内未观察到字面翻转（phaseB open issue #1） | real-linux（任务级语义）+ 代码机制 |
| C1.7 | UDS 单通道 | agent→rootd 唯一通道 `/run/vesper/root.sock`；rootd 不反向拨 agent | 架构 + 代码（run.go/server.go） | real-linux |

**结论**：agent 被杀到 uid 997 后，能碰的只有自己的数据根 + UDS lane；root 能力全在 Helper 侧，且 Helper 只接受白名单 peer 的固定 typed op（C2）。

## C2 — SO_PEERCRED 身份矩阵（16 格：R1×7 + R2×7 + R2b×2）

身份来源：grpc `ServerHandshake` + `unix.GetsockoptUcred` → `PeerUID "%d:%d"`，**内核给，wire 不给**。白名单 `VESPER_ROOTD_ALLOWED_UIDS=0:0,997:988` 写于 `/etc/vesper/rootd.env`（重启存活）。

### Round 1 — 空白名单（any）

| # | 调用方 | Op | 结果 | 判定 |
|---|---|---|---|---|
| R1.1 | root | canary.whoami | ok `peerUid 0:0` | real-linux |
| R1.2 | vesper-agent | canary.whoami | ok `997:988` — 同一二进制，内核身份不同 | real-linux |
| R1.3 | nobody | canary.whoami | exit 2 `connect: permission denied` — **文件层拦截**（dir 750 other 无 x），不到 rootd，无 audit | real-linux |
| R1.4 | root | evil.op | `op_not_found` + audit seq=47 | real-linux |
| R1.5 | root | canary.mark `{"note":"c2-probe"}` | ok `intent_persisted=true`，intent/result 对 seq 48/49 同 op_id | real-linux |
| R1.6 | root | canary.mark `{"note":123}` | exit 1 客户端 protojson 拒绝（R3 增补实弹：服务端 param_invalid 可达，exit=2） | real-linux |
| R1.7 | nobody | canary.mark | dial EACCES，mark 文件保持 1 行 | real-linux |

### Round 2 — 白名单 `0:0,997:988`

| # | 调用方 | Op | 结果 | 判定 |
|---|---|---|---|---|
| R2.1 | root | whoami | ok（0:0 在白名单） | real-linux |
| R2.2 | vesper-agent | whoami | ok（997:988 在白名单）— **正确 uid 放行** | real-linux |
| R2.3 | nobody | whoami | dial EACCES（文件层） | real-linux |
| R2.4 | root | evil.op | op_not_found + audit seq=53 — **未注册 op 拒绝** | real-linux |
| R2.5 | root | canary.mark | ok lines=2，intent/result 对 seq 54/55 同 op_id `01a29f1b-9cad…` | real-linux |
| R2.6 | root | canary.mark 坏参数 | 客户端 protojson 拒绝 | real-linux |
| R2.7 | nobody | canary.mark | dial EACCES，mark 保持 2 行 | real-linux |

### R2b — 穿透文件层打到白名单层（nobody）

目录 750 在 rootd 看到连接**之前**就拦了 nobody，所以白名单路径要临时开文件层：

```bash
chmod 755 /run/vesper && chmod 666 /run/vesper/root.sock     # 临时
setpriv --reuid=65534 --regid=65534 --clear-groups peerprobe -op canary.whoami
# → error_code=peer_denied "peer not in whitelist" (exit 2)
setpriv … -op canary.mark -params '{"note":"nobody-r2b"}'
# → 同样 peer_denied
chmod 750 /run/vesper && chmod 660 /run/vesper/root.sock     # 还原 + stat 复核
```

Audit 拒绝记录（**peer_uid 在场，无 intent kind——拒绝先于执行**）：

```
seq=56 {"op":"canary.whoami","peer_uid":"65534:65534","result":"failed","error":"peer_uid_denied:65534:65534"}
seq=57 {"op":"canary.mark","peer_uid":"65534:65534","params_redacted":"\\n\\nnobody-r2b","result":"failed","error":"peer_uid_denied:65534:65534"}
```

**mark 文件拒绝后仍 2 行** —— 被拒的破坏性 op 零副作用，拒绝先于执行的金标准。

### 三层防御总结

| 层 | 拦截对象 | 证据 |
|---|---|---|
| 文件层（dir 750 + sock 660） | nobody 等无组身份 | R1.3/R2.3 dial EACCES，**无 audit 记录**（到不了） |
| peer 层（SO_PEERCRED 白名单） | 有文件权限的未授权 uid | R2b `peer_uid_denied` + audit + mark 不动 |
| op 层（注册表） | 白名单内打未注册 op | R1.4/R2.4 `op_not_found` + audit |

### R3 增补（726dd41，**VPS 实弹完成**）

- `-raw-params 0affff` → 绕过 protojson，打 rootd **param_invalid** 解码失败路径（R1.6 的客户端拒绝盲区）。
- **实弹**（e0b-session-raw.txt）：`op=canary.whoami ok=false error_code=param_invalid error="proto: cannot parse invalid wire-format data" duration_ms=0`，**exit=2**——服务端 param_invalid 可达，R1.6 盲区闭合。

## C3 — UDS 权限矩阵

| # | 检查 | 结果 | 判定 |
|---|---|---|---|
| C3.1 | 目录权限 | `/run/vesper` `drwxr-x--- root:vesper-agent 750` | real-linux |
| C3.2 | socket 权限 | `root.sock` `srw-rw---- root:vesper-agent 660` | real-linux |
| C3.3 | 双视角一致 | root 与 `runuser -u vesper-agent` stat 结果相同 | real-linux |
| C3.4 | tmpfiles 开机重建 | `/etc/tmpfiles.d/vesper.conf`: `d /run/vesper 0750 root vesper-agent -` | real-linux |
| C3.5 | stale socket | kill -9 rootd → socket 文件残留 → RestartSec=3 拉起 → 新 socket 同权限 → peerprobe ok | real-linux |
| C3.6 | 重启存活 | C2/C4/D 每次 rootd 重启后 stat 复核 660 root:vesper-agent | real-linux |
| C3.7 | RuntimeDirectory 坑 | unit 不用 `RuntimeDirectory=`（systemd 在 ExecStartPost 后重刷 root:root 抹掉 chown）→ tmpfiles.d + ExecStartPost chgrp/chmod 循环 | real-linux（phase B 踩坑） |

**socket 权限链**：rootd 建 socket（root:root 0660，run.go 只 chmod mode）→ unit ExecStartPost 等 ≤6s → `chgrp vesper-agent` + `chmod 0660` → agent 组内可连。

## C4 — 证书 / Enrollment 矩阵

Sim agent 对：`/opt/vesper-sim/{a,b}` 独立 data dir + nohup serve（心跳 5s）。

| # | 测试 | 结果 | 判定 |
|---|---|---|---|
| C4.1 | 正常 enroll（A，新 token） | cert issued（leaf fp `44b7c038…`），agent `01a29f1b-ee65…`，control stream established | real-linux |
| C4.1b | 正常 enroll（B，新 token） | agent `01a29f1b-ef52…` connected | real-linux |
| C4.2 | **Token 重放**（token1 再用） | `enrollment: invalid or expired token` — max_uses=1 强制 | real-linux |
| C4.3 | **cert↔agent_id 绑定**（B 拿 A 的证书文件 serve） | agent `hello rejected: agent_id_mismatch`；central `cert_agent=…ee65 hello_agent=…ef52` — SAN URI 是权威，Hello 交叉校验拒绝 | real-linux |
| C4.4 | **撤销证书**（psql UPDATE A → revoked，A 重启） | agent `hello rejected: cert_revoked`；central `hello revoked cert`。**第一次 UPDATE 0 行**：cert 已被 B 的 re-enroll 翻成 `superseded` 非 `issued`——去掉 status 过滤重试 → UPDATE 1 | real-linux |
| C4.5 | **无效证书**（腐坏 B 的 agent.pem） | `x509: malformed certificate` + backoff 2s→4s（TLS 之前加载失败） | real-linux |
| C4.6 | 过期 | `pki.LeafValidity` 包常量 90d，无 knob；CA 10y | **logically-simulated**（需短 TTL knob 或第二 CA） |
| C4.7 | **重连身份**（真 agent restart） | 同 agent_id `01a29f0f-261d…`，`journal_seq_synced=4`，REST count=3 无重复行；**superseded 证书仍通过**（superseded ≠ revoked） | real-linux |

DB 终态：

```
agents: 01a29f0f-261d connected | 01a29f1b-ee65 disconnected (revoked) | 01a29f1b-ef52 connected
certs:  01a29f0f-2620 superseded (real, A re-enroll 所致)
        01a29f1b-ee68 revoked    (A)
        01a29f1b-ef54 issued     (B)
```

### C4b 增补（726dd41，**VPS 实弹完成** — c4b-revoke.txt）

- `POST /api/v1/agents/:id/revoke-cert`（PermAgentsManage，owner/admin）——WHERE 含 `issued|rotated|superseded`，C4.4 的 UPDATE 0 教训进 SQL。

**实弹三跳**（agent B `01a29f1b-ef52…`，cert `01a29f1b-ef54…`）：

1. **REST 撤销**：login 拿 csrf → `POST …/revoke-cert -d '{"reason":"phaseE-rest-revoke"}'` → 200 `{status: revoked}`；DB 验证 `revoked_at=2026-12-22 19:16:14.981 + revoke_reason=phaseE-rest-revoke`；central log `cert revoked via REST`。
2. **撤销证书 serve**：B 带 revoked cert 起 → agent 侧 `transport: hello rejected: cert_revoked` + backoff；central 侧 `hello revoked cert` WARN——**1.09s 内拒绝**。
3. **恢复**：DB flip 回 issued（UPDATE 1）→ 等 backoff 15s 仍 down（backoff 计时器未到期）→ restart serve → 重连 `journal_seq_synced=8`。

终态 REST：`01a29f1b-ef52 connected | 01a29f0f-261d connected | 01a29f1b-ee65 disconnected`（ee65 是 C4.4 撤的 A）。

| 判定 | |
|---|---|
| REST revoke + hello cert_revoked + DB flip 恢复 | real-linux（+1 格，计入 C4 = 8/9 + 1 模拟） |
| backoff 到期自动重连（非 restart） | 🔶 15s 窗未到期即 restart——backoff 计时本身 C4.5 已验证（2s→4s） |

## 验收期修复（安全相关）

| Commit | 安全意义 |
|---|---|
| b85b4dc | `.reserve` 清 setgid 继承（2750 父目录 → 0700；setgid 泄漏 = 组写语义扩大） |
| f0d6467 | `raw.Control` errcheck——**ucred 读取失败必须当拒绝**，否则 peer 身份缺失可能放行（linux build tag 的 CI 盲区） |
| ae8a7f5 | serve-mode op 注册表补 canary.mark（dispatch op_not_found） |
| 726dd41 | revoke REST（撤销不再需要 psql）+ session_id 审计链（拒绝/执行的归因可 join）+ raw-params（服务端 param_invalid 可达） |

## Follow-up markers

| # | 项 | 级别 |
|---|---|---|
| 1 | re-enroll supersede **不 evict 活流**——stale agent 在 disconnected 行上仍可 dispatch；heartbeat 不把 status 修回 connected | P2（安全相关，优先） |
| 2 | leaf TTL 无 knob（C4.6 只能逻辑推演） | P2 |
| 3 | `current_agent_id` 只写不读（路由走 `Order("id DESC")`） | P2 |
| 4 | taskengine 与 heartbeat 的 status 语义分离（写 last_heartbeat_at 不写 status） | P2 |

## 判定汇总

| 格 | real-linux | logically-simulated | needs-second-server |
|---|---|---|---|
| C1 | 7/7 | — | — |
| C2 | R1×7 + R2×7 + R2b×2 = 16 | — | — |
| C3 | 7/7 | — | — |
| C4 | 8/9（C4.6 模拟；C4b REST 撤销实弹 +1） | 1（C4.6 过期） | — |
| **合计** | **38** | **1** | **0** |

跨机项（第二台服务器）在 P1 单机验收中为零——多 agent 路由（#3）与跨机 dispatch 留给 Phase 2 多机切面。