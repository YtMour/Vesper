# PHASE2_DOCKER_DESIGN.md — Phase 2-A Docker / Container + 2-B Compose

> Phase 2 规划轮交付物 ③。依据：MODULE_DESIGN M3/M4、SECURITY_DESIGN §2（docker socket 安全）/§7（任意 shell 纪律）、TECH_STACK §2/§40（docker SDK + compose CLI v2 已定）、ADR-0008（typed op 七要素）、ADR-0011（双进程 + Helper）、privileged.proto Invoke/InvokeStream 契约、当前代码（executor.go:133 root 路由、rootd/server.go RootRegistry）。
> 规划轮产物——本文是**实施蓝图**，编码在 owner 确认后开始。

---

# Part A — Docker / Container（2-A）

## A.1 执行链路（全链）

```text
Browser (DockerPage)
  │  REST  POST /api/v1/servers/{id}/docker/containers/{name-or-id}/start
  │        （读类走 GET 直查；动作类走 task 包装）
  ▼
Central ── authsvc（session/CSRF）+ RBAC（docker:read / docker:admin /
  │        docker:privileged）+ taskengine.Create（DispatchTask{op, params Any}）
  ▼  gRPC 控制流（mTLS bidi，DispatchTask 必应答）
Agent executor ── opregistry 解析 → spec.Privilege=="root" → executor.go:133 useRootd
  │        → rootdclient.Invoke（UDS /run/vesper/root.sock，SO_PEERCRED 验 uid）
  ▼
rootd ── RootRegistry 查 op → destructive 走 admission + intent-first（两阶段审计）
  │        → docker SDK client（unix:///var/run/docker.sock，rootd 进程内唯一持有者）
  ▼
Docker Engine（dockerd）
```

**权限边界铁律**（SECURITY_DESIGN §2 落地）：

1. `docker.sock` **只被 rootd 进程打开**——agent 主进程用户 `vesper-agent`（uid 997）**不进 docker 组**；socket 文件权限维持发行版默认 root:docker 0660，不加宽；
2. agent 主进程只做**帧转发**（executor → rootdclient），不 import docker SDK；
3. Central 与浏览器**永不接触 socket**——SDK 调用全部发生在 rootd 进程内；
4. 节点侧自查：`ss -lntp | grep -E '2375|2376'` 进 agent 的 diag 上报（TCP daemon 暴露检测）。

## A.2 Docker typed operation 清单（P2 切片，22 op）

全部 `privilege: root`，proto 消息进新文件 `api/proto/vesper/v1/docker.proto`（ADR-0008 per-op Request/Response 模式，对齐 ops.proto 现有风格）。

### 容器（9）

| op | Risk | 说明 |
|---|---|---|
| `docker.container.list` | read | all 过滤；返回 id/names/image/state/status/ports/created |
| `docker.container.inspect` | read | 全量 inspect（截断上限 256KB） |
| `docker.container.stats` | read | **单快照**（P2 切片；流式 follow-up 见 A.9） |
| `docker.container.logs` | read | tail 行数 + since 时间戳，返回上限 256KB |
| `docker.container.start` | write | |
| `docker.container.stop` | write | timeout 参数（docker stop -t） |
| `docker.container.restart` | write | |
| `docker.container.remove` | destructive | force 标志（force = stop+rm） |
| `docker.container.create` | **destructive** | run 参数白名单化——见 A.5 schema |

### 镜像（4）

| op | Risk | 说明 |
|---|---|---|
| `docker.image.list` | read | all/dangling 过滤 |
| `docker.image.inspect` | read | |
| `docker.image.pull` | write | 大超时（默认 10min execution timeout） |
| `docker.image.remove` | destructive | force + noprune |
| `docker.image.tag` | write | src ref → dst repo:tag |

### 网络（3）+ 卷（3）

| op | Risk | 说明 |
|---|---|---|
| `docker.network.list` / `docker.network.inspect` | read | |
| `docker.network.create` | write | driver/subnet 白名单字段 |
| `docker.network.remove` | destructive | |
| `docker.volume.list` / `docker.volume.inspect` | read | |
| `docker.volume.create` | write | driver/name/labels |
| `docker.volume.remove` | destructive | force |

