# PHASE0-CONSISTENCY-REVIEW — Vesper Phase 0 最终架构一致性审查

> 审查日期：2026-12-22。范围：`docs/architecture/` 9 份文档 + README + AGENTS + `docs/decisions/` ADR-0001..0015 + 目录骨架。
> 约束：不改已确认决策；不引入新栈；不抄 GPL；不预支 Phase 1 业务；**不自行把 Proposed 标 Accepted**；需要改决策的发现 → 列理由+建议，等 owner 确认。
> 方法：逐文档全文重读 + 跨文档 grep 交叉（五路关闭/六要素/28.8万/50 万行/status 枚举/SAN 格式/任务状态/三库边界/docker 组/终端端点/TaskAck）。

---

## 1. 分维度审查结论

### 1.1 D11 — 低权限主进程 + Privileged Helper

| 检查项 | 结论 | 修复位置 |
|---|---|---|
| 主进程无多余 root | ✅（修复后）agent 用户 nologin 系统账户；只持 /proc 读、jail 读、非特权 ops；不进 docker 组。**但** ARCHITECTURE §1 全景图与 §8 部署表仍写 "vesper-agent (systemd, root)" 单进程——与 §2.3 自相矛盾 | C-3 已修 |
| Helper 无通用 shell/exec 接口 | ✅ 固定 typed op 清单 + `privilege: agent\|root` 过滤 + execx argv 纪律（禁 `sh -c`，CI lint）+ 三个具名执行入口（cron/deploy/terminal）全部审计 | 无缺口 |
| UDS + SO_PEERCRED + socket 权限 + 客户端身份 = 完整边界 | ⚠️→✅ 链路本身完整（0755 目录 / 0660 root:vesper-agent / 内核 peer cred / uid 白名单 / 无 token 无 TLS），**但 socket 由谁创建、谁 chmod 没有写**——实施者可能靠安装器脚本或手工，边界断在启动时序 | C-2/M-6 已修（systemd `RuntimeDirectory=vesper` + rootd 启动建 socket 并 chmod） |
| Docker socket 处理显式 | ⚠️→✅ 原则已定（agent 用户不进 docker 组、socket 默认 root:docker 0660 不加宽、privileged 参数策略），**但 SECURITY §2 正文仍写 "Docker/Compose op 全部走 Agent 进程内的 SDK/CLI 调用"**——安全文档自己的 §2 与 §1/ADR-0011/TECH_STACK 打架 | H-2 已修（rootd 进程内调用，主进程只转发帧） |
| Helper ops 参数校验/风险分级/审计 | ⚠️→✅ 二次校验 + destructive 加验 + root 侧审计齐备，**但**：① 审计存储没写（"随任务回流 Central" 与 "不依赖主进程诚实" 矛盾——若经主进程转发，诚实性恰是弱点）② 六要素/七要素口径不一（AGENTS 七要素，SECURITY §1/§7 与 ADR-0011 六要素）③ rootd 重启的 pty 孤儿没人收 | M-1/M-2/H-7 已修（rootd 本地 JSONL + agent tail 转发 + offset；七要素统一；孤儿清扫） |

**D11 判定**：决策成立、论证完整；修掉 1 处 Critical 图文矛盾（§1/§8）+ 1 处 High 安全文档自相矛盾（§2）+ 3 处规格补全（socket 归属/审计存储/孤儿回收）。无决策变更。

### 1.2 D6 — 监控分阶段

| 检查项 | 结论 | 修复位置 |
|---|---|---|
| 28.8 万行/天的算法基础 | ⚠️→✅ 原文只给结论不给口径。现明确：**每节点单序列**口径 = 100 × 2880 轮/天（30s）× 1 序列 | H-5 已修（ARCHITECTURE §7.1 + ADR-0006） |
| 采集批次 vs DB 行 vs 指标点 | ⚠️→✅ 现明确定义：1 指标点 = 1 (metric × labels × ts) 三元组 = 1 DB 行；1 采集批次 = ≤5000 指标点的 wire 信封 | H-5 已修 |
| 100 台 × 10s × 20 指标容量账 | ✅ 新增完整账：17.28 万行/天/台 → **1728 万行/天**（≈200 行/s 均值）；批次 ≈1.7/s（120 samples/批 ≪ 5000）；存储 2.6–4.3 GB/天、48h raw 5–9 GB；agent 缓冲 17.3 万行 ≪ 50 万上限（2.9× 余量）；成本大头是 labels_hash 唯一索引 → 落进 >50 节点优化触发线 | H-5 已修 |
| P1 不预支 rollup/优化 | ✅ P1 = 协议 + 缓冲 + 批量接收 + raw 日分区 + 48h 清理；rollup 5m P2、1h/p95/容器级 P4。**矛盾**：MODULE_DESIGN M12 标题写 "Phase 2 基础"（P1 已含协议+入库）；DATABASE_DESIGN §6 rollup 表无阶段标注；缓冲限额三处写法不一（24h/50万 vs 50万/256MB） | M-3/M-4/H-6 已修 |

