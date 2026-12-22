# ADR-0011 — Agent 权限架构：低权限主进程 + Privileged Helper 双进程

- **状态**：Proposed（**R1 修订 + DP-2 决议**：双进程 + 审计管道混合持久化（Intent/Result）+ 容量保护，2026-12-22，待最终签署）
- **日期**：2026-12-22
- **相关**：ARCHITECTURE.md §2.3、SECURITY_DESIGN.md §1/§2/§14、TECH_STACK.md §2/§5、REFERENCE_ANALYSIS.md §I.4/Part V

## 背景

R0 原案：Agent 以 root 单进程运行，靠 typed op 注册表 + 风险分级 + 审计纪律收敛风险，mini-panel 式 root helper 拆分留作 Phase 5 可选。R1 评审推翻：**不直接以 root 单进程作为最终架构**——主进程尽量低权限，独立 Privileged Helper 负责必须 root 的操作，两者经 Unix Domain Socket 通信，SO_PEERCRED 验证调用者，Helper 只允许固定 typed operations，禁止通用 shell，高风险操作加参数验证与审计。蓝本是 mini-panel 的 `mpn web`（非 root）/`mpn root`（root）双进程模型（`internal/ctl/transport.go`：SO_PEERCRED uid 白名单、变更串行、stdin 传密、root 侧审计钩子）。

## 决策

1. **进程拓扑**：同一二进制 `vesper-agent` 双模式——`serve`（主进程，用户 `vesper-agent` 系统账户）+ `root-serve`（Helper，root）；两个 systemd unit（`vesper-agent.service` / `vesper-root.service`），安装器一次放置二进制并创建低权用户。
2. **通道**：UDS `/run/vesper/root.sock`（目录 0755，socket 0660 root:vesper-agent），承载 **gRPC-over-UDS**，复用 buf 生成的同一套 op 参数 message（`PrivilegedService.Invoke` / `InvokeStream`）。socket 归属：目录由 systemd `RuntimeDirectory=vesper` 创建，rootd 启动时建 socket 并 chmod 0660 root:vesper-agent。
3. **身份**：Helper 每连接取 **SO_PEERCRED**（`x/sys/ucred`，内核保证不可伪造），uid 必须命中 `/etc/vesper/rootd.yml`（0600 root）白名单（默认仅 vesper-agent uid）；无 token 无 TLS——文件权限 + 内核身份即认证。
4. **固定 typed op 清单**：注册表每 op 声明 `privilege: agent | root`；**Helper 只认自己清单内的 op**；主进程被完全攻陷时，攻击者能力边界 = Helper 清单 + 每 op 参数 schema。**无通用 shell 接口**（execx argv 纪律两侧通用）。
5. **二次校验**：Helper 侧独立重跑参数 domain 校验（不信任主进程），mini-panel "every value is checked again" 纪律。
6. **高风险加验证与审计**：destructive 级 op 在 Helper 侧过 jail 重判/正则白名单/锁键串行；Helper 写 **rootd 本地 append-only 审计**（`/var/log/vesper/rootd/audit-*.jsonl`，0600 root 属主——不写 agent 的 vesper.db，保单写者纪律），agent tail + offset 游标转发 Central；root 面留痕不依赖主进程诚实（取证兜底 = 磁盘 root 属主文件；rootd 直推留 Phase 5）。
7. **并发模型**：变更类 op 按锁键串行（mini-panel Server.mu 同理）；`InvokeStream`（进度/终端字节）独立并发通道，per-session 上限。
8. **Docker 不进组**：vesper-agent 用户不进 docker 组（进组 = root 等价）；docker/compose op 全标 root 经 Helper。
9. **故障域**：rootd 挂 → root op 快速失败 `helper-unavailable`（退避静默），非特权功能照常；心跳上报 Helper 健康与版本一致性。rootd 重启 → 终端会话 stream EOF → agent 逐会话关闭（shell_exit + helper_restarted 审计标记）；**rootd 启动清扫孤儿 pty**（pid 记录，ADR-0005 §9）。

**复杂度评估**：UDS gRPC server/client + peer cred + 白名单 + 串行化 + root 审计 ≈ **800–1200 LOC**；op 实现只写一份（注册表路由），逐 op 边际成本 ≈ 0；Phase 1 增量 **+1–1.5 周**；热点在终端流式双通道、双进程故障语义、测试矩阵（peer 伪造/序列化竞争）、双 unit 安装编排。

## 理由