### Daemon 健康（1）

| op | Risk | 说明 |
|---|---|---|
| `docker.info` | read | daemon 可达性 + version + 容器/镜像计数——前端 banner 与 daemon-down 检测用（A.8） |

**刻意不做（P2 切片外，防 scope creep）**：exec op（容器内执行——`terminal:exec` 纪律的地盘，P4+）、container update/rename/pause/unpause/clone、build、commit、system prune、network connect/disconnect、compose 之外的一切。每个都是「加一个 op + proto 消息」的低成本扩展，**不做就不进注册表**。

## A.3 Protobuf 设计（docker.proto 骨架）

```proto
syntax = "proto3";
package vesper.v1;

// ---- shared ----
message DockerContainerRef { string id = 1; }   // name 或 id，rootd 侧解析

message ContainerSummary {
  string id = 1;
  repeated string names = 2;
  string image = 3;            // display name
  string state = 4;            // running/exited/...
  string status = 5;           // "Up 3 hours"
  repeated string ports = 6;   // "0.0.0.0:8080->80/tcp"
  int64 created = 7;           // unix
}

// ---- container.list ----
message ContainerListRequest { bool all = 1; }
message ContainerListResponse { repeated ContainerSummary containers = 1; }

// ---- container.create（run 参数白名单化）----
message ContainerCreateRequest {
  string image = 1;                     // repo[:tag|@digest]
  string name = 2;                      // 可选
  repeated string cmd = 3;              // argv 数组——不是命令字符串（§7 纪律）
  repeated string entrypoint = 4;
  repeated string env = 5;              // KEY=VALUE，validator 逐项校验
  repeated string labels = 6;           // KEY=VALUE
  map<string, string> ports = 7;        // "8080/tcp" -> "0.0.0.0:8080"
  repeated string binds = 8;            // "src:dst[:ro]"——safepath jail 校验
  string restart_policy = 9;            // ""/no/on-failure/unless-stopped/always
  int64 memory_limit_bytes = 10;        // 0 = 不限
  // 特权三元组——缺 docker:privileged 权限码在 Central 侧拒绝（A.5）
  bool privileged = 20;
  string pid_mode = 21;                 // ""/host 需特权码
  string network_mode = 22;             // ""/host 需特权码
}
message ContainerCreateResponse {
  string id = 1;
  bool started = 2;                     // create 后是否立即 start（create+start 一体）
}

// ---- 动作类（start/stop/restart/remove 共用形状）----
message ContainerActionRequest {
  string target = 1;                    // name 或 id
  int64 timeout = 2;                    // stop -t；0 = daemon 默认
  bool force = 3;                       // remove 用
}
message ContainerActionResponse { bool ok = 1; string detail = 2; }

// ---- logs / stats（有界返回，A.9）----
message ContainerLogsRequest {
  string target = 1;
  int64 tail = 2;                       // 默认 200，上限 2000
  int64 since = 3;                      // unix；0 = 不限
  bool timestamps = 4;
  bool stderr = 5;
}
message ContainerLogsResponse { bytes content = 1; bool truncated = 2; }

message ContainerStatsRequest { string target = 1; }
message ContainerStatsResponse {
  string target = 1;
  double cpu_pct = 2;
  int64 mem_usage = 3;
  int64 mem_limit = 4;
  double mem_pct = 5;
  int64 rx_bytes = 6;
  int64 tx_bytes = 7;
  int64 pids = 8;
}

// ---- image / network / volume 同模式（Request/Response 各一个，字段直译）----
// docker.image.pull: ImagePullRequest{reference} -> ImagePullResponse{status, layers}
// docker.image.remove: ImageRemoveRequest{reference, force, noprune}
// docker.image.tag: ImageTagRequest{source, target}
// docker.network.create: NetworkCreateRequest{name, driver, subnet, gateway}
// docker.volume.remove: VolumeRemoveRequest{name, force}
// 余略——实施时按 MODULE_DESIGN M3 能力面直译，无新设计点。

// ---- daemon 健康 ----
message DockerInfoRequest {}
message DockerInfoResponse {
  bool daemon_up = 1;
  string version = 2;
  int64 containers = 3;      // total/running/stopped
  int64 containers_running = 4;
  int64 images = 5;
  int64 driver = 6;          // overlay2
}
```