**D6 判定**：决策成立；补口径 + 场景账 + 三处限额统一 + M12 阶段标注。无决策变更。

### 1.3 D5 — 终端独立会话模型

| 检查项 | 结论 | 修复位置 |
|---|---|---|
| 终端不在任务 Retry 管线 | ✅ `terminal.open` = root 流式 op 不进状态机；M11 卡片、SECURITY §6.7、ARCHITECTURE §3.4 一致。**缺口**：MODULE_DESIGN 依赖规则 1 写 "所有业务模块经统一任务管线"，无终端例外 | M-5 已修 |
| 五路关闭完整 | ⚠️→✅ 原 "五路" 标签下挂 6 项枚举（ARCHITECTURE/ADR-0005/M11），SECURITY §6.7 又漏 shell_exit。现统一五路分组：① 客户端主动(user) ② 超时(idle/max_age) ③ shell 退出(shell_exit) ④ admin_killed ⑤ agent_offline；denied = 会话前拒绝审计态 | H-3 已修（4 处文档 + ADR-0005） |
| 租约续期/断开恢复 | ⚠️→✅ 原文未写。现明确：租约 = 一次性引导凭证，**无续期**（设计选择，非遗漏）；握手后权威归 session 记录；WS 重连 = 新租约新会话；控制流断开 → stream EOF → agent_offline 关会话；无接管 | H-4 已修（ARCHITECTURE §3.4 + ADR-0005 §8） |
| PTY 清理 | ⚠️→✅ 原文完全没写。现补：session→pty/pid 映射 + `/run/vesper/rootd-sessions/` pid 记录；关闭触发 → SIGHUP → 10s → SIGKILL；rootd 关机发 EOF、**启动清扫孤儿**；rootd 重启 → 会话 EOF 关闭 + helper_restarted 审计标记（无 schema 变化） | H-7 已修 |
| 审计逻辑一致 | ✅ 租约签发/握手拒绝/开启/关闭/kill 全审 + correlation_id 串联 + 字节计数；**小缺口**：terminal_leases 表无 correlation_id | L-2 已修 |
| 标识符一致（DB/API/WS/Agent/Helper） | ✅ session_id (uuid v7) 贯穿 lease 响应 → WS query → TerminalOpen → terminal_sessions 行 → Helper pty 映射；close_reason 枚举 7 值（6 关闭 + denied）DB/文档一致 | 无缺口 |

**D5 判定**：决策成立；补租约语义 + PTY 生命周期两大空白 + 五路分组统一。无决策变更。

### 1.4 D15 — Backup Storage Provider

| 检查项 | 结论 | 修复位置 |
|---|---|---|
| 接口与业务分离 | ✅ Provider 5 动词 + Capabilities；接口 P1 / Local P2 / S3+业务 P4；M14、ROADMAP、TECH_STACK 一致 | 无缺口 |
| Local/S3 职责一致 | ⚠️→✅ LocalStorage（jail + tmp+rename 原子写）与 S3Compatible（endpoint/path-style/凭据走 credentials）定义一致。**缺口**：两侧（Central/节点）各跑什么实现没写死——"节点侧同接口经 Helper" 一句含糊 | M-7 已修（拓扑：S3+Central 自备份在 Central；节点本地 = Helper LocalStorage；节点远端 = Central 中转，凭据单点） |
| 大文件/分块/完整性 | ✅ 流式 Put + provider 内部 multipart（Capabilities）+ MANIFEST SHA256+签名 + range-get 恢复；流控引用 ADR-0004 同款机制 | 无缺口（ADR-0015 §3 补写明） |
| 不预支备份业务 | ✅ P1 只有接口类型；backup_jobs/backup_sets/backup_objects 与恢复向导全在 P4 | 无缺口 |

