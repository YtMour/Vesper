# ADR-0011 — Agent 权限架构：低权限主进程 + Privileged Helper 双进程

- **状态**：Accepted（**R1 修订 + DP-2 决议 + 审计容量修正**：双进程 + 混合持久化（Intent/Result）+ Emergency Audit Reserve + 原子准入，2026-12-22，owner 签署 2026-12-22（CHARTER））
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
2. **≥75%（384MB）**：高优先级告警——心跳携带 `rootd_audit_bytes`/`audit_disk_pct`，Central 提升安全告警（关键事件 `audit.capacity_warning` 走预留）。
3. **≥90%（460MB）**：**破坏性 op fail-closed**——新 destructive 调用经**原子容量准入**（下下节），Intent 持久化前余量不足 → 拒绝 `audit-capacity-exhausted`（read/write root op 继续，接受断电窗口）。
4. **磁盘满（节点级）**：Intent fsync 失败 → fail-closed 拒绝（同上）；普通 op 审计写失败 → 丢行 + 计数器进心跳，**审计写失败永不阻断 op 执行**（可观测性见下）。
5. **100%（512MB）最后手段**：**Emergency Audit Reserve + 崩溃可恢复截断流程**（下节）——先删最老 gen 再写 truncated 事件会撞上"盘已满写不进"的逻辑洞，预留空间专治此事；30 天兜底只删低于游标的 gen。
6. **恢复流程**：Central 恢复 → agent 从游标续读 → RootdAuditBatch 回放（source_event_id 去重）→ ack 推进游标 → janitor 删低于新游标的 gen → `truncated`/丢失报告一并转发。
7. **诚实边界**：保证的是"未确认记录在容量内保留 + 耗尽升级告警/fail-closed/显式截断"——**有限容量下不宣称无限期零丢失**。

#### Emergency Audit Reserve（紧急审计预留）

- **双档容量**：正常审计 512MB（不变）+ **专用预留 1MB**（初始值；`rootd.audit.reserve_bytes`，默认 1048576）。
- **专用用途**：仅关键事件——`audit.truncated`、`audit.capacity_warning`、`audit.recovered`、`audit.reserve_exhausted`；**普通审计记录（op 记录/Intent/Result）不得占用预留**——写入器分离强制：关键事件走独立 writer，fd 绑定预留区。
- **创建与权限**：rootd 启动时创建 `<audit_dir>/.reserve/`（0700 root）+ `.reserve/events.jsonl`（0600 root:vesper-agent，同主审计组读纪律）+ `.reserve/cursor`（预留消费水位）；O_CREAT|O_EXCL 创建，ftruncate 封顶预留配额——**配额由 writer 强制**（不依赖文件系统 quota）。
- **fsync**：预留只有 1MB，**关键事件每写必 fsync**（无周期批次）。
- **预留耗尽**：关键事件写失败/超配额 → 进入故障态 **`audit_reserve_exhausted`**：① 新关键事件丢弃，计数器 `audit_reserve_dropped_total` 尽力写主审计故障标记 ② 心跳上报 `audit_reserve_bytes` 水位 ③ Central 告警 ④ agent 转发预留事件后水位前进、状态恢复（发 `audit.recovered`）。
- **损坏恢复**：预留文件损坏同主审计纪律——只读完整行、跳行 + 计数器；rootd 重启校验 `.reserve/cursor` 与文件大小，cursor > size → 归零重读（关键事件按 event_id 幂等，可重放）。

#### 截断流程（崩溃可恢复，六步）

100% + agent 永久失联时删除最老 gen 腾容量，全程走预留：

1. 写**截断 Intent** 入 `.reserve/events.jsonl`（op_id=`trunc-<gen>`、gen、reason=capacity、ts）；
2. **fsync** 截断 Intent；
3. **执行 generation 删除**（unlink 最老 gen + 更新 gen 水位文件；unlink 已删 gen = no-op，幂等）；
4. 写**截断 Result**（outcome ∈ {success, failed} + freed bytes）；
5. **fsync** Result；
6. 经 RootdAuditBatch 转发（预留事件走同一通道，`channel=reserve` 字段区分）→ Central 产生告警。