**契约纪律**：只增不改（buf breaking 对比 main）；`scripts/gen-proto.sh` 生成；docker.proto 不进 agent_service.proto（独立文件，import 链干净）。

## A.4 Helper 权限边界

| 层 | 持有什么 | 不持有什么 |
|---|---|---|
| Browser | lease/CSRF/session；只发 REST 意图 | 任何 socket 能力 |
| Central | DB + 权限码判定 + task 编排 | socket；SDK |
| Agent 主进程（vesper-agent, uid 997） | 控制流 mTLS；帧转发；**docker 组？否** | docker.sock fd；SDK import |
| **rootd（root）** | **docker.sock fd（唯一）**；SDK；admission/intent 审计 | — |
| Docker Engine | — | — |

- rootd 侧 SDK client 单例：`dockerclient.NewClientWithOpts(client.WithHost("unix:///var/run/docker.sock"))`，进程生命周期复用；
- RootRegistry 注册：`RegisterDockerOps(rootReg, sdk)`——rootd 启动时装配（run.go 装配点）；agent 侧镜像注册（opregistry 同名 + Privilege:"root"，executor 透明代理——现有 root 路由零改动）；
- **SO_PEERCRED 已验证**（C2 16 格）：docker op 天然继承——非 root peer 打 rootd 直接拒，无需新机制。

## A.5 参数验证规则（rootd 侧 validator + Central 侧权限码）

**双层验证**：Central 验证权限码与格式（快速拒绝，好错误消息）；**rootd 验证是权威**（peer 直连 rootd 的路径也要守住）。

1. **名称/引用正则**（白名单优先，mini-panel `webUserRe` 模式）：
   - 容器/网络/卷名：`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`；
   - 镜像引用：`^[a-z0-9._:/@-]+$`（repo:tag@digest 全形态）；
   - label/env：`^[A-Za-z_][A-Za-z0-9_.]*=.*$`（KEY 白名单正则，VALUE 不限长但总大小 ≤ 64KB）；
   - port map key：`^\d+(/tcp|/udp|)$`；value：`^(\d{1,5}\.)?[\d.:]+(/tcp|/udp|)$`。
2. **bind 挂载 jail**（safepath 包，见 B.6 共用）：源路径 Clean → 必须落在允许前缀内（默认白名单：`/opt/vesper/**`、`/var/lib/**`、`/data/**`——config knob `docker.bind_allow_roots`）→ symlink 解析后**重判** → 命中 `/var/run/docker.sock`、`/etc`、`/`、`/root`、`/proc`、`/sys` 直接拒（无论 allow root）。
3. **create 字段级 schema**：A.3 `ContainerCreateRequest` 字段全集即白名单——proto 未知字段天然丢弃；`cmd/entrypoint` 是 **argv 数组**（拒绝字符串形态，`exec.Command` argv 直通，无 shell 拼接）；空 image 拒；name 冲突交给 daemon（409 → typed error）。
4. **特权码门**（Central 侧，创建/更新前判定）：`privileged==true || pid_mode=="host" || network_mode=="host" || 任一 bind 源路径命中特权敏感挂载`（/、/etc、/root、/var/run、/home、docker.sock 路径）→ 要求 `docker:privileged` 权限码（默认 Admin+；SECURITY_DESIGN §2.2 原文纪律）。rootd 侧二次校验：请求带 `privileged_claim` 布尔（Central 签发），rootd 重跑同一检测函数——不一致拒。

## A.6 幂等与超时