**D15 判定**：决策成立；补拓扑一句 + 大文件一句。无决策变更。

### 1.5 全局交叉核对

| 核对面 | 结论 | 修复 |
|---|---|---|
| Central/Agent/Helper 边界 | ⚠️ §1 全景图 + §8 部署表残留 root 单进程（C-3）；§2.1/DIRECTORY storage 行措辞旧（L-6）；SECURITY §6.4 "pty 以 agent 运行用户起壳" 旧措辞（H-8） | 全修 |
| API / Protobuf / DB 字段 / 任务状态 | ⚠️ 四处打架：① proto 草图 AgentMessage **没有 TaskAck**（§10.3 必应答无消息载体）② §6.1 状态机缺 rejected/expired ③ tasks.status 缺 expired（SECURITY §9 TTL 已定义）④ SAN URI `spiffe://vesper/...`（ARCH §3.1）vs `vesper://agent/...`（SECURITY/ADR-0002） | H-1/H-9/M-8 全修；SAN 以 ADR-0002 为准 |
| 证书生命周期 + agent 重连 | ⚠️ agent_certificates.status 枚举 `issued/revoked/expired` 缺 **rotated/superseded**（SECURITY §4.4 与 ADR-0002 都在用） | M-9 已修；重连三件套（HelloAck/重放清单/journal 差集）各文档一致 ✅ |
| 终端会话生命周期 | 见 §1.3 | 全修 |
| 监控模型 + 存储预算 | 见 §1.2 | 全修 |
| 任务幂等/恢复/去重 | ✅ 幂等键两端唯一 + 先写 journal 再执行 + idempotent=false 拒绝重放 + reconcile 以 agent journal 为准——SECURITY §8/§10 与 ARCHITECTURE §6.2/§10.3 一致；补 TaskAck 载体后闭环 | H-1 已修 |
| Phase 1/2/4 功能归属 | ⚠️ M12 标题（M-3）、ROADMAP Phase 4 "rclone vs SDK Phase 4 决策" 与 ADR-0015 已定接口先行矛盾（M-10）、TECH_STACK D 标记未回链 ADR（L-7） | 全修 |

---

## 2. 发现清单（按严重度）

> 严重度定义：**Critical** = 文档与已确认决策直接矛盾（照做错会建错东西）；**High** = 核心语义/契约级不一致；**Medium** = 规格空白或跨文档口径不一；**Low** = 措辞/索引/陈旧标记。

