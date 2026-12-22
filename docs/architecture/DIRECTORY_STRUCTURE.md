# DIRECTORY_STRUCTURE — Monorepo 目录规划

> Phase 0 交付物 9/9。完整目录树 + 每层职责。规则摘要见 AGENTS.md §2。

## 1. 顶层树

```text
Vesper/
├── README.md                     # 项目门面：定位、文档索引、布局速览
├── AGENTS.md                     # 协作约定（人 & AI agent）
├── LICENSE                       # AGPL-3.0（已存在）
├── .gitignore                    # 排除 /vendor/、构建产物、node_modules 等
├── go.work                       # Go 工作区：聚合 api/gen、backend/central、backend/agent
│
├── api/                          # ★ 契约层（唯一真源）
│   ├── proto/
│   │   └── vesper/v1/            # protobuf 定义
│   │       ├── buf.yaml          # buf 配置（lint/breaking 规则）
│   │       ├── buf.gen.yaml      # 生成器配置（go + grpc）
│   │       ├── envelope.proto    # AgentMessage/CentralMessage 信封
│   │       ├── agent_service.proto    # Connect 双向流
│   │       ├── enrollment_service.proto
│   │       ├── tasks.proto       # DispatchTask/Progress/Result/Cancel
│   │       ├── metrics.proto     # MetricsBatch/Sample
│   │       ├── files.proto       # 文件操作与分块流
│   │       ├── terminal.proto    # 终端控制帧与字节流
│   │       └── ops/              # 各域 op 参数 message（docker/compose/file/...）
│   └── gen/                      # buf 生成产物（独立 Go module github.com/vesper/api/gen）
│       └── vesper/v1/            # *.pb.go（只允许 scripts/gen-proto.sh 写）
│
├── backend/
│   ├── central/                  # ★ 控制平面（Go module: .../backend/central）
│   │   ├── cmd/
│   │   │   └── vesper-central/   # main.go + cobra 子命令（serve/migrate/user/token/backup/version）
│   │   ├── internal/
│   │   │   ├── api/              # Gin：router + middleware + handler（按域分子包）
│   │   │   │   ├── middleware/   # requestID/slog/session/apikey/rbac/audit/ratelimit/sse
│   │   │   │   └── v1/           # handler：auth/servers/tasks/docker/files/...（与模块 1:1）
│   │   │   ├── grpcserver/       # gRPC Server：enrollment + agent 流接入
│   │   │   ├── agentmgr/         # 在线流注册表、心跳、派发路由、reconcile 协调
│   │   │   ├── auth/             # session、CSRF、throttle、APIKey 签名、(P5) passkey
│   │   │   ├── rbac/             # 权限判定 Can(user, perm, server)
│   │   │   ├── task/             # 任务服务、dispatcher（PG SKIP LOCKED）、状态机、schedules
│   │   │   ├── monitor/          # 指标入库、rollup 作业、查询路由
│   │   │   ├── alert/            # 规则评估、事件、通道路由
│   │   │   ├── audit/            # 审计写入、检索、导出
│   │   │   ├── credential/       # envelope 加密、redact、注入
│   │   │   ├── servers/          # 服务器/agent/证书/enrollment 生命周期
│   │   │   ├── events/           # SSE hub
│   │   │   ├── bridge/           # REST ↔ gRPC 桥（API 调用 → DispatchTask → 结果/进度）
│   │   │   ├── storage/          # Storage Provider（接口 + Local/S3 实现）与备份目标（ADR-0015）
│   │   │   ├── repo/             # GORM repo（接口隔离，可逐包迁 sqlc）
│   │   │   ├── model/            # GORM 模型
│   │   │   ├── config/           # viper 配置 + ldflags 版本
│   │   │   └── logx/             # slog 封装
│   │   ├── test/                 # 包内集成测试（testcontainers PG）
│   │   └── go.mod
│   │
│   ├── agent/                    # ★ 节点守护进程（Go module: .../backend/agent）
│   │   ├── cmd/
│   │   │   └── vesper-agent/     # main.go + cobra（serve/root-serve/enroll/status/upgrade/uninstall/diag）——单二进制双模式
│   │   ├── internal/
│   │   │   ├── transport/        # gRPC client：拨号/重连/退避、流复用、reconcile
│   │   │   ├── rootd/            # ★ Privileged Helper 服务端（root-serve 模式）：SO_PEERCRED 白名单、二次校验、串行化、root 审计、pty 派生
│   │   │   ├── helper/           # Agent 侧 Helper 客户端：UDS gRPC dial、deadline、熔断（helper-unavailable）、健康进心跳
│   │   │   ├── executor/         # 步骤机、锁、超时、回滚栈、进度上报
│   │   │   ├── registry/         # ★ typed op 注册表 + 启动自检 + 风险级/锁键/审计模板
│   │   │   ├── journal/          # SQLite journal（幂等键、redact、seq 对账）
│   │   │   ├── ops/              # ★ op 实现，按域包子包：
│   │   │   │   ├── sysinfo/      #   sys.info/uptime/disk（Phase 1）
│   │   │   │   ├── docker/       #   容器/镜像/网络/卷（Phase 2）
│   │   │   │   ├── compose/      #   compose CLI 包装（Phase 2）
│   │   │   │   ├── file/         #   文件操作 + jail（Phase 2）
│   │   │   │   ├── systemd/      #   单元管理（Phase 2）
│   │   │   │   ├── pty/          #   终端会话（Phase 2）
│   │   │   │   ├── nginx/ site/  #   站点与 vhost（Phase 3）
│   │   │   │   ├── ssl/          #   ACME（Phase 3）
│   │   │   │   ├── git/ deploy/  #   部署（Phase 3）
│   │   │   │   ├── db/           #   mysql/pg/redis（Phase 3）
│   │   │   │   └── backup/       #   备份恢复（Phase 4）
│   │   │   ├── metrics/          # 采集环、缓冲、上报、保留清理
│   │   │   ├── execx/            # ★ argv exec 统一封装（禁 shell 的唯一出口）
│   │   │   ├── safepath/         # 路径 jail + symlink 重判
│   │   │   ├── db/               # 三 SQLite 库初始化 + append-only 迁移
│   │   │   ├── config/           # agent.yml + 证书路径 + 版本
│   │   │   └── logx/
│   │   ├── test/
│   │   └── go.mod
│   │
│   └── migrations/               # Central PG 迁移（golang-migrate，*.up.sql/*.down.sql）
│       ├── 0001_identity.sql
│       ├── 0002_servers.sql
│       └── ...
│
├── frontend/                     # ★ React SPA（pnpm workspace member）
│   ├── package.json  vite.config.ts  tsconfig.json  components.json（shadcn）
│   ├── index.html
│   └── src/
│       ├── app/                  # 入口、providers、queryClient、router 装配
│       ├── layouts/              # AppLayout（侧栏/顶栏/服务器切换器/终端 dock 槽）、AuthLayout
│       ├── features/             # ★ 18 模块 1:1（每模块 api/hooks/components/types）
│       │   ├── dashboard/  servers/  docker/  compose/  websites/  ssl/
│       │   ├── files/  services/  git/  databases/  terminal/
│       │   ├── monitoring/  alerts/  backups/  tasks/  users/  audit/  settings/
│       ├── components/
│       │   ├── ui/               # shadcn/ui 生成物（进仓库，可改）
│       │   └── common/           # 业务通用组件（状态徽标、确认框、JSON 查看器...）
│       ├── lib/                  # api client、sse、ws、format、hooks 基建
│       ├── stores/               # Zustand：theme/sidebar/terminal-dock/server-scope
│       ├── styles/               # Tailwind 4 @theme：vesper-midnight 变量、全局 css
│       └── types/                # 跨模块共享类型（proto-gen 或手写 DTO 类型）
│
├── deployments/
│   ├── docker/                   # Central Docker 形态：Dockerfile、docker-compose.yml、entrypoint
│   ├── systemd/                  # vesper-central.service、vesper-agent.service（低权）、vesper-root.service（root Helper）
│   └── installer/                # install-central.sh、install-agent.sh（下载→验签→装→enroll）
│
├── scripts/
│   ├── gen-proto.sh              # buf 生成（唯一写 api/gen 的入口）
│   ├── build.sh / dev.sh         # 构建 / 本地开发（central+agent+frontend 三进程）
│   ├── lint-no-shell.sh          # CI：grep sh -c / bash -c 白名单制（SECURITY §7）
│   ├── check-versions.sh         # 版本基线校验（TECH_STACK §7）
│   └── release.sh                # 打标→构建→签名→SHA256SUMS→release
│
├── tests/
│   ├── integration/              # 跨进程集成：testcontainers PG + 假 agent（内存 gRPC 服务端）
│   ├── e2e/                      # Playwright：登录→enroll→部署→终端→审计 旅程
│   └── fixtures/                 # 测试用 compose 文件、证书、样例数据
│
├── docs/
│   ├── architecture/             # ★ 本次 9 份规划文档（REFERENCE_ANALYSIS.md 为本地研究材料，gitignored）
│   ├── decisions/                # ADR-0001..0015（Proposed，待签核）+ 索引 README
│   ├── reviews/                  # 阶段审查与签署包（PHASE0-CONSISTENCY-REVIEW / PHASE0-SIGNOFF-PACKAGE）
│   └── dev/                      # 开发笔记、运行手册（Phase 1 起）
│
└── vendor/                       # ★ 只读参考（gitignored）
    ├── mini-panel/               # marixdev/mini-panel @ f6e6f82（2026-12-20）
    └── 1panel/                   # 1Panel-dev/1Panel @ 6cfa0b4（2026-12-22）
```

