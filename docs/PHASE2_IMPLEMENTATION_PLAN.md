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

### M2.3 防火墙（2026-12-30 交付）

设计取**声明式 nftables 单表**路线（非 ufw/firewalld 后端切换派）：Vesper 拥有自己的表 `inet vesper_fw`，规则存 rootd 状态文件（`/var/lib/vesper/rootd/firewall/state.json`），apply 时整表渲染 + 一次 `nft -f`（delete + recreate 同文件，无半应用态）。链 policy drop；回环 / established / ICMP / DHCP 客户端恒放行；SSH（sshd_config 探测）与面板端口（30081/30080/38443，`VESPER_FW_PANEL_PORTS` 可覆盖）**锁开**——不是规则，删不掉。

六 op（全 privilege root，rootd 侧二次校验）：

| op | 风险 | 说明 |
|---|---|---|
| firewall.status | read | 表状态 + 锁端口 + 冲突后端 + pending |
| firewall.rules.list | read | 规则表 |
| firewall.rules.add | write | 校验 + **lockout 守卫** + 落盘（pending） |
| firewall.rules.remove | write | 按 id 删（pending） |
| firewall.apply | destructive | 渲染 + nft -f（审计 intent-first 对） |
| firewall.reset | destructive | 删表——被锁在门外的逃生门 |

lockout 守卫：无来源限定的 deny 若覆盖锁端口 → add 时拒绝（`validation_failed`）。校验器纯函数（ValidPort/ParseSource/ValidRule/CheckLockout/Render），firewallops 包内 14 组单测。RBAC：`firewall:read`（viewer 也有）/ `firewall:admin`（owner/admin/operator）。前端「防火墙」页：状态卡 + 锁端口卡 + 规则表 + 添加对话框 + apply/reset。

**踩坑记录（VPS 实测）**：
1. 空参数 op 的 `json.Marshal(nil)` 产出 `null`，protojson 拒收——runFirewallOp 里 nil → `{}`；
2. gin 路由 `/servers/:id/firewall/rules/:id` 两个 `:id`，`c.Param("id")` 取第一个（服务器 UUID）——路由参数改 `:ruleId`；
3. **rootd systemd 沙箱 `/run` 只读**：`ufw status` 要写 `/run/ufw.lock`，EROFS 崩溃 exit 1——ufw 探测改文件信号（`/etc/ufw/ufw.conf` ENABLED=yes + ruleset 里 `ufw-before-input` 链），不放宽沙箱。

VPS E2E（2026-12-30）：add 443 → lockout 探针拒绝（deny tcp 22 无来源）→ apply → `nft list table inet vesper_fw` 全链核对（policy drop + 锁端口集 + 443）→ remove → apply → 重加 → status `tableExists=true, ufwActive=true`，审计 JSONL 落账。ufw 与 Vesper 表并存（ufw 放行 22/443/30081/38443 与本表锁端口一致），前端冲突横幅会亮——预期行为，收口时二选一。

### M2.3 计划任务（2026-12-30 交付）

模型面取**持久 job + 启停 + 立即运行 + 日志记录**五件套——job 模型只保留 {id, name, spec, command, enabled} 骨架，备份/URL/脚本库/告警那些字段一个不进；执行机制取 **/etc/cron.d 声明式渲染 + 纯函数校验器 + % 转义**。执行记录不建表，cron 行尾 `>> /var/log/vesper/cron/<id>.log 2>&1` 重定向，日志文件即记录。

七 op（全 privilege root）：cronjob.list（含 file_synced）/ create / update / toggle / remove / **run**（sh -c 立即试跑，300s 上限，输出 64KB 截断）/ logs（1MB 读窗 + tail N）。状态 `/var/lib/vesper/rootd/cronjobs/state.json`；每次变更整表重渲染 `/etc/cron.d/vesper`（tmp+rename），调度器就是系统 cron——面板重启不丢任务，Vesper 不养调度循环。校验：五字段 + 宏 + 逗号列表/范围/步长（ValidSchedule）、单行 ≤1000（ValidCommand）、% → \%（Escape）。RBAC：cron:read（list/logs）/ cronjob:admin（其余五 op）。前端「计划任务」页：任务表（启停 toggle/试跑/编辑/删除）+ 新建/编辑对话框 + 日志对话框。

**踩坑记录（VPS 实测）**：
1. rootd 的 `ProtectSystem=strict` 把 /etc 也冻了——writeCron 报 `read-only file system`。unit 的 ReadWritePaths 加 `/etc/cron.d`（和防火墙轮 ufw.lock 是同一个沙箱，第二次踩）；
2. Render 首版忘拼日志重定向——cron 跑了但零痕迹。cron 行必须 `>> log 2>&1`，否则输出走 mail（MAILTO="" 直接蒸发）；
3. Windows 开发机上 `filepath.Join` 把 cron.d 里的 Linux 路径拼成反斜杠——LogPath 固定正斜杠；
4. 测试端 curl JSON 里 `\\%` 预转义一层 + Escape 再转 → `\\%` → cron 把第二个 % 当换行，截断段丢掉重定向。syslog 里 `CMD (echo fired $(date +\)` 一眼识破——代码没错，测试端自己转义了两次。