| ID | 级别 | 文件 | 位置 | 问题 | 修复 |
|---|---|---|---|---|---|
| C-1 | Critical | DATABASE_DESIGN | §1 总览 vs §8 表清单 vs §8.1 | 三库边界**三种说法**：§1 把幂等唯一索引放 task.db、任务镜像放 vesper.db；§8 表清单 vesper.db 含 tasks_local、task.db 只两表；§8.1（R1 定稿）vesper.db=身份/配置/journal/幂等、task.db=任务状态/步骤/检查点 | §1 图与 §8 表清单统一到 §8.1/ADR-0003；task.db 展开为 task_records/task_steps/recovery_checkpoint/task_log_lines 四表 + journal 边界注 |
| C-2 | Critical | SECURITY_DESIGN | §2 Docker Socket | "Docker/Compose op 全部走 **Agent 进程内**的 SDK/CLI 调用" ——与 D11（docker op 全 root 经 Helper）、TECH_STACK §2、ROADMAP P2 验收直接矛盾 | §2 第 1/2 条重写：socket 只被 rootd 访问、op 标 privilege:root、主进程只转发帧、agent 用户不进 docker 组 |
| C-3 | Critical | ARCHITECTURE | §1 全景图 + §8 部署表 | 仍画/写 "vesper-agent (systemd, root)" 单进程，与 §2.3 双进程自相矛盾 | §1 图改双框（低权 agent + root Helper + UDS 通道）+ 数据流 3 补 root op 代理；§8 改双 unit（RuntimeDirectory/升级原子替换） |
| H-1 | High | ARCHITECTURE | §3.2 proto 草图 | AgentMessage oneof 无 TaskAck——§10.3 "DispatchTask 必应答" 没有消息载体 | 补 `TaskAck ack = 9`（accepted\|rejected+reason）+ Heartbeat 字段注 + 数据面 RPC 注（TerminalStream/FileTransfer）+ DispatchTask params 改 per-op proto message（ADR-0008） |
| H-2 | High | SECURITY_DESIGN | §6 第 4 条 | "Phase 2 pty 以 agent 运行用户（root）起壳" ——D11 前旧措辞 | 改 "pty 由 root Helper 派生（run_as 默认 root）" |
| H-3 | High | ARCHITECTURE / SECURITY / MODULE / ADR-0005 | §3.4 ⑤ / §6.7 / M11 / ADR §4 | "五路" 标签挂 6 项枚举；SECURITY 版漏 shell_exit；M11 版 idle/absolute 拆开凑数 | 统一五路分组（客户端主动/超时/shell 退出/admin kill/agent 离线）+ close_reason 映射 + denied 注 |
| H-4 | High | ARCHITECTURE / ADR-0005 | §3.4 / 决策 §8 | 租约续期语义、WS 重连、控制流断开会话行为全空白 | 新增 "租约语义与断开行为" 段 + ADR-0005 决策 8（无续期是设计选择） |
| H-5 | High | ARCHITECTURE / ADR-0006 | §7.1 预算锚点 / 理由 | 28.8 万行/天无口径、无 100×10s×20 场景账 | §7.1 新增 "预算口径与容量账"（口径定义 + 场景账 + 批次/存储/缓冲分解）；ADR-0006 理由补口径 |
| H-6 | High | ARCHITECTURE / DATABASE / SECURITY / ADR-0006 | §7.1-3 / §8 / §10 / ADR §3 | 缓冲限额三处写法：24h 或 50 万行 vs 50 万行或 256MB | 统一 "50 万行或 256MB 或 24h 先到先删" |
| H-7 | High | ARCHITECTURE / ADR-0005/0011 | §3.4 / §2.3 | PTY 清理与 rootd 重启孤儿回收完全没写 | §3.4 新增 "PTY 生命周期与清理" 段 + ADR-0005 决策 9 + ADR-0011 故障域补 rootd 重启语义 |
| H-8 | High | ARCHITECTURE | §6.1 状态机 | 缺 rejected（ack 拒绝/op 不存在/锁拒绝）与 expired（TTL）两态——SECURITY §9 与 tasks.status 已用 | 状态机重画 + TaskAck 注 + status 枚举全集声明 |
| H-9 | High | ARCHITECTURE | §3.1 | SAN URI `spiffe://vesper/agent/...` + 陈旧【决策点 D2】标记，与 ADR-0002/SECURITY 的 `vesper://agent/<agent_id>` 冲突 | 以 ADR-0002 为准统一；D2 标记删除 |
| M-1 | Medium | ARCHITECTURE / SECURITY / ADR-0011 | §2.3 审计条 / §1 残余 / 理由 | rootd 审计存储未定（"随任务回流" vs "不依赖主进程诚实" 自相矛盾）；六要素 vs AGENTS 七要素 | rootd 本地 JSONL（0600 root，不写 agent DB 保单写者）+ agent tail 转发 offset；七要素统一（3 处） |
| M-2 | Medium | ARCHITECTURE / SECURITY / ADR-0011 | §2.3 / §1.2 | socket 创建/chmod 归属未写 | systemd RuntimeDirectory + rootd 启动 chmod 0660 root:vesper-agent（3 处） |
| M-3 | Medium | MODULE_DESIGN | M12 标题 | "Phase 2 基础" 与 ADR-0006 P1 含协议+入库矛盾 | 标题改三阶段 + 卡片补分阶段条目（含容器级经 Helper docker.stats） |
| M-4 | Medium | DATABASE_DESIGN | §6 rollup | rollup 表无阶段标注 | 补 "P1 raw only / P2 5m / P4 1h+p95" |
| M-5 | Medium | MODULE_DESIGN | 依赖规则 1 | "所有业务模块经统一任务管线" 无终端例外 | 补唯一例外 M11 + 新增规则 7（root op 经 Helper 总则） |
| M-6 | Medium | ARCHITECTURE | §2.3 身份条 | rootd.yml 路径/权限未定义 | `/etc/vesper/rootd.yml`（0600 root）（ARCH + SECURITY + ADR-0011 三处） |
| M-7 | Medium | MODULE_DESIGN / ADR-0015 | M14 / 决策 1 | Local/S3 跑在哪侧没写死 | 拓扑注：S3+Central 自备份在 Central、节点本地经 Helper Local、节点远端 Central 中转 |
| M-8 | Medium | ARCHITECTURE | §4 REST 面 | 终端只有裸 WS，无 lease 签发与 session kill 端点 | 补 POST leases / WS?lease= / GET sessions / DELETE sessions/{id} |
| M-9 | Medium | DATABASE_DESIGN | §3 agent_certificates | status 枚举缺 rotated/superseded | 补全 5 态 + 语义注（ADR-0002） |
| M-10 | Medium | DEVELOPMENT_ROADMAP | Phase 4 依赖/风险 | "rclone vs SDK Phase 4 决策" 与 ADR-0015 已定接口先行矛盾 | 改 aws-sdk-go-v2 首选 + rclone = Phase 5+ 候选；风险条改 go-licenses 守门 |
| M-11 | Medium | DATABASE_DESIGN | §6 metric_samples | 无 labels_hash/唯一索引；指标名无单位后缀（mem.used/net.rx vs §7.1 约定） | 补 labels_hash 生成列 + 唯一索引 + ON CONFLICT + 单位后缀示例 |
| M-12 | Medium | DATABASE_DESIGN | §9 ER 图 | terminal_sessions/leases 不在 ER | 补 3 条关系 |
| L-1 | Low | DATABASE_DESIGN | §7 audit_logs | id "bigserial 或 uuid v7" 与 D14 全表 uuid v7 矛盾 | 改 uuid v7 |
| L-2 | Low | DATABASE_DESIGN | §5b leases | 无 correlation_id | 补（与会话审计同流）+ 无续期注 |
| L-3 | Low | DATABASE_DESIGN | §5b run_as | "默认 agent 特权用户" vs 其余处 "默认 root" | 统一 "默认 root（Helper 派生）" |
| L-4 | Low | DATABASE_DESIGN | §4 credentials | type 枚举无 s3 | 补 `s3`（ADR-0015，P4） |
| L-5 | Low | DATABASE_DESIGN | §5 tasks | status 缺 expired | 补 + 与 §6.1 一致注 |
| L-6 | Low | ARCHITECTURE / DIRECTORY | §2.1 / §2.1 | storage 行 "S3 兼容备份目标" 旧措辞 | 改 Storage Provider（接口 + Local/S3） |
| L-7 | Low | TECH_STACK | §1/§2 D 标记 | D1/D3/D7/D8/D9/D10 仍标 "决策点" 未回链 ADR | 全部改 "已定（ADR-XXXX）"；D10 补 P1 前复查 gorilla 维护状态 |
| L-8 | Low | TECH_STACK | §6 rclone 行 / §2 Agent 存储行 | rclone 备选措辞旧 / 三库分域措辞 | 对齐 ADR-0015 与 §8 三库定义 |
| L-9 | Low | DIRECTORY_STRUCTURE | docs 树 | "D1–D15 确认后落盘" 陈旧；无 reviews/ | 改 Proposed 待签核 + 补 reviews/ 目录 |
| L-10 | Low | README | 文档索引 | 缺 docs/decisions/ 行 | 补 ADR 索引行 |

