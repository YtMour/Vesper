# MODULE_DESIGN — 功能模块设计与依赖优先级

> Phase 0 交付物 6/9。18 个模块的职责、API/op 面、依赖关系与开发优先级。

## 1. 模块总览与依赖图

```text
                        ┌─────────────────────────────────────────────┐
   基座层（Phase 1）      │  M16 Users&Permissions   M15 Tasks          │
                        │  M2 Servers/Agents/enroll  M17 Audit Logs    │
                        │  M18 Settings              （+ 传输/任务基座） │
                        └───────────────┬─────────────────────────────┘
                                        │ 一切模块都踩在基座上
        ┌───────────────┬───────────────┼───────────────┬──────────────┐
        ▼               ▼               ▼               ▼              ▼
  ┌──────────┐   ┌──────────┐    ┌──────────┐    ┌──────────┐   ┌──────────┐
  │ M3 Docker│   │ M7 Files │    │ M8 Svc   │    │ M12 Monit│   │ M11 Term │
  │ M4 Compose│  │          │    │ (systemd)│    │ M1 Dashboard│ │          │
  └────┬─────┘   └────┬─────┘    └──────────┘    └────┬─────┘   └────┬─────┘
       │              │                               │              │
       ▼              ▼          Phase 2-3            ▼              ▼
  ┌──────────┐   ┌──────────┐                  ┌──────────┐   （授权租约
  │ M9 Git   │   │ M5 Nginx │◄────►M6 SSL      │ M13      │     接 M16）
  │ Deploy   │   │ Websites │   Certs          │ Alerts   │
  │(依赖Files│   └────┬─────┘                  └────┬─────┘
  │ +Git ops)│        │                             │
  └──────────┘   ┌────▼─────┐   ┌──────────┐   ┌───▼──────┐
                 │ M10 DBs  │   │ M14      │   │ settings │
                 └──────────┘   │ Backups  │   │ 深化     │
                                └──────────┘
```

**依赖规则**：

1. 所有业务模块 = **Central 侧 service + REST API + Agent 侧 typed ops**，经统一任务管线派发（M15）；**唯一例外 = M11 Terminal**——D5 独立会话模型，`terminal.open` 是 root 流式 op 但不进任务状态机（无幂等键/无重试/无回滚）。
2. M15 Tasks 依赖传输基座；M17 Audit 依赖 Central 中间件基座；两者是**横切基座**，Phase 1 就位。
3. M1 Dashboard 是**只读聚合器**：依赖 servers/monitor/tasks/alerts 的查询 API，自身无 op。
4. M9 Git Deploy 依赖 M7 Files（工作目录）+ M4 Compose（部署产物）+ git op。
5. M14 Backups 依赖 M10/M5/M4 的"可备份对象"与远端存储目标；M6 SSL 被 M5 消费但可独立存在（证书管理先于站点管理）。
6. M13 Alerts 依赖 M12 指标流 + 通知通道（settings 派生）。
7. **root op 经 Helper**（D11/ADR-0011）：M3/M4/M7/M8/M11/M14 的 root 级 op 标 `privilege: root`，executor 透明代理给 rootd；agent 用户不进 docker 组（docker.sock 只被 rootd 访问，SECURITY_DESIGN §2）。destructive op 经 rootd **原子容量准入**（Intent 预留制，并发不绕过 90% 阈值；Intent 落不了盘执行前拒绝）。

## 2. 模块卡片

### M1 Dashboard（Phase 2 雏形 / Phase 4 完整）
- **Central**：聚合查询（无 op）：服务器健康矩阵、任务流、告警摘要、资源 Top-N。
- **前端**：卡片布局（健康/任务/告警/指标四区）；单服务器详情视图复用模块卡片。
- 依赖：M2、M12、M15、M13（可缺省）。

