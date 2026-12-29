# 归档记录 — 远程 Agent 多服务器连接线（M2.1.2 → M2.1.2-A.1）

> 归档日期：**2026-12-29** · 归档决定：**owner**（「多服务器管理 / Agent 远程线先暂停归档，先把基础功能打造好」）
> 归档性质：**暂停扩展线，不是代码回滚**。决策记录 + 未完成事项盘点 + 参考项目研究（mini-panel 为主 / 1Panel 为副）+ 恢复清单。
> 恢复入口：本文 §4 恢复清单；roadmap 侧记录见 [DEVELOPMENT_ROADMAP.md §11](../architecture/DEVELOPMENT_ROADMAP.md)。

---

## 1. 为什么归档

Phase 2 推进到 M2.1.2 时，连接线连续膨胀了三轮（规划轮 §9.9 → 实施轮 §9.10 → 安全闭环审查轮 §9.11），产出密度很高——但全部服务于**第二台机器进来**这个还没发生的需求。同期单机基础能力还有整块没动：

- M2.2 Compose 10 op（owner 已看过排期，未开工）
- M2.3 Terminal D5 独立会话模型（最高危按钮，本就该在 docker 硬化后进场）
- M2.4 前端 Docker/Compose/终端 dock
- 用户/角色管理 REST（RBAC 测试用户至今 SQL 直插，前端缺口清单第 ① 条）

owner 决定：**基础功能优先，多服务器线封版归档**，等单机基础完善后再解冻。归档时连接线自身是完整状态（T1–T16 全绿 + A.1 五修复 + close-free 流生命周期 -race 实证），不存在半成品要救——这正是能安心归档的前提。

## 2. 归档时留在 main 上的东西（不回滚，冻结）

| Commit | 内容 |
|---|---|
| `f9d505c` | M2.1.2-A 实施：`VESPER_GRPC_ADDR`/`VESPER_GRPC_PUBLIC_SAN` 可配置 · SAN 对账重签（leafCoversSANs）· RequestClientCert 六类审查 · F4 sweep + F5 kick · 传输错误三分类 · L1 到期可观测 |
| `cc08bf3` | 补交 grpcsrv/listener.go（首轮漏 staging） |
| `260065c` | A.1 安全闭环：AgentIDFn + 池化 SQLite 一次性读 + Kicked 前置 + SetKickAgent + close(old.Send) |
| `424e758` | close-free 流生命周期（Send 永不关闭；VPS `golang:1.26 -race` 实证修复前 DATA RACE） |
| `3e7c616` | 补交 main.go 的 `SetKickAgent` 接线（第二轮漏 staging，归档轮收掉） |

**单机部署为什么不受影响**：`install-central.sh` 缺省无 `--grpc-public` flag = 回环 `127.0.0.1:8443`，ufw 8443 无规则，同机 agent 拨回环——M2.1.2-A 的所有改动对单机路径是纯 additive。VPS 147.125.241.159 当前就是冻结态：SAN 对账已把公网 IP 签进 leaf（无害，多一个 SAN 不扩大信任面），远程接入能力在、门开着但 ufw 没放行。

## 3. 归档文档清单（本目录，内容未改，仅 git mv）

| 文件 | 轮次 | 内容 |
|---|---|---|
| [M2.1.2_REMOTE_CONNECTIVITY_AUDIT.md](M2.1.2_REMOTE_CONNECTIVITY_AUDIT.md) | 规划 | 连接链路源码逐行核实，F1–F10 发现编号 |
| [M2.1.2_CONNECTIVITY_DESIGN.md](M2.1.2_CONNECTIVITY_DESIGN.md) | 规划 | 方案 A/B/C 对比 + 推荐 A+C 演进 + 拓扑/端口/证书生命周期 |
| [M2.1.2_TEST_PLAN.md](M2.1.2_TEST_PLAN.md) | 规划 | 单 VPS 十一用例 + 实测/模拟/跨 VPS 边界声明 |
| [M2.1.2_REMOTE_CONNECTIVITY_IMPLEMENTATION.md](M2.1.2_REMOTE_CONNECTIVITY_IMPLEMENTATION.md) | 实施 | Task A–F 交付 + T1–T16 实测 + L2 RPC 提案（§8） |
| [M2.1.2A_SECURITY_CLOSURE_REVIEW.md](M2.1.2A_SECURITY_CLOSURE_REVIEW.md) | 审查 | 四边界审查 + 5 修复 + 跨 VPS 验收清单 8 项（§6） |

