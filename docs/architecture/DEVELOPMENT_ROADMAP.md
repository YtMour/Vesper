# DEVELOPMENT_ROADMAP — Phase 0 至 Phase 5 开发路线

> Phase 0 交付物 7/9。**Phase 1 开工前提：用户确认 §7 的关键架构决策。**

## Phase 0 — 研究与规划（本阶段）

| 项 | 内容 |
|---|---|
| 目标 | 锁定产品范围、技术栈、架构、数据库方向、安全模型、目录与路线 |
| 功能清单 | 无业务功能。允许：目录骨架、规划文档、小型实验代码 |
| 技术依赖 | 无（纯研究） |
| 交付物 | ① docs/architecture/ 9 份文档 ② README.md + AGENTS.md ③ Monorepo 目录骨架 ④ 本路线 ⑤ 待确认决策清单 |
| 验收标准 | 两个参考项目分析全部有源码路径支撑；9 份文档齐；不确定项显式标注；用户确认 §7 决策 |
| 主要风险 | 范围规划过度（对策：MVP 硬切 + 非目标清单）；参考项目结论失真（对策：源码 cite + 待确认标记） |

**Phase 0 内的可选实验**（`tests/integration/` 或 scratch，不进主干）：

1. **proto POC**：buf 生成 + Go 双向流收发（验证 `Connect(stream) returns (stream)` 形态与 mTLS 握手）。
2. **mTLS enrollment POC**：自签 CA → 签发客户端证书 → Go gRPC mTLS dial（验证 SAN 身份提取）。
3. **React shell POC**：Vite + Tailwind 4 `@theme` 落 Vesper Midnight 色板 + shadcn 初始化 + 路由骨架。
4. **PG 写入压测**：100 agent × 30s 采样的 metrics COPY 写入量级验证（rollup 策略输入）。

## Phase 1 — 基座（Foundation）

| 项 | 内容 |
|---|---|
| 目标 | **一条端到端垂直切片打通**：浏览器登录 → 添加服务器 → agent enroll → mTLS 长连 → 心跳 → 派发一个无害任务（`sys.info`）→ 任务日志回流 → 审计留痕 |
| 功能清单 | Monorepo 工程化（go.work/pnpm/CI/lint/no-shell lint）；proto 契约 v1（信封/Hello/Heartbeat/Dispatch/Progress/Result/Enrollment + **root Helper 的 PrivilegedService**）；Central：Gin+REST 骨架、session 认证+CSRF+throttle、RBAC 四角色、servers/enrollments/agents/certificates、任务管线（PG 队列+dispatcher+状态机+unknown/reconcile+**DispatchTask 必应答**）、审计中间件、SSE events、settings、**metrics 批量接收（协议+入库+48h 保留）**；Agent：**双进程骨架（D11 修订）**——`vesper-agent` 低权用户 + root Helper（UDS gRPC + SO_PEERCRED 白名单 + 二次校验 + root 审计 + 串行化）+ systemd×2 + 安装器建 vesper-agent 用户 + helper canary op；transport（重连/退避/journal/reconcile）、executor（步骤机/锁/超时/回滚栈）、registry（首批 ops：`sys.info`、`sys.uptime`、`sys.disk`，全非特权）、metrics 采集环+缓冲、config/enroll CLI；前端：AppLayout+路由+登录+服务器列表+任务中心+审计页；systemd/Docker 部署脚本雏形 |
| 技术依赖 | Go 1.27、Gin、gRPC+buf、x/sys(ucred)、PG16、GORM+migrate、modernc/sqlite、React19+Vite7+pnpm+TW4+shadcn+Query+Zustand+Router |
| 交付物 | 可安装的双二进制（agent + rootd 双 unit）+ enroll 一键脚本 + CI（lint/test/build/proto-gen/breaking-check）+ 集成测试（testcontainers + 假 agent + **伪 uid peer 测试**）+ E2E 一条旅程 + docs 更新 |
| 验收标准 | ① 2 台真机 enroll，杀 Central 重连任务状态正确（unknown→reconcile）② 重复派发同 idempotency_key 不二次执行 ③ revoked 证书拒连 ④ 每个写操作有审计 ⑤ agent idle RSS ≤ 30MB ⑥ enrollment token 重放被拒 ⑦ E2E：登录→加机器→跑任务→看日志→查审计 全绿 ⑧ **主进程以 vesper-agent 用户运行，root canary op 经 Helper UDS 执行，伪 uid 调用被拒，rootd 挂时快速失败降级** ⑨ metrics 批量入库+断网续传+去重 |
| 主要风险 | 任务状态机与 reconcile 语义复杂（对策：状态机先写测试再写实现，抄 RFC-001 §14 故障矩阵）；proto 契约反复（对策：Phase 0 实验先验证流形态；契约变更走 ADR）；前后端并行节奏（对策：REST 契约先行，前端 mock server 起步）；**双进程编排复杂度（对策：Helper 只做四件事，Phase 1 零业务 root op，canary 走测试）** |

### Phase 1 进度日志

> 按提交顺序记录已完成块 + 证据。滚动更新。

| 块 | 提交 | 证据 |
|---|---|---|
| 治理（CHARTER + 15 ADR） | `7035927` | ADR-0001..0015 Accepted 2026-12-22 |
| 契约 v1 + 三 module 骨架 | `5e87f12` | buf lint clean；go.work 聚合；`go build ./...` 全绿 |
| Central 骨架（config/db/pki/enrollment/gRPC/REST healthz） | `cf80450` | 单测 + enroll 单测 |
| Agent 骨架（config/store/enroll CLI/serve） | `03bca5f` | store 单测；enroll 冒烟 |
| Enrollment 服务端 + 冒烟修复 | `d570d17` `ea5e39d` | enrollment 集成测试；`.smoke/` 冒烟脚本化 |
| 控制平面（stream/Hello/心跳/journal 锚点/dispatch/reconcile/cancel/metrics ack/audit batch 去重/重连+revoked 拒绝） | `5888738` `385b345` `cfd2311` | 集成 4 测试全绿；E2E 冒烟：serve→connected→heartbeat→kill→disconnected |
| Agent 任务引擎（ops.proto P1 op 契约 + journal + opregistry + executor 五路 reject + StreamSender） | `ed63c88` | executor 5 单测（sys.info e2e/unknown/duplicate/capacity/lock）+ journal 回环 + registry |
| Central 任务引擎（创建/幂等/派发/状态机/sweeper/journal reconcile/REST tasks） | `23fd013` | 集成 5 测试全绿（含 TestTaskEngineDispatchToResult） |
| **全链路 E2E**（REST→派发→真 agent 执行→结果落库） | 本块 | 见下 |
| Metrics 管线（agent 采集环+刷批器+断网续传；central ingest+labels_hash 去重+48h sweep；心跳 Inventory 实值） | `380d9c1` + windows 参数序修复 | 集成 5/5（入库/去重/sweep）；真机冒烟：2s 采样→3s 批次→PG 行，disk.used_pct=91% 实值，8 批无丢 |
| **rootd Helper**（ADR-0011 P1：rootd 进程 UDS gRPC + SO_PEERCRED 白名单 + canary.whoami + JSONL 审计 gen/seq/32MB 轮转/1MB reserve + agent rootdclient 路由 + audit tailer→RootdAuditBatch + 心跳 helper 探针/audit cursor + `rootd.Run` 共享体 + `vesper-agent root-serve` 单二进制双进程 + systemd×3 + install-agent.sh；windows 用 passthrough dialer 绕开 drive-colon target 解析） | `38758cd` `691faca` `e71061c` | rootd 4 单测（audit 轮转/续写/canary 回环/白名单拒绝/尾递）+ executor 3 单测（root 路由/helper_unavailable 快失败/helper 失败）+ 集成 5/5；真机冒烟：REST→agent→UDS rootd→canary 结果→审计 JSONL→tailer→central `audit_logs`（source_event_id 去重）全链路闭环；root-serve 跨进程续写 audit state（seq 12 接续）；心跳 canary 探针 10s TTL |
| Web auth + RBAC + REST + SSE（authsvc：argon2id + session（cookie=32B random，库存 SHA-256）+ CSRF 双提交 + 登录 throttle 10/5min + 四内置角色权限码 seed + bootstrap admin；REST：servers CRUD/agents/enrollments/tasks+cancel/audit/metrics-latest/SSE /events；REST 审计钩子每写操作一行 audit_logs） | `c5c92d2` | authsvc 3 单测（argon 回环/seed+login+logout/throttle）+ REST 3 集成（未认证 401/servers CRUD+审计 action+CSRF 拒绝/RBAC viewer 403）；活体：curl login→me→servers→REST 派发 sys.info succeeded→SSE 收 task.state 双事件→audit 含 post.servers/post.tasks |
| 前端壳（React 19 + Vite 7 + TS + Tailwind 4 `@theme` Vesper Midnight 色板落地 + TanStack Query + Zustand + Router 7；登录/服务器列表+创建+token 签发/服务器详情/任务中心+派发+取消/审计页；shadcn 风格基元） | `4dbd5e8` | pnpm build 绿（tsc + vite 98 modules，902ms）；dev proxy /api→:8080 |
| CI + E2E 旅程（ci.yml：version gate + gofmt/vet + golangci-lint×2 + tests + buf lint/breaking + pnpm build + E2E job；scripts/e2e-journey.sh 自包含旅程；deploy/docker central 镜像+compose；修复：argv[0] vesper-rootd 默认 root-serve + config 双命名 env） | `857fe8f` | **E2E JOURNEY PASSED**（windows/MSYS 本地跑通，同脚本门 CI）：docker PG→central→REST login+CSRF→token→enroll（CSR/P-256/证书）→rootd+agent mTLS 长连→派发 sys.info+canary.whoami（root 车道）→双 succeeded→REST 审计+rootd 尾流断言 |

**全链路 E2E 证据（2026-12-22，Windows 开发机，PG 容器 + 真双进程）**：

- `POST /api/v1/tasks {op: sys.info}` → 201 → 派发 → agent 执行 → `succeeded`，全程 ~20ms（dispatched_at→finished_at）；result 落 `tasks.result`：`{"hostname":"DESKTOP-S2IHKI9","platform":"windows","cpuCount":"32","osInfo":"windows"}`
- `sys.disk {path:"/"}` → succeeded，真实磁盘数据（184GB total）
- 同 idempotency_key 重放 → `replayed: true` 同任务 ID，不二次执行
- `ghost.op` → 400 `taskengine: unknown op`
- agent 侧：vesper.db journal 行 + task.db 镜像 + idempotency 表（单测覆盖回环）

**Phase 1 验收对照（2026-12-23 收口，证据 = 测试/活体/实测）**：