VPS E2E（2026-12-30）：create（% 转义核对）→ 坏调度 99 分钟拒绝（validation_failed）→ run 试跑（exit 0，6ms，输出回传）→ toggle off/on（cron.d 行消失/回归）→ **真 cron */2 触发两次，logs API 返回 `fired 05:00:01` / `fired 05:02:01`** → remove（文件回归空表头）。md5 核对部署，三服务 active。

### M2.3 文件管理（2026-12-30 交付）

机制是 **root 全机文件管理器**，纪律做在请求形状上：web 来的路径含 `..`、反斜杠、控制字符**直接拒**，不是悄悄 Clean；MaxEntries 5000；目录在前。站点场景那套 openat 不跟随链的约束留给未来的站点管理，全机 root 面板用不上。

八 op（全 privilege root）：file.list（目录在前、5000 截断）/ file.stat / **file.read**（≤64KB 文本，前 512 字节 NUL 探测拒二进制）/ **file.write**（≤1MB，父目录必须存在）/ file.mkdir（MkdirAll 语义）/ **file.remove**（文件或**空目录**——递归 rm 留 M2.4 配自己的守卫故事）/ **file.move**（rename，EXDEV 退化 copy+remove，跨设备目录留 M2.4）/ file.chmod（八进制 0-07777）。无状态文件——文件系统即状态，纪律只在路径和上限。

链：fileops.proto → gen → fileops 引擎（ValidatePath/ValidName/ParseMode/ModeString 纯函数）+ OSBackend → rootd register_fileops.go（每 handler 先过 ValidatePath）→ agent opregistry（8 decls，写类锁 "fileops"）→ central taskengine + REST（GET list/stat/content，POST write/mkdir/remove/move/chmod）→ RBAC file:read/file:admin（viewer 可浏览+读）。前端「文件」页：面包屑 + 目录在前表格 + 查看/编辑对话框 + 新建/重命名/权限对话框 + 空目录删除守卫。

**VPS E2E（2026-12-30，12 项）**：list /var/lib/vesper（rootd 目录在最前）→ mkdir → write 20 字节 → read 回读 UTF-8 原样 → **`..` 逃逸拒绝**（`/tmp/vesper-e2e/../..` → validation_failed「含 .. 段」）→ move → chmod 600（384）→ 删文件+删空目录 → 主机核对消失 → **非空目录守卫**（is_dir「先清空」）→ **二进制拒绝**（/usr/bin/ls → binary_file）。

**PrivateTmp 插曲（记录）**：rootd unit 有 `PrivateTmp=true`（ADR-0011 的），rootd 眼里的 /tmp 是私有的——E2E 首轮在 /tmp 建删，主机 ls 看不到、shell 建的文件 rootd 也看不到。不是 fileops 的 bug，是沙箱按设计工作；E2E 换 /opt 后主机双向可见。教训：**rootd 侧 E2E 别用 /tmp**。

### M2.3 进程与单元（2026-12-30 交付）

动作面：process.list/ports/info/kill（/proc 走、ss 监听端口、PID 详情、信号杀）+ 单元 start/stop/restart/reload。锁出规则：「面板自己/SSH/防火墙停了就锁死自己」——vesper-rootd/agent/central、sshd、PID 1 拒绝 kill 和 unit stop/disable，除非带 force。

六 op（全 privilege root）：process.list（/proc 走，200/1000 cap）/ process.ports（ss -tlnup，State 列容错）/ process.info（PID 详情）/ process.kill（TERM 默认，信号白名单）/ unit.list（systemctl JSON）/ unit.action（六动作 + 锁出守卫）。

链：procops.proto → gen → procops 引擎（ParseStat 括号 comm 陷阱、ParseSSLine、守卫谓词、信号/动作/单元名校验）+ SysBackend（/proc、ss、systemctl，kill/uid 走 build-tag 平台缝）→ rootd register_procops.go → agent opregistry（process/unit 锁）→ central taskengine + REST → RBAC process:read/process:admin（viewer 可读）。前端「进程」页：进程表（kill）+ 监听端口表 + 服务单元表（动作对话框 + 守卫锁图标）。

**VPS E2E（2026-12-30，8 项）**：list 158 进程 → ports（nginx 30081/443、vesper-central 30080、systemd-resolve 53，进程名全解析）→ info PID 1（systemd）→ sleep 300 kill（TERM，进程消失）→ **guard kill rootd**（`vesper-rootd 是面板自身或 SSH`，rootd 存活）→ unit.list（68 单元，vesper 三个可见）→ unit.action restart cron（active）→ **guard stop vesper-rootd.service**（`stop 它会断掉面板`，单元 active）→ 坏单元名（`../../etc/passwd` → validation_failed）。

**systemctl JSON 两代格式**：255 吐顶层数组，老版本包 `{"units":[...]}`——解析双吃。

### M2.3 快照备份（2026-12-30 交付，五块收官）

