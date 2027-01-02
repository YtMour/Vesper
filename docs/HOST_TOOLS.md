# Vesper 主机工具参考（Host Tools）

M2.3–M2.7 五轮迭代的主机面权威参考：**126 个 typed op、15 个族、11 对 RBAC、10 个中文页面**。
每批的交付叙事在 [PHASE2_IMPLEMENTATION_PLAN.md](PHASE2_IMPLEMENTATION_PLAN.md) 的状态块里；
这份文档是**查得到东西**的那份——op 目录、权限矩阵、沙箱契约、E2E 证据、坑账。

链纪律（每个 op 都一样）：

```
proto → scripts/gen-proto.sh → api/gen
      → 引擎包（纯函数 + Backend 接口）
      → rootd register_*.go（RootSpecs，路径先过 ValidatePath）
      → agent opregistry（decl，privilege root，写类带锁）
      → central taskengine（Name/Risk/Privilege/RequestProto/ResultProto）
      → REST（runScopedOp 任务包装）
      → RBAC（read/admin 一对）
      → 前端页（hooks + 中文界面）
```

## 1. 族表

| 族 | op 数 | 权限对 | REST 前缀 | 页面 | 引擎包 |
|---|---|---|---|---|---|
| docker | 23 | docker:read / docker:admin（+privileged） | /servers/:id/docker* | Docker | dockerops |
| compose | 9 | compose:read / compose:admin | /servers/:id/compose* | Docker（tab） | composeops |
| file | 13 | file:read / file:admin | /servers/:id/files* | 文件 | fileops |
| db | 10 | database:read / database:admin | /servers/:id/databases* | 数据库 | dbops |
| site | 9 | site:read / site:admin | /servers/:id/sites* | 站点 | siteops |
| cronjob | 7 | cronjob:read / cronjob:admin | /servers/:id/cronjobs* | 计划任务 | cronjobops |
| snapshot | 6 | snapshot:read / snapshot:admin | /servers/:id/snapshots* | 快照 | snapshotops |
| firewall | 6 | firewall:read / firewall:admin | /servers/:id/firewall* | 防火墙 | firewallops |
| process + unit | 6 | process:read / process:admin | /servers/:id/process* /units* | 进程 | procops |
| sysinfo | 5 | system:read / system:admin | /servers/:id/sysinfo* | 系统 | sysinfoops |
| net | 4 | system:read / system:admin（共享） | /servers/:id/net* | 系统（tab） | netops |
| nginx | 4 | site:read / site:admin（共享） | /servers/:id/nginx* | 站点 | nginxops |
| sshd | 4 | security:read / security:admin | /servers/:id/security/sshd* | 安全 | secops |
| cert | 2 | security:read / security:admin（共享） | /servers/:id/security/certs* | 安全 | secops |
| fail2ban | 3 | security:read / security:admin（共享） | /servers/:id/security/fail2ban* | 安全 | secops |
| host | 2 | system:read / system:admin（共享） | /servers/:id/host* | 系统（tab） | hostops |
| apt | 2 | system:read / system:admin（共享） | /servers/:id/host/apt* | 系统（tab） | hostops |

## 2. op 目录（111 个）

**docker（25）**：container.create/inspect/list/logs/remove/restart/start/stop/stats · image.inspect/list/pull/remove/tag/dangling/prune · info · network.create/inspect/list/remove · volume.create/inspect/list/remove

**compose（9）**：file.validate · file.write · project.down/list/logs/pull/restart/status/up

**file（17）**：list · stat · read · write · mkdir · remove（recursive 标志）· move · copy（M2.10，文件/目录树，目标须不存在）· chmod · chown · compress · decompress · upload（≤16MB base64）· download（≤64MB，文本+base64）· recycle · recycle.list · recycle.purge

**db（10+history）**：list · databases · users · create · drop · dump（pg/mysqldump/redis RDB）· query（SQL console，历史落库 central）· user.create · user.drop · user.grant

**site（12）**：create · read · update · remove（进回收站）· recycle.list · recycle.purge · ssl · ssl.off · logs · proxy · domains · certbot

**cronjob（7）**：list · create · update · toggle · remove · run · logs

