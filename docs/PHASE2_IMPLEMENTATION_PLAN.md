# PHASE2_IMPLEMENTATION_PLAN.md — Phase 2 实施总计划

> Phase 2 规划轮交付物 ①（主文档）。依据：LINUX_ACCEPTANCE_REPORT.md §11 签核、DEVELOPMENT_ROADMAP.md §8.4 入口条件、CHARTER.md 自主开发授权、owner 2026-12-23 指令（冻结基线 → 遗留整理 → 实施计划，**本轮不开始大规模业务编码**）。
> 姊妹文档：PHASE2_OPEN_ISSUES.md（#11-14）、PHASE2_DOCKER_DESIGN.md（2-A/2-B）、PHASE2_TERMINAL_DESIGN.md（2-C）、PHASE2_TEST_PLAN.md（2-D）。

---

## §1 Phase 1 Baseline Freeze（基线冻结记录）

### 1.1 冻结点

| 项 | 值 |
|---|---|
| **验收提交** | `4042c88` docs(acceptance): G five-state table + final §13 sign-off（签核本体） |
| **基线头** | `644a8c5` test(central): remove sqlite sidecars before TempDir RemoveAll（flake 修复，签核后最后一笔） |
| 产品修复链 | b85b4dc（setgid）→ f0d6467 → cde3503 → 1c731ea → ae8a7f5 → 9291462 → f2ed8e9 → 726dd41（revoke REST+session_id）→ ef8bfb3（rootd quota）→ **e667423**（jsonb wrap，最后一个产品修复） |
| ops 工具修复链 | 051bb52（audit dir）→ 5ef11ce（pct_cpu/pg_conns）→ 7e3b8c9 内 CSRF re-login patch |
| CI | **runs 7→25**：窗口内 5 个 failure 全部闭环——4 个早期首跑失败（51134898402/51137055075/51137571761/51140183216，被 f0d6467/cde3503/1c731ea 链修复）+ 1 个 TempDir flake（51152157575，被 644a8c5 修复）；头部 644a8c5/4042c88 双绿 |
| VPS 终态 binary | rootd `ef8bfb3` · agent `726dd41` · peerprobe `726dd41` · central image `e667423`（VPS 203.0.113.10 存活，状态保留） |

### 1.2 验收材料追溯清单（全部可从仓库历史 trace）

| 材料 | 路径 | 追溯 commit |
|---|---|---|
| 总验收报告（§11 签核） | `docs/LINUX_ACCEPTANCE_REPORT.md` | 942372f 起，4042c88 终态 |
| 部署指南 | `docs/LINUX_DEPLOYMENT_GUIDE.md` | a1cee51 起，3afc868 回填 |
| 安全测试报告（38+1 格） | `docs/LINUX_SECURITY_TEST_REPORT.md` | 942372f 起，3afc868/93d6816 回填 |
| 故障注入报告（E/F 全实弹） | `docs/LINUX_FAILURE_INJECTION_REPORT.md` | 942372f 起，7b75bed/93d6816 回填 |
| roadmap §8.2/8.3/8.4 | `docs/architecture/DEVELOPMENT_ROADMAP.md` | 66652f9 → 51500aa → 4042c88 |
| E+F+G 原始证据 | `.ops/evidence/phaseE.md` `phaseF.md` `phaseG.md` + 17 份 raw captures | **7e3b8c9**（20 files 969 lines） |
| E3 回填证据 | `.ops/evidence/e3-backfill.txt`（meta offset 71493→54204，PG 0→8，dedup 244\|244） | 93d6816 |
| F2/F3 证据 | `.ops/evidence/f2-gradient.txt` `f2b-f3-v2.txt` `f2-setup.txt` | 7b75bed/93d6816 |
| E4/E4b 证据 | `.ops/evidence/e4-netcut.txt` `e4b-netcut-40s.txt` | 7b75bed |
| C4b/R3/E0b 证据 | `.ops/evidence/c4b-revoke.txt` `e0b-session-raw.txt` | 3afc868 |
| E2 双轮证据 | `.ops/evidence/e2-crash2.txt` `e2-crash2b.txt` | 59a93f5 |
| **5ef11ce 勘误** | LINUX_ACCEPTANCE_REPORT.md §7 采样器修复史段——`od -c` 逐字节复核 051bb52 blob 证明原文件单份反斜杠，「双份」是读取工具显示转义伪影；真修复 = pct_cpu 100× + pg_conns 引号 | **4042c88**（勘误落盘） |
| **644a8c5 sidecar 修复** | `backend/central/internal/server/rest_test.go`（close 后清 -wal/-shm/-journal）；CI run 51153371743 绿 | 644a8c5 |
| 测试代码 | rootd 五件套（admission/audit/canary_mark/reserve/server _test.go）+ central controlplane service_test.go + rest_test.go flake 修复 | f2ed8e9/e667423/644a8c5 |
| 设计审查 | `docs/reviews/`（agent-2 24-finding review f26615c） | f26615c |
| MIDNIGHT 规范 + @theme | `docs/design/VESPER_MIDNIGHT.md` + `frontend/src/styles/globals.css` | 0e71eac 链 |

### 1.3 Roadmap markers #1–14 冻结态

| # | 态 | # | 态 |
|---|---|---|---|
| 1 任务路由 newest-agent | open（P2 承接） | 8 终端 orphan PTY 回填 | open → **T4.11 闭合**（rootd 启动清扫） |
| 2 re-enroll 不 evict 活流 | open | 9 E3 窗口 8 条回填 | **closed**（93d6816） |
| 3 leaf 90d 无 knob | open | 10 E4b transport 捕获窗 | **closed**（7b75bed） |
| 4 audit REST 无 cursor | open | 11 ack-on-failed-insert | open → **M2.0**（OPEN_ISSUES #11） |
| 5 reserve channel 转发未实现 | open | 12 僵尸 running task | open → **M2.0**（OPEN_ISSUES #12） |
| 6 s.mu 全局锁跨执行 | open（F3 钉死） | 13 truncateOldest 单 gen | open → **M2.0**（OPEN_ISSUES #13） |
| 7 E4 netns/veth 变体 | open（跨机批） | 14 rotation 窗口监控 | open → **M2.0**（OPEN_ISSUES #14） |

**冻结纪律**（owner §8 约束映射）：不重写已有历史提交（勘误走 4042c88 追加段，不改 5ef11ce message）；不删除原始证据（`.ops/evidence/` 全量保留）；markers #1-10 只许「闭合/承接」不许改写语义。

---

## §2 Phase 2 范围

**进**：2-A Docker/Container（22 op）+ 2-B Compose（10 op）+ 2-C Terminal D5（独立会话模型全链）+ 2-D 单机集成验收 + M2.0 quick-win 批（#11-14）+ execx/safepath 基座。

**不进**（owner §8 约束）：Phase 3 网站部署/nginx（M5）；已签署 ADR 改动（terminal 契约全部映射 ADR-0005 原文 + additive proto）；Helper 权限架构变更（rootd 模型原样，docker op 只是新 RootSpec 注册）；Terminal 任务化（独立会话实体）；第二台 VPS 必要前提（T8 边界表标注）；参考项目源码复制（设计思路重实现，不搬代码）。