互链为同目录相对路径，随目录整体移动不断链。VPS 实测证据不随迁：`.ops/evidence/m2.1-vps/10-connectivity/`（本地研究材料，gitignored 纪律同 §4 AGENTS.md）。

## 4. 恢复清单（解冻时按这个顺序捡）

| # | 事项 | 出处 | 级别 |
|---|---|---|---|
| 1 | A / A.1 两轮 owner 复审签认（roadmap §9.10/§9.11 状态行停在「等 owner 复审」） | roadmap | 收账 |
| 2 | 跨 VPS 验收清单 8 项（WAN 长稳 / NAT 超时 / MTU / 丢包退避 / 独立 rootd / 域名 LE / fleet 并发 / IP 变更演练） | SECURITY_CLOSURE_REVIEW §6 | 实测 |
| 3 | 方案 C 正式域名（agent.example.com:8443，A→C 纯配置迁移零返工） | CONNECTIVITY_DESIGN | 演进 |
| 4 | L2 RenewCertificate RPC（proto 提案已写好，agent 侧 renewAfter 自动续期 + 服务端 kick 存量流；需 owner 批准 + 独立 ADR 评审） | IMPLEMENTATION §8 | proto |
| 5 | 8081 ufw 公开化（`ufw allow 8081` 一行，owner 决定） | roadmap §10.1 | 配置 |
| 6 | per-IP 限流子桶（全局单桶定性；触发条件 fleet >100，不取消限流） | SECURITY_CLOSURE_REVIEW D 节 | 提案 |
| 7 | F6 RejectedError 退避打磨（可选；现行 5min 慢环已可用） | AUDIT F6 | 打磨 |

**恢复触发条件**（满足其一即解冻）：第二台真实节点到手 / owner 明确启动多服务器阶段。

## 5. 参考项目研究（恢复时的设计输入）

> 规则同 AGENTS.md §4：vendor 只读，只学设计与思路，引用 cite 路径。

### 5.1 mini-panel（主）— RFC-001 Multi-VPS Hybrid

来源：`vendor/mini-panel/docs/rfc/001-multi-vps-hybrid.md`（219 行，越南语，**提案性质，未实现**——引用时注明）。

**架构**：四模式——Standalone（现状全功能）/ Connected（Standalone + agent）/ Agent Only（无 web 管理面，hosting + scheduler 本地照跑）/ Hub（独立控制平面）。Hub-spoke，**agent 出站 mTLS 拨入 Hub**，Hub 可同机可独立、不默认 root。Hub 挂了 nginx/PHP/DB/SSL/cron/backup 全不停——Hub 不是流量路径。

**协议**（§5）：WSS over mTLS + versioned JSON envelope；`{version, type, request_id, node_id, operation, idempotency_key, deadline, payload}`；node 身份取自认证会话不信自报 node_id；token 10min 单次原子消费 + CSR + Hub 批准发 node UUID + 客户端证书；heartbeat 15s、3 次 missed 判离线；指数退避带 jitter。

**数据**（§6）：**node 是资源真相源，Hub 只有 inventory cache，不做双向 SQLite 同步**；Hub 八张表提案（nodes / node_credentials / enrollments / users+roles+node_grants / jobs+job_attempts / inventory_cache / metrics_samples / audit_events）。

**Job**（§7）：`queued→dispatched→running→succeeded/failed/cancelled/unknown`；timeout≠失败，标 unknown 等重连查 journal；危险操作不自动重放；bulk 有并发上限 + canary + stop-on-failure。

**对 Vesper 的映射**——Vesper 已覆盖且更深的部分：ADR-0001（agent 外连 + gRPC 双向流，方向与 RFC 一致）、ADR-0002（token→CSR + SAN 绑 agent_id，即 RFC §5 全套 + F5/F4 生命周期）、ADR-0011（typed op 注册表 + SO_PEERCRED，RFC 只到「allowlist + peer credentials」一句话）、journal/reconcile/幂等键三件套（RFC §7 的已实现版）。**RFC 真正的增量是这四块**：