- **任务级**：现有 idempotency_key 两端唯一（DispatchTask 契约）——REST 层每动作一个 key；重复 key 不重执行；
- **op 级自然幂等**：start 已 running → daemon 409 → rootd 映射 `error_code=container_already_started` **按成功语义返回**（detail 说明）；remove 不存在 → `container_not_found` 错误码（不吞——调用方该知道）；stop 已 stopped → 同 start 语义；
- **超时**：DispatchTask.execution_timeout 逐 op 默认——list/inspect/stats/logs/info 30s；start/stop/restart/remove/tag 60s（stop 带 -t 时 +t）；**pull 600s**；network/volume create/remove 60s。REST 创建可覆盖（上限 600s）；
- **取消**：运行中 task 取消 → rootd 侧 context cancel → SDK ctx 传导（docker client 尊重 ctx）→ daemon 侧操作尽力取消，**取消不保证回滚**（pull 中断 = 半拉镜像，重 pull 幂等）——审计记录 `cancelled` 态。

## A.7 审计字段

| 字段 | 内容 |
|---|---|
| 任务链 | task_id / correlation_id / idempotency_key（现有全链） |
| rootd 审计 | op 名 / peer_uid（SO_PEERCRED）/ params_redacted / duration_ms / result / error（现有 intent-result 两阶段——destructive 全走） |
| **create 专属**（§2.5 纪律） | 完整参数落审计：image / **全部 binds**（含挂载源）/ env keys（**值 redact**——env 可能带 secret，只记 KEY 与个数）/ ports / restart / **privileged / pid_mode / network_mode 三元组** / cmd argv |
| 错误码 | `docker_daemon_unavailable` / `container_not_found` / `image_not_found` / `name_conflict` / `bind_jail_escape` / `privileged_denied` / `validation_failed` / `cancelled` |

## A.8 Docker daemon 不可用

- rootd SDK 调用统一包一层：连接/调用错误含 `connection refused` / `no such file` / `permissions` / unix socket 类 → **映射 `docker_daemon_unavailable`**（typed，不与业务错误混淆）；
- 快速失败：daemon down 时 list/info 也是 typed error（**不是 panic、不是 500**）——REST 返回 502 + `error_code`；
- 前端：DockerPage 顶部 banner——`docker.info` 失败（连续 2 次）→ 「Docker daemon 不可达」警示条 + 动作按钮禁用；
- **不做自动重试**（task engine 无自动重试语义，用户手动重发；pull 大镜像中断重 pull 幂等）；
- diag 联动：agent diag 上报 `docker.sock` 可达性 + TCP 2375/2376 监听检测（§2 残余风险自查）。

## A.9 数据模型

**核心决策：容器/镜像/网络/卷不进 Central DB——Docker Engine 是唯一事实源，list/inspect 是活查询**（与 1Panel 同路线；避免状态同步/收敛这整类坑）。

Central DB 新增仅两处（都是 Compose 需要，见 Part B）：

```sql
-- compose 项目注册表
compose_projects (
  id uuid v7 pk, server_id fk servers, name text unique per server,
  working_dir text,            -- jail 内路径
  file_name text default 'docker-compose.yml',
  status text,                 -- registered/up/down/unknown
  last_deployed_at timestamptz, last_version int,
  created_by uuid fk users, created_at, updated_at
)
-- 文件版本（回滚依据）
compose_file_versions (
  id uuid v7 pk, project_id fk compose_projects, version int,
  content text,                -- 完整 YAML（secret 在内容里——见 B.7）
  content_sha256 text, created_by uuid fk users, created_at,
  note text,                   -- "deploy: up" / "rollback: v3"
  unique(project_id, version)
)
```

容器级监控指标（P4，MODULE_DESIGN M12）走 Helper `docker.stats` 周期采集进 metrics 管道——P2 只有手动单快照 op。

**logs/stats 流式说明**：MODULE_DESIGN M3 写「logs/stats 走流式（控制流分块回传）」——P2 切片实现为**有界 Request/Response**（logs tail ≤ 2000 行 / 256KB，stats 单快照）：不新增 TaskChunk 帧契约、不碰任务管线流式语义；真流式（follow logs / 持续 stats）列 follow-up marker，等 M12 P4 容器级指标一起设计。这是有意的切片裁剪，不是遗漏。

## A.10 API 与前端

**REST**（`/api/v1/servers/{id}/docker/...`，routes.go 追加组）：