---

## §3 里程碑与顺序

### M2.0 — Quick-win 批 + 基座（先行）

| 项 | 内容 | 文档 |
|---|---|---|
| #12 sweeper | sweep step 3b stale 收割（24h knob）——**长任务进场前必须** | OPEN_ISSUES #12 |
| #11 AuditAck | proto additive failed_seqs + tailer 回拨重发 | OPEN_ISSUES #11 |
| #13 单 gen 兜底 | truncate 失败 + gen==1 → Rotate 再 truncate | OPEN_ISSUES #13 |
| #14 监控补齐 | snapshot +gens_on_disk + tier<75 warn + runbook | OPEN_ISSUES #14 |
| **execx 包** | argv-only Run + 元字符拒 + 截断 + 进程组超时（compose/cron/deploy 共用基座） | DOCKER_DESIGN B.1 |
| **safepath 包** | Clean + jail 前缀 + symlink 解析重判 + 原子写（binds/compose 文件共用） | DOCKER_DESIGN B.5 |
| CI 卡点 | `scripts/lint-no-shell.sh`（grep `sh -c`/`bash -c` 白名单审批制） | SECURITY_DESIGN §7.1 |

**验收门**：T6.5-T6.8 四回归 + CI 绿 + lint 卡点进流水线。

### M2.1 — Docker ops（2-A 后端）

proto docker.proto（22 op）→ gen-proto → rootd dockerops 子包（SDK 单例 + validator + 错误码映射）→ agent opregistry 镜像注册 → central REST 组 + RBAC 权限码种子 + compose DB 迁移（两表先行，M2.2 用）。

**验收门**：T1.1-T1.8 + T2.1-T2.5（权限边界与 ops 同批采样——lsof 采样窗口就是测试窗口）。

**状态（2026-12-29，M2.1.5 补全）**：✅ 设计 22 op 中 M2.1 只落了容器核心 7 个（info/list/inspect/start/stop/restart/stats）。容器模块四视图盘点点名缺口后补 **M2.1.5 十六 op**（commit `05e93b9` + 前端 `d300906`）：

- **container**：logs（tail 有界 [0,5000]，0→200；rootd 侧 demux 8 字节帧头 + 256 KiB cap）、remove（destructive）、create（name/image/cmd/env/ports/volumes/restart/network/privileged——端口与 bind 全部 argv-lane 纯函数解析，`ParsePortSpec`/`ParseBindSpec` 无 shell）
- **image**：list（created 降序、sha256 短 12 位）、inspect（白名单投影：Config.Env/RootFS/History 留在 rootd）、pull（JSONL 进度流收敛为最后一行 status，默认 600s 上限 7200s）、remove（destructive，untagged+deleted 回传）、tag
- **network**：list/inspect（`network.Summary = Inspect` 别名，IPAM.Config → subnets 白名单）、create（driver 默认 bridge + 可选 CIDR）、remove（destructive）
- **volume**：list/inspect/create/remove（destructive）

注册表 7→23 op。rootd 校验前置（ValidateTarget/ValidateImageTarget/ValidateTag/ValidateSubnet 全在 socket 之前）；四个 remove 全 Destructive（intent-first 审计对）；central taskengine 16 条 + REST 15 路由（读 7 条 docker:read / 变更 8 条 docker:admin）。前端 DockerPage 四 tab（容器/镜像/网络/卷，模块对位）+ 容器详情日志卡（tail 500，15s 轮询）+ force remove。

VPS E2E 实证（2026-12-29）：images（vesper-central:phase1 / golang:1.26 / postgres:16-alpine）、networks（含 smoke_default）、volumes、smoke-web-1 日志 demux 干净；volume create→remove、network create(172.31.0.0/24)→remove、image tag nginx:alpine→vesper-tag-test:v1→remove（untagged 语义：只掉 tag 不掉层）全 succeeded；rootd-audit JSONL 三对 intent/result 齐全，create/tag 只有 result。测试：dockerops 纯函数套件（ref/tag/port/bind/tail/demux）+ rootd docker_full_test（23 op 计数、validate-before-socket、审计对、映射）+ fakeBackend 16 可编排方法。

### M2.2 — Compose（2-B）

compose.proto（10 op）→ rootd compose 执行器（execx argv）→ 项目注册表/版本表服务 → validate 三层检查（goccy/go-yaml 提 direct）→ 回滚流 → REST。

**验收门**：T3.1-T3.8。

**状态（2026-12-29）**：✅ 已交付并部署上线（commits `32b031a` / `2035195` / `9cbd131`）。全链：proto 10 op（9 dispatch + file.read DB-direct）→ agent execx argv lane（元字符拒绝、Setpgid 组杀、256K/64K cap + 强制截断标记）→ safepath jail（symlink 尾段复检 + WriteAtomic）→ composevalidate（goccy AST：顶层/service 白名单、敏感 bind、env_file jail；preview=warning / enforce+grant 分级）→ rootd 9 spec（5 destructive，intent-first 审计对，redactOp 把 Content 遮成 `<redacted N bytes>`）→ central REST（registry + 版本表 + 回滚流 + compose:read/admin + docker:privileged 三角色种子）→ ComposePage（列表/注册/编辑器/校验预览/版本/回滚/动作/日志）。

VPS E2E 实证：register → 写 v1（up 链）→ status/logs → v2 → rollback → v3（note `rollback: v1`）；rootd audit trail intent/result 同 op_id、正文零泄漏。上线期修掉三个真 bug：protojson int64→string（list 合并解析 + exitCode 断言）、`compose ps --format json` 端口是数字（psPeer string 声明吞掉全部行）、rootd unit `ProtectSystem=strict` 把 jail 变只读（ReadWritePaths += /opt /srv）。

### M2.3 — Terminal（2-C，TERMINAL_DESIGN T.12 内部序）

T-a models/迁移/lease 服务 → T-b rootd terminals.go（pty/帧桥/pid 清扫，独立可测）→ T-c proto TerminalControl/Frames/Status + 双端桥（**最小环里程碑**：lease→WS→pty→echo）→ T-d 收割/五路关闭/denied 审计/kill API → T-e WS 加固。

**验收门**：T4.1-T4.14（T4.15 前端随 M2.4）。

### M2.4 — 前端

DockerPage（容器表格/操作/日志抽屉/镜像网络卷 tab/create 对话框/daemon banner）→ ComposePage（项目列表/YAML 编辑/版本回滚/validate 预览）→ 终端 dock（xterm.js + Zustand + App 层挂载）。Monaco 编辑器 M2.4 内可选（textarea 降级先行）。

**验收门**：T4.15 + T7.3 E2E 新旅程。

**形态注记（2026-12-29，owner 决策）**：**单面板**——参考项目都没有「服务器」概念，装在哪台管哪台。servers 表降级为内部执行链路（agent→rootd 的 typed op 管道）+ 多服务器复活点（A.1 归档线），不再出现在产品表面：导航摘掉「服务器」项（`/servers` 路由保留）、Docker/Compose 走 `useLocalServer()`（唯一在线服务器即本机）、总览去服务器计数卡、审计/任务去服务器过滤器。多服务器线复活时 selector 按 `count>1` 挂回，执行层零改动。

