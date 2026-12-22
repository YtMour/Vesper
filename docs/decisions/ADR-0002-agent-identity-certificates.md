# ADR-0002 — Agent 身份：per-agent 客户端证书 + enrollment token 引导

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：SECURITY_DESIGN.md §3/§4、ARCHITECTURE.md §3.1、DATABASE_DESIGN.md §3、REFERENCE_ANALYSIS.md §I.10

## 背景

多机架构的第一个信任问题：新服务器如何安全接入 Central？接入后如何证明"我是 agent #X"而不是冒充者？参考：mini-panel RFC-001 §5（提案）给出 enrollment token（一次性、TTL 10min、存 hash）→ 本机生成私钥发 CSR → Hub 审批发证书 → WSS+mTLS 外连的完整流程；1Panel 用 `Proxy-Id` header 对比 `/etc/1panel/.nodeProxyID` 文件做节点绑定（OSS 可见接口，xpack 实现【待确认】）+ 本地 socket 免认证的 `IsMaster` 分界。

## 决策

1. **CA**：Central 首启生成自签 CA（`/etc/vesper/pki/ca.{crt,key}`，ECDSA P-256）；ca.key 0600；Agent 经 enroll 响应拿到 ca.crt 并打印 fingerprint 供人工比对。
2. **Enrollment**：Central 生成 token（32B 随机，DB 只存 SHA-256，TTL 默认 10min，max_uses=1，`UPDATE...WHERE consumed_at IS NULL` 原子消费）→ 运维在节点粘贴一条命令 → Agent 本机生成 P-256 密钥对（**私钥落盘 0600，不过网**）→ `EnrollmentService.Enroll(CSR, token, hostname)`（单向 TLS + token）。
3. **签发**：Central 校验 token/hint → 签客户端证书，**SAN URI = `vesper://agent/<agent_id>`**，有效期 90d，记 `agent_certificates`（serial/fingerprint/status/轮换链 parent_cert_id）。
4. **身份判定**：mTLS 握手后 Central 从 peer cert 提取 agent_id，**不信任消息体自报**；Hello 里的 agent_id 只做一致性断言，不一致 = 断流 + 安全审计。
5. **吊销**：`agent_certificates.status` + 内存缓存；流建立时必查；吊销 → 服务端关流；re-enroll 走新 token。
6. **轮换**：剩余寿命 < 1/3（30d）时经控制流发 CertRenewalRequest → 签新 → 原子换文件 → 旧证书标 rotated（重叠期）；CA 轮换双 CA 并存（Phase 4）。
7. **一机一 agent**：re-enroll = 同 server 新实例，`current_agent_id` 切换，旧证书 superseded（24h 宽限后 revoked）。
8. **可选加固**：双向 fingerprint 钉扎（agent.yml `expected_fingerprint` / Central 侧），默认关。

## 理由

- 证书身份 = **连接级认证**，早于任何应用层消息；吊销/轮换/审计都有现成抓手（证书表）。
- token 只引导信任、不承载运行时认证——10min 一次性窗口把 enrollment 攻击面缩到最小。
- 私钥本机生成不过网：enroll 响应被 MITM 也偷不走私钥（RFC-001 同款判断）。
- SAN 绑定取代 1Panel 的文件指纹对比：内核/TLS 层保证，少一个可被篡改的本地文件。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| 共享预共享 token + TLS（无 per-agent 证书） | 无独立身份：一个 token 泄 = 全网 agent 身份可冒充；无法单节点吊销 |
| 外部 CA（cert-manager/acme） | 多一个依赖；自托管面板自管 CA 是行业常态（Vault/Consul 同款） |
| SSH 引导（Central 存节点 SSH 凭据反连） | 要存全网 SSH 私钥 + 节点开 22 入站；违背外连原则 |
| 1Panel Proxy-Id 文件指纹 | 本地文件可被 root 以下攻击者读/改；证书 SAN 更强 |

## 影响

- DB：`enrollments`、`agent_certificates`（含轮换链字段）、`agents.current_agent_id`。
- Central：CA 管理、EnrollmentService、吊销缓存、证书到期监控（进 Alerts 规则源）。
- Agent：`enroll` CLI、密钥/证书文件管理（0600）、`diag` 只输出证书元数据不输出私钥。
- 安装器：enroll 命令体验（一条 curl | sh 带 token）。

## 实施阶段

- **Phase 1**：CA 生成、enrollment 全流程、SAN 身份、吊销表、90d 证书、re-enroll。
- **Phase 4**：自动轮换（1/3 寿命）、CA 双活轮换、双向钉扎 UI。
- **Phase 5**：Passkey 化的管理员审批流（可选）、证书到期告警接入 Alerts。