### M2 Servers（Phase 1，基座）
- **Central**：CRUD + enrollment token 生成（一次性、TTL、hash 存储）+ agent 注册表 + 心跳状态机 + capabilities 存储 + 证书生命周期（签发/轮换/吊销）。
- **安装（D11 修订）**：installer 创建 `vesper-agent` 系统用户（nologin）+ 双 systemd unit（`vesper-agent.service` / `vesper-root.service`，同一二进制）+ `/run/vesper/` socket 目录 + enroll 命令。
- **Agent ops**：`sys.info`（硬件快照）、`sys.heartbeat`（控制流内建，非 op）；Helper canary：`helper.ping`。
- **前端**：服务器列表/详情、Add Server 向导（复制 enroll 命令）、状态徽标（含 helper 健康）、分组/标签。
- 依赖：无（最底层）。**enrollment 流程是全局第一块多米诺**（SECURITY_DESIGN §3）。

### M3 Docker（Phase 2）
- **Agent ops**：`docker.container.{list,inspect,start,stop,restart,remove,logs,stats}`、`docker.image.{list,pull,remove,tag}`、`docker.network.*`、`docker.volume.*`、`docker.container.create`（run 参数白名单化——**不是任意 run**，字段级 schema）。
- **Central**：Docker service（透传 + 任务包装）；logs/stats 走流式（控制流分块回传）。
- **前端**：容器表格（状态/端口/镜像）、操作菜单、日志抽屉（tail 流）、镜像管理。
- 依赖：M15、M2。参考：1Panel `agent/app/service/container*.go`（20+ 文件）的能力面。

### M4 Docker Compose（Phase 2）
- **Agent ops**：`compose.project.{list,up,down,restart,pull,logs}`、`compose.file.{read,write,validate}`（写前 YAML 解析校验 + 目录锁）。
- 执行：`docker compose -p <project> -f <file> ...` **argv exec**（TECH_STACK §2），env 文件走 credentials 注入。
- **前端**：项目列表、YAML 编辑器（Monaco）、部署/回滚（记住上一版文件内容）、日志。
- 依赖：M3（同基座）、M7（文件落盘）。

### M5 Websites / Nginx（Phase 3）
- **Agent ops**：`nginx.{status,reload,test}`、`site.{list,create,update,remove}`、`site.vhost.{read,write,test}`（写前 `nginx -t`，失败恢复——mini-panel 纪律）、`site.accesslog`。
- 模型：站点（域名/根目录/反代目标/证书引用/PHP 或静态）。
- **前端**：站点列表、vhost 编辑器、反代快捷、访问日志。
- 依赖：M2、M15、M6（证书）、M7。参考：mini-panel `internal/vhost/` + 1Panel `agent/app/service/website*.go`。

### M6 SSL Certificates（Phase 3）
- **Agent ops**：`ssl.cert.{list,install,remove}`、`ssl.acme.{issue,renew,status}`（HTTP-01 走本机 nginx webroot；DNS-01 走 DNS provider API——凭据进 credentials）。
- 续期：Central `schedules` 驱动（每日检查，到期前 30d 续）或 agent 本地 timer——**建议 Central 调度**（统一审计；agent 离线时续期延迟可接受，节点侧留兜底 timer 可选）。
- **前端**：证书列表（到期倒计时）、ACME 账号/DNS 账号管理、手动上传。
- 依赖：M2、M15、credentials。ACME 库：lego（1Panel 同款，注意其 fork replace 的教训——直接用上游）。

### M7 File Manager（Phase 2）
- **Agent ops**：`file.{list,stat,mkdir,rename,remove,chmod,chown,read,write}`（分块）、路径校验（root jail 可配：`/` 或前缀白名单）、回收站（可选）。
- 传输：小文件控制流、大文件分块 stream（ARCHITECTURE §3.3）。
- **前端**：双栏/树形、Monaco 编辑、上传拖拽、权限面板、搜索。
- 依赖：M2、M15、M16（`files:read/write` 独立权限码）。风险最高模块之一（路径穿越）→ SECURITY_DESIGN §7。

### M8 System Services（Phase 2）
- **Agent ops**：`systemd.unit.{list,info,start,stop,restart,enable,disable}`、`systemd.logs`（journalctl argv）。
- **前端**：单元列表（状态/自启）、操作、日志。
- 依赖：M2、M15。注意：agent 自己的 unit 操作要防自杀（`vesper-agent.service` restart 提示）。