**统计**：Critical 3 / High 9 / Medium 12 / Low 10 = **34 项**（部分 ID 跨多文件合并计数）。

---

## 3. 修复文件清单与变更摘要

| 文件 | 变更 |
|---|---|
| `docs/architecture/ARCHITECTURE.md` | §1 双进程全景图 + 数据流 3；§2.1 storage 行；§2.3 socket 归属/rootd.yml 路径/rootd 审计 JSONL；§3.1 SAN 统一；§3.2 TaskAck + Heartbeat 注 + 数据面 RPC + params 措辞；§3.4 五路分组 + 租约语义段 + PTY 清理段；§4 终端 4 端点；§6.1 状态机重画 + 枚举注；§7.1 限额/背压/容量账；§8 双 unit + 升级编排 |
| `docs/architecture/SECURITY_DESIGN.md` | §1.2 socket 归属；§1 残余七要素；§2 docker rootd-only 重写；§6.4 Helper 派生 pty；§6.7 五路 + 租约语义；§7 七要素；§10 限额 |
| `docs/architecture/DATABASE_DESIGN.md` | §1 三库总览图；§3 证书 status 5 态；§4 s3 类型；§5 tasks +expired；§5b run_as/lease correlation/无续期；§6 labels_hash/唯一索引/单位后缀/rollup 阶段；§7 audit id uuid v7；§8 三库表清单统一 + 边界注 + 限额；§9 ER 补终端实体 |
| `docs/architecture/MODULE_DESIGN.md` | 依赖规则 1 终端例外 + 规则 7 root op 总则；M11 五路/租约/PTY；M12 三阶段；M14 存储拓扑 |
| `docs/architecture/TECH_STACK.md` | D1/D3/D7/D8/D9/D10 → ADR 回链；Agent 存储三库措辞；rclone 行对齐 ADR-0015 |
| `docs/architecture/DEVELOPMENT_ROADMAP.md` | Phase 4 依赖/风险对齐 ADR-0015 |
| `docs/architecture/DIRECTORY_STRUCTURE.md` | storage 行；docs 树（decisions Proposed + reviews/） |
| `README.md` | 文档索引补 docs/decisions/ |
| `docs/decisions/ADR-0005` | 决策 4 五路分组；新增 8 租约语义 / 9 PTY 清理；影响补孤儿回收 |
| `docs/decisions/ADR-0006` | 决策 3/4 限额与背压措辞；理由补 28.8 万口径 + 场景账引用 |
| `docs/decisions/ADR-0011` | 决策 2 socket 归属；3 rootd.yml 路径；6 rootd 审计 JSONL；9 rootd 重启/孤儿；理由+影响七要素 |
| `docs/decisions/ADR-0015` | 决策 1 拓扑注；3 大文件/分块/校验注 |

