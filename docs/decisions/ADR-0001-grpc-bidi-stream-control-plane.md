# ADR-0001 — gRPC 双向流作为 Central↔Agent 控制面传输

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：ARCHITECTURE.md §1/§3/§6、SECURITY_DESIGN.md §3/§10、REFERENCE_ANALYSIS.md Part III/IV

## 背景

Vesper 是多机架构：Central 控制 N 台服务器，Agent 跑在节点上。需要决定控制面传输形态。约束：① 节点尽量不开公网管理端口（新服务器接入只靠 outbound）；② 任务派发需要双向（Central 下发、Agent 回进度/结果）；③ 断线重连是常态（网络、重启、升级），恢复语义必须是一等公民。参考项目现状：mini-panel 单机无此层（只有 RFC-001 提案：WSS + JSON 信封）；1Panel OSS 版 core↔agent 只有同机 Unix socket 反代，跨节点在 xpack【待确认】。

## 决策

- **Agent 拨入**：Agent 持 mTLS 客户端证书连 Central `:8443`，开一条 **bidi stream**（`AgentService.Connect(stream AgentMessage) returns (stream CentralMessage)`）长驻。
- **消息信封**：`{request_id, oneof body}`——上行 Hello/Heartbeat/TaskProgress/TaskResult/MetricsBatch/InventorySnapshot/CertRenewalRequest，下行 HelloAck/HeartbeatAck/DispatchTask/CancelTask/RenewCertificate/Ping。
- **多路复用**：HTTP/2 下终端/文件大流量另开独立 stream（同连接），不阻塞控制面。
- **重连**：指数退避 1s→60s + jitter；重连发 `Hello{agent_id, version, capabilities, last_journal_seq}`，Central 回重放清单；Agent 上报 journal 差集 reconcile。
- **心跳**：15s；Central 3 次丢失标 offline + SSE 广播。
- **恢复语义定级**：传输 **at-least-once** + 执行 **effective exactly-once**（幂等键 + journal + reconcile），不宣称网络层 exactly-once。

## 理由

1. **契约免费**：proto 定义消息即文档/校验/代码生成，对比 WS+JSON 要手搓信封（RFC-001 §5 的 request_id/idempotency_key/deadline 字段全得自己实现自己测）。
2. **mTLS 原生集成**：gRPC + x509 握手成熟，peer 身份（SAN agent_id）直接从 TLS 层取，不用应用层再验一遍。
3. **流控/背压/状态码免费**：HTTP/2 流控 + gRPC status 覆盖错误分类。
4. **外连模型**：Agent 拨入天然满足"节点不开端口"；Central 重启后 Agent 自动回连。
5. 用户已定 gRPC 方向，且论据独立成立。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| WebSocket + JSON 信封（RFC-001 提案路线） | 信封/版本/背压/重连全手搓；无契约层；但实现门槛略低、浏览器侧调试直观——留作 Phase 5 重连风暴时的对照参考 |
| Agent 监听 + Central 拉取（1Panel 同机模式的网络化版） | 违背"节点不开端口"原则；NAT/防火墙穿透噩梦 |
| NATS/MQTT 消息中间件 | 多一个集群组件要运维；单人项目前期不值 |
| gRPC unary + Agent 轮询 | 延迟高、心跳/进度全变轮询，浪费且复杂 |

## 影响

- `api/proto/vesper/v1/` 成为全局最关键契约：envelope.proto / agent_service.proto 先行，变更走 buf breaking check。
- Central 需 `agentmgr`（流注册表/派发路由/双实例踢除）+ `grpcserver` 两个组件。
- Agent transport 是 Phase 1 最重的单包：重连、退避、journal 对账、必应答语义全在这。
- 测试矩阵加重：reconnect storm、双实例、journal 差集（RFC-001 §14 借用）。

## 实施阶段

- **Phase 1**：Connect 流 + 信封 + Hello/Heartbeat/Dispatch/Progress/Result + 重连/reconcile + 必应答。
- **Phase 2**：终端/文件独立 stream 接入同连接。
- **Phase 4**：MetricsBatch 完整管线（见 ADR-0006）。
- **Phase 5**：协议版本窗口 N/N-1、能力协商强化、灰度。