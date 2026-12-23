# PHASE2_TEST_PLAN.md — Phase 2-D 集成验收计划（单台 Linux VPS）

> Phase 2 规划轮交付物 ⑤。目标机：VPS 147.125.241.159（1C / 1.9G / Ubuntu 24.04.5，Phase 1 验收同机——**环境连续，binary 升级即 Phase 2 形态**）。
> 报告约定沿用 Phase 1：✅ real-linux-verified / 🔶 logically-simulated / 🔲 needs-second-server。
> 覆盖：Central/PG、agent 低权限、rootd Helper、Docker Engine、Compose、Terminal PTY、RBAC/审计、断线/超时/重连/异常退出 + §8 同机 vs 跨主机能力边界。

---

## T0. 环境整备（验收前置）

| 项 | 动作 | 通过标准 |
|---|---|---|
| 资源预算 | 1C/1.9G 同驻 dockerd+PG+central+agent+rootd——**全部测试用 busybox/alpine 轻镜像**；compose 测试项目 = 2× alpine sleep | docker stats 峰值总量 < 1.2G，OOM 零 |
| Phase 1 基线 | 升级 binary 前快照：agent/rootd/central 三件套版本 + `vesper.db` meta offset + audit 行数 | 回滚路径明确（旧 binary 留存 .ops/bin/phase1/） |
| Docker 安装 | apt docker.io（Ubuntu 24.04 源）+ compose plugin v2 | `docker compose version` ≥ v2.24 |
| socket 权限基线 | `ls -l /var/run/docker.sock` | root:docker 0660（发行版默认，**不加宽**） |
| agent 用户基线 | `id vesper-agent` | **无 docker 组**（uid 997 gid 988 + 既有组） |
| 测试目录 | `/opt/vesper-p2/{compose-test/,terminal/}` + safepath jail root 配置 | 独立于生产路径 |
| RBAC 测试账号 | viewer2（仅 docker:read）+ op2（docker:admin，无 privileged）+ term2（terminal:exec） | 权限码种子就位 |

## T1. Docker Engine ops（2-A 主链）

| # | 用例 | 步骤 | 通过标准 |
|---|---|---|---|
| T1.1 | 容器全生命周期 | REST create（busybox sleep 300）→ list → inspect → stop → start → restart → logs → stats → remove | 每步 task succeeded + 状态迁移正确 + list 反映实况 |
| T1.2 | 镜像生命周期 | pull busybox → list → inspect → tag → remove（tag 先行）→ remove | 同上；pull 走 600s 超时通道 |
| T1.3 | 网络/卷 | volume create → inspect → remove；network create（自定义 bridge）→ 容器挂网创建 → remove | 同上 |
| T1.4 | daemon down | `systemctl stop docker` → 全部读 op → `docker.info` → 起回 | 全 typed `docker_daemon_unavailable`（**零 panic/500**）；info daemon_up=false；恢复后 list 正常 |
| T1.5 | 参数 validator | 名字含 `;` / bind 源 `/etc` / bind 源 `/var/run/docker.sock` / env 坏 KEY / port 坏格式 | rootd 侧 `validation_failed`/`bind_jail_escape`（**rootd 权威**——peerprobe 直打 rootd 绕过 Central 也拒） |
| T1.6 | 幂等 | start 两次 running 容器；remove 不存在容器 | `container_already_started` 成功语义 / `container_not_found` 错误码——精确不吞 |
| T1.7 | 取消 | pull 大镜像（alpine 多次）中途 cancel task | task cancelled + 审计 cancelled 态；重 pull 幂等成功 |
| T1.8 | 特权码门 | op2（无 privileged）create `--privileged` + bind `/` | Central 拒 `privileged_denied`；**rootd 二次校验**：peerprobe 直打带 privileged_claim=false + 特权参数 → rootd 拒 |

## T2. Helper 权限边界（docker 版 C 矩阵）