### M2.5 — 集成验收（2-D）

TEST_PLAN 全矩阵执行（T0 整备 → T1-T7）→ P2_ACCEPTANCE_REPORT.md + `.ops/evidence/p2/`。

**验收门**：T8 三态标注全矩阵 + Phase 1 回归（T7.1-T7.3）不碎。

### M2.6 — 收尾

roadmap §9 完结段 + markers 更新（#8 闭合、新 marker 入账：down orphans knob / TaskChunk 流式契约 / reconcile 收割增强 / 终端规模压测 / 跨机批清单）+ README Phase 2 状态 + 签核。

**顺序依据**：M2.0 先行（#12 是长任务前置；execx/safepath 是 compose 依赖）；docker 先于 terminal（复用任务管线成熟路径 + rootd 装配同进程一次成型；terminal 是最高危按钮，在硬化后的 rootd 上进场）；M2.3 内部 T-b 独立可测降低集成风险。

---

### M2.3–M2.5 主机工具轮（2026-12-30 → 12-31 交付，22 批）

主机面从防火墙一路做到证书：**110 个 typed op、12 个族、11 对 RBAC、10 个中文页面**，
全部部署 VPS 30081、16 个 E2E 脚本全绿、全量回归 traceback 零。

三轮的节奏：

- **M2.3（12-30，11 批）**：防火墙 → 计划任务 → 文件管理 → 进程与单元 → 快照备份 →
  主机工具（sysinfo）→ 数据库 → 安全（sshd + fail2ban）→ 站点/nginx → 站点写面 → 站点 SSL → 证书
- **M2.4（12-31，4 批）**：文件补全（chown/compress/decompress）→ 站点补全（logs + 回收站）→
  数据库补全（console 多标签 + grant）→ 快照补全（recover + upload）
- **M2.5（12-31，4 批）**：文件上传/下载/递归删除 → 网络编辑（net.set/diff）→
  storage provider 骨架（ADR-0015）→ certbot 沙箱路径验证

每批的完整叙事（设计判定、E2E 证据、踩坑）原来逐批堆在这份文档里，22 段 260 行——
现在收进 **[HOST_TOOLS.md](HOST_TOOLS.md)**：族表、110 个 op 目录、RBAC 矩阵、
rootd 沙箱契约（十三项 ReadWritePaths + drop-in 纪律）、E2E 证据表、20 条坑账、M2.6+ 欠账。

里程碑级的三个数字：**97 → 110 op**（M2.5 净增）、**drop-in 十一次扩展**、
**protojson 零值/camelCase 各栽四五次**——都在坑账里。

### M2.6 站点反代 + 多域名（2026-12-31，batch 1）

两个 op：site.proxy（vhost 重写成 proxy_pass 块——标准转发头 Host/X-Real-IP/X-Forwarded-For/Proto + websocket upgrade，upstream 校验 http(s) + host[:port]）+ site.domains（server_name 行重写，无则插在 listen 块后，第一个是主域名）。都走 validateAndReload + 失败恢复。

**websocket map 坑**：`proxy_set_header Connection $connection_upgrade` 引用一个需要 http 级 map 块定义的变量——裸 vhost 被 nginx -t 拒（`unknown "connection_upgrade" variable`）。RenderProxyVhost 现在在 server 块上面发 map（default upgrade / '' close）。

**VPS E2E（2026-12-31，8 项）**：create → proxy → **proxy_pass + upgrade 都在文件里** → domains 三域名 → server_name 重写确认 → 坏 upstream → validation → 坏域名名 → validation → 空列表 → validation → remove。

### M2.6 主机批（2026-12-31，batch 2）

四个 op：host.info（hostname/machine-id/boot-id/virtualization/timezone/clock sync/uptime）/ host.set（hostnamectl + timedatectl set-timezone，形状校验先于 exec）/ apt.sources（deb822 .sources + classic sources.list 列举）/ apt.source.write（tmp+rename，名字 + 内容校验）。

前端：系统页「主机」tab——信息网格 + 主机名/时区输入 + apt 源卡片内联编辑。

**drop-in 第十四形态**：/etc/apt/sources.list.d 只读 → ReadWritePaths 补上。最终十四项。

**VPS E2E（2026-12-31，9 项）**：host.info（srv-493420，Europe/London，kvm，sync=yes）→ set tz（幂等）→ 坏主机名 → validation → 坏时区 → validation → apt.sources（ubuntu.sources）→ write vesper.sources → 列表出现 → 坏名 `../etc/passwd` → validation → 空内容 → validation。

### M2.6 Docker 批（2026-12-31，batch 3）

两个 op：docker.image.dangling（列 <none>:<none> 悬空镜像 + 总大小）/ docker.image.prune（删悬空镜像，force 守卫，被容器引用或竞态的跳过、其余上报）。

**VPS E2E（2026-12-31，4 项）**：dangling 4 个共 214MB → **prune 无 force → guard** → **prune force → reclaimed 214207175，ids 4** → dangling 归零（count=0 被 protojson 省略——第六次零值省略）。

### M2.6 fail2ban 安装批（2026-12-31，batch 4）

fail2ban.install：fail2ban-client 不在 PATH 就 apt-get install，写默认 jail.local（sshd jail、bantime 1h、findtime 10m、maxretry 5、systemd backend），systemctl enable --now。幂等——已装的只补 jail 文件 + enable。

**apt 装在沙箱里的九层皮**（这批最疼的）：ProtectSystem=strict 冻了整个层级树，apt-get install 一路撞——/var/cache/apt（下载缓存）→ /var/lib/dpkg（数据库）→ /var/log/apt（日志）→ /var/lib/dpkg 的 update-notifier stamp → /usr（解包目标）→ /etc/default、/etc/init.d（fail2ban 的 init 脚本）→ /var/log/dpkg.log → /etc/logrotate.d/fail2ban → /etc/monit → /var/lib/fail2ban。每修一层跑一次，dpkg 状态 iHR/iU 半安装，`dpkg --configure -a` 收尾。

**最终解法**：与其逐目录枚举（dpkg 解包会碰任何路径），不如把 **/etc 和 /var/lib 和 /var/log 和 /usr 整棵进 ReadWritePaths**——rootd 是 root 特权进程，沙箱的意义在 UDS peer 校验 + typed op 白名单 + 审计，不在文件系统 jail。最终 drop-in：

```
ReadWritePaths=/var/lib/vesper /run/vesper /etc/cron.d /etc/nginx/sites-available
/etc/nginx/sites-enabled /var/www /run /var/log/letsencrypt /etc/letsencrypt
/etc/ssh/sshd_config.d /opt /tmp /etc/netplan /etc/apt /var/cache/apt /var/lib
/var/log/apt /etc/fail2ban /var/log/fail2ban /usr /etc /var/backups /var/log
```

**VPS E2E（2026-12-31）**：status before（absent）→ install → **installed=true，running=true，Fail2Ban v1.0.2，sshd jail failed=4 banned=0**（jail 真在数 SSH 失败）。

### M2.6 文件回收站（2026-12-31，batch 5）

