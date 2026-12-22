# VESPER MIDNIGHT — 全局设计规范

> 产品全局设计规范。**§1 为 owner 签署的 verbatim 原文**（只格式化、不改措辞）；
> **§2 为落地实现笔记**（token 映射、字体栈决策、依赖与延期事项）。
>
> 落地位置：`frontend/src/styles/globals.css`（Tailwind v4 `@theme` token）、
> `frontend/src/components/`（图标与组件）、本文档（规范与映射真源）。

- Product: VESPER
- Product type: Self-hosted multi-server Linux infrastructure management platform.

---

## 1. 规范原文（verbatim）

### Brand Identity

VESPER represents calmness, precision, reliability, and quiet control.
The visual identity is inspired by the evening star and twilight.
Tagline: Quietly in Control.

### Visual Direction

Premium minimal dark SaaS interface.
Modern enterprise software aesthetics.
Calm, precise, clean, professional and understated.

### Color Palette

| 角色 | 色值 |
|---|---|
| Primary background | `#11131B` |
| Surface | `#1A1D29` |
| Elevated surface | `#222635` |
| Hover surface | `#282D3D` |
| Border | `#303546` |
| Primary accent | `#8B83D6` |
| Accent light | `#AAA2E8` |
| Accent deep | `#655DAB` |
| Primary text | `#F1F0F8` |
| Secondary text | `#AAB0C0` |
| Muted text | `#747C90` |
| Success | `#4DBB91` |
| Warning | `#D8A65E` |
| Danger | `#E16D78` |
| Info | `#6FA8DE` |

### Layout

- Desktop-first responsive design.
- Fixed and collapsible sidebar.
- Compact top navigation.
- Clear content hierarchy.
- 8px spacing system.
- 8-12px border radius.
- Thin subtle borders.
- Consistent component sizing.

### Typography

Inter for English.
Noto Sans SC or system Chinese fonts for Chinese.
JetBrains Mono for terminal output, code, IP addresses and logs.

### Components

Use consistent buttons, cards, tables, tabs, inputs, dropdowns, modals and status badges.
Use Lucide icons with consistent stroke width.
Use ECharts for charts and data visualization.

### Avoid

- Pure black backgrounds.
- Neon purple and saturated gradients.
- Excessive glassmorphism.
- Excessive glow and shadows.
- Generic server rack illustrations.
- Oversized decorative graphics.
- Inconsistent icon styles.
- Unnecessary animations.
- Excessive rounded pill components.

### Final Requirement

Every page must look like part of the same VESPER product.
Prioritize readability, information density, consistency and usability over decoration.
The result must be implementation-ready, not merely concept art.

---

## 2. 实现笔记（Implementation Notes）

### 2.1 Token 映射表（old oklch → new hex）

原则：**保留全部既有 token 名**（`--color-background`、`--color-card`、`--color-primary`…），
只换值，组件零 churn（AGENTS.md §3：禁止散落硬编码色值，一切经 `@theme` token）。
旧 palette 是「深蓝底 + 靛紫 primary + 青色 accent」；新 palette 把 accent 族并入
brand violet，青色退出（青色语义位由新增 `--color-info` 接替，供未来图表/信息态使用）。

| Token | 旧值 (oklch) | 新值 (hex) | 说明 |
|---|---|---|---|
| `--color-background` | `oklch(0.145 0.022 262)` | `#11131B` | Primary background |
| `--color-foreground` | `oklch(0.93 0.012 262)` | `#F1F0F8` | Primary text |
| `--color-card` | `oklch(0.175 0.026 262)` | `#1A1D29` | Surface |
| `--color-card-foreground` | `oklch(0.93 0.012 262)` | `#F1F0F8` | |
| `--color-popover` | `oklch(0.19 0.028 262)` | `#222635` | Elevated surface（浮层压在卡片之上） |
| `--color-popover-foreground` | `oklch(0.93 0.012 262)` | `#F1F0F8` | |
| `--color-primary` | `oklch(0.64 0.19 285)` | `#8B83D6` | Primary accent |
| `--color-primary-foreground` | `oklch(0.97 0.01 285)` | `#F1F0F8` | 沿用旧「浅字压深底」惯例 |
| `--color-secondary` | `oklch(0.24 0.03 262)` | `#222635` | 次级表面 → Elevated surface |
| `--color-secondary-foreground` | `oklch(0.88 0.015 262)` | `#AAB0C0` | Secondary text（ghost 按钮文字） |
| `--color-muted` | `oklch(0.21 0.026 262)` | `#282D3D` | Hover surface（`hover:bg-muted` 全部落到 hover 面） |
| `--color-muted-foreground` | `oklch(0.68 0.022 262)` | `#747C90` | Muted text |
| `--color-accent` | `oklch(0.72 0.14 200)`（青） | `#AAA2E8` | Accent light：accent 族并入 brand violet |
| `--color-accent-foreground` | `oklch(0.16 0.02 262)` | `#11131B` | 深字压浅 violet |
| `--color-destructive` | `oklch(0.62 0.21 27)` | `#E16D78` | Danger（去饱和，避开 neon） |
| `--color-destructive-foreground` | `oklch(0.97 0.01 27)` | `#F1F0F8` | |
| `--color-success` | `oklch(0.74 0.16 152)` | `#4DBB91` | |
| `--color-warning` | `oklch(0.8 0.15 85)` | `#D8A65E` | |
| `--color-border` / `--color-input` | `oklch(0.28 0.03 262)` | `#303546` | Thin subtle borders |
| `--color-ring` | `oklch(0.64 0.19 285)` | `#8B83D6` | Focus ring = primary |
| `--color-sidebar` | `oklch(0.16 0.024 262)` | `#1A1D29` | 侧栏 = Surface，与内容区拉开一级 |
| `--color-sidebar-foreground` | `oklch(0.85 0.015 262)` | `#AAB0C0` | Secondary text |
| `--color-sidebar-border` | `oklch(0.26 0.028 262)` | `#303546` | |
| `::selection` | `oklch(0.64 0.19 285 / 0.4)` | `color-mix(in oklab, var(--color-primary) 40%, transparent)` | 不再硬编码 oklch |
| `--radius-card` | `0.625rem` | `0.625rem`（10px，不变） | 落在 8–12px 规范区间 |
| `--radius-button` | `0.5rem` | `0.5rem`（8px，不变） | 同上 |

