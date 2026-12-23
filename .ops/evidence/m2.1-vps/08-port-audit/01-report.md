# VPS 端口与服务映射审计（只读，2026-12-24 01:50 CST）

审计时点：M2.1 VPS 验收完成后，未做任何修改。原始数据 `00-raw.txt`。

## 1. 当前端口拓扑

```
                         公网
                          │
              ┌───────────┼────────────────┐
              │ 22 (sshd) │ 8080 (REST 直连)│   ← ufw 仅放行这两个
              ▼           ▼                ▼
┌─────────────────────────────────────────────────────┐
│ VPS 147.125.241.159                                 │
│                                                     │
│  *:22    sshd (0.0.0.0 + ::)          ssh.service   │
│  *:8080  vesper-central (dual-stack)  vesper-central.service
│  *:8443  vesper-central (dual-stack)  vesper-central.service  ← ufw 未放行（公网不可达，回环可用）
│  127.0.0.1:5432  postgres              16-main.service         │
│  127.0.0.1:42005 containerd            containerd.service       │
│  127.0.0.53/54:53 systemd-resolved     systemd-resolved.service │
│                                                     │
│  ✗ 8081 无监听者 —— vesper-web 容器崩溃重启循环：     │
│    nginx upstream "vesper-central-1" DNS 失效        │
│    （旧 compose central 容器被 compose down 移除）    │
│    [emerg] host not found in upstream → ExitCode=1   │
└─────────────────────────────────────────────────────┘
```

## 2. 端口 → 进程 → 单元映射

| 端口 | 进程 | PID | UID | systemd unit | 绑定地址 |
|---|---|---|---|---|---|
| 22 | sshd | 28042 | root (0) | ssh.service | 0.0.0.0 + :: |
| 8080 | vesper-central | 753980 | root (0) | vesper-central.service | `*:8080`（0.0.0.0+:: 双栈通配） |
| 8443 | vesper-central（同进程 fd 7） | 753980 | root (0) | vesper-central.service | `*:8443` |
| 5432 | postgres | 745927 | postgres | postgresql@16-main.service（cgroup 显示 16-main.service） | **127.0.0.1** |
| 42005 | containerd | 29034 | root | containerd.service | 127.0.0.1 |
| 53 | systemd-resolved | 14763 | systemd-resolve | systemd-resolved.service | 127.0.0.53 / 127.0.0.54 |
| 8081 | **无**（vesper-web 应占） | — | — | docker vesper-web 容器 | 崩溃循环中 |

其余进程（无监听端口）：vesper-agent 754286 uid **997:988** vesper-agent.service；vesper-rootd 748679 root vesper-rootd.service。

## 3. 八个问题的答案

1. **ss -lntp 全部监听**：上表 7 行（22/8080/8443/5432/42005/53×2）。无其他。
2. **8080** → vesper-central（REST+SSE）；**8443** → vesper-central（gRPC mTLS，同进程独立 listener）；**5432** → postgres 16（仅回环）；**8081** → 曾经 vesper-web，现在无监听者。
3. 见映射表（PID/UID/unit 全部实查 /proc/PID/cgroup + ps）。
4. **0.0.0.0 绑定**：22、8080、8443。**127.0.0.1 绑定**：5432、42005、53。
5. **Nginx upstream**：`/opt/vesper/web-nginx.conf` → `proxy_pass http://vesper-central-1:8080`（compose DNS 名，/api/ 与 /healthz 两处）。**该 upstream 已死**——vesper-central-1 是旧 compose 容器，被 M2.1 部署时的 `docker compose down` 移除，现 central 是 systemd 进程。
6. **前端静态文件**：vesper-web 容器（nginx:alpine），host `/srv/vesper-web`（index.html + assets/）挂载到 `/usr/share/nginx/html`；conf 挂载 `/opt/vesper/web-nginx.conf` → conf.d/default.conf；PortBindings `8081:8081`；网络 vesper_default。**当前全部失效**（容器重启循环）。
7. **8081**：vesper-web nginx 容器（SPA 静态 + API 反代），**不是** Vite dev server、不是预览服务。`curl 127.0.0.1:8081` → 000（连接拒绝）。
8. **浏览器 API 去向**：前端构建产物只有**相对路径** `/api/v1`（assets JS 内 13 处，无绝对 URL）→ 同源请求 → vesper-web nginx `location /api/` 反代到 `vesper-central-1:8080`。即浏览器打 :8081，nginx 转发 central。（本地开发才有 vite.config.ts 的 dev proxy。）
9. **SSE 代理**：web-nginx.conf `/api/` location 有 `proxy_http_version 1.1` + `Connection ""` + `proxy_buffering off` + `proxy_read_timeout 3600s`——**SSE-safe 配置正确**，坏在 upstream DNS 死了。
10. **Agent gRPC mTLS**：8443 由 vesper-central **独立 listener**（fd 7）承载，与 REST（fd 8）同进程不同端口；mTLS 用 agent CA（/var/lib/vesper/ca.pem 验证 Verify 0）；agent.env 指向 `127.0.0.1:8443`（回环）。**ufw 未放行 8443**——公网不可达，单机回环不受影响；跨机 agent 注册时需放行或走隧道。

## 4. 防火墙

ufw active：`22/tcp ALLOW`、`8080/tcp ALLOW`（+v6 两条）。**未放行**：8443、8081、5432、42005。

## 5. 不必要的公网暴露 / 僵尸

| 项 | 问题 | 级别 |
|---|---|---|
| 8080 REST 直连公网 | 无 TLS 明文 HTTP 直达 central（验收期唯一浏览器入口）；最终方案应只留 443 nginx | 中 |
| 8443 绑定 `*` | ufw 挡着公网，但绑定面是通配；单机可收紧 127.0.0.1（保留跨机能力则留） | 低 |
| vesper-web 重启循环 | upstream DNS 死 → `[emerg]` → ExitCode 1 → unless-stopped 无限重启（日志刷屏 + docker 状态 restarting） | 高（僵尸） |
| 8081 死端口绑定 | PortBindings 残留 8081:8081（容器起不来所以无监听） | 低 |
| 5432/42005 | 均已 127.0.0.1 ✓ | 无 |
| docker.sock | root:docker 0660，agent 无 docker 组（M2.1 已证 Permission denied）✓ | 无 |

## 6. 建议的最终部署端口方案（仅建议，本轮不改）

```
浏览器 ──443/TLS──▶ nginx (host 或 vesper-web 容器)
                     ├─ /          → /srv/vesper-web 静态 + SPA fallback
                     ├─ /api/      → 127.0.0.1:8080（SSE-safe：buffering off + 1.1 + 3600s）
                     └─ /healthz   → 127.0.0.1:8080/healthz
Agent ──回环 8443──▶ vesper-central gRPC mTLS（跨机时 ufw allow 8443 或 tailscale）
postgres 127.0.0.1:5432（不变）
ufw: 22 + 443（+ 可选 8443 跨机）；8080 收回 127.0.0.1（REST_ADDR=:8080 → 127.0.0.1:8080）
vesper-web：upstream 改 127.0.0.1:8080（或 host 网络 + host nginx），消灭 DNS 僵尸
```

要点：8080 不再公网直连（浏览器统一 443）；8443 保持回环（单机）；5432 已回环；docker.sock 不暴露（已证）；8081 要么复活（upstream 修好）要么并入 443。