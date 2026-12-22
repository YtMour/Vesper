# PRODUCT — Vesper 产品需求规划

> Phase 0 交付物 1/9。定义产品是什么、给谁用、管什么、MVP 切在哪里。

## 1. 核心定位

**Vesper 是一个自托管的多服务器 Linux 基础设施管理平台**：一台 Central 统一控制 N 台 Linux 服务器上的 Docker、Compose 应用、网站、证书、文件、服务、数据库、备份、监控与告警。

三条产品原则（从参考项目分析反推）：

1. **节点自治，中心协调**（借自 mini-panel RFC-001 与 1Panel 实践）：Central 挂了，各服务器上的 nginx、容器、证书续期、cron、备份照常运行；Central 只是控制台和调度器，不是数据面。节点上的 Agent 是资源状态的真相源，Central 存副本/缓存并标注 `last_seen`/`stale`。
2. **节点不开管理端口**：Agent 主动外连 Central（gRPC + mTLS 双向流），防火墙只需要放行 Central 的 443/8443 入站。新服务器接入 = 一条 enrollment 命令。
3. **一切变更是类型化操作，不是 shell**：Agent 侧只有 typed operation 注册表（无通用 exec），Central 侧只有 REST/gRPC 契约，杜绝"面板 = 远程 root shell 按钮"的审计黑洞。

**非目标**（Phase 0–5 内不做）：Kubernetes 编排、计费/多租户 SaaS、应用商店、HA 多 Central、云厂商 provisioning、Windows 节点。

## 2. 目标用户与场景

| 用户 | 场景 | 痛点 |
|---|---|---|
| 独立开发者 / 小团队运维 | 3–20 台 VPS：跑 Docker 应用、站点、数据库 | SSH 逐台登；noVNC 式 scattered 运维；不知道哪台挂了 |
| 自托管爱好者 | 家庭实验室 / 私有云：QingPan、alist、各种 compose 应用 | 升级/备份/证书全手工 |
| 小型服务商技术人员 | 给客户管几台到几十台机器 | 需要审计、权限分级、操作留痕 |
|  solo 全栈 | 白天写代码晚上当运维 | 要一个"装完就忘、坏前有告警"的控制台 |

**关键用户旅程**：

1. **接入**：装 Central → 网页初始化管理员 → Servers → Add Server → 复制 enrollment 命令 → SSH 到新机器粘贴 → 服务器出现在列表，绿色在线。
2. **日常**：Dashboard 看全局 → 某服务器 CPU 飙 → 点进去看进程/容器 → 重启容器 → 审计日志留痕。
3. **部署**：Git Deployments 填仓库 + 分支 + compose 文件 → Deploy → 看任务流 → 失败回滚。
4. **半夜**：磁盘 90% 告警推到 Telegram/邮件 → 打开面板 → File Manager 清日志 → Backup 任务兜底。

## 3. 功能模块（18 个）

详细设计见 MODULE_DESIGN.md，此处给范围定义：

| # | 模块 | 范围 |
|---|---|---|
| 1 | Dashboard | 全局概览：服务器健康、任务、告警、快捷入口；单服务器详情视图 |
| 2 | Servers | 服务器注册/enrollment、在线状态、分组、标签、能力清单、Agent 版本 |
| 3 | Docker | 容器/镜像/网络/卷：列表、启停、日志、inspect、重建、镜像管理 |
| 4 | Docker Compose | 项目（compose 文件）管理：up/down/restart/pull/日志/编辑 |
| 5 | Websites / Nginx | 站点、vhost 编辑、反代、静态站点、nginx 配置与重载 |
| 6 | SSL Certificates | ACME（HTTP/DNS 验证）、自动续期、自定义证书、到期提醒 |
| 7 | File Manager | 目录树、读写、上传下载（分块）、权限、编辑器、回收站 |
| 8 | System Services | systemd 单元管理：启停、自启、日志、状态 |
| 9 | Git Deployments | 仓库 → 服务器部署：pull/build/compose up、hook 触发、回滚 |
| 10 | Databases | MySQL/PostgreSQL/Redis 实例管理：库/用户/备份/远程访问 |
| 11 | Web Terminal | xterm.js ↔ Central ↔ Agent ↔ pty/SSH；会话授权与录屏（可选） |
| 12 | Monitoring | CPU/内存/磁盘/网络/进程/容器指标；历史曲线；rollup |
| 13 | Alerts | 阈值与事件规则、多通道推送（邮件/Telegram/Webhook）、静默 |
| 14 | Backups | 面板级+节点级备份：站点/库/容器卷/compose 清单 → 本地+S3 兼容远端 |
| 15 | Tasks | 任务中心：类型化任务、进度、日志、取消、重试、计划任务（cron） |
| 16 | Users & Permissions | 用户、角色、权限码、服务器级授权、API Key、会话 |
| 17 | Audit Logs | 全操作审计：谁/哪台/什么/结果/关联 ID；检索与导出 |
| 18 | Settings | 系统设置：Central 地址、证书、通知通道、备份策略、关于 |

