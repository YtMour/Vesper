# Vesper — Linux 单机部署指南（Phase 1）

> 目标环境：Ubuntu 24.04.5 LTS（验收机 147.125.241.159，1C/1.9G，systemd 255，docker 29.1.3）。
> 拓扑：**Central**（Docker Compose：central + postgres:16-alpine）+ **Agent**（低权限 systemd 服务）+ **rootd**（root Helper，UDS gRPC lane）。
> 证据来源：Phase B 真实部署（`.ops/evidence/phaseB.md`）+ `deploy/` 资产。所有命令均在真实 Ubuntu 24.04 上执行过。

---

## 1. 拓扑与端口

```
┌─────────────────────────── Ubuntu 24.04 ───────────────────────────┐
│  ┌─ Docker ──────────────────────┐      ┌─ systemd ──────────────┐ │
│  │ vesper-central-1  :8080 :8443 │◄────►│ vesper-agent (uid 997) │ │
│  │ vesper-postgres-1 :5432(vol)  │ gRPC │   └─ UDS ─► rootd(root)│ │
│  └────────────────────────────────┘ mTLS │ /run/vesper/root.sock  │ │
└────────────────────────────────────────────────────────────────────┘
```

- Agent **主动外连** Central :8443（gRPC 双向流 + mTLS，ADR-0001/0002）。
- Agent ↔ rootd 走 `/run/vesper/root.sock`（UDS gRPC + SO_PEERCRED，ADR-0011）。
- 浏览器访问 :8080（REST + SSE + SPA）。

### 1.1 验收机现网端口（2026-12-29 迁移后）

面板端口迁到 3w 段，避开宝塔类共存场景的 80xx 惯例端口：

| 面 | 旧 | 现 | 监听 |
|---|---|---|---|
| Web（浏览器入口） | 8081 | **30081** | vesper-web 容器（nginx:alpine，host network） |
| HTTPS | 443 | 443 | 同上（TLS 入口不变） |
| Central REST | 127.0.0.1:8080 | **127.0.0.1:30080** | vesper-central（仅回环，nginx 反代） |
| gRPC 控制平面 | :8443 | **:38443** | vesper-central（ufw 对公网开） |

ufw 面：22 / 443 / 30081 / 38443。

> **坑（迁移时实测）**：agent 的拨号地址 **SQLite meta 表压过 env**——`cmd/vesper-agent/main.go` serve 分支先读 `cfg.CentralAddr`（env `VESPER_AGENT_CENTRAL_ADDR`），再被 `meta.central_addr`（enroll 时写入）覆盖。改端口只改 agent.env 没用，必须同步 `UPDATE meta SET value=... WHERE key='central_addr'`（`/var/lib/vesper/vesper.db`）。
>
> 同理 vesper-web 的 nginx conf 是 **ro bind mount**（`/opt/vesper/web-nginx.conf`）：改端口要改**宿主侧**文件再 `docker restart vesper-web`——容器内 `sed -i` 写的是换 inode 的临时文件，bind mount 钉着旧 inode，白改。

## 2. 目录与权限约定

| 路径 | Owner:Group | Mode | 说明 |
|---|---|---|---|
| `/etc/vesper/` | root:root | 0755 | env 文件目录（agent.env / rootd.env） |
| `/etc/vesper/agent.env` | root:vesper-agent | **0640** | `VESPER_AGENT_*`（installer chmod 0640 + chown） |
| `/etc/vesper/rootd.env` | root:root | **0600** | `VESPER_ROOTD_*`（含 ALLOWED_UIDS） |
| `/usr/local/bin/vesper-agent` | root:root | 0755 | 低权限主进程（`root-serve` 子命令同体 Helper，D11） |
| `/usr/local/bin/vesper-rootd` | root:root | 0755 | root Helper 独立入口（`cmd/vesper-rootd`） |
| `/run/vesper/` | root:vesper-agent | 0750 | UDS 目录（tmpfiles.d 开机重建） |
| `/run/vesper/root.sock` | root:vesper-agent | **0660** | rootd 创建后由 unit ExecStartPost chgrp/chmod |
| `/var/lib/vesper/` | vesper-agent:vesper-agent | 0750 | agent 数据根（SQLite、journal、certs） |
| `/var/lib/vesper/rootd/audit/` | **root:vesper-agent** | **2750** | rootd 审计 gen 文件目录（rootd 是 root 进程，single-writer；setgid 让 tailer 组可读） |
| `…/rootd/audit/.reserve/` | root:vesper-agent | **0700** | ADR-0011 物理预留（events.jsonl 0600） |
| `/var/lib/vesper/rootd/audit/canary-marks.jsonl` | root:vesper-agent | 0640 | canary.mark 写标记 |
| `./data/central/`（宿主，bind mount） | uid 100 | — | central 容器数据（PKI 等）；**注意卷权限坑 §7.3** |