三个 op：file.recycle（文件/目录移进 /var/lib/vesper/rootd/recycle/——站点回收站的故事套到文件管理器，目录整体 rename）/ file.recycle.list / file.recycle.purge（单条或全清）。

**EXDEV 坑**：/opt 和 /var/lib/vesper 是不同挂载点——os.Rename 报 `invalid cross-device link`。回退 copy+remove（file.move 同款纪律），目录走 copyTree。

**VPS E2E（2026-12-31，8 项）**：mkdir + 2 文件 → recycle 目录（entry 出来）→ /opt 里消失 → recycle.list（isDir=true）→ purge 单条 → list 空 → 坏名 `../etc/passwd` → file_error → 不存在 → not_found → recycle 单文件 → purge all。

### M2.7 SQL console 历史（2026-12-31，batch 1）

SqlQueryHistory 落 central（AutoMigrate）：每次 db.query 一行——user/server/engine/database/sql/ok/error。runScopedOpRecorded 是 runScopedOp 带结果回调；query 路由在任务落定后记一行。GET /databases/history 读最近 50 条。前端 console 历史列表换成服务端列表。

**psql exit 0 坑**：psql/mysql SQL 出错也 exit 0——错误在输出里。记录器扫 ERROR:/error:/FATAL: 标记翻 ok=false 带错误摘录。**slice bounds panic**：`s[idx:idx+200]` 在 ERROR: 距尾部不足 200 字节时 panic——clamp 到 len。

**VPS E2E（2026-12-31）**：select 1（ok=true）→ select * from no_such_table（**ok=false 带错误摘录**）→ history 10 条两形状都在。

### M2.7 日志切割（2026-12-31，batch 2）

nginx.logrotate：写 /etc/logrotate.d/vesper-sites——daily、rotate 14、compress + delaycompress、create 0640 www-data adm、sharedscripts + httpd-prerotate run-parts + postrotate USR1。从 vhost 表生成，新站点的日志自动进切割。

**VPS E2E（2026-12-31）**：logrotate → path + sites=1 → content 有 daily/rotate 14/postrotate → 主机 `logrotate -d` 读配置无错 → 文件头核对。

### M2.7 certbot 闭环（2026-12-31，batch 3）

site.certbot：certbot --webroot 签发 + vhost 重写成 SSL 形态——一个 op 一个往返。vhost 模板已经服务 /.well-known/acme-challenge/（/var/www/certbot），--webroot 不需要 nginx 插件。签发成功 → RenderVhostSSL 重写 + validateAndReload + 失败恢复。

**VPS E2E（2026-12-31，4 项）**：create e2e-certbot.com → certbot（**真跑**：账号注册 → ACME order → webroot 挑战 → CA 报 NXDOMAIN——e2e-certbot.com 没有 DNS，调用路径全通）→ 坏域名 → validation → 不存在站点 → not_found → remove。

**真实签发路径**：有公网 DNS 的域名 → certbot 签发 → /etc/letsencrypt/live/<域名>/ → vhost 自动重写成 SSL。闭环。

### M2.7 S3 storage provider（2026-12-31，batch 4）

S3Provider（VESPER_S3_BUCKET / PREFIX / ENDPOINT / REGION 从环境读）把 stamp 的 tarball + manifest 通过 aws-cli 或 s3cmd 传到 s3://bucket/prefix/stamp/。snapshot.s3.check 报配置：configured / bucket / prefix / endpoint / region / 工具在不在 PATH。前端快照页加 S3 远端卡。

**VPS E2E（2026-12-31）**：s3.check → `{}`（未配置——VESPER_S3_BUCKET 没设，configured=false 被 protojson 省略——第七次零值省略）。配置路径就绪，真上传要一个 bucket。

### M2.8 体验轮（2026-12-31）

对照两个参考项目的界面体验，行内操作收进溢出菜单。1Panel 的文件表格 20+ 个行操作收进一个 fu-table-operations 溢出菜单，mini-panel 用右键菜单——Vesper 之前每行排 8-9 个 ghost 图标按钮。现在所有列表页的行操作收进一个 ⋯ 菜单：

- **文件**：查看/下载/重命名/权限/属主/压缩/解压/移入回收站/删除
- **站点**：查看配置/编辑/日志/反代/域名/SSL/certbot/删除
- **数据库**：授权/删除
- **快照**：MANIFEST/恢复/上传/删除
- **进程**：杀进程
- **单元**：重启/更多操作
- **计划任务**：立即运行/日志/编辑/删除

文件页工具栏对齐 1Panel 的形状：**新建**下拉（目录/文件）+ **上传/下载**下拉（上传/回收站）。新建文件对话框补上。

**全量回归 25 脚本**：traceback 零，guard/validation 断言全在。

### M2.9 体验完善轮（2026-12-31）

文件页四件套：

- **批量操作**：checkbox 列 + 全选 + 批量工具栏（剪切/压缩/回收站/删除，顺序执行带 ok 计数 toast）
- **右键菜单**：每行右键弹出 mini-panel 形状的菜单（查看/下载/重命名/权限/属主/压缩/解压/剪切/回收站/删除）
- **拖拽上传**：文件拖到卡片上 → 上传对话框预载
- **路径栏可编辑**：✎ 把面包屑变成输入框，Enter 跳转
- **目录大小计算**：行内「计算」按钮（三层深 walk）
- **剪切/粘贴**：剪切板条 + 粘贴到当前目录

全站行 hover（sites/snapshots/databases/processes/units/cronjobs）、空目录两行 EmptyState、删除确认文案修（recursive 两轮前就 shipped 了，文案还停在 M2.4）。

**全量回归 25 脚本**：traceback 零。

### M2.10 体验补完轮（2027-01-01）

M2.8/M2.9 欠账十项一次补齐，七批走完（每批 build + 部署 + 回归 + push）：