**崩溃恢复**：rootd/agent 重启扫 `.reserve/events.jsonl` 中无 Result 的截断 Intent → 补 `Result{outcome: unknown}`（与破坏性 op Intent/Result 同语义，**不推断**）；删除步骤幂等故重入安全。**禁止静默删除未确认审计记录**——每次删除必有预留上的 Intent/Result 配对；预留本身损坏不可证时，`audit_truncated_generations_total` 计数器 + 心跳水位作对账依据。

#### 并发容量准入（破坏性 op 原子准入）

防多个并发 Intent 联合绕过 90% 阈值：

- **单一准入点**：rootd 进程内**准入锁**（mutex + 原子计数器）守护"余量检查 → Intent 预留 → 写入 → fsync"全程；容量核算**按预留制**：准入时预留 `estimate_bytes`（op 声明上限或默认 4KB），写完成/失败即释放——并发 Intent 按预留累加，阈值按 **reserved + written** 判定而非当前磁盘占用。
- **Intent 先行**：准入失败（reserved + written ≥ 90% 阈值，或 Intent 写/fsync 失败）→ **执行前拒绝** `audit-capacity-exhausted`；准入成功但写失败 → 释放预留 + 拒绝（op 不执行）。
- **配置只能提高**：`rootd.yml ops.risk_override` 只允许 write→destructive（提高）；destructive→write / write→read（降低）启动即拒 + 审计——准入点强制同一规则。

#### 风险分类语义

- **destructive 定义**：**需要 Intent + Result 两阶段持久化审计的高风险操作**——按**审计形态**分类，不按操作形态；不局限于删除类（含覆盖/kill/force/mask 类）。
- **PTY spawn（terminal.open）留在高风险集合**：其风险不是"删除"而是**特权 Shell 创建**——root pty 是交互式执行面，Intent/Result 记录"谁在何时开了哪个 root shell"，是终端审计链（ADR-0005）的落盘锚点。

#### 可观测性指标（普通审计丢失）

原则不变：普通 op 审计写失败**不阻断** op；但丢失必须可观测：

| 指标 | 语义 |
|---|---|
| `audit_write_failures_total` | 普通审计行写入失败累计（短写/ENOSPC 等） |
| `audit_dropped_events_total` | 丢弃事件累计（丢行 + 预留关键事件丢弃） |
| `audit_capacity_bytes` | 审计目录当前占用（心跳上报 Central） |
| `audit_truncated_generations_total` | 截断流程删除 gen 累计 |

- **重启行为**：计数器为**进程内累计，rootd 重启归零**（对账依据 = 心跳水位 + 游标，不是计数器）；`audit_capacity_bytes` 与游标重启后随心跳恢复上报。
- **恢复后报告**：Central 恢复后 agent 先发 **`audit_loss_report`**（RootdAuditBatch 专用信封）：{lost_from_seq, lost_to_seq, lost_count, time_range [first_ts, last_ts], truncated_gens[]} → Central 落审计事件 + 告警。丢失数量 = **游标差值法**（转发游标缺口）× `audit_dropped_events_total`（同进程生命周期内）交叉验证。

### 权限与损坏处理

- 目录 `/var/log/vesper/rootd/` **0750 root:vesper-agent**；文件 **0640 root:vesper-agent**——rootd（root）写，agent（vesper-agent 组成员）只读；agent 被攻陷改不了历史审计。
- 损坏：JSON 解析失败 = 跳行 + 计数器（`audit_parse_errors` 进心跳）；半行/截断按上节；损坏文件保留供取证（同 DATABASE_DESIGN §8.4 纪律：corrupt 保留 7 天）。

### DP-2 归档：原多方案对比（已被上方决议取代）

| 项 | 方案 | 结果 |
|---|---|---|
| fsync | a：行 flush + 5s 周期 + 轮转/关闭同步 / b：每事件 fsync | **a** |
| 破坏性 op | 单条后置 / 两段式 Intent+Result | **两段式**（owner 选现场保留） |