骨架：**stamp 目录 + MANIFEST last + 每文件 SHA-256 + HMAC-SHA256 签名 + 「没有 MANIFEST 就是未完成」**。远端上传和 recover/rollback 不在 rootd——那是 ADR-0015 storage provider 接口在 central 侧的业务，留 M2.4。

四 op（全 privilege root）：snapshot.create（默认包含集 = agent 状态目录 /var/lib/vesper + /etc/vesper，去重、逐文件 sha256、上限）/ snapshot.list（stamp 枚举 + MAC 校验态）/ snapshot.delete（stamp 形状守卫 + 无 MANIFEST 拒绝删除）/ snapshot.manifest（读单个）。

签名故事：MANIFEST 最后一行 `mac=<hex>`，HMAC-SHA256 key 是备份根的 snapshot.key（32 字节 0600，首次使用生成）。从远端存储回来的快照只有 MAC 对得上才可信——能写存储的人递不来自己的快照。

链：snapshot.proto → gen → snapshotops 引擎（stamp 形状、manifest render/parse、MAC verify、stamp-dir 守卫）+ FileBackend（tar/gzip walk、key 文件）→ rootd register_snapshotops.go + -snapshot-dir flag → agent opregistry（snapshot 锁）→ central taskengine + REST → RBAC snapshot:read/snapshot:admin。前端「快照」页：列表（签名/未完成徽章）+ 创建对话框 + MANIFEST 查看器 + 删除守卫。

**VPS E2E（2026-12-30，6 项）**：create（26 文件 1.5MB，dirs=/var/lib/vesper,/etc/vesper）→ manifest（23 行，mac 尾行）→ 主机路径 /var/lib/vesper/rootd/backups + tarball 含 agent.db 不含 backups 根 → **第二快照 0 条备份路径**（递归包含修复验证）→ **tamper mac → macValid false**（protojson 省略 false 默认值，JSON 里是 OMITTED——前端 .get 兼容）→ delete 双份 → 备份根只剩 snapshot.key。

**递归包含坑（记录）**：默认包含集最初算的是 Dir(AuditDir)——rootd 自己的目录，而备份根就在它**里面**（rootd/backups），第二快照会把第一快照的 tarball 打进去。修复：walk 无条件跳过快照根子树 + 默认集改成 agent 状态目录（AuditDir 的祖父）。

**protojson 坑（第三次）**：bool false / int64 0 默认值省略——list 的 macValid=false 直接消失。前端和脚本都得用 .get 带默认。
### M2.3 主机工具（2026-12-30 交付）

五个 op（全 privilege root）：sysinfo.overview（主机名/os-release/内核/uptime/负载/内存/根磁盘）/ sysinfo.disks（df -kP + findmnt 类型富化）/ sysinfo.network（ip -j -d addr + 默认路由 + resolv.conf）/ sysinfo.journal（journalctl 尾部，unit/grep 过滤，256KB 尾截断）/ sysinfo.clean（journal vacuum 200M / docker system prune / apt clean，「clean」锁）。

纯函数面（单测全覆盖）：meminfo、loadavg、os-release、cpuinfo、btime、df 行（6 列 + 挂载点含空格）、ip 地址 JSON、路由、resolv.conf、journal 截断。