- **① 批量勾选全站**：文件页 M2.9 有了，这轮推到站点/快照/计划任务（补活——37b0bcc 只画了 checkbox 列，工具栏没人渲染，batchDeleteSites/Snaps 是死代码）+ 数据库（批量 DROP，系统库跳过）+ 进程（批量 TERM）+ 单元（批量 restart）。每个批量删除都带计数确认。
- **② 文件页收藏/备注列**：星标列（localStorage 全路径键）+ 「只看收藏」过滤 + 备注列（M2.9 遗留的按名键保留）。
- **③ toast/空状态**：ToastViewport 单点 bottom-right、移动端 max-w 收进视口、最多显 5 条、160ms rise；空状态全页扫——站点 vhost/回收站、快照（colSpan 6→7 的错也修了）、计划任务、进程/端口/单元、数据库/用户、防火墙、netplan 全进 EmptyState。
- **④ 移动端**：表格统一 overflow-x-auto + min-w，操作列 STICKY_TH/TD（不透明底 + group-hover 跟随行 hover），防火墙规则表补上缺失的滚动容器，console select 行 flex-wrap。route-tour 390px 六页 +0px 溢出。
- **⑤ Skeleton**：Skeleton/SkeletonRows/SkeletonBlock 三件，LoadingRow 从 spinner 改 shimmer 条；十几处 `<Spinner/>` 全换——文件/站点/快照/计划任务/数据库/进程/系统×7/安全×3/概览/Compose 版本/Docker inspect。
- **⑥ 确认文案**：全页 ConfirmDialog 扫一遍——删除类带全路径/引擎/语句，批量类带计数与「单个失败不拦其余」，回收站清空从裸按钮进确认，dump 报工具名与预算。
- **⑦ 复制/移动 + PathPicker**：新 op **file.copy**（第 111 个）走全链——proto → gen → rootd（OSBackend.Copy：文件保留 mode、目录走 copyTree、目标必须不存在）→ agent 注册表（fileops 锁）→ central 引擎 + POST /files/copy（300s）。前端 PathPickerDialog（1Panel 式目录浏览器：面包屑/上一级/手输路径/目录列表）喂复制和移动两个入口——之前复制根本没有入口。
- **⑧ 站点向导**：域名+类型 → root/端口或 upstream → 确认三步，Enter 逐步推进（37b0bcc/ac15166 已落，这轮补 onSubmit 与 mobile）。
- **⑨ 数据库 console**：关当前标签落相邻（原来 activeTab 指死 id）、库 select 补「（不选库）」空项、历史点击回填（M2.7 已有）、执行按钮 loading（已有）。
- **⑩ 全局键盘**：Dialog 栈——叠放的对话框只有栈顶吃 Esc/Enter；文件页 11 个手写 overlay + 计划任务 2 个 + 快照 MANIFEST + 防火墙 AddRule 全收进共享 Dialog；右键菜单吃 Esc；新建/编辑类全带 onSubmit。

**顺手挖出的活虫**（REST 级 E2E 全测不到、浏览器级一次现形的那类）：

- **useFilePost 少 `/files` 段**：文件页写侧自 M2.3 起全体 404（读侧用自己的正确 URL 所以浏览一直好的）；新建文件还多打了个 `/write` 子路径；download 走 POST 撞 GET-only 路由。三处一起修。
- **cronjob invalidation 键前缀不中**：建完任务列表纹丝不动，M2.3 起死着。21 对键审计只断这一对。
- **fail2ban `bannedIps` 空列表 .map 炸页**：banned=0 恰是最常见形状（零值省略第八九次）。
- **进程表 key={pid} 撞车**：process.list 报 171 行 155 个唯一 pid。
- **sid race**：/servers 没解析完就点新建 → mutation 抛 "no server"——新建按钮挂 `disabled={!local}`。
- **snapshots/security 页头 `.length` 炸**：零值省略的又两例。

**验证三件套**（都进仓库，frontend/ 下）：route-tour.mjs（15 路由 + 6 移动页，console/pageerror/溢出三查）、files-smoke.mjs（9 断言：Enter/Esc/星标/过滤/picker/guard/复制落点/批量删除）、pages-smoke + host-smoke（批量工具栏/确认/Esc 全走取消路径）。VPS 侧 e2e-file5.py（copy 全链 + 三守卫）。回归 runner 修了两个自己的 bug（cd 少一层、rc 量了 grep）+ 14 个脚本的旧密码 + 3 个本地驱动脚本的分类。**全量 32 脚本 traceback 零**。

**验证三件套**（都进仓库，frontend/ 下）：route-tour.mjs（15 路由 + 6 移动页，console/pageerror/溢出三查）、files-smoke.mjs（9 断言：Enter/Esc/星标/过滤/picker/guard/复制落点/批量删除）、pages-smoke + host-smoke（批量工具栏/确认/Esc 全走取消路径）。VPS 侧 e2e-file5.py（copy 全链 + 三守卫）。回归 runner 修了两个自己的 bug（cd 少一层、rc 量了 grep）+ 14 个脚本的旧密码 + 3 个本地驱动脚本的分类。**全量 32 脚本 traceback 零**。

### M2.11 参考精华轮 · 终端（2027-01-01）

REFERENCE_ANALYSIS 两个参考项目都有的、Vesper 还没有的最大一块：**终端**。1Panel 有完整终端栈（xterm 6 + addon-fit + auth_lease + ringbuf），mpn 有 web/root 双进程 + pty；Vesper 的设计文档（PHASE2_TERMINAL_DESIGN + ADR-0005）Phase 2 就签了，M2.3 的 2-C 槽位被主机工具轮吃掉，**前端一行终端代码都没有**——xterm 在 TECH_STACK §19 躺着预批，frontend/package.json 里查无此人。这轮把整条链从 proto 打到 xterm：

- **契约**（additive）：CentralMessage.terminal=7（TerminalControl open/close/input/resize）+ AgentMessage terminal_frames=13 / terminal_status=14，帧词表复用 privileged.proto 的 PrivilegedFrame（设计文档说 frames=8/status=9——写的时候 8/9/10 已被 audit/journal/loss 占了，顺延 13/14）。终端不进任务状态机：无幂等键、无重试、无回滚。
- **rootd**：P1 骨架（每个请求回 EXIT(-1)）换成真 lane 管理器——creack/pty 派生（shell 白名单 /bin/bash /bin/sh /bin/ash）、每 lane 一个 pump、单 writer 排空合并 fan（stream.Send 不并发安全）、RESIZE 走 pty.Setsize、CLOSE = SIGHUP → 10s → SIGKILL、pid 落盘 /run/vesper/rootd-sessions + 启动清扫孤儿 shell。
- **agentterm 桥**：一条 rootd InvokeStream 复用全部 lane；stdout 16KB/50ms 攒批上行；流死给每条 lane  refund CLOSED+helper_restarted 让 central 收敛。
- **central terminal 包**：租约签发（256bit token、sha256 落库、明文只回一次）→ 原子单次消费（UPDATE ... WHERE consumed_at IS NULL AND expires_at > now()）→ coder/websocket（Origin 默认校验）→ ws↔gRPC 桥 → **五路关闭**（user/idle/max_age/shell_exit/admin_killed/agent_offline）→ 15s 收割 ticker → 审计一行一个 correlation_id。terminal:exec 全门（owner 种子，不进默认角色）。
- **前端**：@xterm/xterm 6 + addon-fit（参考项目同款对子）。dock 挂 App 层（路由切换不死）；tab 条 + 状态点 + 折叠；pane 常挂载 CSS 隐藏（WS 随 tab 切换存活）；Vesper Midnight 主题喂给 xterm。term-smoke 6/6：header 按钮 → dock → 会话 → 键入 echo 落屏。
- **nginx**：WS upgrade map + `$http_host`——Host 头从 M2.1.1 起就被剥端口，Origin 校验比的正是这个。**浏览器也会撞同一个 403**。

**链上死过的虫**（每条都是实机日志定位）：