---

## 4. ADR-0001..0015 最终状态建议

> 规则：审查不自行改状态；以下全部为**建议**，签核动作归 owner。

| ADR | 当前 | 建议 | 备注 |
|---|---|---|---|
| 0001 gRPC bidi | Proposed | **Accepted** | TaskAck 载体已进 proto 草图，决策文本无需改 |
| 0002 身份证书 | Proposed | **Accepted** | SAN 格式冲突已按本 ADR 统一（ARCH §3.1 是孤证） |
| 0003 存储/ORM/迁移 | Proposed | **Accepted** | 三库边界现为唯一定稿（DATABASE §8.1 + §8 表清单同口径） |
| 0004 文件传输通道 | Proposed | **Accepted** | 无发现 |
| 0005 终端会话模型 | Proposed（R1） | **Accepted** | R1 修订 + 审查补 8/9 两条决策；owner 重点复核 |
| 0006 监控分阶段 | Proposed（R1） | **Accepted** | 口径与场景账已补；owner 重点复核 |
| 0007 Router 库模式 | Proposed | **Accepted** | 无发现 |
| 0008 proto 唯一契约源 | Proposed | **Accepted** | proto 草图措辞已对齐 |
| 0009 slog | Proposed | **Accepted** | 无发现 |
| 0010 coder/websocket | Proposed | **Accepted** | 无发现；P1 落地前复查 gorilla 维护状态（已写入 TECH_STACK，不阻塞签核） |
| 0011 Privileged Helper | Proposed（R1） | **Accepted** | R1 修订 + 审查补 socket 归属/审计存储/孤儿回收；owner 重点复核 |
| 0012 go.work 三 module | Proposed | **Accepted** | 无发现 |
| 0013 MVP = P1+2 | Proposed | **Accepted** | 无发现 |
| 0014 UUIDv7 | Proposed | **Accepted** | audit_logs bigserial 残留已清 |
| 0015 Storage Provider | Proposed（R1） | **Accepted** | R1 修订 + 拓扑/大文件注；owner 重点复核 |

**结论：15/15 建议 Accepted，无一需要改决策内容。** 4 份 R1 修订 ADR（0005/0006/0011/0015）建议 owner 逐份过一眼再签。

---

## 5. Phase 1 开工前提 + 验收标准

### 5.1 前提（开工前清单）

