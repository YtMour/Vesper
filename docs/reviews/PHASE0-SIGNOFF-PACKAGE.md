# PHASE0-SIGNOFF-PACKAGE — Phase 0 Owner 签署包

> 2026-12-22。承接 [PHASE0-CONSISTENCY-REVIEW.md](PHASE0-CONSISTENCY-REVIEW.md)（34 项发现，修复已获 owner 原则认可，15 项决策不推翻）。
> 本包内容：① ADR 文件清单 ② 状态汇总表 ③ 最终文档清单 ④ 三项规格补充 ⑤ Phase 1 前置条件 ⑥ 验收标准 ⑦ Git Diff 摘要。
> **签署状态（2026-12-22 更新）**：owner 交付 `CHARTER.md` = 签署事件，15 份 ADR 全部 Proposed → **Accepted**（各状态行已记录）。三个 DP 均已决议（DP-1 选项 A / DP-2 混合 / DP-3 key 即 ID + 容量修正）。

---

## 1. ADR 完整文件（仓库内，15 + 索引）

```text
docs/decisions/
├── README.md                                        # 索引（状态列）
├── ADR-0001-grpc-bidi-stream-control-plane.md
├── ADR-0002-agent-identity-certificates.md
├── ADR-0003-storage-orm-migrations.md
├── ADR-0004-file-transfer-channel.md
├── ADR-0005-terminal-session-model.md               # + 规格补充（§4.1）
├── ADR-0006-monitoring-phased.md
├── ADR-0007-react-router-library-mode.md
├── ADR-0008-proto-contract-source-of-truth.md
├── ADR-0009-slog-logging.md
├── ADR-0010-coder-websocket.md
├── ADR-0011-agent-privileged-helper.md              # + 规格补充（§4.2）
├── ADR-0012-go-work-three-modules.md
├── ADR-0013-mvp-scope-phase1-2.md
├── ADR-0014-uuidv7-primary-keys.md
└── ADR-0015-backup-storage-provider.md              # + 规格补充（§4.3）
```

## 2. ADR 状态汇总表

| ADR | 主题 | 状态 | 一致性审查 | 签署备注 |
|---|---|---|---|---|
| 0001 | gRPC 双向流控制平面 | Accepted | 通过（TaskAck 载体补进 proto 草图） | 直接签 |
| 0002 | Agent 身份证书（SAN/enrollment/轮换） | Accepted | 通过（SAN 冲突按本 ADR 统一） | 直接签 |
| 0003 | 存储/ORM/迁移（PG + SQLite×3） | Accepted | 通过（三库边界定稿） | 直接签 |
| 0004 | 文件传输通道 | Accepted | 通过 | 直接签 |
| 0005 | 终端会话模型（R1） | Accepted | 通过 + 规格补充 | **重点复核 §4.1 + DP-1** |
| 0006 | 监控分阶段（R1） | Accepted | 通过（口径+场景账已补） | 重点复核 |
| 0007 | React Router 库模式 | Accepted | 通过 | 直接签 |
| 0008 | proto 唯一契约源 | Accepted | 通过 | 直接签 |
| 0009 | slog | Accepted | 通过 | 直接签 |
| 0010 | coder/websocket | Accepted | 通过 | P1 前复查 gorilla 维护状态（不阻塞） |
| 0011 | Privileged Helper（R1） | Accepted | 通过 + 规格补充 | **重点复核 §4.2 + DP-2** |
| 0012 | go.work 三 module | Accepted | 通过 | 直接签 |
| 0013 | MVP = Phase 1+2 | Accepted | 通过 | 直接签 |
| 0014 | UUIDv7 主键 | Accepted | 通过 | 直接签 |
| 0015 | Storage Provider（R1） | Accepted | 通过 + 规格补充 | **重点复核 §4.3 + DP-3** |

## 3. Phase 0 最终文档清单