## 2. 职责说明（为什么这么分）

### 2.1 `api/` 独立于两个 backend

- Central 和 Agent **只经 `api/gen` 交换类型**，互不 import 对方 internal——1Panel 双 module 各带一份 dto 的重复是反面教材（core/agent 各一套 request/response 结构体）。
- buf 管 lint + breaking change 检测：契约变更可 review、可 CI 拦截。
- `ops/` 子包按域拆 proto 文件：Phase 2 起 op 数量爆炸（~100+），单文件会失控。

### 2.2 `backend/central/internal/` 的切分逻辑

- **横切基座**（api/auth/rbac/audit/events/config）与**业务域**（task/monitor/alert/servers/credential/...）平级；业务域内部再分 service/repo（沿用 1Panel `app/{service,repo,model}` 分层，但 model/repo 上提到 internal 顶层避免三层嵌套过深）。
- `bridge/` 是 Vesper 特有组件：1Panel 用"整体反代"把浏览器请求转给 agent（同机 socket），Vesper 跨机必须**把 REST 语义翻译成任务派发**，这个翻译层值得显式存在而不是散在 handler 里。
- `agentmgr/` 与 `grpcserver/` 分开：grpcserver 管连接生命周期，agentmgr 管"哪个 agent 在线、派发怎么路由"——重连风暴/双实例踢除等逻辑都在这。