**snapshot（8）**：create · list · delete · manifest · recover · upload（storage provider）· s3.check

**firewall（6）**：status · rules.list · rules.add · rules.remove · apply · reset

**process + unit（6）**：process.list/ports/info/kill · unit.list/action

**sysinfo（5）**：overview · disks · network · journal · clean

**net（4）**：read · set · diff · apply

**nginx（5）**：status · vhosts · action · logs · logrotate

**sshd（4）**：config · validate · action · set

**cert（2）**：list · issue

**fail2ban（3）**：status · action · install
**host（2）**：info · set
**apt（2）**：sources · source.write

## 3. RBAC 矩阵

11 对权限，四个内置角色：

| 权限对 | owner | admin | operator | viewer |
|---|---|---|---|---|
| servers / agents / tasks / enroll / audit / metrics / events | ✓ | ✓ | ✓（除 users/roles） | read |
| docker:read+admin+privileged | ✓ | ✓（无 privileged） | ✓ | read |
| compose:read+admin | ✓ | ✓ | ✓ | read |
| firewall / cronjob / file / process / snapshot / system / database / security / site（read+admin） | ✓ | ✓ | ✓ | **read only** |

viewer 的规则：主机面全部可读（看机器不算危险），写要 admin 对。
`system:read/admin` 被 sysinfo 和 net 共享；`site:read/admin` 被 site 和 nginx 共享；
`security:read/admin` 被 sshd、cert、fail2ban 共享。

## 4. rootd 沙箱契约

unit：`ProtectSystem=strict` + `PrivateTmp=true` + `ReadWritePaths`（unit 原值
`/var/lib/vesper /run/vesper /etc/cron.d`）。M2.3 起用 systemd drop-in 扩到十三项：

```
/etc/systemd/system/vesper-rootd.service.d/override.conf
ReadWritePaths=/var/lib/vesper /run/vesper /etc/cron.d \
  /etc/nginx/sites-available /etc/nginx/sites-enabled /var/www /run \
  /var/log/letsencrypt /etc/letsencrypt /etc/ssh/sshd_config.d \
  /opt /tmp /etc/netplan /etc/apt /var/cache/apt /var/lib /var/log/apt \
  /etc/fail2ban /var/log/fail2ban /usr /etc /var/backups /var/log
```

apt-get install 装在沙箱里撞了九层只读（cache → dpkg db → log → stamp →
/usr → /etc/default → /etc/init.d → dpkg.log → logrotate.d → /etc/monit →
/var/lib/fail2ban），逐目录枚举枚举不完——最终 /etc /var/lib /var/log /usr
整棵进。rootd 是 root 特权进程，沙箱的意义在 UDS peer 校验 + typed op
白名单 + 审计，不在文件系统 jail。

**drop-in 纪律**：ReadWritePaths 里的目录**必须先存在**，否则 rootd 起不来
（`226/NAMESPACE`，重启循环）。新 op 要写新目录 → 先 mkdir 再改 drop-in 再 daemon-reload。

沙箱三个反复踩的形态：

1. **PrivateTmp**：rootd 眼里的 /tmp 是私有的——rootd 侧 E2E 别用 /tmp，用 /opt 或 /var/lib。
2. **nginx -t 要写文件**：pid（/run/nginx.pid）+ error_log + access_log 全在只读路径。
   解法：`testConf()` 把主配置拷到 /run/vesper/nginx-test.conf，pid 指令改写、
   所有 /var/log/nginx/ 换成 /run/vesper/，`nginx -t -c` 指过去。
3. **certbot 三目录**：--config-dir /etc/letsencrypt、--work-dir
   /var/lib/vesper/certbot/work、--logs-dir /var/log/letsencrypt——默认
   /var/lib/letsencrypt 的锁文件在只读路径上。

ufw 探测不放宽沙箱：文件信号（/etc/ufw/ufw.conf ENABLED + ruleset 链名），
因为 `ufw status` 要写 /run/ufw.lock。

## 5. E2E 证据（16 脚本，VPS 30081）