### M9 Git Deployments（Phase 3）
- **Central**：deployment 实体（repo/branch/path/compose 文件/策略）+ webhook 接收 + 部署历史。
- **Agent ops**：`git.{clone,pull,checkout}`（argv exec，凭证走 credentials/deploy key）、`deploy.run`（组合：git pull → compose up → 健康检查 → 失败回滚到上一 commit/文件）。
- **前端**：部署配置、手动触发、历史、回滚按钮。
- 依赖：M4、M7、credentials、M15。

### M10 Databases（Phase 3）
- **Agent ops**：`db.mysql.*`、`db.postgres.*`、`db.redis.*`：实例状态、库/用户 CRUD、备份（mysqldump/pg_dumpall argv）、远程访问开关（bind/防火墙）。
- **前端**：实例列表、库表用户管理、备份任务。
- 依赖：M2、M15、credentials。Web 管理（phpMyAdmin/Adminer 式）延后——**建议先不做**，psql/mysql CLI + 备份够用（mini-panel 的 pma/adminer 是重水区）。

### M11 Web Terminal（Phase 2）
- **独立会话模型（D5 修订，不走任务管线）**：租约（POST leases，60s 单次消费、无续期）→ WS 握手（Origin 校验 + lease 原子消费）→ `terminal_sessions` 实体（pending→active→closing→closed）→ 五路关闭收敛（客户端主动/超时 idle 15min+absolute 4h/shell 退出/管理员 kill/agent 离线；close_reason 映射见 ARCHITECTURE §3.4）→ close_reason + 字节计数落审计。断开重连 = 新租约新会话（无接管）；PTY 清理与孤儿回收见 ARCHITECTURE §3.4。状态机详见 ARCHITECTURE §3.4、表结构 DATABASE_DESIGN §5b。
- **链路**：浏览器 WS → Central（`terminal:exec` + server grant + 并发上限 per-user 5/per-server 20）→ Agent → **root Helper 派生 pty**（creack/pty；run_as 默认 root，Phase 4 映射系统用户）→ 终端专属 gRPC stream 桥接字节（resize/信号为控制帧）。
- **Agent/Helper 面**：`terminal.open` 是 root **流式 op**（注册表内）但不进任务状态机；Helper 并发通道独立于变更串行通道。
- 审计：租约签发/握手拒绝/会话开启/关闭/kill 全审（denied 也审）；**命令级录制**（Helper ringbuf 抓行）Phase 4 可选开关，默认保留 7 天。
- **前端**：终端 dock（多会话、Zustand 管理、路由切换不死）。
- 依赖：M16（独立权限码 + 可选 re-auth）、M2、Helper（rootd）。**不依赖 M15**（刻意解耦）。
- 明确不做（P2–4）：会话重连/接管（tmux 式 resume 为 Phase 5 候选）、多路复用、录音回放 UI。

### M12 Monitoring（Phase 1 协议+入库 / Phase 2 曲线+rollup 5m / Phase 4 完整）
- **分阶段**（ADR-0006）：**P1** 采集协议（MetricsBatch/labels_hash/去重）+ metrics.db 缓冲 + 批量入库 + raw 日分区 48h 保留；**P2** 5m rollup + ECharts 基础曲线 + 查询路由；**P4** 1h rollup（90d）+ p95 + 进程/容器级指标（容器级经 Helper `docker.stats`）。
- **Agent**：gopsutil 采集环（默认 30s，可配 10s）→ metrics.db → MetricsBatch 上报。
- **Central**：入库（批量 COPY）、rollup 作业（P2 起）、查询 API（粒度路由）、保留清理。
- **前端**：ECharts 曲线（CPU/内存/磁盘/网络/负载）、服务器详情嵌入。
- 依赖：M2、传输基座。

### M13 Alerts（Phase 4）
- **Central**：规则 CRUD + 评估器（内存滚动窗口吃指标流/心跳/证书到期事件）+ 事件去重（fingerprint）+ 通道路由 + 静默/维护窗口 + ack。
- 通道：email（SMTP）、Telegram bot、Webhook（通用）、（扩展：Slack/Discord/自定义）。
- **前端**：规则编辑器、事件中心、通道管理+测试发送。
- 依赖：M12、M2（离线检测）、credentials（通道 secret）。

