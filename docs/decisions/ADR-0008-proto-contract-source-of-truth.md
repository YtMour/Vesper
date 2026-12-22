# ADR-0008 — Protobuf 作为参数校验与契约的唯一真源

- **状态**：Accepted（R1 评审确认 + 工程规范 §6 强化，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：TECH_STACK.md §1/§2、ARCHITECTURE.md §10.1/§10.2、AGENTS.md §3

## 背景

校验源可能散落三处：前端 Zod、后端 validator、op 内部手写检查。R0 已有倾向（proto 为准、Zod 仅 UI），R1 评审把它升为工程规范：**Protobuf 是服务间契约唯一真源，Buf 管理 schema 与 breaking change**。

## 决策

1. **契约面**：Central↔Agent、Agent↔Helper、全部 op 参数与消息以 `api/proto/vesper/v1/` 为唯一真源；`api/gen/` 只经 `scripts/gen-proto.sh` 生成，只读。
2. **Buf 纪律**：`buf lint` + `buf breaking`（对比 main 分支）进 CI；字段编号遵守 reserved 规则；proto 变更必须附 breaking 说明；生成器配置进 `buf.gen.yaml`。
3. **校验分层**：
   - **proto 层**：消息结构（字段类型/存在性），可选 buf validate 插件声明基础约束；
   - **op domain 层**（真校验）：Agent 侧 op 入口过 domain validator（路径 jail、用户名正则、端口范围、域名白名单……）；**root op 在 Helper 侧独立再校验一次**（ADR-0011）；
   - **Zod 层**：仅 UI 表单即时反馈，**不作为安全边界**（前端校验可绕过）。
4. **REST DTO**：由 proto 派生——优先代码生成（proto → TS 类型 / openapi），次选严格对齐 review；禁止 handler 私造第三种参数形态。
5. **中央↔前端类型**：TS 类型从 proto 生成进 `frontend/src/types/`（或 gen 包导出），手改即违规。

## 理由

- 单一真源 = 变更只 review 一处；buf breaking 把"契约回退"从口头上升到 CI 拦截。
- mini-panel 的教训与经验都在 `internal/ctl/request.go`：校验集中在 op 边界做一次做严（Argv 白名单），而不是散在传输层——Vesper 把"op 边界"定为 proto message + domain validator 双层。
- Helper 二次校验要求"校验函数可独立调用"——proto 解码后调同一 validator，天然满足。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| Zod 双源（前后端各自维护 schema） | 两份 schema 漂移是必然；Zod 在前端可绕过，做安全边界是幻觉 |
| OpenAPI-first（REST 定义契约，gRPC 附属） | Agent↔Central 不是 REST 语义；OpenAPI 管不了流式与双向消息 |
| JSON Schema 统一 | 流式/双向/信封表达力弱于 proto；工具链（buf）更成熟 |
| 纯手写 Go struct 校验（1Panel 模式） | 无契约层、无 breaking 检测、前后端类型靠复制 |

## 影响

- `api/proto/` + buf 配置 + `scripts/gen-proto.sh` 成为 Phase 1 第一批文件。
- CI 增加 buf lint/breaking job；PR 模板含 breaking 说明栏。
- 前端类型生成管线（proto → TS）进 Phase 1 工具链。
- Review 规则：op 新增 = proto + domain validator + Helper 校验测试（root op）三件套。

## 实施阶段

- **Phase 1**：buf 工程化 + 首批 proto（envelope/agent/enrollment/tasks/metrics）+ 生成管线 + CI breaking check。
- **Phase 2**：ops proto 按域 expansion + TS 类型生成全量接入。
- **持续**：buf validate 插件按需引入（不强制 Phase 1）。