1. **TerminalLease 没有 ExpiresAt 列**——模型只有 TTL int，原子消费的 WHERE 查的是不存在的列，每张租约生下来就是 lease_expired。
2. **CloseNow RST 发送缓冲**——writePump 排空后 CloseNow，内核把已写帧的缓冲扔了：服务端 write 11 帧成功、客户端只看见 open + EOF。改优雅 Close（close handshake）。
3. **send on closed channel 炸进程**——closeLive close(out)+删 map 与 gRPC handler 的 OnFrames 抢跑：帧先拿到 l、close 后到 → push 进已关 channel → **central 每跑一次 E2E panic 一次**（systemd 拉起，中间窗口就是 502）。outMu + closeOut 幂等关。
4. **python-websockets legacy connect 丢突发帧**——服务端 11 帧 write 成功、库客户端只收 2。raw stdlib 客户端全收。E2E 改用 stdlib WS 客户端（零依赖、行为确定）。**浏览器不受影响**（101 无 extensions 协商，浏览器与 raw 客户端同路径）。

**已知 P2 缺口**（写在 terminal 包头注里）：central 重启丢 live map，rootd lane 还活着——DB sweep 标 closed，shell 死到退出或 rootd 下次启动清扫为止。

**回归**：32 脚本 + e2e-terminal.py（租约→open→echo→replay denied→sessions→审计）。

**同轮的另外两块参考精华**：

- **Monaco 编辑器**（TECH_STACK §20 预批，两个参考项目都装的那个）：CodeEditor 包装层——动态 import 把 monaco 关进自己的 4MB chunk（第一次开编辑器才付，之后缓存），editor.worker 走 `?worker`（monaco 的 exports map 会把 `esm/vs/` 前缀翻倍，正确写法是 `monaco-editor/editor/editor.worker.js`），vesper-midnight 主题按设计令牌喂，扩展名→语言映射，view↔edit 切 readOnly 不重挂载。90 个语言 chunk 全懒加载；配置文件走 monarch 语法高亮（主线程），不拉语言 worker。三处接入：文件查看器（pre/textarea → 编辑器）、站点 vhost 编辑、Compose YAML。monaco-smoke：/etc/hostname 开编辑器、内容渲染、编辑切换。
- **站点详情抽屉**（1Panel website 的招牌）：六个居中对话框（查看配置/编辑/日志/反代/域名/SSL+certbot）收进一个右侧滑入抽屉（vesper-slide 180ms），tab 条 概览/配置/域名/SSL 与证书/反代/日志。行菜单「站点详情」+ 各快捷项都开抽屉对应 tab；配置 tab 内嵌 Monaco；Esc 关。抽屉是现有状态的视图层——openDrawer 调的就是原来菜单项的那套 setter，零新业务逻辑。已知边界：default 站点的配置 tab 读不出（site.read 按域名找，`_` 不中）——文件页直接编辑兜底。drawer-smoke 9/9：向导建站点 → 抽屉 6 tab → config monaco 内容 → ssl+certbot → 日志 → Esc → 删站点清理。

### M2.12 补充迭代轮（2027-01-02，goal 驱动）

M2.11 之后的续篇，挂 goal 推进（goal-ecf054ca），四批：

- **终端会话管理**（T.9 的 P4 欠账——API 在 M2.11 就位，UI 这轮补）：dock 头部的会话管理弹层——服务端记录列表（状态/cols×rows/字节/账龄，8s 轮询 + live 计数徽标），**本窗标记**靠 open 帧的 session_id 回填 store（TermSession.remoteId），kill 按钮走 DELETE（SIGHUP → 10s → SIGKILL）并联动关掉对应的 dock pane。sess-smoke 4/4。
- **Ctrl+K 命令面板**：3 个终端动作 + 15 页跳转，label+中英关键词子串匹配，方向键导航。键盘监听挂 **capture 阶段**——xterm 的 helper textarea 在 pane 聚焦后吃气泡阶段按键，面板必须从终端里也能唤出。两条部署教训进 smoke：deploy-web 可能 tar 到还没落盘的 dist（MSYS 写回延迟——**部署后比对本地/远端 asset hash**），登录重定向后的第一个 Ctrl+K 会撞 app mount。palette-smoke 5/5。
- **任务中心 + 审计过滤 chips**：任务页 op 族 chips（动态、计数、客户端过滤——跟审计 actor 过滤同一条诚实标注）+ 失败/过期计数 pill；审计页 result chips（success/denied/error 带计数）+ action 族 chips，叠在既有服务端 action/source 过滤上。
- **总览快捷入口 + 设置页诚实度**：总览 header 四个快捷（终端直达 store action / 文件 / 站点 / 快照）；设置页路线图卡划掉终端（M2.11 落地）、指标曲线改口径（24h 窗口有、rollup 没有）、加 Ctrl+K 提示。chips-smoke 7/7。

**验证**：route-tour 15+6 零 error，四个 smoke（sess/palette/chips + 前轮 term/drawer/monaco/files/pages/host）全绿，32 脚本回归零 traceback。

### M2.13 设计与体验轮（2027-01-02，goal 驱动）

M2.12 之后不看功能看界面——tour 截图逐页审 + AGENTS.md §3 的硬编码色禁令普查（结果只有 6 处，比预想干净）。五批：

- **非安全上下文 bug**：`crypto.randomUUID` 要 secure context——VPS 是 HTTP + 裸 IP，`useSysInfo`/`useCreateTask` 的幂等键直接抛 "crypto.randomUUID is not a function"，总览的系统信息卡就是可见死因（getRandomValues 在非安全上下文可用，v4 形状手拼兜底，lib/uuid.ts）。同族排查：只有这两处。
- **token 清理**：text-blue-400 ×2 → text-info（文件夹图标）、text-red-400 → text-destructive（Skull）、text-green-500 → text-success、text-amber-500/400 → text-warning（签名盾 + 单元锁）。xterm 的 THEME 字面量是文档化例外（xterm 只收字面量，globals.css @theme 是真源）。
- **文件页**：面包屑栏和 CardHeader 的 title={path} **重复显示同一条路径**——砍掉 CardHeader，行高 py-2 → py-1.5。
- **数据库页**：`capitalize` 把 mysql 变成 "Mysql"——专有名词映射表（PostgreSQL/MySQL/Redis）；未选引擎时下方一片空白——补「选一个引擎」提示卡。
- **交互打磨**：Menu 触发器从 div 变 role=button + tabIndex + Enter/Space（全站 ⋯ 菜单键盘可达，一处改全站受益）；chips 抽成 Chip 组件（focus-visible ring）；header 加「跳转… Ctrl K」触发按钮（面板的可发现性——之前不知道快捷键就等于没有）；站点回收站清空在空时 disable。
- **登录页**：Midnight 辉光 + 点阵背景（token 派生 color-mix）、V 标 glow、密码可见切换、vesper-rise 入场。选择器稳定性保住（smoke 全家老小还靠 form input 那三条）。
- **后端搭车**：nginx -t 解析——两行 "configuration file"，最后一行 "test is successful" 没有 " syntax" 可切，整行成了 ConfigPath——站点页的「配置」行拖着一条 test 输出尾巴。只认带 " syntax" 的行。

**验证**：design-smoke 10/10（eye toggle / header 触发 / sys.info 渲染 / 文件页单路径面 / Menu 键盘 / 引擎正名 / 提示卡 / console 标题 / nginx 行干净）+ tour 15+6 零 error + 32 脚本回归。

### M2.14 重设计 + 参考吸纳轮（2027-01-02，goal 驱动）