| # | 验收项 | 证据 | 状态 |
|---|---|---|---|
| ① | 2 台真机 enroll + 杀 Central 重连任务状态正确 | reconcile/journal 续传集成测试（fake agent）+ 开发机真 agent 断连重连 | 机制 ✓；**双真机待 linux 复测** |
| ② | 重复派发同 idempotency_key 不二次执行 | 集成测试（replayed 同 ID）+ 活体冒烟 | ✓ |
| ③ | revoked 证书拒连 | `TestControlPlaneReconnectAndRevokedCert`（reject `cert_revoked`） | ✓ |
| ④ | 每个写操作有审计 | REST 审计中间件（活体：post.servers / patch.servers/:id / post.tasks）+ rootd JSONL 尾流 + 任务结果审计 | ✓ |
| ⑤ | agent idle RSS ≤ 30MB | 实测 **24.4 MB**（windows，心跳 3s + metrics 2s；linux 基线更低） | ✓ |
| ⑥ | enrollment token 重放被拒 | 集成测试（consume + uses 上限） | ✓ |
| ⑦ | E2E：登录→加机器→跑任务→查审计 全绿 | `scripts/e2e-journey.sh` **PASSED**（windows/MSYS，同脚本门 CI） | ✓ |
| ⑧ | 低权主进程 + root canary 经 Helper UDS + 伪 uid 拒 + rootd 挂快失败 | canary.whoami 经 UDS 活体 ✓ + SO_PEERCRED 白名单单测 + helper_unavailable 快失败单测 | 机制 ✓；**linux 伪 uid/双 uid 待真机复测** |
| ⑨ | metrics 批量入库 + 断网续传 + 去重 | chunk 10：批量接收 + agent 缓冲环 + server_id+metric+labels_hash+ts 去重 + 48h 保留 | ✓ |
| ⑬ | UDS/socket 权限（0660 sock + 0750 目录 + vesper-agent 组） | install-agent.sh + rootd.Run chmod 落盘 | 部署级 ✓；**真机组成员待复测** |
| ⑭ | 容量保护（审计 reserve） | 1MB reserve → `audit_capacity` reject + 心跳容量字段（单测） | ✓ |

**待真机复测清单**（Phase 1 收口前在 linux×2 跑一遍）：① 双机 + 杀 central；⑧ SO_PEERCRED 伪 uid 拒绝 + rootd 独立 root 用户；⑬ RuntimeDirectory 组权限。脚本即 `scripts/e2e-journey.sh` + `deploy/docker/docker-compose.yml` + install-agent.sh。

> 待确认: 验收 ①「杀 Central 重连任务状态正确」目前只验证到断线重连+revoked 拒绝（集成测试），**任务进行中杀 Central** 的 reconcile 路径要靠 metrics/journal 重发联测覆盖——排进 ⑬⑭ 前的补测。

> 待确认: rootd 白名单的 windows 降级——SO_PEERCRED 是 linux 内核特性，windows 开发机回退到 socket 属主进程身份（`peer_other.go`，冒烟里 peer_uid 是 SID 串）；生产 linux systemd 走 `peer_linux.go` 的真 ucred。验收 ⑧「伪 uid 调用被拒」要在 linux 真机上用双 uid 复测。

**已知债务**：go.mod `go 1.26.0`（TECH_STACK 基线 1.27+，工具链 1.26.4 先行）；`ecdsa.PublicKey.Equal` 指针/值比较 quirk（测试用 D.Cmp 绕开）；ops.proto 的 TaskProgress 第 2 字段占位（P2 补 step 序号）。

## Phase 2 — 核心运维（Core Ops）→ **MVP 达成**

| 项 | 内容 |
|---|---|
| 目标 | Docker/Compose/文件/服务/终端/监控六大模块落地，Dashboard 可用，MVP 验收 |
| 功能清单 | **Docker**：容器/镜像/网络/卷全操作+日志流+stats；**Compose**：项目 CRUD+up/down/pull+YAML 编辑+版本回退；**Files**：jail 配置+读写+分块传输+权限+Monaco 编辑+回收站(可选)；**Services**：systemd 单元管理+journalctl 日志；**Terminal**：**独立会话模型（D5 修订：租约/idle+absolute 双超时/五路关闭/close_reason/审计，不走任务管线）**+ WS 桥 + **Helper 派生 pty** + 终端 dock；**Monitoring**：采集环+批量上报+PG 入库+**5m rollup**+基础曲线+Dashboard 卡片；**Tasks 深化**：日志流式、取消、批量父任务；**Helper 迁入**：docker/compose/systemd/pty/文件写全部标 root 经 Helper（agent 用户不进 docker 组）；前端：服务器 scope 切换器+六模块页面 |
| 技术依赖 | docker SDK、compose CLI、creack/pty、gopsutil、coder/websocket、Monaco、xterm.js |
| 交付物 | MVP 安装包（central+agent+rootd+installer）+ 用户文档初版 + 安全自查（SECURITY_DESIGN §1/§2/§6/§7 逐条过） |
| 验收标准 | PRODUCT §4 的 MVP 口径：2 台真机完成「接入→部署 compose 应用→改文件→开终端→看监控→查审计」；拔 Central 节点服务照常；重连 reconcile；终端并发 5 会话不串流、idle 到期自动关、kill 有审计；文件上传 1GB 断点续传或明确失败；agent RSS 预算守住；**`vesper-agent` 用户不在 docker 组也能管容器（全走 Helper）**；终端会话关闭原因正确落审计 |
| 主要风险 | 文件/终端流控与背压（对策：先小文件+64KB 分块，压测后调）；compose CLI 版本差异（对策：检测 `docker compose version` 下限，能力协商）；pty 安全面扩大（对策：租约+独立权限码+审计先行）；模块并行开发冲突（对策：按 §2 模块卡片六切面拆分）；**root op 迁入 Helper 的回归面（对策：executor 透明代理，op 实现不动只改注册表标记，逐域迁移逐域验收）** |

## Phase 3 — 站点与部署（Web & Deploy）

| 项 | 内容 |
|---|---|
| 目标 | 网站/证书/Git 部署/数据库四模块，覆盖"从 git push 到线上站点"全链路 |
| 功能清单 | **Nginx/Websites**：站点 CRUD、vhost 编辑（`nginx -t` 预检+失败恢复）、反代、访问日志；**SSL**：ACME 账号+DNS provider（HTTP-01/DNS-01）、自动续期调度、证书推送给站点、到期预警（先站内横幅）；**Git Deploy**：deployment 配置、webhook、deploy.run 组合任务（pull→build→up→健康检查→回滚）、历史；**Databases**：MySQL/PG/Redis 实例、库/用户、备份任务、远程访问开关 |
| 技术依赖 | lego（ACME）、DNS provider SDK（Cloudflare 先行）、git CLI、mysqldump/pg_dump/redis-cli |
| 交付物 | 四模块 + 站点迁移文档 + 证书续期演练脚本 |
| 验收标准 | ① 新域名 10 分钟出 HTTPS 站点 ② 证书 30 天窗口自动续期且失败有告警(站内) ③ webhook push → 自动部署 → 故意失败 → 一键回滚 ④ 数据库备份可恢复演练通过 ⑤ vhost 写坏被 `nginx -t` 拦住不上线 |
| 主要风险 | DNS provider 碎片化（对策：先 CF + 通用 RFC2136，其余排期）；ACME 续期边缘情况（对策：lego 成熟度 + 到期双保险告警）；nginx 发行版差异（对策：Debian/Ubuntu 先行，EL 跟进；mini-panel 的钉版本策略参考）；回滚语义（对策：文件级快照先行，不承诺万能回滚） |

## Phase 4 — 可靠性（Reliability）

| 项 | 内容 |
|---|---|
| 目标 | 告警/备份/计划任务/权限深化，"装完能忘、坏前有声" |
| 功能清单 | **Alerts**：规则引擎+事件去重+通道（email/Telegram/Webhook）+静默+ack；**Backups**：Central 自备份（PG+pki+config）+节点备份任务（compose/站点/DB/卷 → 本地+S3）+恢复向导+MANIFEST 签名；**Storage Provider 接口落地（D15 修订）**：`LocalStorage` + `S3Compatible` 双实现（接口 Phase 1 已定型）；**Schedules**：cron 计划任务全模块接入；**批量任务**：canary/并发度/stop-on-failure；**权限深化**：server grants UI、自定义角色、API Key 完善、会话管理、终端 run_as 用户映射；**Monitoring 完整**：1h rollup+保留清理+进程/容器级指标；审计检索强化+导出 |
| 技术依赖 | SMTP、aws-sdk-go-v2（S3Compatible 实现，ADR-0015；rclone = Phase 5+ 第三实现候选）、robfig/cron 深化 |
| 交付物 | 告警/备份用户文档 + 灾备演练手册（Central 重建流程） |
| 验收标准 | ① 拔网线/杀进程/磁盘满三场景告警可达 ② 备份→删库→恢复演练通过（含 S3 目标）③ Central 全丢重建：新 PG + enroll 重连 + inventory 重拉，历史监控/审计按保留策略存续 ④ 100 节点模拟压测：指标写入 p95、rollup 作业时长、dispatcher 吞吐达标 ⑤ 自定义角色+grants 生效 |
| 主要风险 | 告警风暴（对策：fingerprint 去重+聚合窗口+静默）；恢复演练变成纸面功夫（对策：演练脚本化进 CI nightly）；S3 依赖树膨胀（对策：ADR-0015 已定 Provider 接口 + S3 SDK 首选，go-licenses 扫描守门）；rollup 作业与查询路由正确性（对策：对拍测试） |

## Phase 5 — 打磨与 GA（Polish & GA）

| 项 | 内容 |
|---|---|
| 目标 | 安全审计、升级体系、体验打磨、1.0 发布 |
| 功能清单 | **Agent 升级体系**：签名产物、`vesper-agent upgrade`、版本/能力协商完善、分组灰度；**安全**：外部渗透/自审计（SECURITY_DESIGN 全清单）、Passkey、审计哈希链(评估)、re-auth 敏感操作；**体验**：空状态/错误态/移动端响应式、i18n 框架(中英)、onboarding 向导；**工程**：govulncheck/license CI、性能基线回归、文档站；**发布**：签名 release + SHA256SUMS + 安装器体验（curl | sh） |
| 技术依赖 | cosign/minisign、go-licenses、Playwright E2E 矩阵 |
| 交付物 | v1.0.0 + 迁移指南 + 安全白皮书（脱敏版）+ Demo 环境 |
| 验收标准 | ① 升级链路：1.x agent 灰度升级失败可回退 ② 安全自查全过（§8 十二题逐条）③ E2E 矩阵（Chromium/Firefox/WebKit × 桌面/移动）绿 ④ 100 节点 30 天稳定性 soak 通过 ⑤ 文档站齐全 ⑥ 安装→首台服务器在线 < 15 分钟 |
| 主要风险 | GA 前范围回流（对策：Phase 5 只进 P4 优先级清单）；升级兼容性（对策：协议版本窗口 + capability 协商 + 迁移备份）；单人 QA 带宽（对策：E2E 矩阵 + soak 自动化） |

## 时间估算（单人，供参考不承诺；R1 修订后含双进程增量）

| Phase | 估算 | 备注 |
|---|---|---|
| 0 | 1–2 周 | 本文档即主体（R1 修订 + 15 份 ADR 已含在内） |
| 1 | **5–7 周** | 基座 + 垂直切片 + 双进程骨架（+1–1.5 周），最枯燥也最关键 |
| 2 | 6–8 周 | 六模块并行度最高 + root op 迁入 Helper |
| 3 | 5–7 周 | 四模块，外部依赖多 |
| 4 | 4–6 周 | 告警/备份/压测 |
| 5 | 4–6 周 | 安全+打磨+发布 |
| 合计 | **~7–9 个月** | MVP（Phase 2 末）约 **3.5–4.5 个月** |

## 7. 关键架构决策（R1 评审后状态）

> 2026-12-22 评审（R1）：总体方案认可；**D5/D6/D11/D15 按下表修订**，其余 11 项按默认确认。全部落 `docs/decisions/ADR-0001..0015`（状态 Proposed，最终确认后转 Accepted）。