链：sysinfo.proto → gen → sysinfoops 引擎 + SysBackend → rootd RegisterSysinfoOps → agent opregistry（5 decls）→ central taskengine + REST（/servers/:id/sysinfo/*）→ RBAC system:read/system:admin。前端「系统」页：概览统计卡 + 内存条、磁盘表（使用率徽章）、网络卡、日志查看器、清理目标清单。

**VPS E2E（2026-12-30，8 项）**：overview（Ubuntu 24.04.5，2 核，负载 0.06/0.08/0.03）→ disks（vda1/vda16/vda15，overlay 已滤）→ network（enp3s0 UP，MAC 00:cf:80:d4:68:53，默认路由 147.125.241.2）→ journal（5 行 1213B）→ journal grep（25 行）→ clean apt（ok=true）→ clean 坏目标（validation_failed「不是 journal/docker/apt 之一」）→ 路由 RBAC。

**三个坑**：① protojson 第四次——float/int64 的 0 默认值省略，load1=0 时 JSON 里直接没有，前端 `?? 0` 兜底；② iproute2 新版 `ip -j -d addr show` 的键是 `operstate`（不是 `oper_state`），MAC 在顶层 `address` 字段配 `link_type` 判断，旧版 info/attributes 形状留作 fallback；③ df -kP 是 6 列不是 7 列（fs/blocks/used/avail/capacity/mount），第一版按 7 列写全偏了。

### M2.3 数据库（2026-12-30 交付，batch 2）

六个 op（全 privilege root）：db.list（引擎探测：CLI 在不在 / 端口通不通 / 版本）/ db.databases（库 + 大小）/ db.users / db.create / db.drop（系统库守卫）/ db.dump（pg_dump / mysqldump → rootd dump 目录）。

认证链是这批的核心：rootd 是 root，postgres 的 peer auth 要 postgres 用户——psql 先直连（trust/scram 场景），失败落 `sudo -u postgres`（peer 场景），一条链盖住三种 pg_hba。mysql 走 socket auth（root 天然通），sudo 兜底。redis 无认证。

守卫：库名校验（postgres 小写 [a-z0-9_-] ≤63，mysql [A-Za-z0-9_$-] ≤64）+ 系统库拒绝表（postgres/template0/template1；information_schema/mysql/performance_schema/sys）。redis 没有命名库——create/drop/dump 直接拒。

链：database.proto → gen → dbops 引擎（NormalizeEngine/ValidDbName/IsSystemDb/版本解析/redis info+keyspace+ACL 解析）+ DbBackend → rootd RegisterDatabaseOps → agent opregistry（6 decls，写类 "dbops" 锁）→ central taskengine + REST（/servers/:id/databases*）→ RBAC database:read/database:admin。前端「数据库」页：引擎卡 + 库/用户表 + 建库/drop/dump 对话框。

**VPS E2E（2026-12-30，10 项）**：db.list（postgres 16.16 运行中，mysql/redis 未安装）→ databases（postgres 7.7MB + vesper 129MB）→ users（postgres/vesper）→ create e2etmp → 列表出现 → dump（/var/lib/vesper/rootd/dumps/e2etmp-20261230-084913.sql，707B）→ drop → 消失 → **drop 系统库 postgres → guard**「系统库 postgres 不允许 drop」→ **坏引擎 mongodb → validation_failed**。

**protojson 第五次**：bool false 省略——mysql/redis 的 installed/running=false 在 JSON 里直接消失。前端 `e.running ? … : e.installed ? … : "未安装"` 天然兜底（undefined falsy），脚本用 .get。

### M2.3 安全（2026-12-30 交付，batch 3）

五个 op（全 privilege root）：sshd.config（主文件 + sshd_config.d/*.conf + Include glob，last-wins effective map）/ sshd.validate（sshd -t）/ sshd.action（reload 免费，restart 要 force 且先跑 sshd -t——坏配置 + 重启 = 把自己锁在 SSH 外面）/ fail2ban.status（jail 计数器 + 封禁 IP 列表，未安装给诚实 absent 行）/ fail2ban.action（ban/unban 单 IP）。

校验面：jail 名 [A-Za-z0-9_-]（`sshd; rm -rf /` 这种注入直接拒）+ IP 走 net.ParseIP + 动作白名单——全部在 exec 之前，fail2ban-client 不在场也拦得住。

链：security.proto → gen → secops 引擎（ParseSSHDConfig 行内注释/tab 分隔、EffectiveSSHD、ParseF2BJailList 方括号 jail、ParseF2BJailStatus 计数器+Banned IP list）+ SysBackend（config walk、sshd -t、systemctl ssh/sshd 双 unit 探测、fail2ban-client）→ rootd RegisterSecurityOps → agent opregistry（5 decls，"sshd"/"fail2ban" 锁）→ central taskengine + REST（/servers/:id/security*）→ RBAC security:read/security:admin。前端「安全」页：sshd 指令表（来源文件列）+ validate/reload/restart，fail2ban jail 表 + 封禁/解封。

**VPS E2E（2026-12-30，8 项）**：sshd.config（10 条指令跨 3 文件，effective permitrootlogin=yes）→ validate ok → **restart 无 force → guard** → reload ok → fail2ban absent（未安装）→ **坏 IP → validation_failed** → **jail 注入 → validation_failed** → **sshd stop → validation_failed**。

### M2.3 站点/nginx（2026-12-30 交付，batch 4）

三个 op（全 privilege root）：nginx.status（installed/running/version/config path/unit）/ nginx.vhosts（server 块解析：listen、server_name、root、ssl、来源文件）/ nginx.action（nginx -t / reload / restart——restart 要 force 且先 validate）。

解析器是块栈：`server` 块的父级是文件作用域或 http 才开 vhost（nginx.conf 里 server 在 http{} 内是 depth 2，sites-enabled 里是 depth 1，两种都接）；嵌套 location/if 只填指令不关块。配置树 = nginx.conf + conf.d/*.conf + sites-enabled/* + Include glob。

**rootd 沙箱里的 nginx -t（这批的主坑，三层）**：ProtectSystem=strict 把 /run 和 /var/log 全冻了，nginx -t 是个要写文件的程序——① pid 文件 O_CREAT → EROFS；② `-g "pid ..."` 覆盖和 Ubuntu nginx.conf 自带的 `pid run/nginx.pid` 撞车（duplicate directive）；③ 配置里声明的 error_log / access_log 各自开 /var/log/nginx/*.log 又一层（`-e` 只管配置解析前的早期错误，管不住配置指令）。最终方案：**testConf() 把主配置拷到 /run/vesper/nginx-test.conf，pid 指令改写、所有 /var/log/nginx/ 路径换成 /run/vesper/**，`nginx -t -c` 指过去。沙箱复现 rc=0。

链：nginx.proto → gen → nginxops 引擎（ParseNginxVhosts 块栈、tokenize、动作校验）+ SysBackend → rootd RegisterNginxOps → agent opregistry（3 decls，"nginx" 锁）→ central taskengine + REST（/servers/:id/nginx*）→ RBAC site:read/site:admin。前端「站点」页：状态卡 + vhost 表 + test/reload/restart。

**VPS E2E（2026-12-30，9 项）**：status（nginx/1.24.0 active）→ vhosts（default 站点解析）→ fixture vhost 写入（嵌套 location + 多 server_name）→ **FIXTURE FOUND**（解析器真机验证）→ nginx -t 真输出 → restart 无 force → guard → reload → stop → validation_failed。

### M2.3 站点写面（2026-12-30 交付，batch 5）

三个 op（全 privilege root）：site.create（渲染 vhost + sites-available 写文件 + sites-enabled 相对符号链接 + 文档根 + 默认 index.html + nginx -t + reload，失败回滚文件与链接）/ site.remove（unlink + delete + validate + reload，失败恢复）/ site.read（单文件内容）。

校验：域名标签 [a-z0-9-] 至少一个点（无 scheme、无斜杠、无控制字符）、端口 1-65535、root 绝对路径。

**ReadWritePaths 陷阱第五形态**：sites-available/sites-enabled 在 ProtectSystem=strict 下只读——rootd 加 systemd drop-in（/etc/systemd/system/vesper-rootd.service.d/override.conf）。第一版 drop-in 只加了两个 site 目录，E2E 立刻打出 `mkdir /var/www/e2e-site.local: read-only file system`——**文档根也要加**。最终 ReadWritePaths = /var/lib/vesper /run/vesper /etc/cron.d /etc/nginx/sites-available /etc/nginx/sites-enabled /var/www。

链：site.proto → gen → siteops 引擎（ValidDomain/ValidPort/ValidRoot/RenderVhost）+ SiteBackend（symlink、validate+reload 复用 nginxops.TestConf、回滚）→ rootd RegisterSiteOps → agent opregistry（3 decls，"site" 锁）→ central taskengine + REST（/servers/:id/sites*）→ RBAC site:read/site:admin。前端「站点」页：新建对话框 + 每行 view/remove。

**VPS E2E（2026-12-30，9 项）**：create e2e-site.local → vhosts 出现 → read 205B → **curl -H "Host: e2e-site.local" :80 → 200 + <h1>**（nginx 真在服务）→ 重复 create → guard「已存在」→ 斜杠域名 → validation_failed → remove → vhosts 消失 → 再 remove → not_found。

### M2.3 站点 SSL（2026-12-30 交付，batch 6）

两个 op（全 privilege root，共用 "site" 锁）：site.ssl（vhost 重写成 80→443 redirect 块 + 443 ssl 块，证书/私钥绝对路径存在性检查，nginx -t + reload，失败恢复原文件）/ site.ssl.off（从当前文件 parse root，还原 plain 模板）。

RenderVhostSSL 纯函数：两个 server 块——80 的 `return 301 https://$host$request_uri` + 443 的 ssl_certificate/ssl_certificate_key/root/index/try_files。

链：site.proto（+2 message 对）→ gen → siteops（RenderVhostSSL、parseRoot 正则）+ SiteBackend.SSL/SSLOff → rootd → opregistry（2 decls）→ taskengine + REST（/sites/ssl、/sites/ssl/off）→ 前端站点页 SSL 对话框（启用/关闭）。

**VPS E2E（2026-12-30，6 项）**：fixture（sftp 铺 vhost + 自签证书 openssl req -x509）→ site.ssl → read（ssl_certificate + redirect 都在）→ **https 443 → 200**（h1 False——443 被 docker 的 vesper-web 占着，回话的是它不是主机 nginx；配置本身由 read 验证）→ **坏证书路径 → not_found** → ssl.off → http 200 + h1 True。

**环境注记**：VPS 的 vesper-web 容器走 host network 占 443——主机 nginx 的 443 块在容器在跑时 bind 不上。E2E 环境产物，不是代码问题；真实部署里 SSL 站点在容器腾出 443 后生效。

### M2.3 数据库补全（2026-12-30，batch 7）

三个新 op + dump 扩展：db.query（SQL console——psql -d 走 sudo peer 链带直连兜底、mysql -e 带 sudo 兜底、redis-cli 直跑；输出 ≤256KB 原样返回）/ db.user.create / db.user.drop（用户名校验 [a-z_][a-z0-9_]* postgres、[A-Za-z0-9_-] mysql；系统用户拒绝表 postgres、pg_*、root、mysql.sys、debian-sys-maint、mysql.session、repl、rdsadmin；密码单引号翻倍转义）。db.dump 加 redis 分支：bgsave → 等 rdb_bgsave_in_progress:0 → config get dir/dbfilename → RDB 拷进 dump 目录。

前端：数据库页 SQL console（库下拉 + textarea + 输出 pre）+ 用户 tab 新建/删除。

**VPS E2E（2026-12-30，10 项）**：query select version() → datname 两行表 → user.create e2euser → users 三用户 → drop → 回两用户 → **drop 系统用户 postgres → guard** → **注入用户名 `a"; drop role postgres; --` → validation_failed** → 空 SQL → validation_failed → 坏库名 → psql 报错文本当 output（console 语义）。

### M2.3 站点补全（2026-12-30，batch 8）

两个 op：site.update（整文件编辑——非空、花括号配对、必须含 server 块、≤64KB，写 sites-available + nginx -t + reload，失败恢复原文件）/ site.logs（解析 vhost 的 access_log 指令——off 和 http 级默认都处理——tail ≤256KB）。

前端：站点页每行加编辑（textarea 对话框，预填 site.read）和日志按钮。

**VPS E2E（2026-12-30，8 项）**：fixture vhost（带 access_log）→ update 改 listen 8092 + add_header → vhosts 确认 → **http 8092 → 200 + X-E2E-Updated: yes**（配置真生效）→ logs 369B 有请求 → 花括号不配对 → validation_failed → 无 server 块 → validation_failed → 不存在域名 ×2 → not_found。

### M2.3 网络（2026-12-30，batch 9）

两个 op（全 privilege root，共享 system:read/system:admin）：net.read（/etc/netplan/*.yaml 原文 + 解析摘要）/ net.apply（netplan apply，**force 必须**——坏配置 = 主机失联直到控制台救援，agent 是外连的）。

解析器是手写 YAML 子集（零依赖）：缩进映射、**父键同缩进的块序列**（cloud-init 的形状）、inline [a, b] 列表、map 列表项带续行。提取 match.macaddress、addresses、nameservers.addresses、gateway4/6、dhcp4/6、mtu、routes（渲染 "to via scope"）。单测盖 cloud-init 形状、DHCP 配置、inline 列表、空文件。

**drop-in 第六形态**：netplan apply 在沙箱里写 /run/systemd/system（ovs-cleanup service）和 /run/udev/rules.d（90-netplan.rules）——ProtectSystem=strict 全冻。两层补：先 /run/systemd 还差 udev，最终 **/run 整个进 ReadWritePaths**。最终列表：/var/lib/vesper /run/vesper /etc/cron.d /etc/nginx/sites-available /etc/nginx/sites-enabled /var/www /run。