| 层 | 文件 | 说明 |
|---|---|---|
| 门面 | `README.md` | 定位、文档索引（含 decisions）、仓库布局、许可、品牌色板 |
| 协作 | `AGENTS.md` | 目录铁律、工程约定（七要素/三件套）、vendor 规则、R1 决策快照 |
| 许可 | `LICENSE` | AGPL-3.0 |
| 架构 ×9 | `docs/architecture/` | PRODUCT / ARCHITECTURE / TECH_STACK / DATABASE_DESIGN / MODULE_DESIGN / DEVELOPMENT_ROADMAP / SECURITY_DESIGN / DIRECTORY_STRUCTURE（8 份入库）+ REFERENCE_ANALYSIS（第 9 份，本地研究材料） |
| 研究材料 | `docs/architecture/REFERENCE_ANALYSIS.md` | **本地研究文档（gitignored）**，与 vendor/ 配套 |
| ADR ×16 | `docs/decisions/` | 15 ADR + 索引（§1） |
| 审查 ×2 | `docs/reviews/` | PHASE0-CONSISTENCY-REVIEW.md（34 项）+ 本签署包 |
| 骨架 | `api/ backend/ frontend/ deployments/ scripts/ tests/` | .gitkeep 目录骨架 + go.work 预留 |

## 4. 三项规格补充说明

> 全文在对应 ADR 的「规格补充（Owner 签署准备）」段；此处是摘要 + 待确认点。

### 4.1 ADR-0005 — Terminal Lease 三层时间模型

| 层 | 名称 | 默认 | 到期行为 |
|---|---|---|---|
| L1 | Lease TTL | 60s | 租约签发→WS 握手消费；未消费即失效（denied）；消费后只剩审计价值 |
| L2 | Disconnect Grace | **0（DP-1 已决议）** | WS/stream 断开→立即收敛 + 杀 PTY 进程树 |
| L3 | Session Lifetime | idle 15min / absolute 4h | idle / max_age 收割 |

- **无续期不杀死正常会话的证明**：租约 t=0 握手原子消费，此后会话存续权威 = `terminal_sessions` 行（L3 计时从激活起算）+ 活流；租约在会话生命周期内不再被引用。idle 只被客户端→pty 输入字节刷新；absolute 不受刷新。
- **关闭原因**：close_reason 6 值 5 路（user / idle / max_age / shell_exit / admin_killed / agent_offline）；**denied 移出 close_reason**——`status=denied` + 独立审计事件 `terminal.session.denied` + `deny_reason` 7 值枚举（lease_expired / lease_replayed / lease_consumed / origin_mismatch / perm_denied / grant_denied / rate_limited）。DATABASE_DESIGN §5b 已同步。
- **DP-1（已决议：选项 A，2026-12-22 → [PHASE0-DP-RESOLUTION.md](PHASE0-DP-RESOLUTION.md)）**：grace = 0——断开即收敛 + 立即终止 PTY 进程树；无 Session Resume/接管/重挂；重连必须新 session_id + 新 PTY；Lease TTL 60s 只用于握手消费；lifetime 仍由 idle/absolute 控制；idle 仅客户端输入字节刷新；denied 独立审计事件。选项 B（30s re-attach）归档为 Phase 5 resume 候选。

### 4.2 ADR-0011 — rootd JSONL 审计管道

| 规格项 | 定稿 |
|---|---|
| 记录格式 | 每行 JSON：`event_id`(uuid v7，去重主键) + `(gen, seq)`(位点坐标) + ts/op/peer_uid/session_id?/params_redacted/argv_digest/duration_ms/result/error? |
| 持久化时机 | **混合（DP-2 决议）**：普通 op 行级 flush + 5s 周期 fsync + 轮转/关闭同步（断电可能丢 ≤5s，不宣称绝对零丢失）；破坏性 op Intent（执行前 fsync，落不了盘 fail-closed）/ Result（success/failed/unknown），rootd 重启清扫补 unknown 不推断 |
| Agent 位点 | 游标 (gen,seq) 持久化 vesper.db meta；tailer 只读 `\n` 结尾完整行 |
| Central 确认 | `RootdAuditBatch`（≤500/批）上行 → ack（批内最大 seq）→ **ack 后才推进游标**（at-least-once） |
| 去重 | `audit_logs.source_event_id` 部分唯一索引（source=agent_rootd） |
| 断点恢复 | rootd 重启续写当前 gen；半行等 flush；游标 offset > 文件大小 → gen 头重读（去重吸收）；agent 重启从 vesper.db 游标续读 |
| Central 不可用 | rootd 只写本地**永不阻塞**；删除门控 = 心跳携带游标，janitor 只删严格低于游标 gen 的文件 → **未确认记录保留至容量上限**（有限容量下不宣称无限期零丢失） |
| 轮转/限额 | 32MB 或跨天轮转；**容量保护三级**：≥75% 告警（心跳 rootd_audit_bytes）/ ≥90% 破坏性 op 原子准入 fail-closed / 100% **Emergency Audit Reserve（1MB 专用预留）+ 崩溃可恢复六步截断**（禁静默删除）+ 四指标可观测 |
| 权限/损坏 | 目录 0750 root:vesper-agent、文件 0640 root:vesper-agent（rootd 写、agent 只读）；解析失败跳行 + 计数器进心跳；损坏文件保留 7 天取证 |