用户/组（验收机实测）：`vesper-agent` uid=997 gid=988；root 0:0；nobody 65534（C2 非法 peer 测试用）。

## 3. 二进制构建

### 3.1 Windows/MSYS 交叉编译（验收用路径）

```bash
cd /d/Github/Vesper/backend/agent
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o .ops/bin/vesper-agent ./cmd/vesper-agent
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o .ops/bin/vesper-rootd  ./cmd/vesper-rootd
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o .ops/bin/peerprobe     ./cmd/peerprobe
```

MSYS 坑：env var 不被路径转换（`GOOS=linux` 原样传递）；`vps.py put` 的远端路径会被 MSYS 重写成 Windows 路径——用 `.ops/vpsx.sh` 重试包装或 python 驱动上传。

### 3.2 Linux 原生

```bash
go build ./cmd/vesper-agent ./cmd/vesper-rootd ./cmd/peerprobe
```

## 4. Central 部署（Docker Compose）

```bash
# 仓库根（或 VPS 上的副本）
docker compose -f deploy/docker/docker-compose.yml up -d
# 验收机实际形态：central 镜像 docker load 预载（vesper-central:phase1），
# 数据 bind mount ./data/central（uid 100）替代 named volume（§7.3）
```

关键 env（compose 已内置）：

| 变量 | 值 | 说明 |
|---|---|---|
| `VESPER_PG_DSN` | `postgres://vesper:…@postgres:5432/vesper?sslmode=disable` | 走 compose 服务名 |
| `VESPER_PKI_DIR` | `/var/lib/vesper/pki` | CA + 签发证书 |
| `VESPER_REST_ADDR` | `:8080` | REST/SSE/SPA |
| `VESPER_GRPC_ADDR` | `:8443` | agent enrollment + 控制平面 |
| `VESPER_ADMIN_NAME/PASSWORD` | `admin/admin` | **首启种子，生产改** |

首启行为：GORM migrate 建表 → 种子 4 内置角色（owner/admin/operator/viewer）+ bootstrap admin → `GET /healthz` 200。

验证：

```bash
curl -s http://127.0.0.1:8080/healthz                      # {"status":"ok",...}
docker compose logs central | grep -i "migrate\|seed"       # 迁移 + 种子日志
docker exec vesper-postgres-1 psql -U vesper -d vesper -c "\dt" | head
```

## 5. Agent 侧部署

### 5.1 一键安装器

```bash
# Central 侧先铸 enrollment token：
#   POST /api/v1/enrollments {"server_hint":"web-01","max_uses":1}
# 目标机（root）：
./install-agent.sh --central 147.125.241.159:8443 --token <TOKEN> --name web-01
```

安装器做的事（顺序）：
1. **CRLF guard**：脚本与 unit 文件含 `\r` 即报错退出（MSYS 上传的头号坑）。
2. 建组/用户：`groupadd vesper-agent`、`useradd -r -g vesper-agent -d /var/lib/vesper vesper-agent`。
3. 二进制落 `/usr/local/bin/`（vesper-rootd 是 vesper-agent 的别名副本——同一二进制双进程，D11）。
4. unit ×2 落 `/etc/systemd/system/` + `daemon-reload` + `enable`。
5. env 文件写 `/etc/vesper/{agent,rootd}.env`。
6. `/run/vesper` 建目录 + `/etc/tmpfiles.d/vesper.conf`（开机重建，§6.2）。
7. enrollment：agent 起 → CSR → central 签发 → 证书落 `/var/lib/vesper/agent/certs/` → mTLS 连接。

### 5.2 env 文件

`/etc/vesper/agent.env`（照抄 installer heredoc，7 个变量；DATA_DIR 写错会复现「enroll 落错目录」坑）：

```bash
VESPER_AGENT_DATA_DIR=/var/lib/vesper
VESPER_AGENT_CENTRAL_ADDR=147.125.241.159:8443
VESPER_AGENT_ROOTD_SOCK=/run/vesper/root.sock
VESPER_AGENT_ROOTD_AUDIT_DIR=/var/lib/vesper/rootd/audit
VESPER_AGENT_HEARTBEAT_INTERVAL=15s
VESPER_AGENT_METRICS_INTERVAL=15s
VESPER_AGENT_METRICS_BATCH_INTERVAL=30s
```

`/etc/vesper/rootd.env`：

```bash
VESPER_ROOTD_SOCK=/run/vesper/root.sock
VESPER_ROOTD_AUDIT_DIR=/var/lib/vesper/rootd/audit
VESPER_ROOTD_ALLOWED_UIDS=0:0,997:988     # root + agent uid:gid（SO_PEERCRED 白名单）
# VESPER_ROOTD_ADMISSION_QUOTA=536870912  # 可选，默认 512MB
# VESPER_ROOTD_ALLOW_NONROOT=1            # CI/e2e 逃生舱（uid 1001 等）
```

