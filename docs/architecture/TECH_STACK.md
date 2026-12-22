# TECH_STACK — 技术栈选型与依据

> Phase 0 交付物 3/9。原则：**已定选型不轻换**，每个组件给出「保留 / 替代建议 / 依据」。依据来源：vendor 两个参考项目的源码实证 + 官方文档 + 生态成熟度。

## 1. 前端

| 组件 | 选型 | 结论 | 依据 |
|---|---|---|---|
| 框架 | React 19 + TypeScript 5 | ✅ 保留（已定） | 生态最大；1Panel 用 Vue 证明 SPA 路线成立，Vesper 选 React 是团队偏好问题，无架构冲突 |
| 构建 | Vite 7 + pnpm | ✅ 保留 | 1Panel frontend 同样 Vite（`frontend/package.json` scripts）；pnpm workspace 为未来分包留口 |
| 样式 | Tailwind CSS 4 | ✅ 保留 | mini-panel 用 Tailwind v4 预编译（`internal/web/assets/input.css`），1Panel frontend 挂 `@tailwindcss/postcss`；v4 的 `@theme` CSS 变量正好承载 Vesper Midnight 色板 |
| 组件库 | shadcn/ui + Radix UI | ✅ 保留 | shadcn 源码进仓库（非 npm 依赖），主题化 = 改 CSS 变量，与 Tailwind 4 天然配套；Radix 提供无头可访问性基座。替代方案：Headless UI——放弃，shadcn 已绑定 Radix |
| 图标 | Lucide | ✅ 保留 | shadcn 默认图标集 |
| 路由 | React Router 7（框架模式 vs 库模式：**库模式**） | ✅ 保留 | 运维控制台是重路由 SPA；TanStack Router 是替代项，但 Router 7 库模式足够且资料多。已定（ADR-0007） |
| 服务器状态 | TanStack Query 5 | ✅ 保留 | 轮询/失效/乐观更新是运维面板刚需；配合 SSE 推送做任务进度失效 |
| UI 状态 | Zustand | ✅ 保留 | 只管主题/侧栏/终端 dock 等；与 Query 分工写进 AGENTS.md |
| 表单 | React Hook Form + Zod | ✅ 保留 | Zod schema 同时供前端校验与（经 JSON Schema 导出）API 文档。已定（ADR-0008）：proto 是唯一契约源——op 参数校验以 proto + domain validator 为准，Zod 只做 UI 层 |
| 图表 | ECharts 6 | ✅ 保留 | 1Panel 同样 echarts 6；指标曲线/仪表盘中庸之选。替代：uPlot（超轻）——监控大屏场景 ECharts 交互更全 |
| 终端 | xterm.js 6（@xterm/xterm + addon-fit） | ✅ 保留 | 1Panel frontend 同款（`@xterm/xterm ^6.0.0` + addon-fit）；业界标准 |
| 代码编辑器 | **建议追加：Monaco Editor**（按需加载） | ⚠️ 新增建议 | File Manager 要编辑配置/代码、Compose 要编辑 YAML、Nginx 要编辑 vhost。1Panel 两个都装（monaco + codemirror，`frontend/package.json`），建议 Vesper 只装 Monaco（懒加载 chunk），Codemirror 留给未来轻量场景 |
| HTTP | axios 或 fetch 封装 | ✅ | 建议薄封装 fetch + TanStack Query；SSE 用原生 EventSource |

**前端不引入**：Element/AntD 全家桶（shadcn 覆盖）、Redux（Zustand+Query 够）、i18n 库延后到 Phase 5（先英文 UI + 中文文档；参考项目 14 语言的维护成本是单人项目的反面教材）。

## 2. 后端