| # | 用例 | 步骤 | 通过标准 |
|---|---|---|---|
| T2.1 | agent 无 docker 组 | `id vesper-agent` + `getent group docker` | 组内成员无 vesper-agent |
| T2.2 | socket 打开者唯一 | 测试期间 `lsof /var/run/docker.sock` 多轮采样（含 agent 忙时） | **只有 rootd（root）**持有；agent 主进程零命中 |
| T2.3 | agent 主进程不 import SDK | `go version -m vesper-agent \| grep docker` + executor 路径 review | agent 二进制 docker 符号仅来自帧转发路径（rootd 才有 SDK client 符号）——以 lsof + 符号双证 |
| T2.4 | SO_PEERCRED 继承 | peerprobe 以 agent uid 直打 rootd docker op | 通过（uid 997 合法 peer）；伪 uid（伪造测试）拒——C2 机制复用零新代码 |
| T2.5 | TCP daemon 不暴露 | `ss -lntp \| grep -E '2375\|2376'` + agent diag 上报字段 | 零监听；diag 带 docker.sock 可达性 |

## T3. Compose（2-B）

| # | 用例 | 步骤 | 通过标准 |
|---|---|---|---|
| T3.1 | 项目纳管 + up | 注册项目（working_dir=/opt/vesper-p2/compose-test/demo，2× alpine）→ file.write → up | 2 容器 running；version=1；compose_projects 行就位 |
| T3.2 | 活发现合并 | daemon 上手工 `docker compose -p stray up -d`（注册表外）→ project.list | unmanaged 徽标出现；纳管后可管理 |
| T3.3 | down/restart/pull/logs | 各动作一发 | task 链 + 容器状态正确；logs 有界 256KB |
| T3.4 | file.validate | 坏 YAML / 顶层 `include` / services 未知 key / `privileged: true`（op2 无码）/ bind 源 docker.sock | errors/warnings 结构化 + 行号；op2 被特权门拒；**rootd 权威复验** |
| T3.5 | path jail | file.write working_dir 相对 `../../etc/passwd` 逃逸 + symlink 指外 | safepath `Resolve` 拒（symlink 解析后重判命中） |
| T3.6 | 回滚 | v1 up → file.write v2（改 image tag 成坏的）→ up 失败 → rollback v1 → up | versions 表 n+1 单调；回滚后容器回 v1；审计 note="rollback" |
| T3.7 | argv 无 shell | execx 审计：up 传含空格项目名参数（validator 允许形态）+ review diff | 全 argv 数组；`lint-no-shell.sh` grep 零命中（CI 卡点） |
| T3.8 | .env | 项目内 .env（IMAGE_TAG=x）+ compose 文件 `${IMAGE_TAG}` | compose CLI 自加载生效；审计只记 content hash 不记全文 |

## T4. Terminal PTY（2-C 主链）