1. **owner 签核**：ADR-0001..0015 状态 Proposed → Accepted（§4 建议）。
2. **版本锁定**：Phase 1 首个 commit 写 `go.mod`/`package.json` 精确版本 + `scripts/check-versions.sh`（TECH_STACK §7 基线表）。
3. **测试环境**：2 台真实 Linux 服务器（acceptance ①⑦⑧ 需要）+ 一台能跑 testcontainers 的开发机。
4. **可选实验**（ROADMAP Phase 0 四件套，不做不阻塞）：proto POC / mTLS enrollment POC / React shell POC / PG 写入压测（容量账已给出预期：200 行/s 均值）。
5. **契约先行**：`api/proto/vesper/v1/` 首批 5 个 proto 文件（envelope/agent_service/enrollment/tasks/metrics）+ `PrivilegedService`（含 TaskAck）经 buf lint 后进主干。

### 5.2 验收标准（ROADMAP Phase 1 ①–⑨ + 审查增量）

| # | 标准 | 来源 |
|---|---|---|
| ① | 2 台真机 enroll，杀 Central 重连任务状态正确（unknown→reconcile） | ROADMAP |
| ② | 重复派发同 idempotency_key 不二次执行 | ROADMAP |
| ③ | revoked 证书拒连 | ROADMAP |
| ④ | 每个写操作有审计 | ROADMAP |
| ⑤ | agent idle RSS ≤ 30MB | ROADMAP |
| ⑥ | enrollment token 重放被拒 | ROADMAP |
| ⑦ | E2E：登录→加机器→跑任务→看日志→查审计 全绿 | ROADMAP |
| ⑧ | 主进程 vesper-agent 用户运行；root canary op 经 Helper UDS 执行；**伪 uid 调用被拒**；rootd 挂时 helper-unavailable 快速失败降级 | ROADMAP |
| ⑨ | metrics 批量入库 + 断网续传 + 去重（labels_hash 唯一索引） | ROADMAP |
| ⑩ | **TaskAck 契约**：每条 DispatchTask 在 proto 层必有 accepted/rejected 应答（契约测试） | 审查增量（§10.3） |
| ⑪ | **七要素自检**：注册表启动自检拒绝缺要素 op；新 root op 附 Helper 二次校验测试 | 审查增量（M-1） |
| ⑫ | **rootd 审计链路**：rootd 写 JSONL → agent tail 转发 → Central audit 可查；rootd 重启孤儿 pty 被清扫 | 审查增量（M-1/H-7） |
| ⑬ | **socket 权限**：安装后 `/run/vesper/root.sock` 为 0660 root:vesper-agent，目录 0755（集成测试断言） | 审查增量（M-2） |

---

## 6. 需 owner 确认的决策级发现

**结果：0 项需要改决策。** 34 项发现全部属于两类：

1. **文档一致性修复**（31 项）：旧措辞/陈旧标记/枚举漏项/图文矛盾——向已确认决策（ADR/§8.1/§7.1 定稿）看齐。
2. **决策范围内的规格补全**（3 项，列出备 owner 过目）：
   - **rootd 审计存储** = rootd 本地 JSONL + agent tail 转发（D11 只说 "root 侧审计"，未定存储；选 JSONL 是为保单写者纪律 + root 属主防篡改）；
   - **socket 创建归属** = systemd RuntimeDirectory + rootd 启动 chmod（D11 只给了目标权限 0660 root:vesper-agent）；
   - **PTY 孤儿回收** = pid 记录 + rootd 启动清扫（D5 只说 "pty 死了就是死了"，未覆盖 rootd 崩溃场景）。

三项都是**在已确认决策内部把实现规格写死**，不新增决策、不改既有结论。owner 若对其中任何一项有异议，改对应 ADR 条目即可（ADR-0011 §6/§2、ADR-0005 §9）。

---

## 7. 遗留开放项（非发现，登记在案）

- DATABASE_DESIGN §10 开放项 #2（task_steps 进 Central 时机）、#3（labels 建模已倾向 jsonb——本次已落实）、#4（audit 哈希链 P5）、#5（inventory_cache P3）——维持开放，Phase 1 不阻塞。
- `REFERENCE_ANALYSIS.md` 为本地研究材料（gitignored），其 Part V 引用的 28.8 万算术保持原样（引用 RFC-001 原文口径）。
- gorilla/websocket 维护状态复查 → P1 实现前（TECH_STACK §2 D10 行）。

*审查执行：lead（富江），2026-12-22。*