| 组件 | 选型 | 结论 | 依据 |
|---|---|---|---|
| 语言 | Go 1.27+ | ✅ 保留 | 两家参考项目全是 Go；单静态二进制部署 = 运维面板的正确形态（mini-panel README 卖点） |
| HTTP 框架 | Gin | ✅ 保留（已定） | 1Panel core/agent 双 Gin（`core/go.mod` gin v1.12）；生态最稳。替代：chi（更轻）/Echo——Gin 中间件生态与招人成本占优，**不换** |
| RPC | gRPC + protobuf（buf 管理） | ✅ 保留（已定） | Central↔Agent 双向流 + mTLS 是 gRPC 主场；1Panel 同场景用 HTTP+socket 反代是因为历史（OSS 只有同机），Vesper 从零做没有理由不拿契约层。已定（ADR-0001） |
| gRPC 代码生成 | buf + protoc-gen-go/grpc | ✅ | `scripts/gen-proto.sh` 统一；`api/gen/` 独立 Go module；**buf lint + buf breaking（对比 main）进 CI**（工程规范 §10.2） |
| Helper 通道 | **gRPC-over-UDS**（`/run/vesper/root.sock`）+ SO_PEERCRED（golang.org/x/sys/ucred） | ✅ | D11 修订（R1）：同二进制双模式（`serve`/`root-serve`），复用 buf 契约白拿 deadline/status/流式；mini-panel 用 JSON over UDS + argv 转换，Vesper 换 gRPC 少一层手搓 |
| Central ORM | **GORM 1.31 + PostgreSQL driver** | ⚠️ 建议 | 1Panel 全 GORM（core+agent）；迁移用 **golang-migrate**（SQL 文件进仓库）而非 gormigrate（自动建表不可 review）。替代：sqlc（纯 SQL 生成）——更严谨但开发速度慢，单人项目前期 GORM 快。已定（ADR-0003） |
| Agent 存储 | SQLite（**modernc.org/sqlite** 纯 Go 驱动）+ 手写 append-only 迁移 | ⚠️ 建议 | mini-panel 用 modernc 保静态编译（`internal/store/store.go` 注释）；1Panel 用 glebarez 也是纯 Go。两者皆 CGO_ENABLED=0 可行，**modernc 社区更大、mini-panel 已验证 30 天监控写入场景**；三库分域（vesper=身份+journal+幂等 / task=任务状态+步骤+日志 / metrics=缓冲+位点，DATABASE_DESIGN §8），迁移学 mini-panel 的 append-only 数组 + 学 1Panel 的分库 |
| 任务调度 | robfig/cron/v3（计划任务）+ 自研任务引擎 | ✅ | 1Panel agent 同款 cron 库（`agent/cron/`）；任务引擎自研（ARCHITECTURE §6），不引入 Temporal 等重器 |
| CLI | cobra + viper | ✅ | 1Panel 同款；`vesper`/`vesper-agent` 子命令（enroll/status/upgrade/...） |
| 日志 | logrus → **建议 slog**（标准库） | ⚠️ 建议 | 两家都用 logrus/sirupsen；Go 1.21+ 标准 slog 零依赖且结构化。建议 Vesper 直接 slog。已定（ADR-0009） |
| 校验 | protobuf validate（buf plugin）+ 手写 domain 校验 | ✅ | mini-panel 的 Argv 白名单思想：校验在 op 边界做一次、做严 |
| Docker | `docker/docker` Go SDK（client）+ **Docker Compose CLI v2**（exec） | ✅ 保留（已定） | 1Panel agent 同时用 SDK（`docker/docker v28`）与 compose-go（解析）；Vesper 按要求走 **compose CLI**（`docker compose ...` argv exec），避免 compose-go 追 v2 语义的坑；SDK 管容器/镜像/网络/卷。**D11 修订配套**：`vesper-agent` 用户不进 docker 组（进组 = root 等价），docker/compose ops 全部标记 root 经 Helper 执行 |
| 指标采集 | gopsutil/v4 | ✅ 保留（已定） | 1Panel agent 同款（`agent/utils/psutil/`）；mini-panel 直接读 /proc 是极简变体。gopsutil 跨发行版稳 |
| systemd | go-systemd/v22（sd-bus 只读状态）+ `systemctl` argv（操作） | ⚠️ 建议 | 读状态走 dbus/sd-bus 或解析 `systemctl show` JSON；**操作一律 argv exec 不走 shell**。mini-panel 全 argv 路线验证过 |
| Nginx | 配置文件模板 + `nginx -t` 预检 + reload | ✅ | mini-panel：vhost 手写配置先 `nginx -t` 再 load、失败恢复（README + `internal/vhost/`）——照这个纪律做 |
| Git | go-git 或 exec git CLI | ⚠️ 建议 exec | 部署场景要的是服务器上真实 git（凭证/credential helper/大仓库）；exec `git` argv，参考 mini-panel 全 argv 纪律。go-git 留给 Central 侧仓库探测（可选） |
| WebSocket（终端/文件流浏览器侧） | gorilla/websocket 或 coder/websocket | ⚠️ 建议 coder/websocket | mini-panel 用 coder/websocket（维护更活跃）；1Panel 用 gorilla。已定（ADR-0010）：浏览器↔Central 走 WebSocket，Central↔Agent 走 gRPC stream 桥接；P1 落地前复查 gorilla 维护状态 |