| # | 决策点 | 结论 | 备选（被否） | 影响 |
|---|---|---|---|---|
| D1 | Central↔Agent 传输 | **gRPC 双向流 + mTLS，Agent 外连** | WS+JSON 信封（RFC-001 提案路线） | 全局；proto 契约、重连、背压 |
| D2 | Agent 身份与证书 | **per-agent 客户端证书**，SAN 绑 agent_id，enrollment token→CSR 签发，Central CA 自管 | 共享 token + TLS（弱）；外部 CA | enrollment、吊销、轮换全流程 |
| D3 | ORM/迁移 | Central **GORM+golang-migrate**；Agent **纯 SQL+append-only 迁移**（三库职责/WAL/限额/损坏恢复见 DATABASE_DESIGN §8） | 全 sqlc；全 GORM | 开发速度 vs 严谨度 |
| D4 | 文件传输通道 | 小操作走控制流关联，大文件独立 stream 分块 | 全走独立 stream | Agent transport 复杂度 |
| D5 | 终端链路 + **会话模型**（R1 修订） | 浏览器 WS ↔ Central 桥 ↔ Agent stream；**独立会话实体**：租约(60s 单次)/idle 15min/absolute 4h/五路关闭/close_reason 审计，**不走任务管线**；pty 由 Helper 派生 | Agent 直连；复用任务管线 | 终端模块、权限、审计、DATABASE_DESIGN §5b |
| D6 | 监控存储（R1 修订） | **自研 PG 分区+三层 rollup，分阶段**：P1 协议+模型+缓冲+接收+48h 保留，P2 rollup 5m+曲线，P4 rollup 完整+容器级指标；预留 Prometheus exposition | VictoriaMetrics/Prometheus 直接上；P1 全量实现 | 部署复杂度 vs 扩展上限；ARCHITECTURE §7.1 |
| D7 | 前端路由 | React Router 7 **库模式** | TanStack Router | 前端骨架 |
| D8 | 参数校验源 | **proto 为准**，Zod 仅 UI 层 | Zod 双源 | 契约纪律 |
| D9 | 日志库 | **slog**（标准库） | logrus（两家参考同款） | 全局依赖 |
| D10 | WS 库 | coder/websocket | gorilla/websocket（1Panel 同款） | 终端模块 |
| D11 | Agent 权限模型（R1 修订） | **低权限主进程 + root Helper 双进程**：UDS gRPC + SO_PEERCRED 白名单 + 固定 typed op + Helper 侧二次校验 + root 审计；分阶段迁入（P1 骨架/P2 docker 等/P3 web 域/P4 backup/P5 精细化） | root 单进程 + 注册表（R0 原案）；net/rpc+JSON 通道 | Agent 架构、安装、安全叙事、Phase 1 工时 |
| D12 | Go 工程形态 | **go.work 聚合三 module**（central/agent/api-gen），统一 go+toolchain 版本 | 单 module 多 cmd | 依赖边界 |
| D13 | MVP 切面 | Phase 1+2 = MVP（Docker/Compose/Files/Services/Terminal/Monitoring/Dashboard） | 更小（砍 Terminal）或更大（+Nginx 基础） | 首版交付时间 |
| D14 | 数据库 id | **UUIDv7** 全表统一（PG+SQLite），proto 以 string 传输 | bigint 序列 | 全表主键风格 |
| D15 | 备份远端（R1 修订） | **Storage Provider 接口先行**（`Put/Get/List/Delete/Stat`+能力探测），实现 `LocalStorage` + `S3Compatible`（S3 SDK 首选）；接口 P1 定型、Local P2、S3+业务 P4。**DP-3 决议（2026-12-22）**：key 即对象 ID；LocalStorage 用 openat2 RESOLVE_BENEATH（回退 dirfd+O_NOFOLLOW） | rclone 全量（mini-panel 路线）；直接写死 S3 | 依赖树、可测试性、ADR-0015 |

**配套工程规范**（R1 补充，落 ARCHITECTURE §10 + AGENTS.md）：proto 唯一契约源 + Buf breaking check 进 CI；断线恢复三件套（DispatchTask 必应答 / journal reconcile / 幂等执行，at-least-once + effective exactly-once）；UUIDv7；三 module Go 版本统一 + check-versions.sh；vendor 只读铁律。

ADR 全部确认 → Phase 1 开工。
## 8. Phase 1 验收状态（2026-12-23，Linux 单机验收专项）

> 验收专项 = Phase 1 的部署/安全/故障/容量/资源五个切面在真实 Ubuntu 24.04 上的闭环。
> 报告：`docs/LINUX_ACCEPTANCE_REPORT.md`（总）+ `LINUX_DEPLOYMENT_GUIDE.md` + `LINUX_SECURITY_TEST_REPORT.md` + `LINUX_FAILURE_INJECTION_REPORT.md`；证据：`.ops/evidence/phase{B,C,D,E,F}.md`。

### 8.1 已交付

| 切面 | 内容 | 状态 |
|---|---|---|
| A 部署前检查 | repo review、CI 四条流水线全绿、Linux 交叉编译、install/start/stop/uninstall、systemd units/users/groups、rootd 启动、DB 迁移、MSYS 路径审计 | ✅ |
| B 真实部署 | fresh Ubuntu 24.04、compose（central+PG）、migrations、agent 用户、rootd unit、UDS、socket 实文件权限、agent 连接、浏览器登录、自恢复 | ✅ |
| C 权限安全 | C1 agent 隔离、C2 SO_PEERCRED 8 格矩阵（含 nobody 文件层拒绝 + 666 socket 穿透到 peer 层）、C3 UDS 0660 root:vesper-agent + RuntimeDirectory、C4 enrollment/撤销/重放/绑定 | ✅ |
| D 任务审计 | sys.info + canary.whoami + canary.mark（新 safe write op）全链：dispatch→accept→authorize→return→converge，correlation_id 三跳串联，rootd intent/result 对，幂等重放 | ✅ |
| E 故障恢复 | E1 agent 重启、E2 rootd kill -9（孤儿 intent + 3s 拉起）、E3 central 重启（审计游标 + 无重复）、E4 tc/iptables 故障 | ✅（E4 见报告） |
| F 容量并发 | F1 **物理预分配**（O_EXCL + ftruncate 封顶 quota，VPS 实测 1MB）、F2 75/90/100 梯度（Go 测试 + VPS 专用目录实弹）、F3 并发准入（200 goroutine 恰好 9 胜 + 50 并发服务端检查点 + 序列化锁语义） | ✅ |
| G 资源稳定 | 五状态采样（idle/longconn/collecting/executing/sustained）：RSS/CPU/DB conns/审计增长/延迟 | ✅（`.ops/g-phase.sh`） |

### 8.2 验收期修复（全部已提交）

| Commit | 内容 |
|---|---|
| b85b4dc | .reserve 清 setgid 继承位（2750 父目录泄漏） |
| f0d6467 | peer_linux.go raw.Control errcheck（linux build tag 的 CI 盲区） |
| cde3503 | golangci-lint v2 配置（exclusions 在 linters 下）+ 全量清零 |
| 1c731ea | canary.mark safe write op + peerprobe 验收工具 |
| ae8a7f5 | agent serve-mode op 注册表补 canary.mark |
| f2ed8e9 | **物理预分配** + F2/F3 容量测试套件（检查点式并发测试 + 序列化锁语义钉死） |
| 726dd41 | revoke REST 端点 + session_id 审计链传导 + peerprobe raw-params |
| ef8bfb3 | rootd standalone 入口读 admission quota（F2 64KB 盘静默失效坑，review #15） |
| e667423 | **central jsonb params wrap + 逐条兜底**（E3 实弹抓出 22P02 整批陪葬 8 条） |
| 051bb52+5ef11ce+7e3b8c9 | g-phase.sh 采样器三连：AUDIT_DIR 默认路径 / pct_cpu 100× 公式 + pg_conns 引号 / CSRF re-login（ops 工具，非产品路径） |

### 8.3 Follow-up markers（P2 承接，验收期发现不扩scope）

| # | 项 | 出处 |
|---|---|---|
| 1 | 任务路由 `Order("id DESC")` 取 newest agent，`current_agent_id` 只写不读 | agent-1 issue ② |
| 2 | re-enroll supersede 不 evict 活流（旧连接断前仍可 dispatch） | issue ③ |
| 3 | leaf 有效期 90d 常量无 knob（到期/续期只能短 CA 模拟） | issue ⑤ |
| 4 | audit REST 无 cursor/filter（oldest 100） | issue ⑦ |
| 5 | reserve `channel=reserve` 转发未实现（agent 只读 audit_state.json 快照，无 events.jsonl reader） | ADR-0011 §139 |
| 6 | s.mu 全局锁跨执行（P1 lock key 语义，粗于 per-op key；拒绝路径在 handler 运行期间排队） | F3 测试钉死 |
| 7 | E4 netns+veth 变体（tc/iptables 已覆盖） | E 任务书 |
| 8 | 终端 orphan PTY 回填（P1 lanes_unsupported，PTY 是 P2 Helper 派生） | E2 |
| 9 | ~~E3 窗口 8 条回填~~ **已执行闭合**（meta `rootd_audit_offset` 71493→54204 → 重发 99 → PG 0→8 行 + dedup 244\|244，wrap 实弹生效） | E3 22P02 |
| 10 | ~~E4 transport error 日志捕获窗~~ **E4b 40s 分区闭合**（stream error → backoff 1s→2s → metrics retry → 0.6s 重连） | E4/E4b |
| 11 | ~~**ack-on-failed-insert**~~ **M2.0 闭合**（c7c7568）：AuditAck +failed_seqs（proto additive），central 记双路径失败 seq，tailer in-flight 窗口回拨重发 + 3 次 park 防钉死；红绿测试 3 个 | E3 |
| 12 | ~~僵尸 `running` task~~ **M2.0 闭合**（cee5712）：sweep step 4 双条件收割（>24h **且** agent 无活流——非纯时间判据，活 agent 慢任务永不误杀）+ swept_stale 错误码；5 个单测 | E2 |
| 13 | ~~truncateOldest 单 gen~~ **M2.0 闭合**（413f0ef）：100% last resort truncate 失败 + gen==1 → Rotate（seal+fsync）再 truncate；牺牲对象=已封存老 gen，live trail 续写不断；红绿测试 2 个 | F2b |
| 14 | ~~rotation 窗口监控盲点~~ **M2.0 闭合**（f5e715d）：StateSnapshot +gens_on_disk；truncate 时 tier<75 发平衡态 warn；runbook 告警规则（truncated_gens_total 增量>5/h 且 tier<75）随 M2.6 文档批落 | F3 |

### 8.4 Phase 2 入口条件

- [x] CI 四流水线绿（proto/frontend/e2e/backend）
- [x] E2E Playwright 绿
- [x] Linux 单机部署 + 安全验收（本报告）
- [ ] **Phase 2 第一块：docker/container op 迁入 Helper**（D11 分阶段迁入的 P2 步）+ terminal（D5 独立会话模型）


---

## 9. Phase 2 计划（2026-12-23 规划轮，待 owner 确认开工）

> 规划文档五件套：`docs/PHASE2_IMPLEMENTATION_PLAN.md`（主文档：基线冻结/里程碑/依赖/风险）· `PHASE2_OPEN_ISSUES.md`（#11-14 七要素）· `PHASE2_DOCKER_DESIGN.md`（2-A 22 op + 2-B 10 op）· `PHASE2_TERMINAL_DESIGN.md`（2-C，ADR-0005 实施蓝图）· `PHASE2_TEST_PLAN.md`（2-D 单机验收矩阵）。

### 9.1 Baseline Freeze

验收提交 **4042c88**（§11 签核）+ 基线头 **644a8c5**（sidecar flake 修复）。CI runs 7→25 窗口内 5 个 failure 全闭环（4 早期首跑 + 1 TempDir flake）。产品修复链 b85b4dc→e667423；ops 链 051bb52→5ef11ce→CSRF（7e3b8c9）；5ef11ce「双份反斜杠」勘误经 od -c 复核落 ACCEPTANCE §7。E+F+G 证据 7e3b8c9（phaseE/F/G.md + 17 captures）。markers #1-14 冻结：#9/#10 closed，#8 由 T4.11 闭合，#11-14 入 M2.0。

