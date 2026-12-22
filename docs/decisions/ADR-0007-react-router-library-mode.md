# ADR-0007 — 前端路由：React Router 7 库模式

- **状态**：Accepted（R1 评审确认，owner 签署 2026-12-22（CHARTER））
- **日期**：2026-12-22
- **相关**：TECH_STACK.md §1、ARCHITECTURE.md §5

## 背景

运维控制台是重路由 SPA：18 个模块 × 服务器 scope（URL 携带 `/s/:serverId/...`）× 嵌套布局（AppLayout + 终端 dock 槽）× 权限守卫（路由级 RBAC，1Panel `routers/index.ts` 的 `hasRouteAccess` 模式）。需要选定路由方案与使用模式。

## 决策

- **React Router 7**，**库模式**（`createBrowserRouter` + RouterProvider，非 framework/SSR 模式）。
- 路由树按模块切分 + **懒加载**（每 feature 一个 chunk）。
- 守卫三层：登录态（auth guard）→ 权限码（`hasRouteAccess` 式）→ 服务器 scope 校验（serverId 存在且用户有 grant）。
- 终端 dock 挂在 layout 层（路由切换不杀会话），dock 状态归 Zustand 不归路由。

## 理由

- 已定技术栈清单里就是 React Router；库模式心智负担最小、资料最多、与 Vite/TanStack Query 组合是社区主流。
- scope-in-URL 是参考项目的教训（RFC-001 §10："每页 scope 在 URL 里，不只存 session"）——路由必须承载 scope，库模式的路径参数最直白。
- 18 模块懒加载控制首屏体积（1Panel frontend 18M 的教训之一是无分包意识）。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| TanStack Router | 类型安全更强，但团队学习曲线 + 生态资料少于 RR；收益不抵切换成本（Phase 5 可重议） |
| RR framework 模式（SSR/RSC） | 面板是纯 SPA + 自托管分发，无 SSR 需求；framework 模式多一层抽象 |
| wouter 等轻量库 | 守卫/嵌套/scope 参数都要手搓 |
| Hash 路由 | 丑且依赖前置反代配置少一条 rewrite；path 路由更正常 |

## 影响

- `frontend/src/app/router.tsx`：路由树唯一入口；feature 内只导出页面组件。
- 守卫中间件与 rbac 权限码表共享（前端常量从后端权限码生成或手工对齐 review）。
- URL 规范：`/s/:serverId/<module>/...` 全局模块在 `/` 下。

## 实施阶段

- **Phase 1**：路由骨架 + AuthLayout/AppLayout + 登录守卫 + 懒加载。
- **Phase 2**：scope 切换器 + 六模块路由 + 权限守卫。
- **Phase 3+**：随模块扩展；Phase 5 重议 TanStack Router（如有真实痛点）。