## 3. 数据库

| 位置 | 选型 | 依据 |
|---|---|---|
| Central | **PostgreSQL 16+** | 已定。多节点指标写入 + JSONB（op 参数/审计载荷）+ 分区表（metrics）；1Panel 同场景用 SQLite 是因为单机，Vesper Central 是聚合点，PG 是正解 |
| Agent | **SQLite × 3 库**：`vesper.db`（业务/缓存/journal）、`task.db`（任务与日志）、`metrics.db`（指标缓冲） | 1Panel 分 5 库的隔离思想（`agent/init/db/db.go`：TaskDB/MonitorDB/AlertDB 分开防写锁互踩）；Vesper 收敛为 3 库够覆盖 Phase 0–5 |
| 迁移（Central） | golang-migrate，SQL 文件版本化进 `backend/migrations/` | 可 review、可回滚 |
| 迁移（Agent） | mini-panel 式 append-only `migrations []string` + schema_version 表 | `internal/store/store.go` 的纪律："Never edit an entry a release has already used" |

## 4. 基础设施与部署

| 项 | 选型 | 依据 |
|---|---|---|
| Central 部署 | 单二进制 + systemd（主）；Docker Compose（次，含 PG） | 1Panel/mini-panel 都证明单二进制是面板类产品的分发正解；Docker 版给自托管玩家 |
| Agent 部署 | 单二进制 + systemd unit；`vesper-agent enroll` 引导 | enrollment 命令一条搞定（RFC-001 §5 流程） |
| 反向代理 | 用户自选（Nginx/Caddy/Traefik）；Central 自带 TLS 兜底 | 1Panel 同策略 |
| CI | GitHub Actions：lint/test/build/proto-gen/release 签名 | mini-panel `.github/workflows/ci.yml + release.yml` 模式（README 描述：gofmt/vet/test/govulncheck + tag 触发签名 release） |
| 发布物签名 | cosign（或 minisign）+ SHA256SUMS | mini-panel：release 内置 key 验签（`internal/update/`、`minisig/`）——照做 |

## 5. 替代方案评估表（被否/延后的）

| 替代 | 用在哪 | 为什么没选 |
|---|---|---|
| chi / Echo 替 Gin | HTTP 框架 | Gin 生态与参考项目验证度更高；换框架收益 < 迁移成本 |
| sqlc 替 GORM | Central ORM | 单人前期开发速度；PG + GORM + migrate 组合成熟。**若 Phase 3 后觉得 GORM 重，可逐 repo 迁 sqlc**（repo 层接口已隔离） |
| WebSocket+JSON 替 gRPC | Central↔Agent | mini-panel RFC-001 的提案路线。gRPC 拿免费契约/流控/状态码/ mTLS 集成；WS 方案要手搓 envelope 协议（RFC-001 §5 那些字段全得自己实现）。**用户已定 gRPC，且论据成立** |
| VictoriaMetrics/Prometheus 替自研指标 | Monitoring | 多一个组件运维成本 + agent 侧拉取模型与"外连"架构别扭；Vesper 规模（≤100 节点、30s 采样）PG 分区 + rollup 够。**Phase 4 若撑不住再引 VM agent 兼容端点**（预留 Prometheus exposition 可选输出） |
| Temporal / asynq 替自研任务引擎 | Tasks | 重依赖（Temporal 要集群或 at least server）；Vesper 任务语义 = 派发到节点 + journal + 回滚，自研 ~2K 行可控（1Panel task.go 证明规模） |
| Headless UI 替 Radix/shadcn | 组件库 | shadcn 已定且源码进仓可控 |
| TanStack Router 替 React Router | 路由 | 已定 Router；库模式够用 |
| uPlot 替 ECharts | 图表 | 交互丰富度优先；uPlot 留给未来低配场景 |
| go-git 替 git CLI | Git Deploy | 服务器侧真实凭证/性能；exec argv |
| NATS/MQ 消息总线 | Central 内部 | 单进程内 channel + PG 队列（tasks 表 SKIP LOCKED）足够；**Phase 5 多 Central 再议** |
| net/rpc+JSON / 裸 length-prefixed proto 替 gRPC-over-UDS | Helper 通道 | mini-panel 是 JSON over UDS + `mpn` argv；gRPC 复用契约+流式+deadline，运行时无新依赖 |
| **root 单进程 Agent + 注册表纪律** 替双进程 | D11 原案（Phase 0 R0） | 省一个进程但 root 常驻面大、docker.sock 天然可达；R1 评审改双进程（+1–1.5 周可接受，ADR-0011） |
| vesper-agent 进 docker 组 替 Helper 代理 docker | Docker 访问 | 进组 = root 等价，等于放弃分权；宁可 Helper 多一跳 UDS |
| rclone 替 Storage Provider 接口 | 备份远端 | rclone 依赖树巨大（mini-panel 的 indirect 清单为证）；Vesper 用接口隔离 + S3 SDK 首选实现（ADR-0015） |