1. **§6 Hub 表结构**——尤其 `node_grants`（按 node × action 授权）与 `inventory_cache`（带 revision/observed_at，UI 区分 cache 与真相）；Vesper 现在的 server grants 粒度到不了 action 级。
2. **§10 UI ServerContext 纪律**——每页 server scope 进 URL 和 header；切 node 取消在途请求、重置 selection、destructive 表单不复用；offline 显示带 timestamp 的 cache 并默认锁写。Vesper 前端 9 页目前 scope 在路由参数里，切服务器纪律没成文。
3. **§11 监控预算**——30–60s 采样、detail 24h / 5m rollup 7d / 1h rollup 30d 三层保留、100 node×30s = 288k 样本/天的容量算式；agent idle RSS ≤20MB 预算。对齐 ADR-0006 分阶段，P2 rollup 时直接抄这个保留矩阵。
4. **§2 Agent Only 模式 + §13 阶段 6**——节点不开 web 管理面、Hub offline 时本地 hosting/timer 照跑。Vesper 天然接近（agent 本来就薄），但「Central 挂了本机不停」这条验收从未显式写过，恢复时补进跨 VPS 清单。

**§16 风险表**里 Vesper 没对策的两条：Hub 被入侵的 blast radius 缩减（node-side policy / 本地 revoke——Vesper 有 revoke 但 agent 侧本地吊销策略没有）；版本不兼容窗口（capability negotiation 有 proto 字段，滚动升级流程没演练过）。

### 5.2 1Panel（副）— core/agent 双模块

来源：`vendor/1panel/`，core 与 agent 两个独立 Go module，**同构分层**：`app/{api,dto,model,repo,service,task}` 两边各一套（`vendor/1panel/core/app/` 与 `vendor/1panel/agent/app/`）。

**多节点机制**（与 Vesper 差异最大的地方）：

- **方向相反**：1Panel 是 **master 反代 HTTP 到 node**——node agent 自己跑 HTTP server（`vendor/1panel/agent/router/` 按模块分 ro_*.go），core 把请求 proxy 过去；Vesper 是 agent 出站拨 gRPC 进 Central。1Panel 模型 node 要开端口 + master 持有全量转发面；Vesper 模型 node 零入站。
- **认证**：`vendor/1panel/agent/middleware/certificate.go`——`global.IsMaster` 直接放行；非 master 走 `xpack.MultiNodeProvider.ValidateCertificate(c)` + `/etc/1panel/.nodeProxyID` 文件 + `Proxy-Id` header 三元组比对（proxy-id 不符 = 403/500）。**节点身份绑在一台本地文件上**，对标 Vesper 的 SAN URI `vesper://agent/<id>`（F10）——Vesper 的做法更强（证书内绑定 vs 文件约定），1Panel 的 `.nodeProxyID` 教训是：身份材料落在文件系统时，rename/重装窗口要当崩溃窗口审（A.1 C 节已经这么审过 SAN rename 了，同一课）。
- **agent 是全量 API 镜像**：node agent 带完整 app 层（database/mysql、container、cronjob、ftp、gpu_group……全在 `vendor/1panel/agent/app/model/`），master 侧模块逐个镜像。**代价**：node 侧持续膨胀、每个功能写两遍 DTO/model/service。Vesper 的对策已在架构里——proto 唯一真源 + agent 只跑 typed op 注册表，恢复多服务器时**不要**因为 1Panel 长这样就往 agent 里搬业务模块。
- **多节点是 xpack 付费特性**（`xpack.MultiNodeProvider`）：商业信号——fleet 管理的工程量被 1Panel 标到了付费墙后面，不是「顺手就有」的功能。

**结论**：1Panel 给的反面教材多于正面——方向（入站 vs 出站）、身份（文件 vs 证书 SAN）、模块（镜像 vs 注册表）三条 Vesper 已经都选对了边。恢复时从 1Panel 只拿两样：`.nodeProxyID` 式的**节点本地身份材料审计**（重装/迁移窗口），以及 ro_* 按模块切 router 的**前端模块划分**习惯。

## 6. 解冻后的第一份文档（预定）

`docs/M2.2X_MULTI_SERVER_RESUME.md`：跨 VPS 验收 8 项执行记录 + 方案 C 域名迁移 + mini-panel §6 Hub 表结构的 Vesper 化评审（node_grants / inventory_cache 是否进 ADR-0016）。在那之前，本目录只读。