| # | 用例 | 步骤 | 通过标准 |
|---|---|---|---|
| T4.1 | 最小环 | lease → WS → pty → `echo hello` → 输出回 WS | xterm 见回显；terminal_sessions active→closed；bytes_up/down > 0 |
| T4.2 | lease 语义 | ① 不消费过期（sleep 61s 后握手）② 重放（同 token 二次握手）③ 正常单次消费 | denied `lease_expired`/`lease_replayed`/正常；**denied 全审计**；并发双 WS 抢一 lease 只一个赢（RowsAffected 原子性） |
| T4.3 | Origin/CSRF | 伪造 Origin 头握手 + 无 cookie 裸 WS | `origin_mismatch` denied；合法 Origin 通过 |
| T4.4 | 权限码 | 无 terminal:exec 账号签发 lease | 403 + `perm_denied` 审计；**不进默认角色**验证（新角色 seed 检查） |
| T4.5 | 并发上限 | 同用户开 6 会话（上限 5） | 第 6 个 429 `rate_limited` |
| T4.6 | idle 超时 | 短配（idle 60s）开会话静置 | close_reason=idle；**resize 不刷新 idle**（发 RESIZE 帧后仍到期）——ADR-0005 纪律实弹 |
| T4.7 | absolute 超时 | 短配（absolute 120s）持续输入 | close_reason=max_age（输入刷新救不了） |
| T4.8 | shell 自然退出 | pty 内 `exit` | shell_exit + EXIT 帧 exit code 落库 + pid 文件清除 |
| T4.9 | 管理员 kill | 活会话 DELETE /terminal/sessions/{sid} | admin_killed + closed_by + kill 审计；SIGHUP→10s→SIGKILL 路径（bash 忽略 SIGHUP 场景验证 KILL 兜底） |
| T4.10 | agent 离线 | 会话中 `systemctl stop vesper-agent` | agent_offline 收敛（Registry 注销回调）+ 审计 |
| T4.11 | rootd 重启孤儿 | 会话中 `kill -9 rootd` → 起回 | shell_exit + **helper_restarted=true**；`/run/vesper/rootd-sessions/` 清扫杀孤儿 pty（ps 零残留 shell）——**marker #8 闭合** |
| T4.12 | rootd 崩溃孤儿清扫 | 活 pty → `kill -9 rootd` → 直接起 rootd（不关 agent） | 启动清扫：pid 文件残留 → SIGHUP/KILL → 文件清 |
| T4.13 | central 重启 | 会话中 `docker restart vesper-central-1` | WS 断 → 会话 `user` 路收敛（grace=0）+ agent 侧 stream EOF → rootd 杀 pty——**双端零孤儿**（DP-1 语义实弹） |
| T4.14 | 帧批量 | 高速输出（`yes` 3 秒）+ 按键风暴 | 16KB/50ms 攒批生效（消息计数 << 字节数/16）；无帧丢失（输出完整） |
| T4.15 | 前端 dock | 浏览器开 3 tab → 切路由 → 回 | 会话不死（dock 挂 App 层）；xterm fit resize 正确 |

## T5. RBAC 与审计横切

| # | 用例 | 通过标准 |
|---|---|---|
| T5.1 | 权限码矩阵 | viewer2：docker 读全通、动作 403；op2：动作通、privileged create 拒；term2：仅 terminal |
| T5.2 | 审计链完整 | T1-T4 每动作 → audit_logs 行：correlation_id 串 REST→task→rootd 审计；docker.container.create 审计含 **binds 全量 + env keys（值 redact）+ 特权三元组** |
| T5.3 | terminal 审计流 | lease.issued / session.denied / opened / closed / killed 五事件 + close_reason/deny_reason 枚举全落 + bytes 计数非零 |
| T5.4 | 意图先行 | destructive docker op（remove/create、compose up/down、file.write）intent 落盘**先于**执行（kill -9 rootd 在 intent 后执行前——journal/reserve 有 intent 无 result） |
| T5.5 | 审计查询 | REST audit 按 source=terminal / action=rootd.* 过滤可查（T.7 零改动承诺验证） |

## T6. 断线/恢复/异常（E 矩阵 Phase 2 版）

| # | 用例 | 通过标准 |
|---|---|---|
| T6.1 | agent 重启 × docker 长任务 | pull 大镜像中 `systemctl restart vesper-agent` → 重连 reconcile：task 终态正确（journal 补/收割——**依赖 #12 sweeper**：无 deadline 场景 24h knob 测试值调短验证） |
| T6.2 | agent 重启 × 终端 | T4.10 变体：start 而非 stop——重连后**旧会话不复活**（DP-1：新租约新会话），新会话正常 |
| T6.3 | central 重启 × docker task | 执行中 task：agent 结果回传重试（metrics/task batch retry——E4 机制）+ 重启后 task 终态收敛 |
| T6.4 | netcut × compose up | up 执行中 iptables DROP 8443 12s → 全吸收（E4 Phase 1 结论回归）；40s 窗 → stream error + backoff + 重连后 compose 状态收敛 |
| T6.5 | #11 回归 | audit ship 失败（PG stop 窗口）→ failed_seqs 回拨重发 → JSONL 与 audit_logs 行数守恒（dedup 吸收） |
| T6.6 | #12 回归 | 无 deadline running 僵尸拨龄 → sweep expired `swept_stale`（E2 i=20 场景） |
| T6.7 | #13 回归 | 单 gen 目录灌满 → rotate+truncate 兜底放行 + trunc-1 审计对 |
| T6.8 | #14 回归 | F3 有界浓缩：truncate 活跃时 snapshot gens_on_disk 下降 + tier<75 warn 日志 |

