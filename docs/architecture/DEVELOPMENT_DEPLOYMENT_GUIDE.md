# Vesper 部署指南（M2.1.1）

单机 / 多机部署参考：安装器、systemd 单元、端口方案、权限模型、幂等与升级。
验收实例：Godlike.Host VPS（Ubuntu 24.04.5，Docker 29.1.3，PG16），M2.1 验收 + M2.1.1 硬化，证据见 `.ops/evidence/m2.1-vps/08-port-audit/` 与 `09-hardening/`，报告见 DEVELOPMENT_ROADMAP.md §9.7/§9.8。

## 1. 组件与进程身份

| 进程 | 用户 | 职责 | 端口 |
|---|---|---|---|
| vesper-central | `vesper`（系统用户，994:986 量级） | 控制平面：REST + SSE + gRPC/mTLS + 任务引擎 | `127.0.0.1:8080`（REST/SSE）、`127.0.0.1:8443`（gRPC mTLS，独立 listener） |
| vesper-agent | `vesper-agent`（低权限） | 被管服务器代理：SQLite ×3、journal、rootd 客户端 | 无监听（外连 central） |
| vesper-rootd | `root` | 特权 Helper：UDS gRPC + SO_PEERCRED 白名单 + docker SDK | UDS `/run/vesper/root.sock` |
| postgresql 16 | `postgres` | 控制平面存储 | `127.0.0.1:5432` |
| vesper-web（nginx:alpine，host network） | root（容器） | 浏览器入口：静态 + API/SSE 反代 | `0.0.0.0:443`（TLS）、`0.0.0.0:8081`（纯 HTTP 直连） |

**权限不变量**（M2.1/M2.1.1 验收项）：

- central 不碰 docker.sock、不执行 root 命令、不在 docker 组；
- agent 不在 docker 组（`echo > /var/run/docker.sock` 必须 Permission denied）；
- rootd 白名单 = `VESPER_ROOTD_ALLOWED_UIDS=0:0,<agent_uid>:<agent_gid>`，install-agent.sh 用 `id -u/-g` 实取，**不硬编码**；
- socket `/run/vesper/root.sock`：owner root、group vesper-agent、mode 0660——rootd 只 Chmod，group chown 由 unit 的 ExecStartPost 循环完成（模板已内置）；
- `/run/vesper` 目录 root:vesper-agent 0750 + `/etc/tmpfiles.d/vesper.conf` 开机重建；
- PG 连接用 `vesper` 角色（非超级用户）；
- master.key 0600 vesper:vesper，生成一次不覆盖；
- central.env 0640 root:vesper；agent.env 0640 root:vesper-agent；rootd.env 0600。

## 2. 安装器

### 2.1 install-central.sh（控制平面）

```bash
# 作为 root 在 central 主机执行；二进制与 systemd/ 模板放在脚本同目录
./install-central.sh --pg-password '<PG vesper 角色密码>'
# 或远程库（库已建好）：
./install-central.sh --pg-dsn 'postgres://vesper:pw@db.host:5432/vesper?sslmode=disable'
```

步骤（每步 `stage:` 前缀，失败即退）：preflight（二进制 + CRLF 守卫）→ 用户/组 `vesper` → 目录 `/etc/vesper`、`/var/lib/vesper-central{,/pki}`（已存在则 `chown -R vesper:vesper`）→ master.key（**生成一次**）→ PG role/database（catalog 守卫，`--pg-password` 路径才建）→ admin 凭据（flag > 既有 central.env > /root/.vesper-admin-creds > 生成）→ central.env（**存在即保留**，`--reconfigure-central-env` 才重写）→ 二进制 + unit → daemon-reload/enable/restart → 健康检查（healthz 30s 轮询 + admin login 200）→ 凭据落盘 0600。

**幂等**：重复执行不产生重复用户/组/unit，不重置 admin 密码，不覆盖 master.key 与 central.env。

### 2.2 install-agent.sh（被管服务器）

```bash
# 首次（需要 central 侧 mint 的单次 enrollment token）：
./install-agent.sh --central central.example.com:8443 --token <enroll-token> [--name <name>]
# 重复执行（已注册主机）：
./install-agent.sh --central central.example.com:8443          # 无需 token
# 强制重新注册：
./install-agent.sh --central central.example.com:8443 --token <token> --force-enroll
```