| 方法 | 路径 | 类型 |
|---|---|---|
| GET | `/containers?all=` / `/containers/{t}` / `/containers/{t}/stats` / `/containers/{t}/logs?tail=&since=` | 读（task 包装，同步等结果 ≤30s） |
| POST | `/containers`（create）/ `/containers/{t}/{start,stop,restart,remove}` / `/containers/{t}?force=`（DELETE） | 动作（task） |
| GET | `/images?all=` / `/images/{ref}` | 读 |
| POST | `/images/pull` / `/images/{ref}` DELETE / POST `/images/{ref}/tag` | 动作 |
| GET/POST/DELETE | `/networks...` `/volumes...` | 同模式 |
| GET | `/info` | 读 |

读类也走 task 管线（统一审计 + journal——**不为读类开直连旁路**；同步等待结果，前端一个轮询/SSE 拿 task 终态）。

**前端**（新页面 `DockerPage`，路由 `/servers/:id/docker`，ServerDetail 加 tab）：

- 容器表格（TanStack Query 轮询 list）：状态徽标/名称/镜像/端口/操作菜单（start/stop/restart/logs/remove——RBAC 隐藏）；
- 日志抽屉：tail 选择 + 手动刷新 + 自动刷新（5s 轮询 task）；
- 镜像/网络/卷三个子 tab（表格 + pull/create/remove/tag 对话框）；
- create 容器对话框：字段表单（image/name/env/ports/binds/restart）——特权三元组开关在 `docker:privileged` 才渲染；
- daemon banner（A.8）。

**RBAC 权限码**：`docker:read`（全部读 op）/ `docker:admin`（write+destructive）/ `docker:privileged`（create 特权字段）——权限种子表追加，默认角色映射：Admin 全有，Viewer 仅 read。

---

# Part B — Docker Compose（2-B）

## B.1 执行方式：argv exec，禁止 shell 拼接

TECH_STACK §40 已定：**compose CLI v2 走 `docker compose` argv exec**（不用 compose-go 解析——避开追 v2 语义的坑）：

```go
// execx 包（新建，backend/agent/internal/execx/）——SECURITY_DESIGN §7 机制层
execx.Run(ctx, "docker", []string{
    "compose", "-p", project, "-f", filePath, "up", "-d",
}, execx.Options{Timeout: 120s, StdoutLimit: 256*1024, StderrLimit: 64*1024, Dir: workingDir})
```

**execx 包契约**（M2.0 基座，compose 与未来 cron/deploy 共用）：

1. 只暴露 `Run(ctx, name string, args []string, opts) (*Result, error)`——**argv 形态，无 shell**；
2. 入口自检：`name` 不含空格/shell 元字符（`$ ; & | < > \` ' " * ? [ ] ( ) { }` 与换行）；args 逐元素同检 + 拒绝 `"-c"` 开头的**白名单外**组合（白名单机制审批，`docker`/`compose` 等具名可进）；
3. `exec.CommandContext` 直启（`exec.LookPath` 解析绝对路径）——`bash -c` 类在 CI `lint-no-shell.sh` grep 规则下无处藏身；
4. stdout/stderr 上限截断（超限保留头部 + `[truncated]` 标记）；ctx 超时 kill 进程组（Setpgid + kill -TERM 组 → 5s → KILL）；
5. Result{Stdout, Stderr, ExitCode, Truncated}。

## B.2 Compose op 清单（10 op，全 `privilege: root`）

| op | Risk | 说明 |
|---|---|---|
| `compose.project.list` | read | 活发现：SDK 按 label `com.docker.compose.project` 过滤容器聚合 + DB 注册表合并（见 B.3） |
| `compose.project.status` | read | 单项目：`docker compose -p <p> -f <f> ps --format json`（argv）解析 |
| `compose.project.up` | **destructive** | `up -d`（120s 超时）；intent-first 审计 |
| `compose.project.down` | **destructive** | `down --remove-orphans`？——**否**，裸 `down`（remove-orphans 会杀注册表外的同 label 容器，越权面大；留 marker） |
| `compose.project.restart` | write | `restart`（无参） |
| `compose.project.pull` | write | `pull`（600s 超时） |
| `compose.project.logs` | read | `logs --no-color --tail <n>`（有界 256KB） |
| `compose.file.read` | read | 版本表读当前 content（Central 侧直接查 DB，**不走 agent**——见 B.5） |
| `compose.file.write` | **destructive** | 校验 → 版本表落 row → 写盘（safepath jail）→ 审计（content hash，非全文） |
| `compose.file.validate` | read | YAML 解析 + schema/特权字段扫描（rootd 侧执行——与写盘同进程复用校验器；Central 侧预校验用同逻辑的 Go 包共享） |