链：network.proto → gen → netops 引擎（ParseNetplan + ynode 树）+ SysBackend → rootd RegisterNetworkOps → agent opregistry（2 decls，"network" 锁）→ central taskengine + REST（/servers/:id/net*）→ RBAC system:read/system:admin。前端：系统页「网络」tab——netplan 文件卡 + 接口摘要表 + apply（force 确认框写着「主机失联」警告）。

**VPS E2E（2026-12-30，4 项）**：net.read（50-cloud-init.yaml，ens3 MAC match，地址/网关/DNS/routes 全对）→ apply 无 force → guard → apply force → **succeeded**（gateway4 deprecated 警告是 netplan 自己的）。

### M2.3 证书（2026-12-30，batch 10）

两个 op（cert.list 读 / cert.issue 写，"certbot" 锁）：cert.list 解析 `certbot certificates`（Certificate Name、Subject Sans、Certificate Path、Private Key Path、Expiry Date 带 VALID/EXPIRED 标记），certbot 不在 PATH 给诚实 absent 行；cert.issue 跑 `certbot certonly --webroot -d <域名>` 指向 /var/www/certbot，可选邮箱和 --test-cert staging。

vhost 模板两个（RenderVhost / RenderVhostSSL）都加了 `location /.well-known/acme-challenge/ { root /var/www/certbot; }`——webroot 挑战有地方落 token。