- **最小权限的实质**：主进程是攻陷概率最高面（解析最多外部输入：gRPC 帧、任务参数、指标、文件流），root 单进程把它的最坏后果放大到全网 root；分权后主进程被攻陷 = 普通用户 + Helper 清单边界。
- **SO_PEERCRED 是内核担保**：比 token/文件指纹强一个量级（1Panel Proxy-Id 文件可被改，mini-panel uid 不可伪造）。
- **Helper 代码面极薄**：与主进程共享 ops 包，只加"验 peer/校验/执行/审计"四件事——不是新攻击面类别，是受控入口。
- **注册表 review 升级为安全卡点**：新 root op = 新攻击面，七要素（名称/参数 schema/风险级/特权级/锁键/回滚/审计模板）+ Helper 校验测试缺一不可——制度有了物理载体。
- 参考项目已验证：mini-panel 双进程跑在真实 VPS 生态上（SO_PEERCRED/串行/stdin 传密全在生产）。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| root 单进程 + 注册表纪律（R0 原案） | 可行但 root 常驻面大、docker.sock 天然可达、审计依赖主进程诚实；R1 评审判定分权收益 > +1.5 周成本 |
| net/rpc + JSON over UDS（mini-panel 原形态） | 手搓信封/超时/流式；gRPC-over-UDS 复用契约零新序列化 |
| 每 op sudo 提权（sudoers 白名单命令） | sudoers 粒度 = 命令行前缀，参数注入面大；审计散在 sudo log |
| Helper 独立二进制/独立代码库 | 代码漂移风险；同二进制双模式保证原子升级与共享 ops |
| vesper-agent 进 docker 组 | 进组即 root 等价，分权作废 |
| Capability 拆分（CAP_DAC_OVERRIDE 等细粒度） | Phase 1 就拆会拖慢基座；留 Phase 5 精细化（rootd 仍全 root 起步） |

## 影响

- **注册表**：`privilege` 列成为 op 元数据必填；root op 需 Helper 校验测试（七要素 +1）。
- **代码**：agent internal 新增 `rootd/`、`helper/`；executor 透明代理。
- **部署**：installer 创建 vesper-agent 用户 + `/run/vesper/` + 双 unit + rootd.yml；升级双 unit 编排（先 rootd 后 agent，SECURITY §12.8）。
- **测试**：伪 uid peer 测试进集成矩阵；helper-unavailable 降级测试；root op 迁移逐域回归。
- **安全文档**：SECURITY §1 重写、§2 docker 策略、§13/§14 更新。

## 实施阶段

- **Phase 1**：双进程骨架（UDS gRPC、SO_PEERCRED 白名单、二次校验、串行化、root 审计、systemd×2、安装器建用户）+ `helper.ping` + 测试 canary op；业务 ops 全非特权，验证代理链路。
- **Phase 2**：docker/compose/systemd/pty(终端)/jail 外文件写迁入 Helper。
- **Phase 3**：nginx/site/ssl/git/db 特权 op 迁入。
- **Phase 4**：backup/restore（受保护目录、S3 凭据注入）。
- **Phase 5**：可选精细化——AmbientCapabilities 拆权、secret side-channel、per-class socket、资源限额、rootd fuzz。

---

## 规格补充：rootd 审计管道（Owner 签署准备，2026-12-22）

### 记录格式与唯一事件 ID

每行一个 JSON 事件：`{event_id (uuid v7), gen, seq, ts, op, peer_uid, session_id?, params_redacted, argv_digest, duration_ms, result, error?}`。`event_id` 全局唯一 = **去重主键**；`(gen, seq)` 单调递增 = **位点坐标**（gen = 文件代际，seq = 文件内序号）。

### 持久化时机（DP-2 决议：混合）

- **普通 op**：执行**完成后**写一条（结果已知）；流式 op（terminal/进度流）在 stream 关闭时写（带字节数/时长）。写 = append + 行级 flush + **每 5 秒周期 fsync** + 轮转与正常关闭时 fsync。
- **高风险破坏性 op（Intent/Result 两段式）**：
  1. **Intent** 在执行前写入（op_id、op、peer_uid、params_redacted、ts）——**执行前必须完成 fsync 持久化**（持久化闸门：Intent 落不了盘 → 拒绝执行，fail-closed）；
  2. **Result** 在执行完成后写入：`outcome ∈ {success, failed, unknown}`；
  3. **rootd 重启清扫**：扫当前 gen 内无 result 的 intent → 逐条补 `result{outcome: unknown}`；**unknown 不推断为成功或失败**（终态，由 Central/人工对账裁决）。
- 崩溃窗口（执行完 → Result 落盘前）：Intent 已在盘，重启清扫标 unknown；agent journal + Central 任务审计做任务级兜底。
- **断电边界（明写，不宣称绝对零丢失）**：fsync 周期性的，断电可能丢最近 ≤5s 已 flush 未 fsync 的普通 op 记录；Intent/Result 不受影响（执行前已 fsync）。**不宣称绝对零丢失。**

### Agent 读取位点与 Central 确认

- Agent tailer 按行读（只认 `\n` 结尾的完整行），游标 = `(gen, seq)`，持久化在 **vesper.db meta**（`rootd_audit_cursor`）。
- 转发：控制流新增 `RootdAuditBatch`（≤500 条/批）上行；Central 回 ack（批内最大 seq）；**agent 收到 ack 才推进游标**——at-least-once 转发。
- Central 去重：`audit_logs.source_event_id` 唯一索引（source=agent_rootd 部分索引），重复批静默吞掉。

