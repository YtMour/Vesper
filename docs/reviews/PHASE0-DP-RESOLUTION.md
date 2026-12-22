# PHASE0-DP-RESOLUTION — 三项决策点裁决记录

> 2026-12-22，项目负责人裁决。承接 [PHASE0-SIGNOFF-PACKAGE.md](PHASE0-SIGNOFF-PACKAGE.md) §4 的三个待决规格点。
> 全文落点：ADR-0005 / ADR-0011 / ADR-0015「规格补充」段 + 六份架构文档同步。所有 ADR 保持 Proposed，等最终签署。

---

## DP-1 — ADR-0005：Disconnect Grace = 0（选项 A）

| # | 裁决 |
|---|---|
| 1 | WebSocket / agent stream 断开 → 原会话**立即**收敛 |
| 2 | 断开立即终止原 PTY 进程树（TerminalClose → Helper SIGHUP → 10s → SIGKILL；stream EOF 同路径） |
| 3 | 不提供 Session Resume / PTY 接管 / 旧会话重挂 |
| 4 | 重连必须创建新 session_id 与新 PTY |
| 5 | Lease TTL 60s 只用于握手消费 |
| 6 | Session Lifetime 仍由 idle 15min / absolute 4h 控制 |
| 7 | idle 仅由客户端 → PTY 的实际字节刷新 |
| 8 | denied 保持独立审计事件（status=denied + `terminal.session.denied`），不进 close_reason |

**一致性核对**：

| 面 | 位置 | 结果 |
|---|---|---|
| DB | DATABASE_DESIGN §5b：status 5 态 / close_reason 6 值 / deny_reason 7 值 / leases 无续期 + grace=0 注 | ✓ |
| API | ARCHITECTURE §4：leases 签发 + `WS ?lease=` + sessions list/kill | ✓ |
| WS | bridge 断开 → TerminalClose 同 tick（grace=0）；agent stream EOF → Helper 杀 pty | ✓ |
| Helper | TerminalClose/EOF/TTL 三触发 + rootd 启动清扫孤儿；rootd 重启 → shell_exit + helper_restarted（ADR-0011 决策 9） | ✓ |
| 审计 | 租约签发/拒绝/开启/关闭/kill 全审 + correlation_id；denied 独立事件 | ✓ |

选项 B（30s grace re-attach）归档为 Phase 5 resume 评估候选。

## DP-2 — ADR-0011：混合持久化

**普通 op**：行级写入 + flush；每 5 秒周期 fsync；轮转与正常关闭时同步。**断电边界明写**：可能丢最近 ≤5s 已 flush 未 fsync 的记录，**不宣称绝对零丢失**。

**破坏性 op（Intent/Result 两段式）**：
1. **Intent** 执行前写入，**执行前必须完成 fsync**——落不了盘 → 拒绝执行（fail-closed 闸门）；
2. **Result** 执行后写入：`success / failed / unknown`；
3. **rootd 重启**：扫无 result 的 intent → 补 `unknown`；**unknown 不推断为成功或失败**，由 Central/人工对账裁决。

**分类机制**（调用方不得降级）：`risk ∈ {read, write, destructive}` 由注册表七要素声明；destructive 集合在注册表包（代码常量 + 启动自检）；`rootd.yml ops.risk_override` **只允许收紧**（write→destructive），放宽启动即拒 + 审计；CI `registry_lint` 卡 Intent/Result 配对。

**覆盖清单（Phase 2 迁移基线）**：docker.container.remove、docker.volume.remove、compose.project.down、file.{write,delete,chmod,chown}（jail 外）、systemd.{disable,mask}、nginx.site.remove、ssl.revoke、git.deploy（force）、db.{drop,recreate}、backup.restore、pty spawn（terminal.open）。

## 容量保护（Rootd Audit Capacity Protection）

裁决的冲突：Central 长期不可用的未确认保留 × 512MB 硬顶 × 30 天兜底。

| 级别 | 阈值 | 行为 |
|---|---|---|
| 正常 | — | 删除门控：janitor 只删严格低于 agent 游标的 gen；**未确认 gen 永不静默删除** |
| 告警 | ≥75%（384MB） | 心跳携带 `rootd_audit_bytes`/`audit_disk_pct` → Central 高优先级安全告警 |
| fail-closed | ≥90%（460MB） | **破坏性 op 拒绝**（Intent 持久化前查余量，`audit-capacity-exhausted`）；read/write root op 继续 |
| 磁盘满 | 节点级 | Intent fsync 失败 → fail-closed 拒绝；普通 op 审计写失败 → 丢行 + `audit_write_errors` 计数器，**审计写失败永不阻断 op** |
| 最后手段 | 100%（512MB） | agent 永久失联 + 仍在涨 → **Emergency Audit Reserve（1MB 专用预留）+ 崩溃可恢复六步截断**：Intent→fsync→删最老 gen→Result→fsync→RootdAuditBatch 转发告警；重启扫无 Result 的截断 Intent 补 unknown；**禁止静默删除**（30 天兜底只删低于游标的 gen） |
| 恢复 | Central 回来 | 游标续读 → RootdAuditBatch 回放（source_event_id 去重）→ ack 推进 → janitor 删低于新游标 gen → truncated 标记转发 |

**诚实边界**：保证 = "未确认记录在容量内保留 + 耗尽升级告警/fail-closed/显式截断"；**有限容量下不宣称无限期零丢失**。

## DP-3 — ADR-0015：key 即对象 ID + 内核强制 jail

- 不引入 object_id 映射表；Central 构造 Key；LocalStorage 不解析业务语义；Provider 接口只接受受控 Key；根目录启动时固定；禁止任意绝对路径。
- **路径安全**：主路径 **openat2(RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS)** + rooted dirfd（Linux ≥5.6）；回退 **dirfd + 逐组件 O_NOFOLLOW walk**（经安全评估的内核层等价物）；字符串检查降为第三层防御纵深——**不能退回仅靠字符串检查**。
- **Put 管线**：openat2 打开 `.tmp/<rand>.part`（O_CREAT|O_EXCL|O_NOFOLLOW）→ write → fsync 文件 → renameat2(REPLACE) → **fsync 父目录** → 覆盖审计（目标已存在时记 key/旧 size/mtime/新 size）。

---

## 同步文件清单（提交 `49996cb`）

| 文件 | 变更 |
|---|---|
| ADR-0005 | 状态行 + 决策 8/9 + 规格补充（L2 行、证明段、DP-1 决议 8 项 + 一致性核对） |
| ADR-0011 | 状态行 + 持久化时机重写（混合）+ DP-2 决议 + 分类机制 + 容量保护 7 条 + DP-2 归档表 |
| ADR-0015 | 状态行 + 穿越防护重写（内核优先）+ Put 管线 + DP-3 决议 |
| ARCHITECTURE | §2.3 审计条（Intent/Result + 容量三级）、§3.4 租约条（grace=0） |
| SECURITY_DESIGN | §1 第 4 条（Intent/Result + 只能收紧 + 容量三级） |
| DATABASE_DESIGN | §5b leases 行（grace=0 注） |
| MODULE_DESIGN | M14（openat2 jail + DP-3） |
| TECH_STACK | §7 x/sys 行（openat2/RESOLVE_BENEATH） |
| DEVELOPMENT_ROADMAP | §7 D15 行（DP-3 决议） |
| decisions/README | 0005/0011/0015 索引行（R1+DP 标注） |

*裁决记录编制：lead（富江），2026-12-22。停止点：等 owner 签署 15 份 ADR。*