### 2.3 `backend/agent/internal/` 的切分逻辑

- **registry + executor + ops 三件套**是 Agent 的灵魂：registry 声明能力（元数据），executor 提供执行语义（步骤/锁/回滚），ops 提供实现。新模块 = 新增一个 `ops/<域>` 包 + 注册表条目，**不改 transport/executor**——这是 18 模块不烂掉的结构保证。
- **rootd + helper 是 D11 双进程的两侧**：rootd 无业务（验 peer/二次校验/执行/审计四件事，`root-serve` 模式），executor 按注册表特权级透明路由——主进程代码不感知 op 跑在哪一侧；新 root op 只需注册表标 `privilege: root` + Helper 侧校验测试。
- `execx/` 与 `safepath/` 是全 Agent **仅有的两个**对外作用出口（命令执行、路径访问），全部经它俩——安全审计时只需盯住两个包（SECURITY_DESIGN §7）。
- `db/` 管三库初始化 + append-only 迁移（mini-panel `internal/store` 纪律 + 1Panel 分库思想；职责边界与运维策略见 DATABASE_DESIGN §8）。

### 2.4 `frontend/src/features/` 与 18 模块 1:1

- 每模块自包含 `api/`（query hooks + fetch 封装）、`hooks/`、`components/`、`types/`；跨模块只许 import 对方的 `index.ts` 导出（ESLint `import/no-restricted-paths` 强制）。
- 参考 1Panel `frontend/src/views/` 的 15 域切分，但比 views 更彻底：API 调用也收进 feature，防止 axios 散落（1Panel `src/api/` 集中目录 + views 互调的耦合是它的痛点之一）。

### 2.5 `tests/` 顶层 vs 包内

- 包内 `*_test.go`：单元 + 包级集成。
- 顶层 `tests/integration`：**跨进程**场景（真 PG + 假 agent gRPC 服务端 + 真 central 二进制），testcontainers 编排。
- `tests/e2e`：Playwright 跑真浏览器，覆盖 MVP 旅程矩阵。
- 假 agent（`tests/integration/fakeagent`）是集成测试的关键资产：不起真节点就能测派发/进度/取消/reconcile 全链路。

### 2.6 `deployments/` 与 `scripts/`

- installer 脚本承担**第一次信任**（下载→验签→安装→enroll），与升级体系（SECURITY_DESIGN §12）共用校验代码路径。
- `lint-no-shell.sh` 进 CI：制度写进工具（SECURITY_DESIGN §7）。

## 3. 命名与边界规则

| 规则 | 内容 |
|---|---|
| Go module 路径 | `github.com/vesper/vesper/backend/central`、`.../backend/agent`、`.../api/gen`（仓库定名后统一改，Phase 1 第一件事） |
| go.work | 根目录聚合三 module；CI 与本地统一 `go work` 构建 |
| proto 包 | `vesper.v1`；文件级 `option go_package` 指向 `api/gen` |
| REST | `/api/v1/*`；SSE `/api/v1/events`；WS `/api/v1/servers/{id}/terminal` |
| 表名 | snake_case 复数；索引 `ix_<table>_<cols>`；分区表 `metric_samples_YYYYMMDD` |
| op 命名 | `<域>.<名词>.<动词>`：`docker.container.restart`、`file.read`、`ssl.acme.renew` |
| 权限码 | `<域>:<动作>`：`servers:update`、`terminal:exec`、`files:write`、`*.destructive` |
| feature 边界 | feature 间只 import `index.ts`；共享物下沉 `components/common` 或 `lib` |
| vendor | 只读；引用格式 `vendor/<项目>/<路径>` 写进文档与注释 |

## 4. Phase 1 首批落地文件（骨架清单）

```text
go.work
backend/central/go.mod  backend/agent/go.mod  api/gen/go.mod
backend/central/cmd/vesper-central/main.go
backend/agent/cmd/vesper-agent/main.go
api/proto/vesper/v1/{buf.yaml,buf.gen.yaml,envelope.proto,agent_service.proto,enrollment_service.proto}
scripts/{gen-proto.sh,build.sh,dev.sh}
frontend/package.json  frontend/vite.config.ts  frontend/src/app/main.tsx
deployments/systemd/*.service
.gitignore 补全（node_modules、dist、*.log、coverage、/build）
```