### 9.2 里程碑

| M | 内容 | 验收门 |
|---|---|---|
| M2.0 | quick-win 批（#11 AuditAck failed_seqs / #12 sweeper stale 收割 / #13 单 gen rotate 兜底 / #14 监控补齐）+ **execx/safepath 基座** + lint-no-shell CI 卡点 | T6.5-T6.8 回归 + CI 绿 |
| M2.1 | Docker 基础能力 7 op（owner 授权裁剪：info/container list/inspect/start/stop/restart/stats；proto docker.proto + rootd SDK 子包 + validator + 权限码 + REST；create/特权门留 M2.2 安全评审） | T1.1-T1.8 + T2.1-T2.5 子集 |
| M2.2 | Compose 10 个（compose.proto + execx argv + validate 三层 + 版本回滚 + compose_projects/file_versions 表） | T3.1-T3.8 |
| M2.3 | Terminal D5（lease/WS 桥/rootd pty/五路关闭/denied 审计/kill API——TERMINAL_DESIGN T.12 五步） | T4.1-T4.14 |
| M2.4 | 前端：DockerPage + ComposePage + 终端 dock（xterm.js + Zustand） | T4.15 + E2E ×3 |
| M2.5 | 单机集成验收（TEST_PLAN 全矩阵，✅/🔶/🔲 三态） | P2_ACCEPTANCE_REPORT |
| M2.6 | 收尾：roadmap §9 完结 + markers 更新 + 签核 | — |

顺序：M2.0 先行（#12 是长任务前置；execx/safepath 是 compose 依赖）→ docker 先于 terminal（rootd 装配一次成型；terminal 最高危按钮在硬化后进场）。

### 9.3 范围纪律

**进**：docker 22 op + compose 10 op + terminal 全链 + M2.0 + execx/safepath。**不进**：M5 网站/nginx（Phase 3）、容器 exec/build/commit/prune、exec op（terminal:exec 地盘）、TaskChunk 流式契约（留 M12 P4）、会话 resume/多路复用/录制 UI（Phase 4-5）、compose-go（CLI argv exec）、已签 ADR 改动（全 additive）、第二台 VPS 必要前提（T8 边界表）。

### 9.4 新依赖（TECH_STACK 预批）

docker/docker SDK v28（Apache-2.0）· compose CLI v2（二进制）· creack/pty（MIT）· coder/websocket（MIT）· goccy/go-yaml（direct 化）· @xterm/xterm ^6 + addon-fit（MIT）· Monaco（可选）。

### 9.5 状态

- [x] owner 确认（2026-12-23 实施授权：分阶段小批量提交，M2.0 先行，未经确认不进 M2.1）
- [x] **M2.0 开工**——四 marker 逐项独立提交：
  - c7c7568 `fix(audit)` #11：AuditAck failed_seqs + tailer 回拨重发（proto additive；红绿测试 central 1 + agent 2）
  - 413f0ef `fix(rootd)` #13：单 gen 100% last-resort rotate 兜底（红绿测试 2 个，quota fixture 修正钉死 TryAcquire 数学）
  - cee5712 `fix(taskengine)` #12：sweep step 4 双条件 stale 收割（>24h 且 agent 无活流；5 个单测）
  - f5e715d `fix(rootd)` #14：gens_on_disk + tier<75 平衡态 warn（2 个单测）
  - 0564e7d `style` gofmt 收尾（CI 51277032875 gofmt job 抓出）
  - CI 51278774354 四流水线全绿（backend/frontend/proto/e2e）