- **DP-2（已决议：混合，2026-12-22 → [PHASE0-DP-RESOLUTION.md](PHASE0-DP-RESOLUTION.md)）**：普通 = 行 flush + 5s 周期 fsync（断电边界明写）；破坏性 = 两段式 Intent/Result + rootd 重启清扫；分类机制：注册表声明 risk、rootd.yml 只能收紧不能放宽、CI registry_lint 卡 Intent/Result 配对；覆盖清单 12 类固化。

### 4.3 ADR-0015 — LocalStorage

| 规格项 | 定稿 |
|---|---|
| 固定根目录 | `storage.local.root` 配置单点（默认 `/var/lib/vesper/backups`，Central/节点同配置项），**启动时固定**运行期不可变；接口无 per-call root；根 0750 + `.tmp/` 同 fs 暂存 |
| 对象 ID 映射 | **key 即对象 ID**（无独立表）；key 由 Central 备份服务构造 `vesper/<scope>/<server_id>/<backup_id>/...`（UUIDv7 不撞）；LocalStorage 不解析语义只做校验；MANIFEST 固定 `<key>/MANIFEST` |
| 穿越防护（内核强制优先） | ① 接口层禁令（五动词只收 key，无路径参数）② **openat2(RESOLVE_BENEATH\|RESOLVE_NO_SYMLINKS) + rooted dirfd**（Linux ≥5.6，内核保证不越根不跟软链）③ 回退 dirfd + 逐组件 O_NOFOLLOW walk（经安全评估，字符串检查非唯一防线）④ 字符串层第三层（白名单 + prefix 判定）⑤ 越界 = ErrObjectPath/ErrClosedDirectory + 审计 |
| 覆盖策略 | Put 管线全程 dirfd：openat2 打开 .tmp（O_CREAT\|O_EXCL\|O_NOFOLLOW）→ write → fsync 文件 → renameat2(REPLACE) → **fsync 父目录** → 覆盖审计（key/旧 size/mtime/新 size）；备份流只增不改；Delete = unlink + 空目录 prune |
| 权限边界 | 节点侧 Helper（root）直写，不经主进程；Central 侧进程用户自持；**调用方传不了绝对路径**（第 ① 闸） |

- **DP-3（已决议：key 即对象 ID，2026-12-22 → [PHASE0-DP-RESOLUTION.md](PHASE0-DP-RESOLUTION.md)）**：无映射表；Central 构造 Key；LocalStorage 不解析业务语义；接口只接受受控 Key；根目录启动时固定；禁止任意绝对路径；openat2 主路径 + dirfd/O_NOFOLLOW 回退。

## 5. Phase 1 开发前置条件

1. **owner 签核**（✅ 2026-12-22 完成）：DP-1/DP-2/DP-3 已决议（[PHASE0-DP-RESOLUTION.md](PHASE0-DP-RESOLUTION.md)）；章程交付 = 签署事件，ADR-0001..0015 → Accepted（§2 表）。
2. **版本锁定**：首个 commit 写 `go.mod`/`package.json` 精确版本 + `scripts/check-versions.sh`（TECH_STACK §7 基线：Go 1.27.x / Node 22 LTS / PG 16.x / gRPC-Go 1.8x / google/uuid ≥1.20）。
3. **测试环境**：2 台真实 Linux 服务器（验收 ①⑦⑧）+ testcontainers 开发机。
4. **可选实验**（不阻塞）：proto POC / mTLS enrollment POC / React shell POC / PG 写入压测（预期 200 行/s 均值，ARCHITECTURE §7.1 容量账）。
5. **契约先行**：首批 proto（envelope / agent_service / enrollment_service / tasks / metrics + `PrivilegedService` + `TaskAck` + `RootdAuditBatch`）过 buf lint 进主干。