步骤：CRLF 守卫 → 用户/组 `vesper-agent` → 目录（`/var/lib/vesper` 0750 agent 所有；`/run/vesper` 0750 root:vesper-agent + tmpfiles.d）→ 二进制 → agent.env / rootd.env（**ALLOWED_UIDS 实取 uid:gid**）→ setgid audit 目录 2750 → unit ×2（模板含 socket chgrp ExecStartPost）→ **enrollment 以 `agent.pem + agent.key` 存在为标记跳过** → agent 重启 → **健康检查**（双 unit active + stat socket owner/group/mode + journalctl control stream）。

**注意**：`--data-dir /var/lib/vesper` 必须显式传（二进制默认 `/var/lib/vesper-agent`）；enroll token 走 CLI flag（单次、短 TTL、成功即消费，脚本不回显、日志不落）。

### 2.3 systemd 单元模板（deploy/systemd/）

| 单元 | 要点 |
|---|---|
| vesper-central.service | `User=vesper`、Type=simple、ProtectSystem=strict、`ReadWritePaths=/var/lib/vesper-central`、空 CapabilityBoundingSet |
| vesper-rootd.service | Type=simple、`ExecStartPost` ×2（目录 chown + socket 等待/chgrp 循环，最多 6s）、**无 RuntimeDirectory=**（systemd 会在 active 转换后重置属主，用 tmpfiles.d 替代）、**空 CapabilityBoundingSet 不可加**（chgrp 需要 CAP_CHOWN/CAP_DAC_OVERRIDE） |
| vesper-agent.service | `User=vesper-agent`、`Wants=vesper-rootd.service`（rootd 缺席时优雅降级 helper_unavailable）、空 CapabilityBoundingSet |

## 3. 端口方案（最终）

```
浏览器 ──443/TLS──▶ vesper-web (host network nginx)
                     ├─ /        → /srv/vesper-web 静态 + SPA fallback
                     ├─ /api/    → 127.0.0.1:8080（proxy_buffering off + HTTP/1.1 + 3600s，SSE-safe）
                     └─ /healthz → 127.0.0.1:8080/healthz
                    :8081 同配置纯 HTTP（ufw 仅回环）
Agent ──回环 8443──▶ central gRPC mTLS
ufw: 22 + 443
```

- central.env：`VESPER_REST_ADDR=127.0.0.1:8080`、`VESPER_GRPC_ADDR=127.0.0.1:8443`（单机回环；跨机 agent 时把 gRPC 绑回 `:8443` 并 ufw allow 8443 或走隧道）；
- vesper-web 容器：`--network host`（upstream 用 127.0.0.1，不再依赖 compose DNS——M2.1 审计的僵尸就是 `vesper-central-1` DNS 失效导致 `[emerg]` 重启循环）；
- TLS：自签 `CN=vesper-m211` + SAN IP（`/etc/vesper/web/tls.{crt,key}`，825 天）；换真证书时替换文件 + `docker restart vesper-web`；
- 前端构建产物只含相对 `/api/v1`，同源反代，无绝对 URL；
- docker.sock 永不出公网（root:docker 0660，agent 无 docker 组）。

## 4. 升级流程

1. 新二进制交叉编译：`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"`；
2. 上传至 `/opt/vesper/m211/`（含 installer + systemd/ 模板），`chmod 0755`（Windows tar 会丢执行位）；
3. `install-central.sh --pg-password <pw>`——central.env/master.key 自动保留；
4. `install-agent.sh --central 127.0.0.1:8443`——enrollment 自动跳过；
5. 健康检查由脚本内置；额外跑七 op 回归 + RBAC 抽查。

## 5. 卸载

- central：`systemctl disable --now vesper-central` + 删 unit + `/var/lib/vesper-central` + `/etc/vesper/{central.env,master.key,web}` + `userdel vesper` + PG `DROP DATABASE vesper; DROP ROLE vesper;`；
- agent：`systemctl disable --now vesper-agent vesper-rootd` + 删两 unit + `/var/lib/vesper` + `/run/vesper` + tmpfiles.d + 两 env + `userdel vesper-agent`（组 vesper-agent）+ central 侧 revoke agent cert；
- 卸载前**必须**备份 `/var/lib/vesper/agent.{pem,key}`（重注册要新 token）与 PG dump。

## 6. 已知边界（M2.1.1 记录）

- rootd-audit 轮转 32 MB / 跨天；`.reserve/` 1 MB ftruncate 封顶；admission quota 默认 512 MB（ADR-0011）；
- REST 任务创建 `timeout` 字段范围 0–86400（0 = 无 deadline），越界 400；
- 无用户管理 REST 路由（RBAC 测试用户经 SQL 直插）——M2.x 既定；
- `docker.container.logs` M2.2+；
- 真实 409 start 竞态需活 daemon 竞态窗口，单机难稳定复现。