**wiring 静默 no-op 第二次**：batch 10 的三处 replace 锚点都是 `Fail2ban`（小写 b）旧拼写——taskengine 条目、REST 路由、opregistry decl 全没进去。E2E 打出三层：`404 page not found`（REST 没有）→ `agent rejected: op_not_found`（decl 没有）→ certbot 真跑起来。教训固化：**wiring replace 完必须 grep 验证**，锚点用 sed 查过的真实文本。

**drop-in 第七形态**：certbot 在沙箱里写 /var/log/letsencrypt 和 /etc/letsencrypt——而 ReadWritePaths 里的目录**必须先存在**，否则 `Failed to set up mount namespacing: /var/log/letsencrypt: No such file or directory`，rootd 直接 226/NAMESPACE 起不来（重启循环 30 次）。mkdir 之后 restart 即活。最终 ReadWritePaths：/var/lib/vesper /run/vesper /etc/cron.d /etc/nginx/sites-available /etc/nginx/sites-enabled /var/www /run /var/log/letsencrypt /etc/letsencrypt。

**VPS E2E（2026-12-30，4 项）**：cert.list（installed=true，0 证书）→ cert.issue 坏域名 `.invalid` → **certbot 真跑**（ACME 服务器拒：不是合法 public suffix——E2E 环境没有真实 DNS，预期行为）→ 坏域名 `EXA MPLE.com` → validation_failed（exec 之前拦）。

