# ADR-0013 — MVP 切面：Phase 1 + Phase 2 为首版交付

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：PRODUCT.md §4、DEVELOPMENT_ROADMAP.md §3/§4

## 背景

18 个模块（M1–M18）+ 基座，一次做完要 7–9 个月，风险与反馈周期都太长。需要切一个"MVP"：做完就能真实管住两台服务器、有闭环价值、且是后续模块的依赖底座。

## 决策

**MVP = Phase 1（基座）+ Phase 2（核心 ops）**：

- **Phase 1 基座**：Monorepo/契约/CI、任务管线（派发/journal/reconcile/幂等/审计）、认证授权（session/CSRF/RBAC）、enrollment + 证书、双进程骨架（ADR-0011）、监控协议与入库、前端骨架（登录/服务器列表/任务中心/审计）。
- **Phase 2 核心 ops**：Docker、Compose、Files、Services、Terminal（独立会话模型）、Monitoring 曲线、Dashboard 卡片、Helper 迁入（docker/compose/systemd/pty/文件写）。
- **验收口径**：PRODUCT §4——两台真机完成「接入 → 部署 compose 应用 → 改文件 → 开终端 → 看监控 → 查审计」闭环。

**MVP 之后**：Phase 3（Nginx/Sites、SSL、Git Deploy、DB）→ Phase 4（Alerts、Backups、Schedules 全接入、批量任务）→ Phase 5（安全精细化、升级、多实例）。

## 理由

- Phase 2 的六模块互相咬合：Compose 依赖 Docker、Files 为 Compose 改配置、Terminal 是万能兜底、Monitoring 验证基座数据面——拆开任何一个都会让闭环断掉。
- Docker/Compose + Files + Services + Terminal 覆盖单机运维 80% 日常；Nginx/SSL/Git/DB 是"网站主机"场景扩展，放第二批不伤通用性。
- 基座先行（Phase 1 单独验收）：任务管线与 enrollment 是全局多骨之骨，先钉死再铺模块，避免模块倒逼基座返工。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| 更小 MVP（Phase 1 + Docker/Terminal 两模块） | 无 Files/Compose 则真实部署场景残缺；用户日常仍要 SSH |
| 更大 MVP（+ Nginx/Sites 基础） | 拖 4–6 周；网站主机是场景不是普适需求 |
| 按模块垂直切片先做全模块纵切一遍再横向深化 | 基座（任务管线/reconcile）没先钉死，每模块都浅尝任务语义，返工面大 |

## 影响

- ROADMAP 的阶段/验收/估算以此切面为准（Phase 1 5–7 周、Phase 2 6–8 周，MVP 3.5–4.5 个月）。
- 前端 Phase 1 只做骨架四页，Phase 2 铺六模块页面——避免骨架期过度建设 UI。
- 发布物：MVP 安装包（central + agent 双模式 + installer）在 Phase 2 末产出。

## 实施阶段

- 本 ADR 即切面定义；执行随 DEVELOPMENT_ROADMAP Phase 1–2。
- **复核点**：Phase 1 验收后重估 Phase 2 排期（基座实际耗时偏差 > 2 周则调整模块顺序）。