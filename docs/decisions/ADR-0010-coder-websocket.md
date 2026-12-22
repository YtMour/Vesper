# ADR-0010 — 浏览器侧 WebSocket 库：coder/websocket

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：TECH_STACK.md §2、ADR-0005（终端链路）

## 背景

浏览器 ↔ Central 的 WebSocket 只服务两个场景：Web Terminal 字节流与（可选的）任务日志流式推送。Central 侧需要一个 Go WS 库做握手、帧读写、ping/pong、关闭码。两个参考项目各选一家：1Panel 用 `gorilla/websocket`（core/agent go.mod），mini-panel 用 `coder/websocket`。

## 决策

- **`coder/websocket`**（v1，`github.com/coder/websocket`）作为 Central 侧 WS 实现。
- 使用面收敛在 `internal/api` 的终端/日志两个 handler + 一个薄桥接层（WS conn ↔ gRPC stream 双向 copy，带帧大小/速率上限）。
- 浏览器侧用原生 `WebSocket`（xterm.js 对接），不引前端 WS 库。

## 理由

- **维护活跃度**：gorilla/websocket 长期由单一维护者看顾（2022 年后节奏放缓，社区多次呼吁接管）；coder/websocket 由Coder 团队为生产环境（Workspaces）维护，API 更现代（context 原生、Close 语义清晰、buf 读写）。【Phase 1 落地前复核两家最新维护状态，若 gorilla 恢复活跃则本 ADR 重开——成本极低，两个库 API 面相近】
- mini-panel 在"面板终端 + 受限环境"场景已验证 coder/websocket 的适配性。
- context.Context 原生贯穿握手/读写，与 Vesper 的 deadline/取消纪律（终端会话收割）一致。
- 依赖面：两者都轻，差异不构成架构影响——所以按维护性与 API  modernity 选。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| gorilla/websocket（1Panel 同款） | 成熟但维护节奏存疑；API 无 context；Close 语义历史包袱——不致命，Phase 1 复核后可翻案 |
| nhooyr/websocket（melody 接力） | 社区接力后活跃度同样存疑 |
| 原生 hijack 手搓 RFC6455 | 握手/mask/close 帧全手搓，纯浪费 |
| SSE 单向替代 | 终端是双向字节流，SSE 只够日志流——日志流也可以 SSE，但统一 WS 少一套机制 |

## 影响

- Central go.mod 直接依赖 +1（coder/websocket）；TECH_STACK §6 许可核对：MIT（注意仓库双授权版本说明，核对所选 license 文件）。
- 终端桥接层：WS ↔ gRPC stream copy，帧上限（防巨帧 DoS）、ping/pong 30s、关闭码映射（1000 normal / 1001 going-away / 4000+ 应用码：lease 失效、session 收割、agent 离线）。
- Origin 校验中间件（`middleware/websocket_origin.go` 思路，1Panel 同款）挂在 WS 升级路径。

## 实施阶段

- **Phase 2**：随终端模块落地（ADR-0005）；桥接层 + Origin 校验 + 关闭码映射 + 并发/泄漏测试。
- **Phase 4**：任务日志流式推送若选 WS 通道则复用本库（或 SSE，届时再定）。