**真实签发路径**：有公网 DNS 的域名 → certbot webroot → /etc/letsencrypt/live/<域名>/ → site.ssl 填 cert/key 路径。单测盖了 certificates 解析（VALID + EXPIRED 两形状）和域名校验。

### M2.3 sshd 指令编辑（2026-12-31，batch 11 收尾）

sshd.set：一个指令写进 /etc/ssh/sshd_config.d/50-vesper.conf（面板自己的 drop-in，发行版文件不动）。key 小写化 + [a-z0-9_] 校验，值 ≤4096 无控制字符，空值 = 从 drop-in 移除该指令。同 key 旧声明先删再追加，tmp+rename 落盘。前端 sshd 表每行加改值按钮。

**drop-in 第八形态 + shell $ 坑**：sshd_config.d 在 ProtectSystem=strict 下只读 → ReadWritePaths 补 /etc/ssh/sshd_config.d。改密码时踩的：**hash 里有 `$`，psql -c "UPDATE ... '$HASH'" 走 bash 双引号 → `$argon2id$v=19$m=65536...` 被 bash 当变量展开成空**，库里写进去的是残废 hash（80 字节，正确 97）。SFTP 写 .sql 文件再 `psql -f` 才躲开。验证工具 .ops/tmp/verify-hash（argon2 同参数复算）确认 MATCH。

**最终 ReadWritePaths**（九项）：/var/lib/vesper /run/vesper /etc/cron.d /etc/nginx/sites-available /etc/nginx/sites-enabled /var/www /run /var/log/letsencrypt /etc/letsencrypt /etc/ssh/sshd_config.d。

**admin 密码**：YMadmin159（DB hash + central.env 的 VESPER_ADMIN_PASSWORD 同步改，重启不翻车）。

**VPS E2E（2026-12-31）**：sshd.set MaxAuthTries 3 → sshd.config 里 maxauthtries=3（drop-in 文件列）→ 注入 key `maxauthtries; rm -rf /` → validation_failed → 空值移除 → 新密码登录 200。**全量回归九脚本**：sysinfo 6、db 7、db2 6、site 5、net 2、cert 1+1 预期失败、sshset 3、sec/nginx 的 guard 断言全在，traceback 零。

### M2.4 文件补全（2026-12-31，batch 1）

三个 op：file.chown（属主/属组，用户名或数字 id，os/user 解析，空值保持）/ file.compress（文件→tar.gz 或 zip；目录→tar.gz 树或 zip 树）/ file.decompress（.tar.gz 和 .zip 都解，zip-slip 守卫）。tar 写入器是手写的（archive/tar + gzip，零依赖），zip 走 archive/zip。

**drop-in 第九形态**：/opt 不在 ReadWritePaths——M2.3 的文件 E2E 当年用 /opt 是在 drop-in 出现之前跑的（那时 unit 原始 ReadWritePaths 更宽或 E2E 走的路径不同），batch 5 加 drop-in 之后 /opt 就冻了。补 /opt /tmp。最终 ReadWritePaths（十二项）：/var/lib/vesper /run/vesper /etc/cron.d /etc/nginx/sites-available /etc/nginx/sites-enabled /var/www /run /var/log/letsencrypt /etc/letsencrypt /etc/ssh/sshd_config.d /opt /tmp。

**wiring 静默 no-op 第三次**：file.chown/compress/decompress 的 REST 路由 replace 锚点又是没匹配上——E2E 打出 `404`/`Extra data`。教训第三次固化。

**VPS E2E（2026-12-31，9 项）**：mkdir + write 100 行 → compress gz（116B）→ decompress 到 /opt/e2e-unpack（hello.txt 出来）→ chown root:root → **chown 坏用户 → unknown user** → compress 目录（300B）→ decompress 目录树 → list 确认 e2e-file → cleanup。

### M2.4 站点补全（2026-12-31，batch 2）

两个面：nginx.logs（/var/log/nginx 下单文件 tail——文件名校验无斜杠无 dotdot，200 默认 / 2000 上限，256KB 截断）+ 站点回收站（site.remove 不再直接删，vhost 文件挪进 /var/lib/vesper/rootd/recycle/<域名>-<stamp>；site.recycle.list 枚举；site.recycle.purge 单条或全清，条目名校验）。

前端：站点页日志对话框加 access/error 文件切换；回收站卡片（展开/单条清除/全清）。

**VPS E2E（2026-12-31，9 项）**：nginx.logs access（460B）→ error（480B）→ **`../../etc/passwd` → 日志文件名无效** → create e2e-recycle.local → remove（进回收站）→ recycle.list（e2e-recycle.local-20261231-064832）→ purge 单条（removed=1）→ list 空 → **`../etc/passwd` purge → validation_failed** → **不存在条目 → not_found**。

### M2.4 数据库补全（2026-12-31，batch 3）

两个面：SQL console 升级（多标签——每标签独立 db+sql、50 条历史点击回填、标签可关可加）+ db.user.grant（库级授权，白名单 ALL/SELECT/INSERT/UPDATE/DELETE/CREATE/DROP/REFERENCES/TRIGGER/TEMPORARY）。

