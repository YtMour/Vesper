# VESPER

> **Quietly in Control.**

Vesper（维斯珀）是一个自托管的多服务器 Linux 基础设施管理平台。它提供统一的控制中心，让你在一台 Central 上集中管理散落在各台 Linux 服务器上的 Docker 环境、应用部署、网站、证书、文件、服务、监控与日常运维。

- **架构**：Central（控制平面）+ Agent（节点守护进程）+ root Helper（rootd，UDS gRPC + SO_PEERCRED），gRPC + mTLS 通信，Agent 主动外连 Central，节点无需开放公网管理端口。
- **形态**：Monorepo —— React 前端、Go Central（PostgreSQL）、Go Agent（SQLite）、Protocol Buffers 契约。
- **状态**：**Phase 1 基座已交付** —— Central/Agent/rootd 三进程、mTLS enrollment、任务引擎（typed op + journal + 幂等）、审计链、canary 验收 op；**Linux 单机部署与安全验收 PASS**（Ubuntu 24.04 实弹，见下方验收报告）。`vendor/` 内是两个参考项目的源码（只读研究用，不入版本管理）。

## 文档

| 文档 | 内容 |
|---|---|
| [docs/architecture/PRODUCT.md](docs/architecture/PRODUCT.md) | 产品定位、使用场景、功能模块、MVP 范围 |
| [docs/architecture/REFERENCE_ANALYSIS.md](docs/architecture/REFERENCE_ANALYSIS.md) | mini-panel 与 1Panel 源码级分析 + 横向对比（**本地研究文档**，与 vendor/ 配套，不入版本库） |
| [docs/architecture/TECH_STACK.md](docs/architecture/TECH_STACK.md) | 最终技术栈与选型依据、替代方案 |
| [docs/architecture/ARCHITECTURE.md](docs/architecture/ARCHITECTURE.md) | 系统架构、通信协议、gRPC/REST 设计、任务系统 |
| [docs/architecture/DATABASE_DESIGN.md](docs/architecture/DATABASE_DESIGN.md) | 核心实体、字段方向、关联关系 |
| [docs/architecture/MODULE_DESIGN.md](docs/architecture/MODULE_DESIGN.md) | 18 个功能模块设计与依赖优先级 |
| [docs/architecture/DEVELOPMENT_ROADMAP.md](docs/architecture/DEVELOPMENT_ROADMAP.md) | Phase 0 – Phase 5 开发路线 |
| [docs/architecture/SECURITY_DESIGN.md](docs/architecture/SECURITY_DESIGN.md) | Agent 权限、mTLS、凭据、审计等安全设计 |
| [docs/architecture/DIRECTORY_STRUCTURE.md](docs/architecture/DIRECTORY_STRUCTURE.md) | Monorepo 目录结构与职责 |
| [AGENTS.md](AGENTS.md) | 协作约定（给 AI / 开发者） |
| [docs/decisions/](docs/decisions/) | ADR-0001–0015 架构决策记录（Proposed，待签核）+ 索引 |

### Phase 1 Linux 验收（2026-12-23）

| 文档 | 内容 |
|---|---|
| [docs/LINUX_ACCEPTANCE_REPORT.md](docs/LINUX_ACCEPTANCE_REPORT.md) | **总报告**：A–G 七切面验收矩阵 + 修复清单 + follow-up markers + 最终判定 |
| [docs/LINUX_DEPLOYMENT_GUIDE.md](docs/LINUX_DEPLOYMENT_GUIDE.md) | 单机部署指南：compose/systemd/用户组/权限契约/enrollment/升级卸载/已知坑 |
| [docs/LINUX_SECURITY_TEST_REPORT.md](docs/LINUX_SECURITY_TEST_REPORT.md) | 安全测试：C1 隔离 + C2 SO_PEERCRED 三层防御 + C3 UDS 权限 + C4 证书（37 real-linux 格） |
| [docs/LINUX_FAILURE_INJECTION_REPORT.md](docs/LINUX_FAILURE_INJECTION_REPORT.md) | 故障注入：E1–E4 恢复 + F1 物理预分配 + F2/F3 容量并发 |
| [.ops/evidence/](.ops/evidence/) | 原始证据：phaseB/C/D/E/F.md + raw captures |

## 仓库布局（速览）

```text
Vesper/
├── api/            # Protocol Buffers 契约 + 生成代码
├── backend/
│   ├── central/    # Go 控制平面（Gin + gRPC + PostgreSQL）
│   └── agent/      # Go 节点守护进程（gRPC + SQLite）
├── frontend/       # React + TypeScript + Vite + shadcn/ui
├── deploy/         # Docker Compose / systemd units / 安装器
├── scripts/        # 构建、代码生成、开发脚本
├── tests/          # 集成与端到端测试
├── docs/           # 架构文档与 ADR
└── vendor/         # 参考项目源码（gitignored，只读）
```

## 许可

- Vesper 本体：**AGPL-3.0**（见 [LICENSE](LICENSE)）。
- `vendor/mini-panel`、`vendor/1panel`：均为 **GPL-3.0** 上游源码，仅作研究参考，**不复制代码、不纳入本仓库版本管理**（见 [.gitignore](.gitignore)）。复用规则见 REFERENCE_ANALYSIS.md 第 4 节。与之配套的研究文档 `docs/architecture/REFERENCE_ANALYSIS.md` 同为本地材料，同样 gitignore；其余文档中的 vendor 路径引用是证据标注，随文档提交。

## 品牌

Vesper Midnight 深色主题。核心色板：背景 `#11131B`、面板 `#1A1D29`、抬升面 `#222635`、描边 `#303546`、主色 `#8B83D6`、亮强调 `#AAA2E8`、主文字 `#F1F0F8`、次文字 `#AAB0C0`。极简、低饱和紫、适合长期注视的运维控制台。