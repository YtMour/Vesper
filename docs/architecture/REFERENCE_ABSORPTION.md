# REFERENCE_ABSORPTION — 两个参考项目的功能吸纳矩阵

> M2.14 审计交付物。对照 [REFERENCE_ANALYSIS.md](../architecture/REFERENCE_ANALYSIS.md) 的两个
> 参考项目（**mpn**：单二进制 SSR 面板，执行面安全范本；**1Panel v2**：core+agent+Vue SPA，
> 控制面工程范本），逐项对照 Vesper 现状。
>
> 状态记号：✅ 已吸纳 · 🟡 部分（缺什么写清楚）· ❌ 缺失（进路线）· ⛔ 范围外（形态/体量决定）。
> 审计时间 2027-01-02（M2.13 收口后）。原则：**不伪造吸纳**——1Panel 有 73 个 agent API
> 模块不等于 Vesper 要 73 个 op，但每一项的缺失要么进路线、要么有理由。

## 1. mpn（参考项目一）

| 功能面 | mpn 形态 | Vesper 现状 | 状态 |
|---|---|---|---|
| 站点 kind | static/php/node/proxy/python/go，每站 PHP 版本、mem_mb、app_port | site.create/remove + proxy + domains + SSL + certbot + 回收站 + 日志 | 🟡 缺应用 kind（php/node 运行时安装属应用商店族）|
| 多域名 | hostnames 表 | site.domains（server_name 重写） | ✅ |
| 数据库 | 每站 FK RESTRICT + phpMyAdmin/Adminer 临时账号 | db 10 op（pg/mysql/redis + console + 用户 + 授权 + dump） | 🟡 缺每站 FK、管理面板临时账号 |
| 计划任务 | 每站 FK CASCADE | cronjob 7 op（扁平） | ✅ |
| 防火墙 | nftables + 防锁死 | firewall 6 op + 锁定端口保底 | ✅ |
| 邮件 | Postfix/Dovecot + Cloudflare DNS | — | ❌ 路线（体量大） |
| 备份 | MANIFEST 签名 + rclone 云 | snapshot 8 op（MANIFEST HMAC + S3 provider 骨架） | 🟡 rclone 全族云同步缺，S3 先行 |
| 审计 | internal/audit + ctl 钩子 | audit 族 + rootd JSONL trail + correlation | ✅ |
| plan/apply | 默认 dry-run 展示计划，-apply 执行 | typed op + 风险分级 + 审计模板；无计划预览 | 🟡 缺 dry-run 预览（task 引擎可承载） |
| web/root 双进程 | SO_PEERCRED + typed op 白名单 | ADR-0011 同构 + gRPC mTLS 跨机（Vesper 更强） | ✅ |
| 会话安全 | cookie SHA-256 落盘 + 每会话 CSRF + throttle fail-closed | SECURITY_DESIGN §4 同族 | ✅ |
| **2FA TOTP** | pquerna/otp + setup link | — | ❌ **M2.14 吸纳** |
| 站点委派用户 | view/manage/full 三级 | 全局 RBAC 四角色 | ❌ 路线 |
| 更新签名 | release 验签 + SHA-256 钉死 | — | ❌ 路线（升级系统） |
| 版本钉死 | nginx hold + versionlock | — | ❌ 路线 |
| 多机 RFC-001 | 提案（Standalone/Hub/Agent） | proto 契约 + gRPC 外连 + mTLS（Vesper 的主张） | ✅ 架构层 |

## 2. 1Panel v2（参考项目二）