| 脚本 | 覆盖 | 最近一轮 |
|---|---|---|
| e2e-sysinfo | overview/disks/network/journal/clean + guard | 6 ok |
| e2e-db | db.list/databases/users/create/dump/drop + guard | 7 ok |
| e2e-db2 | query/user.create/drop + 注入/系统用户 guard | 6 ok |
| e2e-sec | sshd config/validate/action + fail2ban + 注入 guard | 全断言 |
| e2e-nginx | status/vhosts/action + fixture vhost + guard | 全断言 |
| e2e-site | create/read/update/remove + 9 项 | 5 ok |
| e2e-net | net.read/apply + guard | 2 ok |
| e2e-cert | cert.list + issue 坏域名 guard | 1+1 预期 |
| e2e-sshset | sshd.set + 注入 guard + 移除 | 3 ok |
| e2e-file2 | chown/compress/decompress + 坏用户 guard | 9 ok |
| e2e-site3 | nginx.logs + 回收站 9 项 | 7 ok |
| e2e-grant | user.grant + has_database_privilege 验证 | 4 ok |
| e2e-snap2 | recover/upload + stamp/dir guard | 5 ok |
| e2e-file3 | upload/download/recursive + 坏 base64 | 7 ok |
| e2e-net2 | net.set/diff + 空名 guard | 4 ok |
| e2e-cert2 | certbot 沙箱路径 + staging 全链 | 2+1 预期 |
| e2e-file5 | file.copy 全链 + exists/validation/not_found 三守卫 | 10 ok |
| e2e-terminal | 终端全链：租约→WS→pty→echo→replay denied→审计（M2.11） | 全断言 |

traceback 零。guard/validation 断言（status=failed 的）都是**预期失败**。

## 6. 坑账（按出现序）

1. **protojson 省略零值**（五次）：int64 0、float 0、bool false 直接从 JSON 消失——前端 `.get` 带默认，脚本同理。
2. **protojson camelCase**（四次）：`content_b64` 的 json tag 是 `contentB64`——proto 字段名下划线、JSON 名驼峰。
3. **gin 路由同名参数**：`:id` 两次 → `c.Param("id")` 取第一个；改 `:ruleId`。
4. **nil 参数**：`json.Marshal(nil)` → `null` 被 protojson 拒——发 `{}`。
5. **rootd ReadWritePaths**（十一次）：cron.d → ufw.lock → nginx sites → /var/www → /run → letsencrypt ×2 → sshd_config.d → /opt /tmp → /etc/netplan。目录必须先存在。
6. **PrivateTmp**：rootd 侧 E2E 别用 /tmp。
7. **systemctl JSON 两代**：255 顶层数组，老版本 `{"units":[...]}`——双吃。
8. **ss 列数**：State 列 7 列形状，Local 在 f[3] 或 f[4]。
9. **ParseStat 括号 comm**：进程名带括号要找回最后一个 `)`。
10. **df -kP 是 6 列**：fs/blocks/used/avail/capacity/mount，挂载点可含空格。
11. **iproute2 JSON**：`operstate`（不是 oper_state），MAC 在顶层 `address` + `link_type`。
12. **nginx -t 沙箱三层**：pid O_CREAT → `-g` 撞 duplicate → error_log/access_log。testConf 拷贝路线。
13. **postgres 授权语义**：DATABASE 级只有 CONNECT/TEMPORARY/CREATE；表级动词映射到库级。
14. **DROP ROLE 依赖**：库级授权就是依赖——先 REVOKE 再重试。
15. **bash 双引号吃 $**：hash 里的 `$argon2id$...` 被当变量展开——SFTP 写 .sql 文件再 `psql -f`。
16. **wiring 静默 no-op**（三次）：replace 锚点拼写漂移（Fail2ban 大小写）——锚点没匹配也不报错。**wiring replace 完必须 grep 验证**。
17. **Go 测试反引号**：raw string 里的 fail2ban 树形 `|-` 反引号提前关串——双引号串 + \n。
18. **Windows 测试工件**：path.Dir 反斜杠、chmod perm、filepath.Join 期望值、key perm——`runtime.GOOS != "windows"` 守卫或 ToSlash。
19. **git 提交身份**：`-c user.name` 覆盖仓库 local config——64 个提交写成 YtMour。重建身份修回 YtMuxiao。**提交不带 `-c`，用仓库 config**。
20. **Co-Authored-By trailer**：规则在 M2.1.2 时代定的，72 个提交丢了——commit-tree 重建补上。**每个新提交带 trailer**。
21. **前端写侧 URL 少一段**（M2.10）：useFilePost 拼 `/servers/:id/<op>`，`/files` 段丢了——文件页全部变更操作自 M2.3 起 404，REST 级 E2E 测不到这层（脚本直接打 REST），浏览器级 smoke 一次现形。**写侧 op 落地配一个浏览器级断言**。
22. **invalidateQueries 前缀不中**（M2.10）：键 `["cronjob","list",sid]`，失效写 `["cronjob",sid]`——第二元不同，前缀匹配永远空转，建完任务列表不动。21 对键审计只断这一对。**失效键抄查询键的前缀，别凭记忆写**。
23. **空列表 .map**（M2.10，零值省略第八、九次）：fail2ban jail `bannedIps` 空时整个字段消失，`j.bannedIps.map` 直接炸——banned=0 恰是最常见形状。**列表字段渲染一律 `?? []`**。
24. **部署 tar 到未落盘的 dist**（M2.12）：MSYS 写回延迟——vite 报完 ✓ built，deploy-web 的 os.walk 看到的 index.html 还是上一版的，"部署成功"服务着旧 bundle。**deploy-web.py 部署后比对本地/远端 entry hash，不一致 exit 2**。同族：登录重定向后的第一个按键会撞 app mount（smoke 加 settle）。
25. **crypto.randomUUID 要 secure context**（M2.13）：HTTP + 裸 IP 的部署里它是 undefined——所有走任务路由的幂等键（sys.info/派发/docker action）在前端就抛 TypeError，总览系统信息卡是可见死因。**getRandomValues 兜底手拼 v4**（lib/uuid.ts）。同族：nginx -t 两行 "configuration file"，尾行没有 " syntax" 可切，整句成了 ConfigPath——解析只认带 " syntax" 的行。
26. **坑账 #16 咬自己**（M2.13）：24/25 两条的 wiring replace 锚文本凭记忆写（"第八九次" vs 文件里的 "第八、九次"），不匹配不报错，连打两次 "ok" 提交了两轮空文档。**坑账追加一律用文件实文锚定 + grep 验证**——就是 #16 原文自己说的。

