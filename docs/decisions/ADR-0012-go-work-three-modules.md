# ADR-0012 — Go 工程形态：go.work 聚合三 module

- **状态**：Accepted（R1 评审确认 + 版本统一规范，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：TECH_STACK.md §7、DIRECTORY_STRUCTURE.md §2、AGENTS.md §2/§3

## 背景

Vesper 有三个 Go 编译单元：Central、Agent、api/gen（buf 产物）。1Panel 的先例是 core/agent 两个独立 module（各自 go.mod/go.sum）；代价是 dto/request/response 结构体在两侧各一份、依赖版本漂移。R1 评审要求：**统一 Central、Agent、api-gen 的 Go 版本及依赖管理**。

## 决策

1. **三 module**：`backend/central`、`backend/agent`、`api/gen` 各自 go.mod（module path `github.com/vesper/vesper/...`）。
2. **go.work 聚合**：根目录 `go.work` 列出三 module；本地与 CI 统一 `go work` 构建；`go work sync` 进维护脚本。
3. **依赖边界**：central 与 agent **只经 `api/gen` 交换类型**，禁止互相 import 内部包（ESLint 式规则用 `depguard`/CI import 检查落地）；共享极小工具（logx 等）允许**复制优于共享**（各 ~80 行）。
4. **版本统一**：三 module 的 `go` + `toolchain` 指令一致；`scripts/check-versions.sh` 校验（go 版本、关键依赖大版本）进 CI；依赖升级单点（renovate/Dependabot 一个配置）+ go-licenses 扫描。
5. **api/gen 独立 module 的理由**：buf 产物有自己的依赖面（grpc/protobuf），独立 module 让 central/agent 按自身节奏升 grpc，不被对方绑定。

## 理由

- 独立 module = 依赖边界物理化：agent 不会被动吃进 central 的 PG 驱动；central 不会吃进 agent 的 docker SDK——go.mod 体积与 CVE 面都收窄。
- go.work 解决多 module 本地开发体验（一次 build/test 全部）。
- 1Panel 双 module 证明了可行性，也暴露了"无边界规则时类型复制"的痛点——Vesper 用 api/gen 唯一交换点补掉。
- 版本统一 + CI 校验是 R1 规范条文，check-versions.sh 是它的执行形态。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| 单 module 多 cmd（1Panel core 早期形态/ mini-panel 形态） | central 与 agent 依赖面混在一起（PG 驱动 + docker SDK 同树）；api/gen 产物与手写代码同 module 边界模糊 |
| go.work + 共享 `pkg/` 第四 module | 共享包会慢慢长成垃圾场（谁都想塞）；复制优于共享更干净 |
| 单 git repo 多 module 无 go.work | 本地开发要逐 module cd，CI 矩阵翻倍脚本 |
| Replace 指令互指 | 循环依赖隐患；go.work 是官方解 |

## 影响

- 根目录：`go.work`、`go.work.sum`、`scripts/check-versions.sh`。
- CI：三 module 矩阵构建 + import 边界检查 + 版本一致性检查。
- 发布：release 产物 = vesper-central + vesper-agent（双模式）+ 前端嵌入资源；api/gen 随两侧引用版本走 tag。

## 实施阶段

- **Phase 1**：三 module + go.work + check-versions.sh + import 边界 CI + renovate 配置。
- **持续**：升级走 ADR；Phase 5 复核是否值得引入第四共享 module（若复制痛点真实出现）。