## T7. 回归（Phase 1 不碎）

| # | 用例 | 通过标准 |
|---|---|---|
| T7.1 | Phase 1 安全矩阵抽检 | C2 peerprobe 全 16 格 + C3 socket 权限 + C4 enroll/revoke 快跑——**32 个 docker/compose op 注册后 rootd 装配不破坏既有 op 路径** |
| T7.2 | CI 全绿 | 四流水线（proto buf breaking 全 additive / frontend / e2e / backend lint+test）|
| T7.3 | E2E Playwright | Phase 1 旅程不碎 + docker/compose/terminal 新旅程各一条（T7 e2e 层） |

## T8. 同机 vs 跨主机能力边界（§6 明题）

**单台 VPS 能证明的**：

- op 逻辑与参数校验全链（validator rootd 权威性可用 peerprobe 直打证明）；
- **权限边界**：docker 组隔离、socket 打开者唯一、SO_PEERCRED、特权码门——全是**节点本地属性**，同机即完整证明；
- 审计链完整性（correlation_id 全链同机闭合）；
- 故障恢复语义（netcut/restart/kill 都是本机操作——E4 已证明同机 iptables 分区有效）；
- Terminal 五路关闭 + PTY 清理（全部节点本地 + Central 状态机）；
- 容量/并发（F 矩阵机制同机已验证，Phase 2 无新增面）。

**同机证明不了 / 需要第二台（或替代证据）**：

| 项 | 缺口 | 替代/后续 |
|---|---|---|
| 真 WAN 延迟下的终端交互体验 | 同机 RTT < 1ms，帧批量阈值（16KB/50ms）在真实 RTT 下的行为未验证 | 🔲 第二节点后复测 T4.14；P2 记录阈值推导依据 |
| 多 agent fan-out（同 server 多 agent 路由） | 只有一个 agent（marker #1 同族） | 🔲 跨主机批 |
| 资源竞争画像 | 1C 同驻 = 全竞争（docker+PG+central）——**这是过度竞争不是真实拓扑**（生产 docker 与面板分机） | 🔶 记录为「竞争上限观测」：峰值数字标注同驻条件，不当生产基线 |
| dockerd 与 agent 分机部署 | compose/terminal 的 rootd 与 dockerd 同机是 P2 形态；分机形态（agent 机无 dockerd）未测 | 🔲 P2.5 部署形态批 |
| 终端规模（50+ 并发会话） | per-server 20 上限只测到 6 | 🔶 逻辑推演 + 单元级并发测试补 |

**报告标注纪律**：每条结论 ✅/🔶/🔲 三态 + 证据文件路径（`.ops/evidence/p2/` 命名沿用 Phase 1）。

## T9. 验收产物

- `docs/P2_ACCEPTANCE_REPORT.md`（矩阵 + 证据索引 + 三态判定，Phase 1 报告同款结构）；
- `.ops/evidence/p2/` raw captures（T1-T6 逐用例）；
- `PHASE2_IMPLEMENTATION_PLAN.md` §6 验收门勾选；
- roadmap §9 完结段 + markers 更新（#8 闭合、新 marker：down orphans knob / TaskChunk 流式契约 / reconcile 收割增强 / 终端规模压测）。

## T10. 执行顺序与依赖

```text
T0 整备 → T1（docker ops）→ T2（权限边界，与 T1 同批采样）
        → T3（compose，依赖 T1 的 execx/safepath）
        → T4（terminal，独立可并行——但 rootd 装配同进程，串行更稳）
        → T5（审计横切，T1-T4 数据上跑查询）
        → T6（故障矩阵，依赖 #11-14 修复已合入 = M2.0 前置）
        → T7（回归收尾）
```

T6.5-T6.8 是 M2.0 quick-win 批的实弹验证——**quick-win 必须先于 T6 合入**（IMPLEMENTATION_PLAN §3 顺序依据）。