owner 三连问：「重新设计了界面没有？」「还是有点丑，使用技能进行设计」「参考项目全部功能是否吸纳？」——前两问的答案：M2.13 是 token 打磨不是重设计；技能 = 图像生成。这轮补上。

**重设计**（mockup 靶子驱动）：gpt-image-2.6 出三张目标 mockup（总览/文件/站点，Vesper Midnight 语言写进 prompt），逐条提取落差实现：

- **设计系统**：sidebar 分组（监控/主机/工具/系统 + 10px 字距 section 标签）+ active 项 violet 左条；StatCard 图标 chip（size-10 tone-tinted）+ 28px tabular 数字；sparkline 渐变面积（useId 防串）；token 加深——background #0E1017 / card #171A24 / border #2A2F3E / sidebar #12141C，页与卡的对比拉开。
- **站点 hero**：nginx 卡加 violet 渐变 wash + 绿色 glyph chip + amber restart；主域名 violet「主」chip。
- **文件页**：上一级右移成按钮。
- **部署教训 ×2**：MSYS 写回延迟第二次咬人（build ✓ 后 deploy tar 到旧 dist，verify 逮住 exit 2 但 `| tail -1` 吞了退出码）——**deploy-web 不要进管道**；nginx -t 的 ConfigPath 修了两次才对：先去掉尾句，再发现路径本身就是 testConf 副本——真源是 `nginx -V` 的 `--conf-path=`。

**参考吸纳审计**：[REFERENCE_ABSORPTION.md](architecture/REFERENCE_ABSORPTION.md)——两个参考项目逐项对照，✅/🟡/❌/⛔ 四态，不伪造吸纳。本轮吸纳五件，全部 REST 级 E2E 实证：

- **A. GPU 卡**：sysinfo.gpu（nvidia-smi 查询；无驱动 = 空列表 + 诚实的「未检测到」）。VPS 无 NVIDIA → succeeded {} 就是证明。
- **B. 文件历史**：file.history.list/restore + Write/Upload 写前快照（/var/lib/vesper/rootd/history，500 条上限最旧先删；restore 自身破坏性——还原前再快照）。E2E：写 v1 → 写 v2（快照 v1）→ restore 读回 'v1' → 历史出现两条（还原前的 v2 安全网）。
- **C. 站点模板**：SiteCreateRequest.template（static/php/node）+ 向导四张 kind 卡。php 模板死过两次 nginx -t：unix fastcgi socket 在解析期被 stat（VPS 没 php → emerg）改 TCP 9000；相对 include 跟着 test conf 的目录（/run/vesper/）走——fastcgi 参数整组内联，零 include 依赖。
- **D. 告警 webhook**：Setting 表 Phase 1 就有、路由零——GET/PUT/alert-test 三件套，中心侧直接 POST（webhook 是面板属性，不经 agent）。验证链上三个 bug：GORM Save 非零主键是 UPDATE（新行被 0 行吸收——fresh 必须 Create）；SQL 里 MySQL 反引号进 PG（syntax error，GET 和存在性检查双双静默失败）；test handler 的字面量反引号躲过第一把 sed。
- **E. 2FA TOTP**：RFC 6238 零依赖实现（house rule 赢过 pquerna/otp——TECH_STACK 预批的是 xterm/monaco，不是 60 行 HMAC）。User.TOTPSecretEnc Phase 1 预留、零消费者——这轮是它的第一次使用。±1 窗口 30s；enroll 发 secret+otpauth URL（无 QR 库，手动输入），enable 验码落库，disable 密码复认；登录第二步：有 secret 无 otp → 200 {otp_required}（不发 session），带码验证走同一个 throttle。两个 bug：`code &= 999999` 是位与不是十进制取模（RFC 是 %= 10^6，跟 DT mask 行抄串了——同 step 对拍 Go/python 抓出来的）；me 的 totp_enabled 用匿名结构体 First 查（没主键，静默失败恒 False——换 db.User）。

明确不吸纳的（应用商店/邮件/VM/Clam/FTP/脚本库/SSO/...）各有理由进路线表。

### M2.15 完善优化轮（2027-01-02，goal 驱动）

M2.14 收口后的线上验证轮 + 剩余十页的逐页审计。

**线上同步验证**（owner 要检查效果）：web entry hash 本地==远端、central/agent/rootd 三个二进制 md5 逐字节一致、三服务 active、10 连 smoke 全绿（files/pages/term/drawer/monaco/palette/chips/sess/design/host）、回归 32/32 零失败——第一轮整批全绿。

**逐页审计抓的**：

- **进程页 NaN TB**：kworker 内核线程的 memRss 是 -1/NaN，本地 fmtMem 落进 TB 分支。守卫 →「—」。顺带：用户列表头折行（nowrap）、CPU% 列（process.list 的 cpuPercent 被 protojson 零值省略 → `?? 0` 显示 0.0%）。
- **系统页「网络」tab 撞名**：network（网卡）和 net（netplan）都叫网络——net 改 netplan。
- **总览第四卡**：监听端口（mockup 的四 KPI 行补齐），process.list 的 ports 计数。
- **相对时间**：任务表三列 + 审计表时间列改 fmtAgo + title 绝对值。
- **文件页排序**：名称/大小/修改时间/权限四列头可点，目录恒在前，升降序切换。
- **设置页权限墙**：44 个 badge 一锅烩 → 按族前缀分组（族名单色 mono + 去前缀 badge）。这次 replace 锚少了 `className="lg:col-span-2"` 又静默 no-op——**坑账 #16 第三次咬人**，带 assert 的 replace 才是正解。
- **deploy-web SIGPIPE 竞态**：`find | head -5` 在 pipefail 下，head 读满 5 行退出、find 写第 6 行吃 SIGPIPE 141 当场击杀脚本——swap 和 verify 都没跑，"部署成功"服务旧 bundle。以前活下来是 find 抢在 head 前写完的竞态运气。改 `wc -l`。

### M2.16 完善轮（2027-01-02，goal 驱动）

M2.15 之后的三件大事——参考项目最后一块没吸纳的面 + 两个 Phase 1 预留 schema 的第一次使用。

- **A. 用户与角色管理**：users/roles/permissions 三套路由 + /users 页。表、RBAC 解析、权限码 Phase 1 全在（设置页路线图自己承认「当前仅 SQL 直插」），纯缺表面。守卫在服务端：不能删自己、最后一个 owner 不能动、内建角色只改权限不删（1Panel 同款）、角色有人挂着不能删。Go 细节：函数内声明的类型作用域从声明处**之后**才开始——userRow 前向引用了下面才声明的 roleRef，编译器说 undefined。users-smoke 6/6。
- **B. 文件分享链接**：FileShare 表（元数据 central 侧可查，公开路由不用打 agent）+ file.share op（rootd 只验存在 + 回 size）+ 内容走正常 file.read（runOpSync 从 runScopedOp 抽核心——公开路由要的是内容不是 JSON 写入）。GET /share/:token 出一页 Vesper Midnight 查看器（文本内联 ≤2MB，二进制 → 下载）。**nginx 把 /share/ 当 SPA 兜底吃了**——两个分支都返回 index.html，看着像内容 bug。还埋着大的：⋯ 菜单和右键菜单是**两个菜单**，内联列表从 M2.14 起就没拿到历史/分享，而 HistoryDialog 的 render 插入锚点不存在——**静默 no-op 三天**（坑账 #16 在一个文件里咬第三次）。share-smoke 5/5。
- **C. 通知中心**：Notification 表（UserID nil = 广播）+ engine 在 OnTaskResult（failed/cancelled）和 deadline sweeper（expired）写一条 + notifyops 读侧三路由 + header 铃铛（徽标/下拉/点击跳任务列表/全部已读，30s 轮询）。notify-smoke 的调试全是 smoke 自己的 bug：seed evaluate 自己 fetch-login **轮换了 session cookie** 而 api client 揣着旧 CSRF（之后所有变更 403——改从 /auth/me 拿 token）；text=全部已读 匹配到面板容器，点击落在行上；必败任务 settle 要 ~9-10s，mark-all  raced 迟到的通知（改成轮询徽标）。