- [x] owner 审查 M2.0（2026-12-23 第二轮授权：代码+CI 验收通过；VPS 实测仍按 TEST_PLAN 排期，不得记为已实测）
- [x] **M2.1 开工**——Docker 基础能力 7 op（owner 授权 §二）：
  - 0f6b019 `feat(docker)`：docker.proto 7 op（additive，buf 过）+ agent dockerops 包（Backend 接口 + SDKBackend 懒连接 + *CodeError typed 契约 + ValidateTarget/Timeout + CLI 公式 stats）+ rootd RegisterDockerOps（start/stop/restart Destructive→intent-first 审计）+ Invoke coded-error 透传 + RunConfig.DockerSocket（双入口 flag/env）+ agent opregistry 七镜像（action 粗锁 docker）+ central 注册表七条 + docker:read/docker:admin 权限码（viewer 只读）+ REST /servers/:id/docker/* 任务包装（服务器存在性=归属锚，30s/60s 有界等待，200 带结果或 202 带 task id）
  - ccba061 `test(docker)`：rootd fake-Backend 全矩阵（daemon up/down、not found、状态转换+幂等 already、非法 target 6 形先验后打、timeout 界、审计完整性）+ dockerops 表驱动（mapSDKError 14 形、validator、stats 数学）+ executor（root 路由、helper_unavailable、错误码进 task message）+ REST（202 形状、404 锚、RBAC viewer 403、跨服务器 scope）+ engine（七 op 镜像、幂等键重放、坏参数拒绝）
  - 依赖：docker/docker v28.3.3+incompatible + go-connections pin v0.5.0（workspace MVS 经 central testcontainers 拉 v0.8.2 砍掉 sockets.DialPipe；testcontainers 只用 nat.Port）
- [x] owner 独立审查 M2.1（2026-12-23 第三轮授权：P0 inspect 敏感信息 / P1 task polling 授权 / P1 错误与幂等语义 / P2 文档）→ 整改提交：
  - 12eed83 `fix(docker)` P0：ContainerInspectDTO 字段白名单（proto + dockerops.ProjectInspect + rootd 边界投影）——raw inspect JSON 不再离开 rootd，Config.Env/Labels/User、HostConfig 权限面、Mounts-raw、NetworkSettings 内部全部在可信边界丢弃；256KB cap 随 DTO 改变语义（raw blob 不再下行，无需下游截断）；TestProjectInspect_DropsSensitiveFields（敏感 needle 全灭 + 白名单存活）+ TestDockerInspect_ChainSensitiveFields（全链路 protojson 无泄漏）+ nil-guard
  - 9cc7bdd `fix(central)` P1：task polling 授权——taskServerScopes（users:manage/agents:manage = 无限制；否则 ServerGrant 过期过滤集合）+ applyTaskScopeFilter（列表）+ taskReadableBy（单任务 404 非 403，无存在性 oracle）；任务 ID 是定位符不是凭证；跨用户/跨服务器/列表过滤测试
  - 9e3baf2 `fix(docker)` P1：mapSDKError 类型优先（errhttp.ToNative 包装的 404/409/304 → containerd errdefs typed 判定；daemon-down dial 族保留文档化字符串检查——go-connections socket 层无类型）；start/stop 吸收 typed conflict 为 already（竞态败者=已处于目标态）；restart 不吸收（异常冲突 → docker_conflict）；TestMapSDKError_TypedErrdefs + TestDockerREST_DuplicateSubmission（两次 POST = 两个 task，副作用计数由 op 语义约束）
- [x] owner 最终复审补充核对（2026-12-23 第四轮：DTO 启动参数 / polling 全路径 / 304-409 语义 / 范围纪律）→ 整改提交：
  - 启动参数出 DTO：Config.Cmd/Args/Entrypoint 不再投影（`--password=secret`、`--token`、`--api-key=secret`、`DATABASE_URL=postgres://user:pass@host` 都是真实形态）；proto 字段 12-14 留线兼容（buf 对比 main）但**无人填充**——投影即执法点；working_dir 保留（路径非秘密）；fixture 加四形秘密 needle 全链路验证
  - polling 全局权显式化：新权限码 `tasks:read:all`（owner/admin builtin）——taskServerScopes 只认这个码，不再经 users:manage/agents:manage 隐式扩大；任务 ID 入口盘点：详情/结果（GET /tasks/:id，scope 检查）、列表（scope 过滤）、docker 202-poll（委托 GET /tasks/:id）；logs/steps/retry-history 路由**尚不存在**（未来路由必须复用 taskReadableBy）；cancel 是写路径非读路径（gap 记录）
  - 304/409 语义收紧：start 的 already 只来自 pre-check（409 → docker_conflict 带诊断，不吸收）；stop 的 304/409 → **re-inspect 确认目标态**才 already，未确认 → typed conflict；restart 不吸收；docker client 把 304 吞成 success（checkResponseErr status<400）→ 成功路径本就 re-inspect 取状态值；8 个 SDKBackend httptest 测试（真 client wire）
- [x] owner task authorization 最终收口（2026-12-23 第五轮：P1-1 cancel scope / P1-2 unscoped 隔离）→ 整改提交：
  - **P1-1 cancel**：POST /tasks/:id/cancel 先查任务 → `taskCancellableBy`（与读路径同一 scopes 规则 + 显式 `tasks:cancel:all`）→ 越权 404 非 403（无存在性 oracle）；`tasks:read:all` **不**推导 cancel——全局取消必须由独立权限码声明（owner/admin builtin 新增 `tasks:cancel:all`）；5 个测试（grant 内 200 / grant 外 404 / 零 grant 404 / 系统任务可取消 / read:all 无 cancel:all 404 + cancel:all 200）
  - **P1-2 unscoped 隔离**：`taskAuthorizedBy` 统一规则——unscoped 分支**先于** scope 分支（NULL 不再短路放行）：系统任务（created_by system/cron）全 tasks:read 可见；**用户创建的空 scope 任务仅创建者本人**（created_by=principal name）或 tasks:read:all 可见；引擎 CreateTask 空 scope 归一化为 NULL（`&req.ScopeServerID` 空串指针 bug）+ dispatch nil-guard；6 个测试（A 建/B 读 404/B 列表不泄漏/A 自读 200/系统任务 B 可见/admin 按规则读）
- [x] owner 最终授权边界核对（2026-12-23 第六轮：系统任务取消 / created_by 可信度 / 竞态）→ 整改提交：
  - **系统任务取消边界**（真实 gap，已修）：`taskCancellableBy` 的 unscoped 分支原样沿用读规则（`isSystemCreator || creator`）——任意 ServerGrant 的 operator 可取消全局系统任务。修为：unscoped 取消只认 `tasks:cancel:all`（前置已检）或**自己的**任务（creator 分支保留）；系统任务取消权不再跟随读可见性。scoped 规则零改动。测试：grant operator 取消 system 404 + 行未暗杀、read:all 无 cancel:all 404（读仍 200）、cancel:all 200、creator 取消自己的 unscoped 200、旧测试断言同步修正
  - **created_by 可信度**（核对结论：可信，零改动）：两条任务创建路径（POST /tasks、docker wrapper）均 `CreatedBy: PrincipalFrom(c).Name`——请求体 bind 结构**无** created_by 字段，gin bind 只填已声明字段，伪造被静默丢弃；isSystemCreator 匹配 system/cron 而用户名为 user.Name（可含空格/点，撞名需精确同名）；系统写入方仅引擎 sweeper（actor "system" 只进 CancelTask 的 plane 调用，不写 task 行）；历史数据 created_by 空串 → 非系统非任何 creator → 仅 read:all 可见（fail-closed）
  - **竞态**（核对结论：无真实风险，零锁）：ScopeServerID/CreatedBy 均无 UPDATE 写路径（CancelTask 只写 status/error_code/finished_at；dispatch 只写 status/dispatched_at）；授权检查与 CancelTask 间 id 重查但两列不可变；同键幂等重放返回已存任务（字段同源）；TOCTOU 仅存在于「授权后 cancel 执行前」——cancel 无副作用差异（幂等状态写）
- [x] owner 复审 M2.1 → 确认后 M2.2 容器创建安全门（privileged/binds/devices/pid/host-network/cap-add/security-opt 分级 + 特权凭证短期绑定 rootd 独立验证）
- [x] **M2.1 VPS Real Environment Acceptance**（2026-12-23 深夜 → 12-24 凌晨，owner 授权重置 VPS）→ 报告见 §9.7

### 9.6 M2.1 审查整改记录（2026-12-23）

**Inspect DTO 字段白名单**（rootd 投影，边界外不再敏感）：

| 保留 | 丢弃 |
|---|---|
| id / name / image / image_id | Config.Env（DB 密码/API key/token） |
| state / status / started_at / finished_at / exit_code | Config.Labels（任意秘密）、Config.User |
| restart_policy / working_dir | HostConfig 全量（Binds/Devices/CapAdd/SecurityOpt/PidMode/NetworkMode/Privileged/PortBindings-raw） |
| —（最终复审：cmd/args/entrypoint 出 DTO） | Config.Cmd/Args/Entrypoint（启动参数常带 --password=/--token/--api-key/DATABASE_URL user:pass；proto 字段 12-14 留线兼容但无人填充） |
| ports（"host:cont/tcp" 显示形） | Mounts-raw（替换为白名单行） |
| mounts（type/name/source/destination/mode 行） | NetworkSettings 内部（MAC/gateway/sandbox/endpoint；替换为 per-network name/id/ip 行） |
| networks（name/network_id/ip_address 行） | created/platform 保留 |

设计说明：mount source/destination **保留**——宿主机路径正是运维视图的意义所在。**权限含义（最终复审记录）**：`docker:read` 用户（含 viewer）经 mounts 行可见**宿主机挂载路径**（bind source 与 volume 的 _data 位置）——这是有意的设计选择：路径本身是运维信息非凭证，且 list/stats 已暴露容器身份；若 owner 认为路径应提级，做法是 mounts 行按 docker:admin 过滤（DTO 加字段级权限），留 M2.2 同评审。权限模型：inspect 维持 `docker:read`，因为 DTO 已白名单化，无需 admin 提级；未来 raw inspect 视图（admin-only debug）做独立 op `docker.container.inspect.raw` 与 M2.2 特权门同评审。

**敏感字段处理规则**：脱敏在 rootd（可信边界）完成——`ProjectInspect` 只读白名单字段；task result 与 REST response 收到的是 DTO proto，不是 raw JSON；256KB cap 旧语义作废（raw blob 不再下行；超大 Env 只占 rootd 本地解码内存）。

**Task polling 授权规则**（最终复审修订）：`tasks:read:all`（显式权限码，owner/admin builtin）→ 无限制；否则 ServerGrant（user 级，过期过滤）集合；无 grant → 只见 unscoped 系统任务；单任务越权回 404（非 403，无存在性 oracle）；创建时的权限不替代读取时的权限——读路径独立走 scope 检查。**不再经 users:manage/agents:manage 隐式扩大**（第四轮修订：全局权必须是声明的权限码）。

**任务 ID 入口盘点**（收口轮修订）：①GET /tasks/:id（详情+结果，taskReadableBy）②GET /tasks（列表，applyTaskScopeFilter）③docker REST 202-poll（委托 ①）④POST /tasks/:id/cancel（写路径——收口轮补：taskCancellableBy 同 scopes 规则 + 显式 tasks:cancel:all，越权 404）⑤logs/steps/retry-history 路由——**当前不存在**（agent journal 在 agent 侧，central 只存 Task 行）；未来加路由时必须复用 taskAuthorizedBy。

**统一授权规则**（收口轮，taskAuthorizedBy 单一真源）：unscoped 分支先判——系统任务（created_by system/cron）全 tasks:read 可见；用户空 scope 任务仅创建者本人或 tasks:read:all；scoped 分支——tasks:read:all 或 ServerGrant。**NULL scope 不再是绕过**（旧规则先短路 NULL）。引擎空 scope 归一化 NULL + dispatch nil-guard。

**取消授权**（边界核对轮定稿）：`tasks:cancel:all` → 全局取消；unscoped → 仅 creator 自己的任务（系统任务取消权**不**跟随读可见性——全局对象要全局码）；scoped → ServerGrant（grant 即服务器权限，读与取消通用）。`tasks:read:all` 不推导任何取消权。**created_by 可信度**：两条创建路径均取认证 principal（bind 结构无 created_by 字段，伪造静默丢弃）；系统写入方仅引擎 sweeper；空 created_by 历史数据 fail-closed（仅 read:all 可见）。**竞态**：scope/created_by 无 UPDATE 写路径，不可变——检查与执行间无越权窗口，零锁。

**权限码增量**（收口轮）：`tasks:read:all`（第四轮，owner/admin）+ `tasks:cancel:all`（第五轮，owner/admin）——全局读/全局取消各自独立声明，互不推导。

**Docker 锁串行化范围**：action 类（start/stop/restart）共享粗锁键 `docker`——不同容器的 action 互相串行（marker #6 已知语义，M2.x 后续按容器 ID 细化）；读 op（info/list/inspect/stats）无锁。

**already 与 conflict 的边界**（最终复审修订）：`already=true` 只有两条来路——①pre-check 命中（start 见 running / stop 见非 running）；②stop 收到 304/409 后 **re-inspect 确认**目标态。start 的 409（already-started 竞态）**不吸收** → docker_conflict 带诊断；restart 永不吸收；未知冲突保留 typed error + 原始 cause。SDK 层事实：docker client 把 304 吞成 success（checkResponseErr status<400 → nil），所以被吞的 304 走成功路径（成功路径本就 re-inspect 取状态）；404 在 conflict 之前判定（typed IsNotFound 优先）→ container_not_found。测试：8 个 SDKBackend httptest 真 client wire 测试（stub daemon 状态翻转）。

**本地测试 vs VPS 实测边界**：本轮全部为本地（fake Backend / errhttp 合成错误 / httptest REST）；未实测项：真实 SDK wire（inspect DTO 对真 daemon 的字段映射）、竞态 already 吸收路径（需要活 daemon 的 409 竞态）、VPS 上 rootd 二进制升级后的七 op 实弹——统一排进 M2.1+ VPS 验收窗口，未经 owner 确认不在 VPS 容器上做破坏性 op。

**遗留 gap**（收口轮后）：①docker.container.logs 未实现（M2.2+）②stats 一次性快照非流式③REST 202 需浏览器轮询（SSE 是 M2.4）④inspect 无 admin raw 视图⑤mount source/destination 对 docker:read 可见（有意设计，提级方案留 M2.2）⑥fakeBackend 不经过真 SDK wire——**部分消除**：sdkbackend_test.go 的 httptest stub 覆盖真 client wire（304/409/404/参数透传），但 stub 不是真 daemon⑦VPS 实测未做（同⑥边界）。（原⑤ cancel scope 已收口。）

### 9.7 M2.1 VPS Real Environment Acceptance Report（2026-12-24）

**环境**：Godlike.Host VPS `147.125.241.159`（Ubuntu 24.04.5 LTS，kernel 6.8.0-134，1 vCPU / 1919 MB / 29 GB 根分区）；Docker Engine 29.1.3 + Compose 2.40.3；PostgreSQL 16（apt 原生，127.0.0.1:5432）；ufw active（22 + 8080）。重置策略：**不清盘重装**——owner 允许 reset，实测旧 phase1 compose 栈 + 旧 rootd 残留可直接替换（两个 stale rootd 进程 59943/415263 持有旧 socket 导致首轮 PEERCRED 拒绝，kill 后恢复；证据 00-host-baseline/00-survey.txt）。

**部署拓扑**（单机 Central + Agent，独立进程/权限/链路）：

```
SSH (root, 管理) ──> VPS
  vesper-central (systemd, root, REST :8080 + gRPC/mTLS :8443)
  postgresql 16 (systemd, 127.0.0.1:5432, 不暴露公网)
  vesper-agent (systemd, vesper-agent uid 997:gid 988, SQLite ×3)
  vesper-rootd (systemd, root, UDS /run/vesper/root.sock 0660 root:vesper-agent)
  docker daemon 29.1.3 (socket /var/run/docker.sock, root:docker 0660)
```

二进制：本地 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 -trimpath -ldflags="-s -w"` 交叉编译（central 30.6 MB / agent 19.4 MB / rootd 14.6 MB），经 paramiko SFTP 分块上传（winuxcmd 沙箱把 vps.py 的 POSIX 路径映射成 Windows 路径——`.ops/tmp` 中转 + base64 分块绕过；证据 00-host-baseline）。

**部署中发现并修复的三个环境问题**（非产品代码改动，全部记录在案）：

1. **rootd socket group chown 缺失**：run.go 只 `Chmod(0660)`，注释写明「group chown lands with the installer」——全新 systemd 部署没有 installer 步骤，socket 落在 `root:root`，agent（997:988）connect 被拒。修法：rootd.service 加 `ExecStartPost=/usr/bin/chown root:vesper-agent /run/vesper/root.sock`（Type=exec 保证 socket 已建）。**这是部署缺口不是代码缺口**（代码注释已声明 installer 责任）——后续 install-agent.sh 应内置该步。
2. **rootd.env 的 ALLOWED_UIDS**：新部署 vesper-agent uid 997:988 必须进白名单（`0:0,997:988`），否则 PEERCRED 拒绝。
3. **两个 stale rootd**（phaseC 时代）持有旧 socket inode——kill 后新 rootd 正常接管。

**Central 验收**（12/12 PASS）：PG 初始化 ✓、AutoMigrate ✓（database ready 日志）、启动 ✓、healthz 200 ✓、登录 ✓（csrf_token + 全权限列表）、CSRF ✓（无 header 403 / X-Vesper-CSRF 201）、RBAC ✓（login perms 按角色）、REST ✓、SSE ✓（text/event-stream 200 + task.state 事件捕获，证据 01-central-sse.txt）、审计 ✓（30 条 docker 条目）、重启数据保留 ✓（tasks  survive central restart）、systemd ✓。

**Agent 注册 + mTLS + rootd**（13/13 PASS）：enroll token（POST /enrollments，单次 15m）✓、CSR + CA 签发 ✓（leaf fingerprint 9d0283cf...）、客户端证书连接 ✓、mTLS 双向 ✓（s_client Verify return code: 0）、gRPC 双向流 ✓（control stream established 日志）、断开恢复 ✓（agent down → 202 pending → start → connected + 恢复执行）、rootd 独立进程 ✓（ps 验证 root:root）、UDS ✓、SO_PEERCRED ✓（audit trail `peer_uid:"997:988"`）、非授权 UID 拒绝 ✓（m21probe uid 1000 connect → Permission denied）、agent 无 docker 组 ✓（id vesper-agent 无 docker；echo > docker.sock → Permission denied）、进程身份实查 ✓（ps -o user,group）。

**七 op 实弹**（7/7 PASS，全走 Web/API → Central → Agent → rootd → Docker Daemon，无 SDK 旁路）：

| op | 结果 | 证据 |
|---|---|---|
| docker.info | `{"containersRunning":"2","daemonUp":true,"version":"29.1.3"}` | 04/01 |
| docker.container.list | 3 容器（m21-secret/m21-plain/vesper-web）全字段 | 04/02 |
| docker.container.inspect | DTO 白名单 15 键，mounts/networks 完整 | 04/03 |
| docker.container.start | running | 04/06, 05 |
| docker.container.stop | exited | 04/05, 05 |
| docker.container.restart | running（新 uptime） | 04/07 |
| docker.container.stats | cpuPct/memPct/memUsageBytes/pids 真实值 | 04/04 |

**Inspect 敏感信息**（PASS）：m21-secret 容器带 `-e DB_PASSWORD=sup3r-s3cret-fake`、`-e DATABASE_URL=postgres://admin:pgpass-fake@...`、Cmd `--password=cmdtok_FAKE77123 --api-key=cmdkey_FAKE4456`、Label `sk-live-FAKE9988`——docker inspect 本地可见全部；Vesper REST 响应 12 个 needle 全 clean（cmdtok/cmdkey/sk-live/sup3r/pgpass/db_password/database_url/password/cmd/args/entrypoint/env），DTO keys 仅 15 个白名单键。

**RBAC**（4/4 PASS）：viewer（docker:read）info 200 / start **403** `required: docker:admin`；operator（docker:read+admin）全 op 200；viewer tasks 200（tasks:read）；无权限 URL 绕过 = 403 中间件级。

**错误与边界**（9/9 PASS）：不存在容器 ×4 op → `container_not_found` typed error（task_failed）；已运行再 start → `already:true`；已停止再 stop → `already:true`；restart 目标态 running；succeeded task cancel → 409 `task not cancellable`；viewer cancel（无 tasks:cancel）→ 403；operator cancel admin 的 unscoped task → **404**（VPS 上实证边界规则）；admin cancel pending → 200；超时 = 202-poll 路径（见下）。

**资源与稳定性**：20 连续 inspect 全 200（6s）；10 并发只读 40ms；5× start/stop 全 200；daemon 重启后 ops 恢复（m21-plain 自动回 running，live-restore）；agent 重启恢复 ✓；central 重启恢复 + agent 重连 ✓；agent down 窗口 → 202 pending + poll 恢复 ✓；RSS：central 170 MB / agent 23 MB / rootd 18 MB；PG 连接 16；无永久 running 任务、无重复执行、无 goroutine 异常（ps 稳定）。

**部署级限制（如实记录；M2.1.1 复核修正 ②③）**：①VPS 无用户管理 REST 路由（/api/v1/users 404——M2.x 未实现），RBAC 测试用户经 SQL 直插（同 admin 密码 hash，文档记录）②~~timeout 未绑定~~ **修正**：REST 字段名是 `timeout`（json tag），验收测试误发 `timeout_sec` 导致未生效——引擎绑定本身完整（M2.1.1 §四补了范围校验 + 测试）③~~rootd-audit 1 MB 未轮转~~ **修正**：轮转阈值是 32 MB（DefaultRotationBytes），1.1 MB 远未达标——正常，非缺陷（M2.1.1 §五容量核查确认）④`docker.container.logs` 未实现（M2.2+，既定）。

**测试统计**：总数 **63**；PASS **61**；FAIL **0**；BLOCKED **0**；NOT RUN **2**（①~~rootd 202-poll timeout 路径~~ M2.1.1 已补验：`timeout` 字段绑定 + 范围校验 + deadline 落库实测 ②真实 409 竞态——需要活 daemon 的 start 竞态窗口，VPS 单机无法稳定复现）。

**证据目录**：`.ops/evidence/m2.1-vps/`（00-host-baseline 调查 + 最终端口 / 01-central 健康登录CSRF RBAC SSE 审计 / 02-agent-enrollment 注册流程 / 03-mtls-rootd 15 节 socket 权限进程身份证书链 PEERCRED audit / 04-docker-operations 10 节七 op / 05-security 13 节 RBAC / 06-failure-recovery 16 节错误边界 cancel / 07-resource 12 节并发重启资源）。

**基线**：commit `3b5a81c`（HEAD）· CI run `51351529544` 全绿 · 部署二进制 = 该 commit 交叉编译。

### 9.8 M2.1.1 Deployment Hardening & Installation Reliability（2026-12-24）

**范围**：M2.1 验收后的部署硬化——Central 非 root、rootd socket 权限安装自动化、安装脚本幂等、timeout API gap、rootd audit 容量核查、端口与网络方案。**不是** Docker 功能轮（无 Create/Image/Network/Volume/Compose/Terminal/Nginx-SSL 管理模块）。

**端口审计先行**（只读，报告 `.ops/evidence/m2.1-vps/08-port-audit/`）：审计发现 ①8081 无监听者——vesper-web 容器 upstream `vesper-central-1`（compose DNS）随旧 compose central 被移除而 `[emerg] host not found in upstream` 崩溃重启循环（unless-stopped 无限重试）②8080/8443 双栈通配绑定、ufw 只放行 22+8080 ③8443 公网被 ufw 挡（回环 agent 不受影响）④前端构建产物只有相对 `/api/v1`（13 处），同源走 vesper-web 反代 ⑤SSE 代理配置本身 SSE-safe（buffering off + HTTP/1.1 + 3600s），坏在 upstream DNS。

**最终端口拓扑**（实测 ss + ufw）：

```
浏览器 ──443/TLS──▶ vesper-web (nginx:alpine, host network)
                     ├─ /        → /srv/vesper-web 静态 + SPA fallback
                     ├─ /api/    → 127.0.0.1:8080（SSE-safe）
                     └─ /healthz → 127.0.0.1:8080/healthz
                    :8081 同配置纯 HTTP 直连（ufw 仅回环可达）
Agent ──回环 8443──▶ vesper-central gRPC mTLS（独立 listener，fd 6/7）
postgres 127.0.0.1:5432 · containerd 127.0.0.1:42005 · sshd :22
ufw: 22 + 443（8080/8443/8081/5432 全部回环或 ufw 拦截）
```

**§一 Central 非 root**：`vesper` 系统用户（994:986）；install-central.sh 创建；unit 模板 `User=vesper` + `ReadWritePaths=/var/lib/vesper-central`（独立树，避开 all-in-one 上 agent 的 /var/lib/vesper）；master.key 0600 vesper:vesper（生成一次不覆盖）；central.env 0640 root:vesper（已存在则保留）；PG 用 vesper 角色（pg_stat_activity 实测 usename=vesper，非超级用户）；重启后 ps 实测 vesper:vesper ✓；REST 8080 + gRPC 8443 均改绑 127.0.0.1（agent 走回环，CENTRAL_ADDR 不变）。

**§二 rootd socket 安装自动化**：仓库 `deploy/systemd/vesper-rootd.service` 模板已含双 ExecStartPost（目录 chown + socket 等待/chgrp 循环，Type=simple + 最多 6s 等待窗口）——VPS 首装用的 /opt/vesper 旧 unit 没有这两行才需要手工 chown。install-agent.sh 现在：`id -u/-g vesper-agent` 实取 uid:gid 写 `VESPER_ROOTD_ALLOWED_UIDS=0:0,<uid>:<gid>`（不再硬编码 997:988）；安装末尾强制健康检查（双 unit active + stat socket owner/group/mode + journalctl control stream）。**实测**：rootd 重启后 socket `root:vesper-agent 660` 自动重建 ✓；agent 重启后 control stream 恢复 ✓。

**§三 安装脚本可靠性**：install-central.sh（新，~180 行）+ install-agent.sh（补强）。幂等契约：用户/组 getent 守卫、目录 install -d、master.key 生成一次、central.env 存在即保留（--reconfigure-central-env 才重写）、PG role/db catalog 守卫、enrollment 以 agent.pem+agent.key 存在为标记跳过（--force-enroll 覆盖）、重复执行零重复用户/组/unit/env。**双跑实测**：两个 installer 各跑两次——第二次全绿、无重复、健康检查通过、docker.info 全链路恢复。失败时 `stage: <阶段>` 前缀退出。Token/密码只落 central.env（0640 root:vesper）+ master.key（0600）+ /root/.vesper-admin-creds（0600），脚本不回显 token，无日志泄漏。

**§四 timeout_sec API gap**：真实原因是**验收测试发错键**——REST body 字段是 `timeout`（json tag），引擎绑定完整（CreateRequest.TimeoutSec → tasks.deadline → sweeper expired + cancel，dispatch 携带 deadline_ts）。最小修复：路由层范围校验 `0 < timeout ≤ 86400`（0/缺省 = 无 deadline；负数会被引擎静默当 0，极大值会钉住 deadline 数年——都在门口拒绝 400）。幂等语义不变（校验在 CreateTask 之前，replay 仍 200）。测试：TestTaskCreateTimeoutValidation（6 个范围用例 + deadline 落库 + 无 deadline 用例 + 幂等 replay）+ VPS 实测 timeout=-1 → 400、86401 → 400、30 → 201 + deadline 落库 + cancel → cancelled。**无 proto/ADR 改动**（deadline_ts 字段 tasks.proto:7 已存在）。

**§五 rootd audit 容量核查**（结论：**无需改动**，§9.7 ③ 是误读）：AuditWriter 轮转阈值 **32 MB**（DefaultRotationBytes，flag `-rotation-bytes`）+ 跨天先到先转；VPS 实测 rootd-audit-1.jsonl 1.1 MB ≪ 32 MB——未轮转是**正常**。Emergency Audit Reserve：`.reserve/` 0700 root（setgid 清除，ADR §121）+ events.jsonl **ftruncate 封顶 1048576 = 1 MB 实测精确** + 仅关键事件（truncated/capacity_warning/recovered/reserve_exhausted）+ 每写 fsync。Admission quota 默认 512 MB（0 = default）。容量模型与 ADR-0011 一致：32MB 轮转 / 1MB 预留 / 512MB 准入 / 75-90-100% 分级。audit_state.json gen=1 seq=6107 连续。

**§七 实机验收**（12 项 + 回归，证据 09-hardening/）：①Central 非 root 启动 ✓（ps vesper:vesper）②Central 重启 ✓ ③Agent 重启 ✓ ④rootd 重启 ✓ ⑤socket 权限重建 ✓（root:vesper-agent 660）⑥agent↔rootd 握手 ✓（canary.whoami peer_uid 997:988）⑦mTLS ✓（connected + control stream）⑧PG vesper 角色 ✓ ⑨installer 幂等 ✓（双跑）⑩timeout API ✓（400/400/201+deadline）⑪七 op 回归 ✓（全走 443 nginx：info 29.1.3 / list / inspect / stats / start / stop / restart 全 succeeded）⑫RBAC+audit+task 回归 ✓（viewer info 200 / start 403 docker:admin；67 条 docker audit；tasks 列表完整）。外部验证（Windows → VPS）：https://147.125.241.159/ 200、/healthz 200、:8080 被 ufw 拦（000）；SSE 经 443 代理捕获 `event: tasks` task.state 事件 ✓。

**本轮失败与修复**（如实）：①install-central.sh 首跑 `missing vesper-central`——Windows tar 丢执行位，chmod 0755 后通过（模板无变化，部署侧问题）②install-agent.sh 首跑 enrollment 标记用了不存在的 meta.json → 误判首次注册要求 token——改为 agent.pem+agent.key 双文件标记 ③Python 补丁把两个 installer 写成 CRLF（LF guard 自己会拦）+ brace group 缺 `;`（`{ ...; exit 1 }` → `{ ...; exit 1; }`）——tr -d \r + sed 修复，bash -n 双绿 ④SSE 验证第一次 POST stats 404（stats 是 GET 路由）——改 GET 后捕获成功。

**测试统计**：本轮 **12/12 PASS + 7 op 回归 7/7 + RBAC/audit 回归全绿 + 幂等双跑 2/2 + timeout 4/4**；证据 `.ops/evidence/m2.1-vps/08-port-audit/`（审计）+ `09-hardening/`（226 行全量）。

**基线**：M2.1 验收 commit `2065969` · 本轮二进制从工作树交叉编译（含 timeout 修复）· CI 见交付记录。

### 9.9 M2.1.2 Remote Agent Connectivity & Multi-Server Readiness（2026-12-24，规划轮）

> **🗄 归档 2026-12-29**：§9.9–9.11 整条远程连接线封版归档（owner 决定：基础功能优先）。文档迁至 [docs/archive/remote-agent-connectivity/](../archive/remote-agent-connectivity/README.md)，决策记录 + 恢复清单见该目录 README 与 §11。本节保留为历史规划记录。

**性质**：源码审查 + 方案设计 + 测试计划——**本轮不实施架构级修改**，交付后暂停等 owner 批准连接方案。三份文档：

- [M2.1.2_REMOTE_CONNECTIVITY_AUDIT.md](../archive/remote-agent-connectivity/M2.1.2_REMOTE_CONNECTIVITY_AUDIT.md)——连接链路源码核实（grpcsrv/transport/controlplane/enrollment/pki 逐行 + VPS 实测），发现 F1–F10；
- [M2.1.2_CONNECTIVITY_DESIGN.md](../archive/remote-agent-connectivity/M2.1.2_CONNECTIVITY_DESIGN.md)——方案 A（公网 gRPC 端口）/ B（nginx stream）/ C（独立域名）比较 + 推荐 + 拓扑 + 端口/防火墙/证书生命周期/断线恢复；
- [M2.1.2_TEST_PLAN.md](../archive/remote-agent-connectivity/M2.1.2_TEST_PLAN.md)——单 VPS 十一用例（netns + veth + 测试身份 + 外部探针）+ 实测/模拟/跨 VPS 边界声明。

**核心发现**（详见 AUDIT §5）：

| # | 发现 | 级别 |
|---|---|---|
| F1 | server leaf SAN 无公网 IP/域名（只有 localhost/hostname/回环）——远程 agent 主机名校验必败 | 阻塞 |
| F2 | EnsureServerLeaf 不协调 SAN——server.crt 存在即原样加载，加 SAN 要删文件重签 | 阻塞 |
| F3 | 90 天证书无轮换——无 RenewCertificate RPC（proto 仅 Stream+Enroll），HelloAck.RenewAfterSeconds agent 侧无消费者 | 运营 |
| F4 | superseded→revoked 24h sweep 注释声称存在、grep 无实现 | 卫生 |
| F5 | 重新注册不踢旧流——旧 cert superseded（非 revoked）→ 旧 agent 重连仍被接受，新旧双流并存 | 卫生 |
| F6 | 吊销后 RejectedError fatal → systemd 崩溃循环直到重注册（行为明确，无退避） | 运营 |
| F7 | gRPC 绑回环（M2.1.1 决定）——远程需改绑 `:8443` + ufw allow（纯配置） | 配置 |
| F8 | enrollment token 10min 单次——远程带外传递流程需文档化 | 运营 |
| F9 | Web TLS 与 Agent mTLS 已分离（不同 CA/目录/消费者） | 已满足 |
| F10 | SAN URI `vesper://agent/<id>` 为身份权威，Hello.agent_id 仅交叉核对 | 已满足 |

**推荐**：**方案 A 立即实施**（`VESPER_GRPC_ADDR=:8443` + SAN 含 147.125.241.159 + ufw allow 8443），**方案 C 为正式多服务器演进**（agent.example.com:8443，A→C 纯配置迁移零返工），**B 否决**（L4 透传无安全增量、central 回环收益 ⊂ ufw 规则收益、stream 块要换 vesper-web 主 nginx.conf、SAN 问题 B 也救不了）。

**证书生命周期三层**：L1 runbook（notAfter 监控 + <60 天人工重注册，立即）；L2 RenewCertificate RPC 提案（proto 变更 + agent 侧 renewAfter 自动续期 + 服务端主动 kick 存量流，**需批准**）；L3 CA 轮换（双 CA 重叠，远期）。

**owner 决定事项**：①方案 A+C 演进 vs B ②SAN 策略（公网 IP 现在 / 域名等）③grpcsrv SAN 可配置 + leaf 协调重签（小代码改动，无 proto）④F4 sweep + F5 踢旧流（bug-fix 级提案）⑤L2 RenewCertificate RPC（proto 提案）⑥F6 RejectedError 退避（可选打磨）。

**预计修改文件**（批准后）：grpcsrv.go（SAN 可配置）· pki.go（leaf 协调重签）· install-central.sh（--public-san）· central.env/ufw（配置）· enrollment/service.go + controlplane（F4/F5）· proto + agent（L2，独立批准）· install-agent.sh 文档。

**回滚**：A→现状 = central.env 回 127.0.0.1:8443 + restart + ufw delete 8443（同机 agent 零影响）；leaf 重签失败 = 删 pki/server.* 重启（CA 不变）；L2 = 删 RPC 重生成。

**测试**（TEST_PLAN，单 VPS 十一用例）：T1 同机回归 / T2 外部探针（SAN before/after）/ T3 netns 完整链 / T4 错误 CA / T5 错误客户端证书 ×2 / T6 身份不匹配 / T7+T8 断网恢复（+netem 变体）/ T9 吊销全路径 / T10 SAN 缺失对照 / T11 ufw 单规则裁决。**边界声明**：T2/T11 实测（真实外部路径）；T3–T9 实测但 netns 本机折返（≠ 跨 VPS）；未来第二节点清单 8 项（WAN 长稳/NAT 超时/MTU/丢包退避/独立 rootd/域名 LE/fleet 并发/IP 变更演练）。

**基线**：M2.1.1 commit `3e1ed5f` · CI `51417592924` · 审查全部源码核实 + VPS 实测，无文档推断。

- [x] owner 批准连接方案（A+C 演进）→ 实施 SAN 可配置 + leaf 重签 + ufw + T1–T11 实测（**§9.10 已实施**；方案 C 域名部分随归档顺延）
- [ ] ~~owner 批准 L2 RenewCertificate RPC（proto 提案）→ 证书自动续期~~ **归档顺延**（恢复清单 #4）
- [ ] ~~未来第二网络节点 → 跨 VPS 验收清单 8 项~~ **归档顺延**（恢复清单 #2）

### 9.10 M2.1.2-A Remote Agent Connectivity 实施（2026-12-24 实施轮）

> **🗄 归档 2026-12-29**：Task A–F 完成态冻结，owner 复审并入恢复清单 #1。见 [归档 README](../archive/remote-agent-connectivity/README.md)。

**性质**：§9.9 规划的方案 A 实施（Task A–F，无 proto/ADR 改动），VPS 16 项实测 + 6 个新单测文件。交付文档 [`M2.1.2_REMOTE_CONNECTIVITY_IMPLEMENTATION.md`](../archive/remote-agent-connectivity/M2.1.2_REMOTE_CONNECTIVITY_IMPLEMENTATION.md)。

- **A**：`VESPER_GRPC_ADDR` 可配置（缺省 `:8443`，旧 `127.0.0.1:8443` 兼容）+ `VESPER_GRPC_PUBLIC_SAN`；install-central.sh `--grpc-public`/`--public-san` 显式远程模式（缺省 loopback，ufw allow 8443 幂等）
- **B**：server leaf SAN 对账（`leafCoversSANs` superset 判定；覆盖不重签；缺 SAN 原子重签 + `.prev` 回滚对；CA/agent 证书永不触碰）——修 F1+F2
- **C**：RequestClientCert 六类审查落地：链重验证（`verifyPeerChain`，RequestClientCert 不保证已验证）+ 监听器令牌桶（10 conn/s burst 32，关闭 conn + 节流日志）+ 安全日志四态（unauthenticated/mismatch/unknown/cert-status，均带 remote）+ keepalive enforcement
- **D**：F4 `superseded_at` + 24h grace 每小时 flip-not-delete 清扫（幂等，边界单测）；F5 registry kick channel（无 proto 改动）+ Enroll 提交后 kick 旧流 + Hello cert 状态门双保险（kick 加速、门保证）
- **E**：传输错误三分类（网络→指数退避 / cert 过期→5min 慢环 / RejectedError→5min 慢环）；慢环每次重读磁盘证书 → 重注册 ≤5min 自愈；禁止认证失败崩溃环（T13 实证）；enrollcli token 提示
- **F**：L1 到期可观测（leaf expiry Warn <60d + `GET /agents` additive `cert_not_after`/`cert_days_remaining`，不扩权）；L2 RenewCertificate RPC 仅提案（§8，不动 proto）
- **实测**：T1–T16 全绿（netns m212test simulated 非 loopback 路径；T10-before 外部探针复现 F1 `IP address mismatch` → SAN 对账重签 → verify 0；T12 活踢 + T13 慢环 + T9 revoke→re-enroll 自愈 + T14 双 agent 1s 重连 seq 522 + T15 ufw 判定 + T16 443/SSE/docker 回归）；证据 `.ops/evidence/m2.1-vps/10-connectivity/`
- **部署事故记录**：首轮重签踩 17 字节 `::1` 字面量（`net.IP` 长度非法 → leaf parse fatal 崩溃环）→ `net.ParseIP("::1")` 修复；教训已入 §10 回滚

> 状态：Task A–F 完成，等 owner 复审（实施 commit + CI 4 管道）。遗留：C 方案域名、跨 VPS 验收、L2 RPC 批准、8081 公开化（owner）。

### 9.11 M2.1.2-A.1 安全闭环审查（2026-12-24 审查轮）

> **🗄 归档 2026-12-29**：审查 + 5 修复 + close-free 收尾轮全部冻结在 main（`260065c` `424e758` `3e7c616`），owner 复审并入恢复清单 #1。见 [归档 README](../archive/remote-agent-connectivity/README.md)。

**性质**：M2.1.2-A 四边界只读审查 + 最小修复（零 proto/ADR/DB schema）。报告 [`M2.1.2A_SECURITY_CLOSURE_REVIEW.md`](../archive/remote-agent-connectivity/M2.1.2A_SECURITY_CLOSURE_REVIEW.md)。

- **A 恢复能力**：八问逐条 + 完整状态机。T12 mismatch 判定 = 安全拒绝 + 身份更新不完整**两者皆是**。发现两层缺口：A-1 `opts.AgentID` 启动读一次（`AgentIDFn` 修复）；A-2 **池化 SQLite 连接钉死 WAL 读快照** → 跨进程 `agent_id` 写入永久不可见（**一次性连接读取**修复；VPS 实测 12:27/12:32 两次探测都读旧值的根因）。无新 token = 无限 5min 慢环是**设计行为**（限制显式标记）。VPS 实证：re-enroll → kick → **1.01s connected，PID 不变，零拒绝**
- **B 并发/旧流**：六场景审查。修复 B-1（§8 select 竞态：msgCh 前置 `Kicked()`）、B-2（revoke-cert 只改 DB 不踢活流 → `SetKickAgent`）、B-3（替换 handle 不关旧 Send → `close(old.Send)` + sendDone 分支拆解滞留旧流）。验收：重连侧 cert 状态门 + 活流侧 kick/拆解/revoke-kick 三层，per-RPC DB 复查列提案
- **C SAN 收缩**：superset 策略文档化（添加自动重签 / 不变不重签 / 删除受控强制 / 失败回滚 / CA 零触碰）；两次 rename 崩溃窗口 = 下次启动配对失败 → CA 重签自愈（已有分支 + 补测试）；`.prev` = 回滚工具非崩溃恢复
- **D 限流**：全局单桶定性（非 per-IP）；5 个模拟测试（单 agent 风暴 / 5 并发 / 20 fleet 重连 / 200 风暴恢复 / 正常+异常并发）+ **burst-20 同机实证 20/20 OK 36ms**；per-IP 子桶提案（fleet >100 触发，不取消限流）
- **新发现（记录不修）**：enroll 乐观写 `status=connected`（首次 Hello 收敛）；恢复失败无限慢环（设计）

> 状态：审查完成 + 5 修复 + 8 新测试 + R1–R4 VPS 实证，等 owner 复审。跨 VPS 验收清单 8 项（§6 报告）。

**收尾轮（最终并发验证，报告 §7）**：Send channel 生命周期审查——修复前 `Remove` 与 §4 替换**两个关闭者** + mu 外发送 → send-on-closed / double-close / recv goroutine 泄漏三类竞态；VPS docker `golang:1.26 -race` 实证修复前 `WARNING: DATA RACE`（Remove close vs Dispatch send，0.01s 触发）。修复 = **close-free 生命周期**（Send 永不关闭；Register/Remove/Kick 三处 once 守护 kick；send loop select kick；streamDone 释放 recv goroutine）+ 修复后四包 -race 全绿（controlplane/enrollment/grpcsrv/server）+ 4 新测试 + VPS 活体 re-enroll 4s 恢复、PID 不变、central goroutines=6。装饰性记录：agent established 日志 id 字段为静态值（Hello 实携新 id，不修）。

## 10. Frontend Productization — React 运维控制台（2026-12-24 实施）

> 把 M2.x 验收期的「能用页面」变成真正的多服务器运维产品。Vesper Midnight 设计系统 + 统一布局 + 9 页面 + 真实 VPS 数据验收。零新依赖（无 radix/shadcn/echarts/axios，全部手写 kit + 纯 SVG 图表）。

### 10.1 实施前审计

**前端存量**：Login / Servers / ServerDetail / Tasks / Audit 五页 + 手写 `ui.tsx`（无设计系统分层、无共享表格、无统一数据层——各页散落 fetch）。

**VPS 端口审计**（147.125.241.159，证据 `.ops/evidence/port-audit-2026-12-24.md`）：

| 端口 | 进程 | 绑定 | ufw | 结论 |
|---|---|---|---|---|
| 22 | sshd | 0.0.0.0 | allow | 保留 |
| 8080 | vesper-central（systemd, uid 0） | \*:8080 | **allow** | REST + SSE 公开面（控制台经 8081 反代） |
| 8443 | vesper-central gRPC mTLS | \*:8080→8443 | **deny**（无规则） | 同机 agent 拨 127.0.0.1；远程 agent 需 allow + SAN（M2.1.1 方案 A） |
| 5432 | postgres 16（16-main.service, uid 109） | 127.0.0.1 | — | 回环 ✓ |
| 8081 | vesper-web（nginx:alpine 容器） | host-network :8081 | 无规则→VPS 本机 | 静态 SPA + `/api` 反代 127.0.0.1:8080；SSE-safe（buffering off / 3600s） |
| 42005 | containerd-shim | 127.0.0.1 | — | Docker 内部 ✓ |

**8081 事故记录**：审计时 vesper-web crash-loop——`/opt/vesper/web-nginx.conf` 残留 compose DNS upstream `vesper-central-1`，`docker compose down` 删容器后 `[emerg] host not found in upstream` 无限重启；docker-proxy 发布端口绕过 ufw。M2.1.1 已改 host-network + `proxy_pass http://127.0.0.1:8080`，本轮部署确认 conf 与容器配置就位。

**最终端口方案**：22（ufw）/ 8080 central REST+SSE（ufw，API 权威面）/ 8081 web 控制台（host-network nginx，公开化 = `ufw allow 8081` 一行，owner 决定）/ 8443 gRPC mTLS（远程 agent 才开）/ 5432+42005 回环。

### 10.2 实施产物

- **设计系统**：`styles/globals.css` Vesper Midnight `@theme` tokens（14 色板 + 双字体栈）；`components/ui.tsx` ~28 组件（Button×5 variant、Card、Table、Badge、StatusDot、Tabs、Dialog、ConfirmDialog、Menu、Toast、StatCard、ProgressBar、Empty/Error/Unavailable/Loading 态）；`components/charts.tsx` Donut + Meter（纯 SVG）；`components/tables.tsx` Container/Task/Audit 共享表格（页面与 ServerDetail tab 复用）。
- **数据层**：`lib/hooks.ts` 全部 server state（TanStack Query 5）+ `useEventStream`（SSE 总线 → invalidate，任务详情 2s 轮询兜底，202 回退轮询）；`stores/ui.ts`（sidebar/toast/SSE 状态，Zustand）；`lib/format.ts`、`lib/types.ts`（DTO 全镜像，含 protojson camelCase + 零值省略）。
- **布局**：`AppLayout`（可折叠侧边栏 6 项按权限过滤、header 标题 + Agent 连接 pill + SSE 点 + 用户菜单、移动端抽屉、ToastViewport、`/` → Overview 落地）。
- **页面 ×9**：Overview（6 StatCard + 状态分布 Donut + 资源 Meter + 最近任务/审计 + Server 健康）/ Servers（搜索过滤 + enrollment token 铸造）/ ServerDetail（Overview·Docker·Tasks·Audit·System 五 tab，任务/审计走服务端 server_id 过滤）/ Docker（daemon 卡 + 容器表 + 双重确认 start/stop/restart）/ ContainerDetail（inspect 白名单 DTO + mounts/networks + stats 卡）/ Tasks（状态/服务器过滤 + 派发）/ TaskDetail（时间线 + 错误卡 + result/params）/ Audit（server/action/source 服务端过滤 + actor 页内过滤如实标注）/ Settings（用户/权限/会话/连接/路线图，无伪用户 CRUD）。
- **交互纪律**：无 mock；loading row / empty / error+retry / 权限 denied / 离线态；确认弹窗点名 target+action；docker:admin 前端 gate 仅 UX（后端权威）；inspect 不露 Env/Labels/Cmd/Args/Entrypoint；零 proto 改动。

### 10.3 API 覆盖与缺口

**已覆盖**：auth（login/logout/me/CSRF）· servers CRUD+list · agents list · enrollments mint · tasks list/detail/create/cancel · audit list · metrics latest · docker info/containers/inspect/stats/start/stop/restart · SSE events。**未用**：PUT/DELETE /servers/:id（有 API，UI 暂只读——列入缺口）、revoke-cert（agents 页保留）。

**缺口清单**（不伪造，记录在 Settings 路线图卡 + 本节）：① 用户/角色管理 REST（当前 SQL 直插）② server 无 address 字段 ③ audit 过滤仅 server/action/source/limit（actor/时间为页内过滤）④ 无指标历史/CPU%（load1 如实代理）⑤ 无任务 steps ⑥ 无容器日志/终端（M2.2+ 独立会话模型）⑦ 无通知持久化 ⑧ 8081 ufw 公开化待 owner 决定 ⑨ API Key 无 UI。

### 10.4 验证

- `tsc --noEmit` 0 error · `vite build` js 390.4 KB / css 30.7 KB（gzip 119 / 6）
- Playwright journey **3/3**（登录页表单 / 错误密码 / 登录→Overview→服务器导航）
- 截图 14 张（9 页 @1440×900 + 768×1024 ×2 + 375×812 ×2），真实 VPS 数据，`docs/screenshots/frontend-v1/`
- 部署：dist → `/srv/vesper-web`（sha256 e5a6382c…，8081 index/healthz 200，asset 哈希一致）
- 验证期修复：inspect DTO 形态漂移（state 为字符串、mounts/networks 小写数组、protojson 零值省略 → exited 容器 stats 仅 `{target}`）· server 搜索 null 字段崩溃 · 表格 loading row 补齐

### 10.5 环境笔记（Windows 沙箱）

- esbuild 原生进程 spawn 被沙箱 EPERM → 构建需完整权限（`pnpm build` 同理）
- 沙箱出站 HTTP 到 VPS:8080 被截断（空响应，源 198.18.0.1）而 SSH 正常 → `.ops/vps-tunnel.py`（paramiko direct-tcpip，127.0.0.1:18080 → VPS 127.0.0.1:8080），preview/截图/Playwright 全走隧道
- 部署脚本 `.ops/deploy-web.py`（tar+b64 单文件 SFTP → 原子换入 webroot → VPS 侧 curl 验证）

## 11. 多服务器 / 远程 Agent 线归档决定（2026-12-29，owner）

> owner 原话要旨：「参考 mini-panel（主）、1Panel（副），多服务器管理 / Agent 这些先暂停归档，等完善好了再来——现在先把基础功能打造好。」

### 11.1 决定

- **归档范围**：§9.9–9.11 远程连接线整条（规划 + M2.1.2-A 实施 + A.1 安全闭环），五份文档 `git mv` 至 [`docs/archive/remote-agent-connectivity/`](../archive/remote-agent-connectivity/README.md)，目录 README 为归档主文档（决策记录 + 冻结 commit 清单 + 恢复清单 7 项 + 参考项目研究）。
- **冻结语义**：暂停扩展线，**不回滚代码**。四个实施 commit（`f9d505c` `cc08bf3` `260065c` `424e758`）+ 接线补交 `3e7c616` 留在 main；单机路径纯 additive（缺省回环 `127.0.0.1:8443`，ufw 未放行 8443），VPS 现网即冻结态。
- **解冻触发**：第二台真实节点到手，或 owner 明确启动多服务器阶段。
- **主线切换**：Phase 2 继续走单机基础——下一块 **M2.2 Compose 10 op**（§9.3 排期不变，execx/safepath 基座 M2.0 已铺），其后 M2.3 Terminal → M2.4 前端 → M2.5 单机集成验收。

### 11.2 参考项目结论（详见归档 README §5）

- **mini-panel RFC-001**（`vendor/mini-panel/docs/rfc/001-multi-vps-hybrid.md`，提案非实现）：Vesper 已覆盖且更深——外连方向（ADR-0001）、token→CSR + SAN 身份（ADR-0002）、typed op + journal/reconcile（ADR-0011 + 任务引擎）。**真正的增量四块**，解冻时捡：①§6 Hub 表结构（`node_grants` 按 node×action 授权、`inventory_cache` 带 revision/observed_at）②§10 UI ServerContext 纪律（scope 进 URL、切 node 取消在途请求、offline 锁写）③§11 监控三层保留矩阵 + RSS 预算（对齐 ADR-0006 P2 rollup）④§2/§13「Central 挂了本机不停」验收 + Agent Only 模式。
- **1Panel core/agent**（`vendor/1panel/`）：反面教材多于正面——方向相反（master 反代 HTTP 入站 vs Vesper agent 出站拨入）、身份绑文件（`agent/middleware/certificate.go` 的 `.nodeProxyID` + `Proxy-Id` vs Vesper SAN URI）、agent 全量 API 镜像（node 侧持续膨胀、功能写两遍）。Vesper 三条都选对了边，**解冻时不许因为 1Panel 长这样就往 agent 搬业务模块**。只拿两样：节点本地身份材料的重装/迁移窗口审计，`ro_*` 按模块切 router 的前端划分习惯。多节点在 1Panel 是 xpack 付费特性——fleet 管理的工程量参照系。

### 11.3 归档轮附带收账

- `3e7c616`：main.go `SetKickAgent` 接线补交（`260065c` B-2 漏 staging，与 `cc08bf3` 同类坑；归档前工作树两侧 `go build ./...` exit 0）。
- 归档时未决 owner 事项归入恢复清单：A/A.1 复审签认、跨 VPS 8 项、方案 C 域名、L2 RPC、8081 公开化、per-IP 子桶、F6 退避——全部登记在归档 README §4，roadmap 侧不再单独追踪。