## 7. M2.6+ 欠账

| 项 | 说明 | 前置 |
|---|---|---|
| S3 storage provider | Provider 接口已就位（LocalProvider 先行），S3Compatible 落同一接口 | ADR-0015 |
| certbot 真签发 | 路径全通（staging + webroot + 三目录），差一个公网 DNS 域名 | 域名 |
| vhost 日志切割 | per-vhost access_log 已有读取；logrotate 配置生成未做 | — |
| 文件流式传输 | >16MB 走终端通道（pty lane），现在 upload ≤16MB base64 | ADR-0005 |
| 跨设备目录 move | EXDEV copy+remove 已做文件级，目录级留 | — |
| 快照 rollback | recover 是 best-effort 覆盖；真 rollback 要 ADR-0015 的存储侧 | ADR-0015 |
| SQL console 历史持久化 | 现在前端内存 50 条；落库要 central 侧表 | — |
| 站点 SSL 自动化 | site.ssl 手填证书路径；certbot 签发 → 自动填路径的闭环 | 域名 |

## 8. 部署与运维

- **二进制**：.ops/deploy-m22.py（SFTP 三件 → /usr/local/bin → restart rootd→agent→central）+ .ops/deploy-web.py（dist → nginx）。
- **交叉编译**：`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w"`。
- **drop-in**：`/etc/systemd/system/vesper-rootd.service.d/override.conf`（§4）。
- **E2E 跑法**：脚本在 .ops/tmp/e2e-*.py，`run-e2e-remote.py <脚本>` paramiko 推上去跑。
- **登录**：30081，admin / YMadmin159（central.env 的 VESPER_ADMIN_PASSWORD 同步）。
- **git 提交**：Conventional Commits + `Co-Authored-By: 沐星 <92254553+YtMour@users.noreply.github.com>` trailer，作者用仓库 local config（YtMuxiao），**不带 `-c`**。