## §4 依赖

### 4.1 新 Go/npm 依赖（TECH_STACK 已预批，license 已核）

| 依赖 | 模块 | license | TECH_STACK 出处 | 用途 |
|---|---|---|---|---|
| docker/docker SDK v28 | agent（rootd 编译进） | Apache-2.0 | §40/§96 | 容器/镜像/网络/卷 |
| compose CLI v2 | **二进制**（apt 安装，非 Go 依赖） | Apache-2.0 | §40 | `docker compose` argv exec |
| creack/pty | agent | MIT | §97 | rootd pty 派生 |
| coder/websocket | central | MIT（BSD-3 双授权核对） | §45/§101 | WS 桥 |
| goccy/go-yaml | central（indirect→direct） | MIT | 已在 go.mod | compose validate |
| @xterm/xterm ^6 + addon-fit | frontend | MIT | §19/§102 | 终端 UI |
| Monaco（可选） | frontend | MIT | — | YAML 编辑器（可降级 textarea） |

**纪律**：AGENTS.md「新依赖需讨论」——本表即讨论记录（TECH_STACK 预批 + license 核对），owner 确认计划 = 批准。**compose CLI 是 exec 的二进制**，rootd 侧 LookPath 校验 + diag 上报缺失检测。

### 4.2 里程碑依赖图

```text
M2.0 (#11-14 + execx + safepath + lint 卡点)
  ├─→ M2.1 (docker ops)  ──→ M2.2 (compose: execx+safepath+M2.1 SDK 基座)
  └─→ M2.3 (terminal: rootd 装配同进程, 与 M2.1/M2.2 无代码耦合但同 rootd 进程)
M2.1+M2.2+M2.3 ──→ M2.4 (前端三面)
M2.0-T7 回归门 ──→ M2.5 (验收: T6.5-6.8 依赖 M2.0 合入)
M2.4+M2.5 ──→ M2.6 (收尾)
```

### 4.3 外部/环境依赖

- VPS：docker.io + compose plugin 安装（T0）；1C/1.9G 资源预算（T0 轻镜像纪律）；
- Central：RBAC 权限码种子扩展（docker:read/admin/privileged、compose:read/admin、terminal:exec——**不进默认角色**）；
- Installer（M2.6 顺带）：compose CLI 存在性检测进 diag（不强制——无 compose 的节点 docker ops 照常）。

---

## §5 风险清单

| # | 风险 | 概率/影响 | 缓解 |
|---|---|---|---|
| R1 | **docker root 等价残留**——rootd 持 socket 即 root 等价（§2 原文，不可根除） | 已知/高 | 边界在节点防火墙：2375/2376 不暴露 + diag 自查（T2.5）；特权码门；binds jail；审计全参数。**接受并记录**（同类架构同处境） |
| R2 | **单 VPS 资源竞争**——dockerd+PG+central+agent 同驻 1.9G，OOM 或延迟失真 | 中/中 | T0 轻镜像纪律（busybox/alpine）；峰值标注「同驻条件」不当生产基线（T8）；回滚路径（旧 binary 留存） |
| R3 | **WS↔gRPC 桥复杂度**——双工帧批量/背压/半关是 M2.3 最大新面积 | 中/高 | T.12 内部序（T-b rootd 独立可测先打通）；T-c 最小环里程碑；帧批量 16KB/50ms 阈值有推导依据；T4.14 帧压测 |
| R4 | **proto 契约面膨胀**——docker/compose/terminal 三块新消息，未来 breaking 压力 | 低/中 | 全 additive 纪律；buf breaking CI 已就位；docker.proto/compose.proto 独立文件隔离演进 |
| R5 | **scope creep**——docker 能力面（exec/build/commit/prune…）诱人扩 | 中/中 | A.2「刻意不做」清单钉死 22+10 op；新 op 必须 owner 点头进注册表 |
| R6 | **terminal 高危面**——授权 shell，WS 劫持/CSRF/越权开壳 | 低/极高 | ADR-0005+§6 全套：独立权限码不进默认角色、Origin+CSRF、帧限、速率桶、denied 全审计、五路关闭、PTY 清扫——T4 矩阵 15 格逐项实弹 |
| R7 | **compose down orphans 语义**——裸 down 不杀 orphan，用户预期差 | 中/低 | 文档注明 + knob marker（B.7 记录） |
| R8 | **审计写放大**——32 op 全审计 + terminal 全事件，audit 容量压力上升 | 中/低 | M2.0 #13/#14 修复先行（last-resort 兜底 + 监控可见）；F 矩阵机制已验证 |
| R9 | **M2.0 与主链同 PR 冲突**——rootd server.go 相邻改动（#13 truncate + docker 装配） | 中/低 | M2.0 先合入（顺序纪律）；docker 子包独立目录减少冲突面 |
| R10 | **VPS 升级回滚**——binary 升级破坏 Phase 1 形态 | 低/中 | T0 快照纪律：旧 binary .ops/bin/phase1/ + vesper.db 备份 + compose 镜像 tag 固定 |

---

## §6 验收门总表

| 里程碑 | 门 |
|---|---|
| M2.0 | T6.5-T6.8 回归 + CI 绿 + lint-no-shell 进流水线 |
| M2.1 | T1.1-T1.8 + T2.1-T2.5 |
| M2.2 | T3.1-T3.8 |
| M2.3 | T4.1-T4.14 |
| M2.4 | T4.15 + E2E 新旅程 ×3 |
| M2.5 | TEST_PLAN 全矩阵三态标注 + T7.1-T7.3 回归 |
| M2.6 | roadmap §9 + markers 更新 + 签核 |

---

## §7 Owner 确认清单（本文档交付后等待的事项）

1. **计划确认**：五份文档 + roadmap §9——开工指令；
2. **依赖批准**：§4.1 表（TECH_STACK 预批记录的正式确认）；
3. **切片裁剪认可**：logs/stats 有界切片（A.9，流式契约留 M12 P4）；compose down 裸语义（B.7）；Monaco 可降级 textarea；
4. **顺序认可**：M2.0 先行 + docker 先于 terminal（§3 顺序依据）；
5. **风险接受**：R1 docker root 等价（节点防火墙边界）+ R2 单 VPS 竞争标注纪律。

确认后进入 M2.0 编码。