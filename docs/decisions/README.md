# docs/decisions — 决策索引

> Phase 0 R1（2026-12-22 评审后）。状态 **Accepted** = owner 2026-12-22 签署（`CHARTER.md` §0 签署记录），15 份全翻。
> 修订说明：ADR-0005 / 0006 / 0011 / 0015 为 R1 评审修订项（其余 11 项按 Phase 0 默认确认）。

| ADR | 标题 | 决策一句话 | 状态 |
|---|---|---|---|
| [0001](ADR-0001-grpc-bidi-stream-control-plane.md) | gRPC 双向流控制面 | Agent 外连 Central，bidi stream + mTLS，at-least-once + effective exactly-once | Accepted |
| [0002](ADR-0002-agent-identity-certificates.md) | Agent 身份与证书 | per-agent 客户端证书（SAN 绑 agent_id），enrollment token→CSR，90d + 轮换 | Accepted |
| [0003](ADR-0003-storage-orm-migrations.md) | 存储与迁移 | Central GORM+golang-migrate；Agent SQLite ×3 纯 SQL + append-only + WAL + 损坏恢复 | Accepted |
| [0004](ADR-0004-file-transfer-channel.md) | 文件传输通道 | 小操作走控制流关联，大文件独立分块 stream（64KB），Central 流式中转 | Accepted |
| [0005](ADR-0005-terminal-session-model.md) | 终端会话模型（R1 修订 + DP-1） | 独立会话实体：租约/双超时/五路关闭/审计，不走任务管线；pty 由 Helper 派生；**DP-1：Grace = 0，断开即杀 PTY，重连 = 新会话** | Accepted（R1+DP-1） |
| [0006](ADR-0006-monitoring-phased.md) | 监控分阶段（R1 修订） | 自研 PG 分区 + rollup；P1 协议+缓冲+接收+48h，P2 rollup 5m，P4 完整 | Accepted（R1） |
| [0007](ADR-0007-react-router-library-mode.md) | 前端路由 | React Router 7 库模式，scope-in-URL，feature 懒加载 | Accepted |
| [0008](ADR-0008-proto-contract-source-of-truth.md) | proto 契约唯一真源 | buf lint/breaking 进 CI；proto 结构 + op domain 双层校验；Zod 仅 UI | Accepted |
| [0009](ADR-0009-slog-logging.md) | 日志库 | 标准库 slog + logx 薄封装；运行日志（journald）与业务审计（PG）分界 | Accepted |
| [0010](ADR-0010-coder-websocket.md) | 浏览器 WS 库 | coder/websocket；Phase 1 复核 gorilla 维护状态后可翻案 | Accepted |
| [0011](ADR-0011-agent-privileged-helper.md) | Agent 权限架构（R1 修订 + DP-2） | 低权限主进程 + root Helper 双进程：UDS gRPC + SO_PEERCRED + 固定 typed op + 二次校验 + root 审计；**DP-2：混合持久化（Intent/Result 两段式破坏性 op）+ 容量保护** | Accepted（R1+DP-2） |
| [0012](ADR-0012-go-work-three-modules.md) | Go 工程形态 | go.work 聚合 central/agent/api-gen 三 module；类型只经 api/gen；版本统一 CI 校验 | Accepted |
| [0013](ADR-0013-mvp-scope-phase1-2.md) | MVP 切面 | Phase 1（基座）+ Phase 2（六核心模块）= MVP，闭环验收 | Accepted |
| [0014](ADR-0014-uuidv7-primary-keys.md) | 主键策略 | 全表 UUIDv7（PG + SQLite），proto/URL/日志以 string 传输 | Accepted |
| [0015](ADR-0015-backup-storage-provider.md) | 备份存储抽象（R1 修订 + DP-3） | Storage Provider 接口先行；LocalStorage + S3Compatible 双实现；业务 Phase 4；**DP-3：key 即对象 ID + openat2/dirfd 内核 jail** | Accepted（R1+DP-3） |

**配套工程规范**（落 ARCHITECTURE.md §10 + AGENTS.md §3）：proto 唯一契约源；断线恢复三件套（必应答/reconcile/幂等）；UUIDv7；三 module Go 版本统一；vendor 只读。

> 研究材料说明：`vendor/`（mini-panel、1Panel 源码）与 `docs/architecture/REFERENCE_ANALYSIS.md`（源码级分析）为**本地研究材料，不入版本库**（gitignore）；其余文档内的 vendor 路径引用是证据标注，随文档提交。