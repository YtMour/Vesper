# ADR-0004 — 文件传输通道：控制流关联（小操作）+ 独立分块 stream（大文件）

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：ARCHITECTURE.md §3.3、MODULE_DESIGN.md M7、SECURITY_DESIGN.md §7

## 背景

File Manager 有两类流量：高频小操作（ls/stat/mkdir/rename/chmod/读小文件，延迟敏感）和大文件传输（上传下载，吞吐敏感、可能数 GB）。节点不开端口，一切经 Central 中转。需要决定这两类流量在 Agent 连接上的承载方式。

## 决策

1. **小操作走控制流**：`FileOp` 信封挂在 Connect 双向流上，`request_id` 关联应答（与 DispatchTask 同一套关联机制，不新增连接语义）。
2. **大文件走独立 stream**：同一 HTTP/2 连接上开专属 `FileTransfer` bidi stream，64KB 分块，双向流控；进度上报；断点续传或明确失败（Phase 2 二选一实现，先明确失败）。
3. **阈值**：≤ 1MB 走控制流内联（base64/bytes 字段），> 1MB 或客户端声明流式 → 独立 stream。
4. **权限与校验**：路径全部过 `safepath`（Clean + jail 前缀 + symlink 解析后重判）；写类与 jail 外路径经 root Helper（ADR-0011）。
5. **Central 中转**：浏览器 ↔ Central 用 REST（分块 multipart）/ Central ↔ Agent 用 gRPC stream；Central 不落盘（流式转发），内存窗口限压。

## 理由

- 小操作占 File Manager 请求量 95%+，走控制流省掉 stream 建立/清理/并发管理。
- 大文件走独立 stream 避免 head-of-line blocking 卡住控制面（任务派发/心跳不被 GB 级传输饿死）。
- 同一连接多路复用：不增加端口、不增加 mTLS 会话数。
- 阈值分流是 1Panel/mini-panel 文件管理实现的共同直觉（小 API + SFTP/分块并存），Vesper 用一条连接统一。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| 全走独立 stream（含小操作） | 每次 ls 一个 stream 的建立/关闭开销与代码复杂度；并发管理面变大 |
| 全走控制流（含大文件） | GB 级传输阻塞控制面帧；分块重组逻辑污染信封层 |
| Agent 侧临时 SFTP/HTTP 服务 | 节点开端口，违背外连原则；多一套认证 |
| 第三方对象存储直传（预签名 URL） | 节点要能直达存储；Phase 5+ 优化项（备份场景先评估） |

## 影响

- proto：files.proto（FileOp 信封 + FileTransfer stream + 分块/进度消息）。
- Agent：transport 增加 stream 解复用；ops/file 实现分两条路径。
- Central：bridge 层流式转发（不整读内存）；限压与超时。
- 测试：1GB 传输、中途断流、jail 穿越（`../`、symlink）、并发传输上限。

## 实施阶段

- **Phase 2**：小操作全量 + 大文件分块 stream + 进度 + 明确失败语义 + jail 校验测试。
- **Phase 4**：断点续传（可选）、传输速率限制、回收站。
- **Phase 5**：直传优化评估。