### 重启与断点恢复

- **rootd 重启**：续写当前 gen（跨天/超限时开新 gen）；终端会话语义不变（决策 9：stream EOF → shell_exit + helper_restarted）。
- **rootd 崩溃留下半行**：tailer 只读完整行，半行等下一次 flush，轮转后忽略；游标 offset > 文件大小（文件被截断/轮转）→ 从该 gen 头部重读，重复由 Central 去重吸收。
- **agent 重启**：游标在 vesper.db，恢复即续读。
- **Central 长时间不可用**：rootd 只写本地文件、**永不阻塞等 Central**；agent 游标停推进、文件随轮转增长；恢复后按游标回放——本地审计一条不丢。

### 轮转与磁盘限额

- 轮转：单文件 32MB 或跨天（先到先转）；gen 命名 `audit-<n>.jsonl`。
- **删除门控**：心跳携带 agent 的 `(gen, seq)` 游标；janitor 只删**严格低于游标 gen** 的旧文件——Central 不可用 → 游标停 → 不删 → 本地审计不丢。
- 硬顶与告警：75% 告警 / 90% 破坏性 op fail-closed / 100% 显式截断——完整分级见下节「容量保护」。

### DP-2 决议：混合持久化（owner 确认 2026-12-22）

- 普通 op = 方案 a（行 flush + 5s 周期 fsync + 轮转/关闭同步）；破坏性 op = **两段式 Intent + Result**（推翻"单条后置"倾向——owner 选现场保留形态）。
- 断电边界明写进规格：可能丢最近 ≤5s 普通记录，不宣称绝对零丢失。

**高风险 op 清单与分类机制**（调用方不得降级）：

- 风险级在 op 注册表七要素中声明：`risk ∈ {read, write, destructive}`；**destructive 集合由注册表包维护**（单一真相源，代码常量 + 启动自检），不在运行期配置。
- `rootd.yml` `ops.risk_override` 只允许**收紧**（write→destructive，如加 require_reauth/deny），**永不放宽**（destructive→write 启动即拒 + 审计）。
- CI 卡点：新 destructive op 无 Intent/Result 配对 → `registry_lint` 测试失败；destructive 集合变更需 PR review。
- Intent/Result 覆盖清单（Phase 2 迁移基线）：docker.container.remove、docker.volume.remove、compose.project.down、file.{write,delete,chmod,chown}（jail 外）、systemd.{disable,mask}、nginx.site.remove、ssl.revoke、git.deploy（force）、db.{drop,recreate}、backup.restore、pty spawn（terminal.open）。

### 容量保护（Rootd Audit Capacity Protection）

冲突源：Central 长期不可用的未确认保留 × 512MB 硬顶 × 30 天兜底。裁决（优先级低 → 高）：

1. **删除门控不变**：janitor 只删严格低于 agent 游标的 gen；**未确认 gen 永不静默删除**。
2. **≥75%（384MB）**：高优先级告警——心跳携带 `rootd_audit_bytes`/`audit_disk_pct`，Central 提升安全告警。
3. **≥90%（460MB）**：**破坏性 op fail-closed**——新 destructive 调用在 Intent 持久化前检查余量，不足 → 拒绝 `audit-capacity-exhausted`（read/write root op 继续，接受断电窗口）。
4. **磁盘满（节点级）**：Intent fsync 失败 → fail-closed 拒绝（同上）；普通 op 审计写失败 → 丢行 + `audit_write_errors` 计数器进心跳，**审计写失败永不阻断 op 执行**。
5. **100%（512MB）最后手段**：agent 永久失联 + 容量仍在涨 → 删最老 gen，但**必须写 `truncated` 标记事件** + Central 告警（显式截断，**非静默删除**）；30 天兜底只删低于游标的 gen。
6. **恢复流程**：Central 恢复 → agent 从游标续读 → RootdAuditBatch 回放（source_event_id 去重）→ ack 推进游标 → janitor 删低于新游标的 gen → `truncated` 标记一并转发。
7. **诚实边界**：保证的是"未确认记录在容量内保留 + 耗尽升级告警/fail-closed/显式截断"——**有限容量下不宣称无限期零丢失**。

### 权限与损坏处理

- 目录 `/var/log/vesper/rootd/` **0750 root:vesper-agent**；文件 **0640 root:vesper-agent**——rootd（root）写，agent（vesper-agent 组成员）只读；agent 被攻陷改不了历史审计。
- 损坏：JSON 解析失败 = 跳行 + 计数器（`audit_parse_errors` 进心跳）；半行/截断按上节；损坏文件保留供取证（同 DATABASE_DESIGN §8.4 纪律：corrupt 保留 7 天）。

### DP-2 归档：原多方案对比（已被上方决议取代）

| 项 | 方案 | 结果 |
|---|---|---|
| fsync | a：行 flush + 5s 周期 + 轮转/关闭同步 / b：每事件 fsync | **a** |
| 破坏性 op | 单条后置 / 两段式 Intent+Result | **两段式**（owner 选现场保留） |