## 4. MVP 范围（Phase 1 + Phase 2 交付）

**MVP = 一个能安全接入服务器、跑容器、管文件、开终端、看监控、留下审计的闭环。**

纳入 MVP：

- Servers + enrollment + mTLS + 心跳 + Agent 状态
- Users & Permissions（Owner/Admin/Operator/Viewer 四角色 + 服务器级授权）
- Tasks（派发/进度/日志/取消 + Agent journal/幂等）
- Docker + Docker Compose（完整日常操作）
- File Manager（读写/上传下载/权限/编辑）
- System Services（systemd 基础操作）
- Web Terminal（授权 + 审计 + 会话管理）
- Monitoring（基础指标 + 曲线 + Dashboard 卡片）
- Audit Logs（全链路审计 + 检索）
- Settings（基础）+ Dashboard

MVP 明确**不**含：Websites/Nginx、SSL、Git Deploy、Databases、Backups、Alerts（仅 Dashboard 显示指标，不做告警引擎）——它们是 Phase 3/4 的增量，依赖关系见 MODULE_DESIGN.md §4。

**MVP 验收口径**：在 2 台真实 Linux 服务器上，用浏览器完成「接入 → 部署一个 compose 应用 → 改文件 → 开终端 → 看监控 → 查审计」全流程，拔掉 Central 再插上，节点本地服务不受影响，任务状态正确 reconcile。

## 5. 暂不开发（Phase 5 之后评估）

| 功能 | 理由 |
|---|---|
| Kubernetes | 参考项目都没有成功先例；单机 Docker 场景先吃透 |
| 应用商店 | 1Panel 的 appstore 是重资产（165+ 应用资源）；Git Deploy + Compose 覆盖 80% 需求 |
| 多 Central / HA | 单点 + 备份恢复先行（RFC-001 同判断） |
| SSO（OIDC/LDAP/SAML） | 1Panel 放在 xpack 的位置；本地账号 + Passkey 先行 |
| 邮件服务器 / WAF / fail2ban 管理 | mini-panel 的深水区，非多机运维主线 |
| 计费 / 多租户 | 独立开发项目，自托管为主 |
| 移动端原生 App | 响应式 Web 先行 |
| AI 集成 | 1Panel v2 的 MCP 方向；等平台稳定后再议 |

## 6. 产品级风险

| 风险 | 缓解 |
|---|---|
| 范围爆炸（18 模块 × 参考项目功能面巨大） | MVP 硬切 + MODULE_DESIGN 依赖排序 + 每 Phase 验收标准 |
| "面板变成 root shell" 安全滑坡 | typed op 注册表纪律（SECURITY_DESIGN §1/§7），Code Review 卡 |
| Agent 资源占用拖垮小 VPS | 预算：idle RSS ≤ 30MB、CPU < 1%（RFC-001 预算的放宽版）；Phase 1 起持续测 |
| 多节点规模下的指标写入压力 | rollup 三层 + 批量上报 + PG 分区（DATABASE_DESIGN §6） |
| 单人开发节奏 | Phase 0 文档锁范围，Phase 1 骨架先行，垂直切片推进 |