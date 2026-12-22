# AGENTS.md — Vesper 协作约定

给在本仓库工作的 AI agent / 开发者。动手之前先读这里，再读 [docs/architecture/](docs/architecture/) 下与你任务相关的文档。

## 1. 项目一句话

Vesper = 自托管多服务器 Linux 运维面板。**Central**（Go + PostgreSQL）做控制平面，**Agent**（Go + SQLite）跑在每台被管服务器上，两者走 **gRPC + mTLS**，Agent 主动外连 Central。前端是 React SPA。Phase 0 已签署：15× ADR Accepted（2026-12-22），自主开发授权见根目录 [CHARTER.md](CHARTER.md)（签署记录 + 权限 + 禁止事项 + 阶段完成标准），当前按其推进 Phase 1+。

## 2. 目录铁律

| 路径 | 规则 |
|---|---|
| `vendor/` | **只读**。参考项目源码（mini-panel、1Panel），gitignored。任何任务都**不许修改、不许格式化、不许删**里面的东西。要引用就 cite 路径。 |
| `api/proto/` | 契约唯一真源。改 proto 必须跑 `scripts/gen-proto.sh` 重新生成，不许手改 `api/gen/`。 |
| `backend/central/` `backend/agent/` | 两个独立 Go module，由根 `go.work` 聚合。共享类型只经 `api/gen`，禁止互相 import 内部包。 |
| `frontend/` | pnpm 管理。状态：TanStack Query（服务器状态）+ Zustand（UI 状态），不许混用。 |
| `docs/architecture/` | 9 份规划文档。结构性变更要同步更新对应文档。 |
| `docs/decisions/` | ADR。重大决策（改技术栈、改协议、改权限模型）落一份 `ADR-NNNN-*.md`。 |
| `CHARTER.md` | 自主开发章程（根目录）。签署记录 §0；**改已签署 ADR 需 owner 批准**（章程 §5）。 |

## 3. 工程约定

- **语言**：文档与注释中文为主；标识符、commit message、代码注释英文。
- **Go**：标准 `golangci-lint` + `go vet` + `gofmt`；错误包装用 `%w`；目录布局遵循 `cmd/` + `internal/`。**三 module（central/agent/api-gen）统一 `go` + `toolchain` 指令**，go.work 聚合，`check-versions.sh` 进 CI。
- **契约**：proto 是服务间契约**唯一真源**（Central↔Agent、Agent↔Helper、全部 op 参数）；buf lint + buf breaking（对比 main）进 CI；`api/gen/` 只经 `scripts/gen-proto.sh` 生成。
- **主键**：全表 UUIDv7（PG + SQLite），proto 以 string 传输。
- **断线恢复三件套**：DispatchTask 必应答（Accepted/Rejected）+ journal_seq reconcile + 幂等键两端唯一——at-least-once 传输、effective exactly-once 执行。
- **任务系统**：一切对机器的变更都是 **typed operation**（注册表 + 参数校验 + 风险分级 + **特权级 agent/root** + 锁键 + 回滚 + 审计模板），**不存在通用 shell 执行 op**。新 op 必须声明七要素；root op 另需 Helper 侧二次校验测试。
- **前端**：shadcn/ui 组件 + Vesper Midnight CSS 变量（Tailwind v4 `@theme`）；禁止散落的硬编码色值。
- **测试**：单元（`*_test.go` 同包）、集成（`tests/integration/`，testcontainers 起 PostgreSQL + 假 agent + 伪 uid peer 测试）、E2E（`tests/e2e/`，Playwright）。
- **提交**：Conventional Commits（`feat:` `fix:` `docs:` `refactor:` `test:` `chore:`）。

## 4. 参考项目使用规则（许可证）

`vendor/` 两个项目都是 GPL-3.0：

- **mini-panel**（marixdev/mini-panel，GPL-3.0）：研究它的 **root helper / typed operation 注册表 / plan-apply-rollback / session-CSRF-throttle / SQLite 迁移** 设计。
- **1Panel**（1Panel-dev/1Panel，GPL-3.0）：研究它的 **core/agent 分层 / 任务引擎（SubTask+Rollback）/ 多 SQLite 分库 / API Key 签名 / 前端模块划分**。
- **规则**：只读、只学**设计与思路**；Vesper 从行为规格重新实现；**不逐行抄、不搬结构体、不复制模板**。发现疑似复制即返工。Vesper 自身选 AGPL-3.0，即使将来借鉴到代码级别也兼容，但纪律照旧——这是质量问题，不只是法律问题。
- mini-panel 的 `docs/rfc/001-multi-vps-hybrid.md` 是一份**提案性质的多机架构 RFC**（未实现），价值极高，引用时注明「提案，非实现」。
- **研究材料不入库**：`vendor/` 与 `docs/architecture/REFERENCE_ANALYSIS.md`（源码级分析）均为本地研究材料，gitignore 不入版本库；其余文档里的 vendor 路径引用是证据标注，照常提交。

## 5. Agent 工作流

1. 读相关架构文档 → 2. 需要事实时 cite `vendor/` 源码路径 → 3. 小步提交 → 4. 更新受影响文档 → 5. 不确定的标 `> 待确认:` 块注，**不许虚构**。
- 不许在 Phase 0/1 引入未经讨论的新依赖（引入前查 TECH_STACK.md 的替代方案表）。
- 不许过早设计 Kubernetes / 微服务拆分。
- 破坏性操作（删目录、改 vendor、覆盖文档）先确认。

## 6. 关键决策快照（Phase 0 R1，2026-12-22 评审后）

完整 15 条见 `docs/decisions/ADR-0001..0015`；这里只列最常踩的：

| 决策 | 结论 | 出处 |
|---|---|---|
| 通信 | Agent 外连 Central，gRPC 双向流 + mTLS | ADR-0001 |
| Agent 身份 | per-agent 客户端证书（SAN 绑 agent_id）+ enrollment token→CSR | ADR-0002 |
| **Agent 权限** | **低权限主进程 + root Helper 双进程**（UDS gRPC + SO_PEERCRED + 固定 typed op + 二次校验 + root 审计） | ADR-0011 |
| Central DB | PostgreSQL + GORM+migrate；Agent SQLite ×3（modernc + append-only 迁移 + WAL） | ADR-0003 |
| 任务引擎 | 自研：Central 调度 + Agent journal/回滚；DispatchTask 必应答 + reconcile | ADR-0001/0011 |
| 终端 | **独立会话模型**（租约/双超时/五路关闭/审计，不走任务管线），pty 由 Helper 派生 | ADR-0005 |
| 监控 | 分阶段：P1 协议+缓冲+接收+48h 保留，P2 rollup 5m，P4 完整 | ADR-0006 |
| 备份 | Storage Provider 接口先行（LocalStorage + S3Compatible），业务 P4 | ADR-0015 |
| Web 认证 | 服务端 session + CSRF；API Key 用 HMAC-SHA256 时间戳签名 | SECURITY_DESIGN §4 |
| 主键 / 契约 / vendor | UUIDv7 全表；proto 唯一真源 + buf breaking；vendor 只读 | ADR-0014 / §3 / §4 |
| 许可证 | AGPL-3.0 | LICENSE |