### M14 Backups（Phase 4）
- **两层**：① Central 自备份（PG dump + pki + config → 远端）；② 节点备份任务（对象：compose 文件/站点目录/DB dump/容器卷 tar → 本地目录 + S3 兼容远端）。
- **存储拓扑（ADR-0015）**：`S3Compatible` 与 Central 自备份跑在 **Central 侧**；节点本地备份经 Helper 用 `LocalStorage`；节点远端备份（S3）由节点流向 **Central 中转**（节点不直连对象存储，凭据只在 Central 解密）。
- **Storage Provider 接口（D15 修订）**：`Put/Get/List/Delete/Stat` + 能力探测（multipart/range）；实现 `LocalStorage`（**openat2 RESOLVE_BENEATH 内核 jail**，回退 dirfd+O_NOFOLLOW walk；tmp+rename 原子写 + 父目录 fsync + 覆盖审计）与 `S3Compatible`（MinIO/R2/B2/AWS，endpoint/path-style 可配，凭据走 credentials 库）。**接口 Phase 1 定型、LocalStorage Phase 2 落地（开发/测试）、S3 + 业务 Phase 4**（DP-3 决议：key 即对象 ID，ADR-0015）。
- **Agent ops**：`backup.{create,restore,list,verify}`（tar/zstd argv、MANIFEST + 签名——mini-panel `internal/backup/` 模式；restore 为 destructive 级，经 Helper）。
- **前端**：备份策略（schedules 驱动）、历史、恢复向导（两步确认 + 输入目标名防误触）。
- 依赖：M4/M5/M10 的对象、Storage Provider、M15、Helper。

### M15 Tasks（Phase 1 基座 / Phase 4 计划任务）
- 见 ARCHITECTURE §6。模块面：任务中心 UI（过滤/详情/日志流/取消/重试）、schedules CRUD、批量任务（canary/并发度）。
- 依赖：传输基座。

### M16 Users & Permissions（Phase 1 基础 / Phase 4 完整）
- 见 DATABASE_DESIGN §2。模块面：用户 CRUD、角色管理、server grants、API Key 管理、会话列表（踢人）、Passkey（Phase 5）。
- 依赖：无。**权限码表是全局契约**，每个模块上线时注册自己的码。

### M17 Audit Logs（Phase 1 基座 / Phase 4 检索强化）
- Central 审计中间件（声明式元数据：perm + audit 模板）+ 任务完成审计 + 登录审计；检索 UI（actor/action/server/时间/相关性）+ CSV/JSON 导出 + correlation 跳转任务。
- 依赖：基座。

### M18 Settings（Phase 1 基础）
- 系统设置键值 UI：Central 对外地址/端口、enrollment 默认策略（TTL/max uses）、指标采样与保留、审计保留、通知通道入口（Phase 4）、关于/版本。
- 依赖：基座。

## 3. 优先级矩阵

| 优先级 | 模块 | 理由 |
|---|---|---|
| P0 基座 | M2 Servers、M15 Tasks、M16 Users、M17 Audit、M18 Settings | 没有它们其他模块无处落脚 |
| P1 核心运维 | M3 Docker、M4 Compose、M7 Files、M8 Services、M11 Terminal、M12 Monitoring、M1 Dashboard | MVP 承诺的闭环 |
| P2 站点与部署 | M5 Nginx、M6 SSL、M9 Git、M10 Databases | 第二增长曲线，依赖 P1 |
| P3 可靠性 | M13 Alerts、M14 Backups、schedules 深化、批量任务 | "装完能忘"的前提 |
| P4 打磨 | 国际化、Passkey/SSO、哈希链审计、灰度升级、Prometheus 输出 | Phase 5+ |

## 4. 每模块的统一交付切面（Definition of Module Done）

1. proto：op 定义 + REST DTO（Zod/validator 对齐）；
2. Agent：op 实现 + 注册表条目（风险级/锁键/回滚/审计模板）+ 单测；
3. Central：service + repo + REST + 权限码 + 审计元数据；
4. 前端：feature 目录（api/hooks/components）+ 路由 + 权限守卫；
5. 测试：op 单测 + 派发集成测试（testcontainers PG + 假 agent）+ E2E 一条旅程；
6. 文档：MODULE_DESIGN 卡片补细节 + CHANGELOG。

**任何新模块不许绕过这六件事**——这是防止 18 模块烂掉的制度。