> ALLOWED_UIDS 的 gid 部分就是 vesper-agent 的 gid——换机器部署时 `id vesper-agent` 复核后改这里，否则 agent 全被 peer_denied。**注意**：ALLOWED_UIDS 留空 = **any**（standalone 入口语义），installer 显式写白名单；ADMISSION_QUOTA 在 standalone 入口与 root-serve 都读（ef8bfb3 起 standalone 也读）。

## 6. systemd unit 详解

### 6.1 vesper-rootd.service（关键指令）

| 指令 | 为什么 |
|---|---|
| `User=root` | Helper lane 本体（rootd 就是 root 进程） |
| `EnvironmentFile=/etc/vesper/rootd.env` | socket/audit/白名单集中管理 |
| `Restart=always` + `RestartSec=3` | E2 崩溃恢复：kill -9 后 3s 拉起，新 socket 替换 stale |
| `ProtectSystem=strict` + `ReadWritePaths=/var/lib/vesper /run/vesper` | 只放开两条写路径 |
| **无 `RuntimeDirectory=`** | **坑**：systemd 在 active 转换时（ExecStartPost 之后）重刷 runtime dir 为 root:root，**抹掉 chown**。改用 tmpfiles.d 开机重建 + rootd 自己 MkdirAll（no-op）+ ExecStartPost chown |
| `ExecStartPost` chgrp/chmod 循环 | rootd 先建 socket（root:root 0660——run.go chmod mode 不碰 group），unit 等最多 6s 再 `chgrp vesper-agent` + `chmod 0660` |
| **无空 CapabilityBoundingSet** | **坑**：`/var/lib/vesper` 是 vesper-agent 0750，socket handoff 要 chgrp——空 bounding set 会丢掉 CAP_DAC_OVERRIDE/CAP_CHOWN 导致 unit 起不来（agent unit 才有空 set） |

### 6.2 vesper-agent.service

| 指令 | 为什么 |
|---|---|
| `User=vesper-agent` + `CapabilityBoundingSet=` | 低权限主进程，零 capability |
| `Wants=vesper-rootd.service`（非 Requires） | rootd 缺席时 agent **优雅降级**：helper client lazy dial，任务级 `rootdclient: invoke …: Unavailable` 收敛 failed（`helper_unavailable` reject + `helper_healthy=false` 心跳是代码机制——VPS 窗口内未观察到字面翻转，phaseB open issue #1） |
| `ReadWritePaths=/var/lib/vesper` | 数据根唯一写路径 |
| `After=vesper-rootd.service` | 启动顺序（socket 先于 agent 不强制，agent 有重连） |

### 6.3 tmpfiles.d

```
# /etc/tmpfiles.d/vesper.conf
d /run/vesper 0750 root vesper-agent -
```

开机重建 `/run/vesper`（root:vesper-agent 0750），rootd 起来建 socket，unit ExecStartPost 交给 vesper-agent 组。

## 7. 已知坑（全部真实踩过）

### 7.1 socket 权限三层结构
- 目录 `/run/vesper` 0750 root:vesper-agent —— 进得去
- socket 0660 root:vesper-agent —— 连得上
- **文件层**：audit dir 0750 vesper-agent —— nobody（65534）连目录都进不去，**EACCES 在 connect 之前**（C2 实测：nobody 直连 = 文件层拒绝，无 audit 记录；经 755 临时目录 + 666 socket 才打到 SO_PEERCRED 层 → `peer_denied`）

### 7.2 setgid 泄漏进 .reserve
audit dir 若带 setgid（2750），MkdirAll 创建的 `.reserve/` 继承 setgid → `drwx--S---`。**修**：NewReserveWriter 在 MkdirAll 后无条件 `os.Chmod(dir, 0o700)`（b85b4dc）+ 测试种 2750 父目录。

### 7.3 Docker 卷 root:root vs uid 100
central 容器内 uid=100（vesper:vesper，Dockerfile `USER vesper`），named volume 首挂是 root:root 0755 → central 写不进 PKI → crash-loop。**修**：bind mount `./data/central`（宿主 `chown 100:101`——容器内 vesper 的 uid:gid）+ Dockerfile chown。

### 7.4 MSYS 三连
- CRLF：unit/sh/env 文件 `\r` → systemd/bash 解析炸。安装器有 guard；上传后 `tr -d '\r'` 或 git `core.autocrlf=input`。
- 路径转换：`vps.py put` 远端路径被 MSYS 改写 → `.ops/vpsx.sh` 包装。
- 权限位：MSYS `ls -l` 报 0777 是假象，以 VPS 侧 stat 为准。