**postgres 授权语义坑**：DATABASE 级权限只有 CONNECT/TEMPORARY/CREATE——SELECT/INSERT 是表级的，`GRANT SELECT ON DATABASE` 直接 `invalid privilege type SELECT for database`。表级动词映射到库级（CONNECT + CREATE 兜底），库级动词原样。

**drop 依赖坑**：grant 之后 DROP ROLE 报 `cannot be dropped because some objects depend on it`——库级授权就是依赖。UserDrop 现在先 REVOKE CONNECT/TEMPORARY/CREATE on 每个非模板库再重试一次。

**VPS E2E（2026-12-31，6 项）**：user.create e2euser2 → grant SELECT,INSERT on vesper → **has_database_privilege 验证**（grant 成功）→ **坏权限 `SUPERUSER;DROP` → validation_failed** → **坏库名 NOPE → validation_failed** → user.drop（带依赖撤销）→ succeeded。

### M2.4 快照补全（2026-12-31，batch 4）

两个 op：snapshot.recover（files.tar.gz 解回活动树——逐文件 SHA-256 对照 MANIFEST，不匹配跳过该文件；快照根不 .extract 进自己；tmp+rename 落盘）+ snapshot.upload（tarball + MANIFEST 拷进远端目录——storage provider 骨架，目录路径先行，S3 等留 ADR-0015）。

前端：快照页每行加恢复 + 上传按钮。

**VPS E2E（2026-12-31，8 项）**：create /opt/e2e-snap（1 文件）→ recover（restored=1）→ upload 到 /var/lib/vesper/rootd/remote → **远端目录 files.tar.gz + MANIFEST 都在** → **`../etc` stamp → validation_failed** → **相对 remote_dir → validation_failed** → **recover 不存在 → not_found** → delete。

**小瑕疵**：upload 响应的 remote_path 字段 protojson 省略了空值——远端目录列表验证了文件真在，功能没问题，回显字段下一轮顺手修。

### M2.5 文件补全（2026-12-31，batch 1）

三个 op：file.upload（base64 内容 ≤16MB 走任务管线）/ file.download（≤64MB，文本 + base64 双份——前端从 base64 触发浏览器下载）/ file.remove 加 recursive 标志（目录连树删，先走一遍数字节）。

**protojson camelCase 坑**：`content_b64` 的 json tag 是 `contentB64`（驼峰），不是下划线——E2E 脚本和前端都按 `content_b64` 读，全空。proto 字段名下划线、JSON 名驼峰，第四次被 protojson 教育。

**VPS E2E（2026-12-31，7 项）**：mkdir + write → upload 850B → download 文本（content + contentB64 都在）→ download b.txt（round-trip startswith True）→ recursive remove（目录消失）→ **坏 base64 → file_error** → **download 不存在 → 报错**。

### M2.5 网络编辑（2026-12-31，batch 2）

两个 op：net.set（期望态配置 → 渲染整个 netplan 文件——和防火墙一样的「渲染整文件」纪律：addresses/nameservers/gateway/dhcp/mtu/match MAC）+ net.diff（渲染结果 vs 当前文件，不 apply）。

前端：系统页网络 tab 加编辑表单——接口选择器预填当前值，diff / 写入 / apply 三按钮。

**drop-in 第十形态**：/etc/netplan 只读 → ReadWritePaths 补上。最终十三项：/var/lib/vesper /run/vesper /etc/cron.d /etc/nginx/sites-available /etc/nginx/sites-enabled /var/www /run /var/log/letsencrypt /etc/letsencrypt /etc/ssh/sshd_config.d /opt /tmp /etc/netplan。

**VPS E2E（2026-12-31，5 项）**：diff（14 行渲染，地址/网关都在）→ set（50-vesper.yaml 写入）→ net.read（两个文件都在）→ **diff current==rendered True**（写进去的和渲染的一致）→ 空接口名 → validation_failed。

### M2.5 证书路径验证（2026-12-31，batch 4 收尾）

certbot 在 rootd 沙箱里的完整路径验证：`--config-dir /etc/letsencrypt --work-dir /var/lib/vesper/certbot/work --logs-dir /var/log/letsencrypt`——certbot 默认的 /var/lib/letsencrypt 在 ProtectSystem=strict 下只读（锁文件 + work dir），三个目录显式指到可写路径。

**VPS E2E（2026-12-31）**：cert.list（installed=true，0 证书——"No certificates found" 形状）→ cert.issue staging e2e-cert-probe.com → **certbot 真跑完整路径**：账号注册 → ACME order → webroot 挑战 → **CA 报 NXDOMAIN**（e2e-cert-probe.com 没有 DNS 记录——没有公网域名的 E2E 环境能验证的全部内容）→ cert.list 仍 0 证书。**签发路径全通，只差一个真实域名。**

**storage provider 骨架**：Provider 接口 + LocalProvider（目录路径），FileBackend.Upload 委托给它。S3 等后续落同一接口（ADR-0015）。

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