## 6. 第三方许可核对清单（发布前逐项过）

Vesper = AGPL-3.0。直接依赖核对（参考 mini-panel `NOTICE` 的做法，Vesper 建自己的 NOTICE）：

| 依赖 | 许可 | 备注 |
|---|---|---|
| gin-gonic/gin | MIT | ✅ |
| gorm.io/gorm | MIT | ✅ |
| jackc/pgx / lib/pq | MIT / MIT | ✅ |
| google.golang.org/grpc + protobuf | Apache-2.0 | ✅（专利条款，无传染性） |
| shirou/gopsutil | BSD-3 | ✅ |
| docker/docker + go-connections | Apache-2.0 | ✅ |
| creack/pty | MIT | ✅ |
| modernc.org/sqlite | BSD-3 + libc(BSD) | ✅（mini-panel NOTICE 同判） |
| robfig/cron | MIT/MIT（含部分 BSD 依赖链） | ✅ 核对传递依赖 |
| spf13/cobra/viper | Apache-2.0 / MIT | ✅ |
| coder/websocket | MIT（BSD-3 双授权版本注意） | ✅ 核对所选 license 版本 |
| xterm.js | MIT | ✅（1Panel 同款） |
| shadcn/ui + Radix | MIT | ✅ |
| ECharts | Apache-2.0 | ✅ |
| react 全家桶 | MIT | ✅ |
| logrus（若用） | MIT + 传递依赖核对 | 建议 slog 免此事 |
| rclone（Backups 远端） | MIT（云 SDK 传递依赖多） | ⚠️ 大依赖树；已定（ADR-0015）：S3Compatible 实现用 aws-sdk-go-v2 首选 / minio-go 备选；rclone 降为 Phase 5+ 第三实现候选 |

**规则**：AGPL-3.0 项目链接 MIT/BSD/Apache 无问题；**唯一要防的是 GPL 传递依赖**（如某些云 SDK），每次 `go get` 后跑 license 扫描（`go-licenses` 进 CI）。

## 7. 版本基线（Phase 1 锁定）

```text
Go            1.27.x        （与 vendor 两个参考项目同代；三 module 统一 go + toolchain 指令）
Node          22 LTS        （前端构建）
pnpm          9.x
React         19.x
Vite          7.x
Tailwind      4.x
TanStack Query 5.x
Gin           1.12.x        （1Panel 同代）
gRPC-Go       1.8x          （vendor go.mod 显示 grpc v1.84 代际）
protobuf      1.36.x
buf           1.x
x/sys         1.x           （ucred/SO_PEERCRED，Helper 通道；openat2/RESOLVE_BENEATH，LocalStorage jail，DP-3）
google/uuid   ≥1.20         （NewV7；Phase 1 锁精确版本；替代 oklog/ulid）
PostgreSQL    16.x
```

> 锁定动作：Phase 1 第一个 commit 写 `go.mod`/`package.json` 精确版本 + `scripts/check-versions.sh` 校验。**三 module（central/agent/api-gen）统一 `go` + `toolchain` 指令**，go.work 聚合，CI 校验一致性（工程规范 §10.5）。升级走 ADR。