### 7.5 stale socket
rootd kill -9 后 socket 文件残留（inode 未释放前）。新进程 ListenUnix 前 unlink 重建；E2 实测 3s 内恢复。

## 8. Enrollment 与证书生命周期

```
Central: POST /api/v1/enrollments {server_hint, max_uses:1} → token
Agent:   install → CSR (SAN=vesper://agent/<id>) → gRPC :8443 Enroll
Central: 验 token → 签 leaf（90d，pki.LeafValidity）→ 证书 + agent 行落库
Agent:   证书落 data dir → mTLS 双向认证 → 控制平面流
```

- **重连身份**：同证书同 agent_id，reconnect 替换旧流（新替旧）。
- **重 enroll**：旧 cert → `superseded`，新 cert `issued`。**注意**：supersede 不 evict 活流（旧连接直到断才失效——follow-up marker）。
- **撤销**（726dd41 起有 REST；**认证是 session cookie + CSRF，REST 无 Bearer**——authsvc/middleware.go 只认 `vesper_session` cookie）：

```bash
# 1. login 拿 session cookie + CSRF token
curl -s -c /tmp/vesper-cookie -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -d '{"email":"admin@vesper.local","password":"<admin-pw>"}'
CSRF=<login 响应 JSON 的 csrfToken 字段>
# 2. 撤销（cookie + X-CSRF-Token）
curl -s -b /tmp/vesper-cookie -H "X-CSRF-Token: $CSRF" \
  -X POST http://127.0.0.1:8080/api/v1/agents/<agent-id>/revoke-cert \
  -d '{"reason":"compromised"}'
# WHERE status IN (issued|rotated|superseded) —— superseded 的 current cert
# 也能撤（Phase C 的 UPDATE 0 教训）
# 下次 hello → cert_revoked ack → agent 进 backoff
```

- **吊销/过期**：leaf 90d；过期 renewal 走 `RenewAfterSeconds` 提示（P1 无自动续期——follow-up）。

## 9. 验证清单（部署后逐项打勾）

```bash
# 1. central 健康
curl -s http://127.0.0.1:8080/healthz | jq .status                    # "ok"
# 2. agent 连上（session cookie + CSRF，REST 无 Bearer）
curl -s -b /tmp/vesper-cookie http://127.0.0.1:8080/api/v1/agents | jq '.items[0].last_heartbeat_at'
# 3. rootd socket 权限
stat -c '%A %U:%G %n' /run/vesper /run/vesper/root.sock               # drwxr-x--- root:vesper-agent / srw-rw---- root:vesper-agent
# 4. SO_PEERCRED 白名单
./peerprobe -op canary.whoami                                          # exit 0（root 身份）
sudo -u vesper-agent ./peerprobe -op canary.whoami                     # exit 0（997:988）
sudo -u nobody ./peerprobe -op canary.whoami                           # EACCES（文件层）
# 5. 物理预留（F1）
stat -c %s /var/lib/vesper/rootd/audit/.reserve/events.jsonl     # 1048576
stat -c '%A' /var/lib/vesper/rootd/audit/.reserve                # drwx------
# 6. 全链任务（D）
curl -X POST .../api/v1/tasks -d '{"scope_server_id":"...","op":"canary.mark","params":{"note":"deploy-check"},"correlation_id":"deploy-check"}'
#    → rootd audit intent/result 对 + mark 文件 +1 行 + session_id=deploy-check
```

## 10. 升级与卸载

**升级**（二进制替换）：
```bash
systemctl stop vesper-agent vesper-rootd
install -m 0755 vesper-agent /usr/local/bin/vesper-agent
install -m 0755 vesper-rootd /usr/local/bin/vesper-rootd
systemctl start vesper-rootd vesper-agent
# central 升级：docker build/load 新镜像 → docker compose up -d central
```

**卸载**：
```bash
systemctl disable --now vesper-agent vesper-rootd
rm /etc/systemd/system/vesper-{agent,rootd}.service
rm /usr/local/bin/vesper-{agent,rootd}
rm -r /etc/vesper /var/lib/vesper /run/vesper /etc/tmpfiles.d/vesper.conf
userdel vesper-agent && groupdel vesper-agent
# central：docker compose down（保留卷 = 数据；-v = 连卷）
```

## 11. 验收机实测快照（2026-12-22/23）

| 项 | 实测值 |
|---|---|
| OS | Ubuntu 24.04.5 LTS，kernel 6.8 |
| 硬件 | 1 vCPU / 1.9G RAM |
| docker | 29.1.3，compose v2 |
| systemd | 255 |
| agent RSS 基线 | 24.4 MB（idle） |
| central 容器 | vesper-central-1（bind mount ./data/central） |
| postgres | vesper-postgres-1（pgdata volume） |
| agent uid:gid | 997:988 |
| 白名单 | `0:0,997:988`（/etc/vesper/rootd.env） |