## 6. Phase 1 验收标准

| # | 标准 | 来源 |
|---|---|---|
| ① | 2 台真机 enroll，杀 Central 重连任务状态正确（unknown→reconcile） | ROADMAP |
| ② | 重复派发同 idempotency_key 不二次执行 | ROADMAP |
| ③ | revoked 证书拒连 | ROADMAP |
| ④ | 每个写操作有审计 | ROADMAP |
| ⑤ | agent idle RSS ≤ 30MB | ROADMAP |
| ⑥ | enrollment token 重放被拒 | ROADMAP |
| ⑦ | E2E：登录→加机器→跑任务→看日志→查审计 全绿 | ROADMAP |
| ⑧ | 主进程 vesper-agent 用户运行；root canary 经 Helper UDS；伪 uid 被拒；rootd 挂 → helper-unavailable 降级 | ROADMAP |
| ⑨ | metrics 批量入库 + 断网续传 + labels_hash 去重 | ROADMAP |
| ⑩ | TaskAck 契约测试：每条 DispatchTask 必有 accepted/rejected | 审查增量 |
| ⑪ | 七要素注册表自检拒绝缺要素 op；root op 附 Helper 二次校验测试 | 审查增量 |
| ⑫ | rootd 审计链路：JSONL → RootdAuditBatch → Central audit 可查；杀 Central 再恢复，游标回放不丢不重；rootd 重启孤儿 pty 清扫 | 审查增量 + §4.2 |
| ⑬ | socket 权限集成断言：root.sock 0660 root:vesper-agent、目录 0755 | 审查增量 |
| ⑭ | 审计容量保护：`.reserve/` 1MB 0600 专用创建（普通记录占不进）；截断流程中途杀 rootd → 重启补 Result=unknown 不推断；N 并发 destructive op 预留制不联合绕过 90% 阈值；四指标 + audit_loss_report 恢复后上报 Central | 容量修正 |

## 7. 最终 Git Diff 摘要

**DP 决议轮（`5b0f40b..49996cb` 累计）**：

```text
 15 files changed, 701 insertions(+), 104 deletions(-)
```

**全 Phase 0 签署轮（R1 决策提交 `5b0f40b` → 本包）**：

| 提交 | 内容 | 规模 |
|---|---|---|
| `5b0f40b` | ADR-0001..0015 + 索引 | 16 文件 |
| `9eaf3f5` | 一致性修复（34 项）：9 文档 + 4 ADR + README | 11 文件 +152/−86 |
| `d2f5e04` | 审查报告 + DIRECTORY docs 树 | 2 文件 +216/−3 |
| `50599e8` | 三项规格补充 + 传播 | 6 文件 +133/−8 |
| `c1b2d2d` | PHASE0-SIGNOFF-PACKAGE.md | 1 文件 |
| `49996cb` | **DP-1/DP-2/DP-3 决议 + 容量保护 + 10 文档同步** | 10 文件 +84/−54 |
| 本包 | PHASE0-DP-RESOLUTION.md + 签署包更新 | 2 文件 |

> 注：docs/architecture/ 共 9 个 .md = 8 份入库规划文档 + REFERENCE_ANALYSIS.md（第 9 份，gitignored 本地研究材料，与 vendor/ 配套）。

**累计**：15 个文档/ADR 文件被签署轮触碰（+701/−104 至 `49996cb`，加决议记录与本包约 +830 行）；**零代码、零 vendor 触碰、零新依赖**——Phase 0 边界守住。

---

*签署包编制：lead（富江），2026-12-22。DP-1/DP-2/DP-3 已决议（[PHASE0-DP-RESOLUTION.md](PHASE0-DP-RESOLUTION.md)）。停止点：等 owner 对 15 份 ADR 正式签署。*