`docker.proto` 同文件追加（`compose_*` 前缀消息），或独立 `compose.proto`——**选独立文件**（消息量级独立演进）。

## B.3 项目发现

两条来源合并，`compose.project.list` 返回：

1. **活发现**（daemon 事实）：SDK `ContainerList` 带 label filter `com.docker.compose.project` → 按 project 名聚合（容器数/状态/working_dir label `com.docker.compose.project.working_dir`）；
2. **注册表**（Central DB）：`compose_projects` 行——status/版本/部署历史。

合并规则：注册表为**管理面真源**（哪些项目归 Vesper 管、文件在哪、什么版本）；活发现补充「daemon 上存在但注册表没有」的项目（显示 unmanaged 徽标，可一键纳管 = 注册行创建）。**不反向**——活发现项目缺 working_dir 时纳管对话框要求填。

## B.4 配置校验与预览（compose.file.validate）

YAML 解析（`goccy/go-yaml`——central go.mod 已有 indirect，提 direct；**不用 compose-go**）后三层检查：

1. **结构层**：顶层 key 白名单 `services / volumes / networks / configs / secrets / x-* / name / include`（include 出现即拒——P2 不支持跨文件 include，路径 jail 复杂度高）；services 下每项 key 白名单直译 docker compose spec 常用集（image/container_name/ports/volumes/environment/env_file/command/entrypoint/depends_on/restart/labels/networks/deploy/healthcheck/build——**build 出现要求 docker:privileged**，build context 可指向任意路径）；
2. **特权扫描**（要求 `docker:privileged`，否则 validate 报 warning 级 + write 拒绝）：`privileged: true`、`pid: host`、`network_mode: host`、`cap_add` 非空、`devices` 非空、`volumes` 源路径命中 docker.sock / `/` / `/etc` / `/root` / `/var/run`、`deploy.resources` 无特权（不拦）；
3. **env_file 路径检查**：必须落在项目 working_dir jail 内（相对路径）——绝对路径要求 jail 内绝对。

**预览**：validate 结果结构化返回（errors/warnings 列表，行号标注）——前端 YAML 编辑器保存前调 validate，红字阻止提交；后端 write op 再跑一遍（**rootd 权威**）。

## B.5 文件路径安全（safepath 包，与 A.5 共用）

`backend/agent/internal/safepath/`（新建）：

```go
// Resolve jail-resolves p against allowed roots, symlink-safe.
func Resolve(jailRoots []string, p string) (string, error)
```

1. `filepath.Clean` → 前缀判定（`jailRoots` 任一命中）；
2. **symlink 解析后重判**（`filepath.EvalSymlinks` 对最长存在父目录 → 拼回剩余段 → 重跑前缀判定）——mini-panel `internal/safedir/` 的存在证明这是必踩坑；
3. compose 场景 jail root = 项目 `working_dir`（注册表行）；`.env` 等相对路径解析后重 jail；
4. 写盘原子性：`os.CreateTemp` 同目录 → write → `fsync` → `os.Rename` 覆盖（不产生半写文件）。

## B.6 环境变量与 Secret