| 功能面 | 1Panel 形态 | Vesper 现状 | 状态 |
|---|---|---|---|
| 容器 | 25 op 全族（含 stats/create/网络/卷） | docker 25 op 同构 | ✅ |
| Compose | 9 op + 版本 + 回滚 | compose 9 op + 版本 + 回滚 | ✅ |
| 应用商店 | 195 service 文件的 app 族 | — | ❌ 路线（最大的一块） |
| 网站 | nginx + ACME + **DNS 账户** + **模板** + 重写 | site/nginx 族 17 op | 🟡 缺 DNS 账户、模板（**M2.14 吸纳**）、rewrite |
| 数据库 | + **MongoDB** + 备份策略 | pg/mysql/redis | 🟡 缺 mongo（宿主机没有）、备份策略 |
| 文件 | + **分享链接** + **历史版本** + SFTP | 管理全族 + 回收站 + 上传下载 | 🟡 分享 ❌、历史 **M2.14 吸纳**、SFTP ⛔（终端覆盖） |
| 终端 | lease + ringbuf + SSH backend | lease + WS + pty 全链（M2.11） | 🟡 ringbuf 客户端 4096 行、SSH backend ❌ |
| 监控 | gopsutil + 告警 | metrics 族 + 24h 曲线 | ✅ |
| **告警** | webhook/bark/email/飞书渠道 | — | ❌ **M2.14 吸纳 webhook 测试** |
| 计划任务/防火墙/快照/进程/网络/nginx/fail2ban | 各族 | 同构全有 | ✅ |
| **GPU** | gpu 模块（nvidia-smi） | — | ❌ **M2.14 吸纳** |
| VM | KVM helper | — | ❌ 路线（helper 族） |
| 设备 | 语言 + 时区 | host.set 时区 ✅；语言 ❌ |  琐碎 |
| ClamAV / FTP | 查杀 + FTP 用户 | — | ❌ 路线 |
| 脚本库 / 命令库 | script_library + command | — | ❌ 路线 |
| MCP / AI agent | v2 xpack 族 | — | ⛔ 范围外（xpack 层） |
| API Key / SSO | api_key + OIDC/SAML/LDAP/passkey | api_key HMAC 签名 ✅；SSO ❌ |  路线 |
| 备份策略 | 定时 + 轮转 + 云 | 手动 + S3 骨架 | 🟡 定时可经 cronjob 族交叉 |
| 任务引擎 | SubTask/Rollback/Retry/ParentID | task + journal + cancel + reconcile | 🟡 缺子任务/重试 |
| 前端 15 视图域 | Vue SPA | 17 路由 + dock + 抽屉 + 面板 | ✅ |

## 3. M2.14 吸纳批次（本轮动手的）

| 批 | 功能 | 来源 | 形态 |
|---|---|---|---|
| A | **GPU 卡** | 1Panel gpu | sysinfo 族加 gpu.info（nvidia-smi 查询），系统页卡片，无 GPU 时诚实显示「未检测到」 |
| B | **文件历史** | 1Panel file history | file.history.list/restore + 写前快照（rootd history 目录），文件页行菜单 + 查看器入口 |
| C | **站点模板** | 1Panel website templates | 向导加模板选择：静态 / 反代 / PHP-FPM 注释模板 / Node 反代模板 |
| D | **告警 webhook** | 1Panel alert | 设置卡：webhook URL（setting 表）+ 中心侧测试推送（central 直接 POST，不经 agent） |
| E | **2FA TOTP** | mpn totp | pquerna/otp（TECH_STACK 核）+ 登录第二步 + 设置页 enrollment/恢复码 |

## 4. 明确不吸纳（有理由）

- **应用商店 / 邮件 / VM / ClamAV / FTP / 脚本库 / SSO / ModSecurity**：体量各是一个里程碑，
  进路线表，等主机面需求真实出现再立项（AGENTS.md：不过早设计）。
- **SFTP**：终端栈已覆盖远程文件操作的心智；SFTP 服务器是另一个 daemon。
- **MCP/AI**：1Panel 的 xpack 层，形态决定。
- **每站委派用户**：全局 RBAC + ServerGrant 已覆盖多机场景；站点级委派等托管形态。

## 5. 吸纳后的数字

- op：111 → **114**（sysinfo.gpu、file.history.list、file.history.restore；webhook/TOTP 走 setting 与 auth 路由，不进 op 目录）
- 页面：文件历史入口、系统页 GPU 卡、设置页告警卡 + 2FA 卡、站点向导模板步
- 路线表新增 12 项（应用商店/邮件/VM/Clam/FTP/脚本库/SSO/DNS 账户/rewrite/mongo/子任务重试/plan 预览）