**新增 token**（规范色板中旧名无处安放的语义位）：

| Token | 值 | 规范角色 |
|---|---|---|
| `--color-elevated` | `#222635` | Elevated surface（下拉、弹层、次级面板） |
| `--color-hover-surface` | `#282D3D` | Hover surface（行 hover、ghost hover） |
| `--color-info` | `#6FA8DE` | Info（图表/信息态；接替旧青色 accent 的位置） |
| `--color-primary-light` | `#AAA2E8` | Accent light |
| `--color-primary-deep` | `#655DAB` | Accent deep（violet 阴影面/渐变端点，克制使用） |
| `--color-secondary-text` | `#AAB0C0` | Secondary text |
| `--color-muted-text` | `#747C90` | Muted text |

> 注：`--color-accent` 与 `--color-primary-light` 当前同值 `#AAA2E8`——前者是
> shadcn 兼容名（组件在用），后者是规范名；改规范色时两个都要看。

### 2.2 字体栈决策

```css
body { font-family: Inter, "Noto Sans SC", system-ui, sans-serif; }
/* mono（--font-mono，font-mono utility 与 code/pre/kbd 共用） */
"JetBrains Mono", ui-monospace, monospace
```

- **只引用字体名，不打包 webfont**：Inter / Noto Sans SC / JetBrains Mono 本机装了就用，
  没装逐级回落到 `system-ui` / `ui-monospace`。中文回落顺序由 system-ui 决定
  （Windows 上是 Microsoft YaHei），不再手写 PingFang/YaHei 串。
- 理由：避免 ~数百 KB 字体资产入库与 `@font-face` 阻塞；自托管面板部署在企业内网，
  浏览器端字体下载本来就不可靠。
- 若 owner 日后要求保证渲染一致，P2 加 `@fontsource/inter` + `@fontsource-variable/jetbrains-mono`
  （npm 自托管、无 CDN），Noto Sans SC 全量子集过大，维持 system 回落。
- `--font-sans` / `--font-mono` 同步进 `@theme`，保证 Tailwind 的 `font-sans` /
  `font-mono` utility 与 body 规则同源。
- `font-feature-settings: "cv02", "cv03"` 保留（Inter 的 alternate glyphs，回落时无副作用）。

### 2.3 lucide-react 依赖

- 引入：`pnpm add lucide-react`（frontend workspace，MIT，tree-shakable，按图标分包）。
- 依据：规范 §Components 明文要求 Lucide；AGENTS.md「不许引入未经讨论的新依赖」——
  本次为 **owner 规范直接指定**，视为已讨论。
- 当前使用位（surgical，只做导航与状态密度）：
  - `AppLayout` 侧栏导航：`Server`（服务器）、`ListChecks`（任务中心）、`ScrollText`（审计）；
  - `AppLayout` 登出按钮：`LogOut`；
  - `StatusDot` 语义修正：`success/healthy` 归 success 绿、`failed/failure` 独立为
    destructive 红（原先 failed 与 offline 同为灰）、其余维持原映射；
  - `AuditPage` 结果列补 StatusDot + Badge（信息密度）。
- **约定：全局统一 `strokeWidth={1.75}`、导航/按钮内 `size={16}`**。lucide 默认 2 偏重，
  1.75 与 premium minimal 的细边框（#303546）更协调；后续新图标一律沿用。

### 2.4 ECharts — 延期至 P2

- 规范 §Components 提到 ECharts，但 P1 前端没有图表位：`ServerDetailPage` 的指标是
  表格（latest-per-metric），时间序列图依赖 P2 的 rollup 数据（ADR-0006 分阶段）。
- P2 接入约定：`echarts` + 按需注册（`echarts/core`），主题色**在 render 时读 CSS token**
  （`getComputedStyle` 取 `--color-primary` 等），不做第二份 JS 色值表。

### 2.5 验证口径

- `cd frontend && pnpm build`（`tsc --noEmit` + `vite build`）绿。
- `cd frontend && pnpm exec playwright test`：`tests/e2e/journey.spec.ts` 3 条
  （登录页渲染 / 错密码报错 / admin 登录进服务器页）对 running stack 全绿。
- E2E 选择器依赖：`p.text-destructive`、`button[type=submit]` 文案「登录」、
  heading「Vesper」/「服务器」——本次改动不触碰这些类名与文案。