- **`.env` 文件**（compose 原生）：放项目 working_dir 内，`docker compose` 自动加载——Vesper **不代理解析**，只做 jail 校验（B.5）+ 审计记 hash；
- **Central 注入**：`compose.file.write` 时 content 里的 `${VAR}` 引用不展开（compose CLI 自己读 .env）——P2 不做 Central 侧变量替换（credentials 库联动是 M16 的事，P2 只做「文件级」）；
- **审计 redaction**：compose 文件可能带 secret → rootd 审计记 `content_sha256 + 大小 + 路径`，**不记全文**；全文只进 `compose_file_versions.content`（Central DB，PG 权限面）——审计层与内容层分离；
- **版本表即 secret 快照**：回滚需要历史 content，代价是 DB 里存明文 YAML——runbook 注明（P4 可选：content 走 credentials 加密列，M16）。

## B.7 更新与失败回滚

```text
部署流：file.write(校验过) → version+1 落 row → 写盘 → up -d
  ├─ up 成功 → project.last_version = n
  └─ up 失败（非零退出/超时）→ 审计记失败 → **回滚提示**（不自动）：
       前端「回滚」按钮 → file.write(content = versions[n-1].content, note="rollback")
       → version n+1（版本表单调增，回滚也是一次部署）→ up
```

**回滚是显式动作不是自动魔法**：up 失败后项目处于半部署态（部分容器起了部分没起）——自动回滚可能与用户手动的中间态打架；P2 给一键回滚按钮 + 版本列表，自动回滚留 marker。

## B.8 Compose API 与前端

**REST**：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/servers/{id}/compose/projects` | 合并列表（B.3） |
| POST | `/servers/{id}/compose/projects` | 纳管注册 {name, working_dir} |
| GET | `/compose/projects/{p}/file` | 当前 content + version（DB 直读） |
| PUT | `/compose/projects/{p}/file` | write（validate → version+1 → 写盘 → 可选 up） |
| POST | `/compose/projects/{p}/file/validate` | 校验预览（**不落版本**） |
| GET | `/compose/projects/{p}/versions` | 版本列表 |
| POST | `/compose/projects/{p}/{up,down,restart,pull,logs}` | 动作（task） |
| POST | `/compose/projects/{p}/rollback` | {version} → 回滚部署 |

**前端**（`ComposePage`，同 DockerPage 子路由）：项目列表（managed/unmanaged 徽标）→ 项目详情：YAML 编辑器（**xterm 同款 Monaco——新 npm 依赖，见 §D**；P2 可先用 textarea 降级，Monaco 列 M2.4 内可选）、版本历史 + 回滚、动作按钮、日志抽屉、validate 红字预览。

---

# Part C — 汇总

## C.1 op 总账

- Part A：22 op（container 9 / image 5 / network 3 / volume 4 / info 1）
- Part B：10 op（project 7 / file 3）
- **共 32 op**，全 `privilege: root`，proto 两个新文件（docker.proto / compose.proto），buf breaking 全 additive。

## C.2 新代码资产

| 资产 | 位置 | 服务 |
|---|---|---|
| execx 包 | `backend/agent/internal/execx/` | compose（未来 cron/deploy 共用） |
| safepath 包 | `backend/agent/internal/safepath/` | compose 文件 + docker binds |
| docker SDK 封装 | `backend/agent/internal/rootd/dockerops/`（新子包） | rootd 进程内 |
| compose 执行器 | 同上（execx 调用） | rootd 进程内 |
| 权限码 | central RBAC 种子 + validator | `docker:read/admin/privileged`、`compose:read/admin`（复用 docker:privileged 特权门） |
| DB 迁移 | compose_projects + compose_file_versions | central PG |
| 前端 | DockerPage / ComposePage / ServerDetail tab | — |

## C.3 风险与残留（→ IMPLEMENTATION_PLAN §5 详表）

1. **docker root 等价残留**（§2 原文）：rootd 持 socket 即 root 等价——不可根除，边界在节点防火墙（2375/2376 不暴露 + diag 自查）；
2. **单 VPS 资源竞争**：1C/1.9G 上 dockerd+PG+central+agent 同驻——验收计划用 busybox/alpine 轻镜像控 footprint（TEST_PLAN T0）；
3. **compose down 的 orphans 语义**：裸 down 不杀 orphan——文档注明，marker 留 knob；
4. **logs/stats 有界切片**：流式契约（TaskChunk）留 M12 P4 一起设计——有意裁剪已记录（A.9）。