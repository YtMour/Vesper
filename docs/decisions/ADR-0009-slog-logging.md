# ADR-0009 — 日志库：标准库 slog（替代 logrus）

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：TECH_STACK.md §2、ARCHITECTURE.md §7

## 背景

两个参考项目都用 `sirupsen/logrus`（1Panel core/agent go.mod 直接依赖；mini-panel 经间接依赖）。Vesper 从零选择：Central 与 Agent 都需要结构化运行日志（JSON、request_id 关联、级别过滤），且 Agent 日志要进 journald 供 `diag` 打包。

## 决策

- **`log/slog`**（Go 1.21+ 标准库）作为唯一日志 API。
- `internal/logx/` 薄封装：JSON Handler 默认、`request_id`/`server_id`/`agent_id` 走 `With` 上下文注入、级别由配置（`LOG_LEVEL`/config）、输出 stdout（systemd journal 收集）。
- 第三方库回调桥接：gin/grpc/docker SDK 等要求 logrus/标准 log 的地方用适配 writer 导入 slog（`slog` → `log.Logger` bridge），不反向。
- Gin 中间件：请求日志一条结构化记录（method/path/status/duration/request_id/user）。

## 理由

- **零依赖**：标准库，免 logrus 的传递依赖与许可核对（TECH_STACK §6 清单项 -1）。
- 结构化原生（Attrs），性能与 API 设计是 logrus 的换代方向；logrus 社区事实上的维护停滞。
- 上下文关联（With/Handler）正好承载 Vesper 的 request_id/correlation_id 纪律。
- 参考项目用 logrus 是历史（2010s 选型惯性），不是论证——vendor 只读规则下我们学设计不学依赖。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| logrus（两家参考同款） | 多一个直接依赖；维护停滞；结构化 API 老旧 |
| zap（uber） | 性能极致但 API 侵入（SugaredLogger 分裂）；Vesper 非瓶颈场景，slog 够用 |
| zerolog | 同上；零分配优势在日志量级（<1k 行/s）下无感 |
| log/slog + 自研 handler 全家桶 | 过度工程；logx 薄封装即可 |

## 影响

- 三 module 各自 `internal/logx/`（或 central/agent 共用一份小包——经 api/gen 之外允许极小共享？规则：复制优于共享，两个 logx 各 ~80 行）。
- 审计/运行日志分界写进 ARCHITECTURE §7：slog = 运行日志（journald），audit_logs = 业务审计（PG）。
- `vesper-agent diag` 打包 journald 最近 N 行 + 配置文件 + 证书元数据。

## 实施阶段

- **Phase 1**：logx 封装 + gin/grpc 桥接 + 请求日志中间件 + diag 雏形。
- **Phase 2**：结构化字段规范（哪些 op 日志带哪些 Attr）进模块六切面。
- **Phase 5**：日志采样/级别动态调整（可选）。