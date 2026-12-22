# SECURITY_DESIGN — 安全架构设计

> Phase 0 交付物 8/9。对应任务书 §8 的十二个安全问题逐一作答，每个问题给出：威胁 → 设计 → 参考依据（vendor 源码或文档）→ 残余风险。
>
> 总原则：**Central 被攻陷 ≠ 全网沦陷；Agent 被攻陷 ≠ 单点即 root 宇宙**。权限在每一层都收敛一次。

## 1. Agent 最小权限原则（D11 修订：低权限主进程 + Privileged Helper）

> 2026-12-22 评审修订：不再以 root 单进程为最终架构。Vesper 采用 **mini-panel `mpn web`/`mpn root` 双进程模型**的 Vesper 化：主进程低权限运行，独立 root Helper 经 Unix Domain Socket 服务特权操作。进程拓扑与分阶段计划见 ARCHITECTURE §2.3，本节是安全论证。

**威胁**：Agent 主进程若以 root 常驻且持有任务派发入口，被攻陷（op 实现漏洞、依赖 RCE、反序列化）= 所有节点 root。

**设计（五层收敛）**：

1. **进程分权**：
   - `vesper-agent serve`：用户 `vesper-agent`（系统账户、nologin、home=/var/lib/vesper）。持有传输、注册表、任务执行、指标、journal、非特权 ops、文件 jail 读。**它被攻陷时，攻击者拿到的是普通用户**。
   - `vesper-agent root-serve`（Helper）：root，但**代码面极薄**——只做四件事：验 peer、二次校验参数、执行注册表里的 root op、记审计。业务逻辑与主进程共用同一 `ops` 包（同二进制双模式），Helper 不新增攻击面类别，只新增一个受控入口。
2. **UDS + SO_PEERCRED 认证**：`/run/vesper/root.sock`（目录 0755，socket 0660 root:vesper-agent；目录由 systemd `RuntimeDirectory=vesper` 创建，rootd 启动时建 socket 并 chmod 0660 root:vesper-agent）；Helper 对每条连接取**内核 peer cred**（`golang.org/x/sys/ucred`，不可伪造），uid 必须命中 `/etc/vesper/rootd.yml`（0600 root）白名单（默认仅 vesper-agent uid）。无 token、无 TLS——**文件权限 + 内核身份**即认证；攻击者知道 socket 路径也没用，uid 不对直接拒。mini-panel 已验证（`internal/ctl/transport.go`：`Allow(func(uid))` + `Peer(SO_PEERCRED)`，注释原文 *"the uid comes from the kernel (SO_PEERCRED), so the caller cannot claim another"*）。
3. **固定 typed op 清单，无通用 shell**：注册表每个 op 声明 `privilege: agent | root`；**Helper 只认自己清单里的 op**（同一注册表包按特权级过滤）——即使主进程被完全攻陷、能向 socket 写任意帧，可执行的能力边界 = Helper 清单 + 每 op 的参数 schema。**主进程与 Helper 两侧独立校验参数**（mini-panel 纪律：*"every value is checked again before it becomes a command-line argument"*），Helper 不信任来料。
4. **高风险 op 加验证与审计**：`destructive` 级 op 在 Helper 侧额外过：参数 domain 校验（路径 jail 重判、用户/端口/域名正则白名单）、锁键串行、**Intent/Result 两段式审计**（Intent 执行前 fsync，落不了盘 → fail-closed 拒绝；Result ∈ success/failed/unknown；rootd 重启清扫补 unknown）、**root 侧审计**（rootd JSONL，0640 root:vesper-agent）——root 面留痕不依赖主进程诚实。风险级由注册表七要素声明，**rootd.yml 只能收紧不能放宽**（准入点强制）；**destructive = 按审计形态定义**（需 Intent+Result 两阶段持久化的高风险 op，不限删除类；PTY spawn 因特权 Shell 创建风险保留在集合内）；容量保护 75% 告警 / 90% 原子准入 fail-closed / 100% Emergency Audit Reserve（1MB 专用）+ 崩溃可恢复截断流程 + 四指标（ADR-0011）。
5. **节点侧本地策略**：`rootd.yml` 可配 `ops.deny` / `ops.require_reauth`（Central 被攻陷后节点本地兜底），主进程侧同名策略两层独立生效——RFC-001 §9 的判断："Hub 被占仍是最大风险，node-side policy 降低但不能消除"。

**与 mini-panel 的差异（有意为之）**：mini-panel 是 web(非root)/root 两进程 + JSON over UDS + `mpn` argv 转换；Vesper 是 agent/rootd 两进程 + **gRPC-over-UDS + proto op**（契约复用、deadline/status/流式免费）、终端字节流独立并发通道（mini-panel 全串行）、run_as 用户映射（Phase 4）。

**实现复杂度评估**：

| 项 | 评估 |
|---|---|
| 代码量 | UDS gRPC server/client + peer cred + 白名单 + 串行化 + root 审计 ≈ **800–1200 LOC**；op 实现只写一份（注册表路由），逐 op 边际成本 ≈ 0 |
| Phase 1 增量 | **+1–1.5 周**（骨架、systemd×2、安装器建用户、集成测试矩阵） |
| 复杂度热点 | ① 终端流式 op 的并发/串行双通道 ② 双进程故障语义（helper-unavailable 快速失败+退避静默）③ 测试矩阵（peer 伪造、socket 权限、序列化竞争）④ 安装/升级双 unit 编排 |
| 运行成本 | 一个常驻瘦 root 进程；无新端口、无新依赖（gRPC 已链接） |

**分阶段实施**：Phase 1 双进程骨架 + 测试 canary op（业务 ops 全非特权，验证代理链路）→ Phase 2 docker/compose/systemd/pty/文件写迁入 → Phase 3 nginx/ssl/git/db 迁入 → Phase 4 backup/restore → Phase 5 可选精细化（AmbientCapabilities 拆权、secret side-channel、per-class socket、资源限额）。

**残余风险**：Helper 是 root 常驻——**它的 op 清单就是节点 root 能力的全集**，注册表 review 升级为安全卡点（新 root op = 新攻击面：七要素声明（名称/参数 schema/风险级/特权级/锁键/回滚/审计模板）+ 二次校验测试缺一不可）；rootd 自身漏洞面薄（无 HTTP 解析面，输入只有 proto 帧 + peer cred）但非零 → Helper 入参解码 fuzz 进 Phase 5。

## 2. Docker Socket 安全

**威胁**：`/var/run/docker.sock` = 无验证 root（挂卷 `/:/`、`--privileged`、PID namespace 逃逸全是文档化操作）。Agent 持 socket 即持 root；**任何能访问该 socket 的进程 = root**，所以问题不是"保护 socket"而是"谁配持有它 + 面板自己别把 socket 能力漏给低权用户"。

**设计**：

1. Agent 经 Unix socket 用 docker SDK（`docker/docker` client，1Panel 同款依赖）。**socket 只被 rootd（root）访问**：Docker/Compose op 全部标 `privilege: root`，executor 透明代理给 Helper——**vesper-agent 主进程用户不进 docker 组**（进组 = root 等价，等于废掉 §1 的分权；ADR-0011/TECH_STACK §5）。socket 文件权限维持发行版默认（root:docker 0660），**不加宽**。
2. **面板侧不漏 socket**：Docker/Compose op 全部在 **rootd 进程内**做 SDK/CLI 调用（主进程只转发帧，不碰 socket）；Central 与浏览器**永远不直接接触 socket**；`docker.container.create` 类 op 的参数 schema 对 `privileged`、`pid_mode=host`、`network_mode=host`、卷挂载源做**白名单/标记策略**（host 挂载与 privileged 需要 `docker:privileged` 权限码，默认 Admin 以上）。
3. **可选：socket proxy**（tecnativa/docker-socket-proxy 风格）：Phase 5 评估——Agent 的只读查询（list/inspect/stats）走 proxy 只读 API，变更走 SDK。收益是把"读面"从 root socket 摘出去；成本是多一个容器。**默认不做，留扩展点**（docker client 的 host 可配置）。
4. Compose 同理：`docker compose` CLI 也走 socket，项目目录锁 + YAML 预校验防止 compose 文件里藏 privileged（`compose.file.write` 写前解析，检测特权字段要求权限码）。
5. 审计：`docker.container.create/run` 类 op 审计记录完整参数（含挂载/网络/特权标志）。

**残余风险**：docker root 等价性无法在 Agent 层根除（这是 Docker 的已知属性，1Panel/mini-panel 同样面对）；真正的边界在**节点防火墙**：docker.sock 不暴露 TCP 2375/2376（Agent 装完自查 `ss -lntp | grep 2375` 进 `diag`）。

## 3. mTLS 证书管理

**设计**（完整生命周期）：

```text
CA 生成    vesper-central 首启：/etc/vesper/pki/ca.{crt,key}（ECDSA P-256 或 Ed25519）
           ca.key 0600；Central 内存持链；agent 只信 ca.crt（enroll 响应下发 + fingerprint 打印）
Enrollment ① Central: POST /servers/enrollments → token（32B 随机，DB 只存 SHA-256，
              TTL 10min，max_uses=1，原子消费）② 运维把一条命令贴到节点：
              curl ... | vesper-agent enroll --token xxx --central https://c:8443
           ③ Agent 本机生成 P-256 密钥对（私钥 0600 落盘后才发 CSR，私钥不过网）
           ④ EnrollmentService.Enroll(CSR, token, hostname) —— 单向 TLS + token 认证
           ⑤ Central 校验：token 有效、未消费、server_hint 匹配 → 签发客户端证书
              SAN URI = vesper://agent/<agent_id>，有效期 90d，记 agent_certificates
           ⑥ Agent 存 cert+key → 开 mTLS 控制流 → Hello{agent_id} → Central 查
              certificates 表：SAN 的 agent_id == 会话证书 agent_id 且未吊销 → 放行
Rotation   Agent 剩余寿命 < 1/3（30d）时经控制流发 CertRenewalRequest（旧证书认证的流内）
           → 签新证书 → 下发 → Agent 原子换文件 + 重拨；旧证书标记 rotated（不立即吊销，
           留重叠期）——RFC-001 §5："CA rotation 有阶段重叠"
Revocation agent_certificates.status=revoked；Central 每次流建立/重连查表；
           吊销后该 agent 的在连流被服务端关闭；re-enroll 走新 token
CA 轮换    新 CA 生成 → Central 双 CA 并存（服务端 cert 链含双 CA）→ agent 逐个
           信任新 CA 重签 → 旧 CA 退役。【Phase 4 实现，Phase 1 留字段 parent_cert_id/issuer】
```

**依据**：RFC-001 §5（token hash 存储、原子消费、CSR、私钥不过网、双向验证、revoke/re-enroll/CA 重叠）+ 1Panel `agent/middleware/certificate.go`（网络请求证书校验 + Proxy-Id 二次绑定思想 → Vesper 用 SAN agent_id 绑定取代文件指纹）+ mini-panel `internal/panelkey/`、更新验签（密钥管理习惯）。

**约束**：禁 `InsecureSkipVerify`（代码 review 卡点 + CI grep）；Central 地址带 fingerprint 提示；证书/私钥权限 0600；`vesper-agent diag` 只输出证书**元数据**（序列号/有效期/fingerprint），不输出私钥。

## 4. Agent 身份验证

**威胁**：伪造 agent 拨入 Central（冒充节点收任务/灌指标）；被吊销/换机的旧 agent 残留访问；同机多 agent 串号。

**设计**：

1. **身份 = 证书**：SAN URI `vesper://agent/<agent_id>` 是唯一身份源；mTLS 握手后服务端从 peer cert 提取 agent_id，**不信任消息体里自报的 node_id**（RFC-001 §5："danh tính node lấy từ phiên xác thực, không tin trường node_id tự khai"）。Hello 里的 agent_id 只做一致性断言，不一致 = 断流 + 安全审计。
2. **吊销表**：`agent_certificates.status` + Central 内存缓存（变更时失效）；每次**流建立**必查（流内不逐条查，吊销经"关流"生效——服务端发现 revoked 主动 Close）。
3. **Enrollment 绑定**：token 一次性（`consumed_at` 原子 UPDATE ... WHERE consumed_at IS NULL 判定影响行数）；token 只存 hash；TTL 到期作废；enroll 成功写审计（IP/hostname/证书指纹）。
4. **一机一 agent**：re-enroll 语义 = 同 server_id 新 agent 实例，`current_agent_id` 切换，旧实例证书标 `superseded`（宽限 24h 自动 revoked）——防"换机后旧机永生"。
5. **节点本地绑定**（可选加固，1Panel `.nodeProxyID` 思想）：agent.yml 可配 `expected_fingerprint`，Central 侧同样可配 `expected_agent_fingerprint` 做双向钉扎。默认关，高安模式开。

## 5. 凭据加密存储

**设计**（envelope encryption）：

```text
master.key（/etc/vesper/pki/master.key 0600 或 VESPER_MASTER_KEY env）
   └─ 加密每个 credential 的数据密钥 DEK（AES-256-GCM）
        └─ DEK 加密 secret 本体（AES-256-GCM，nonce 随机 12B 前置）
             AAD = "vesper:credential:v1:" + credential_id   ← 密文与记录绑定
```

- **AAD 绑定 id**：抄 1Panel `core/utils/encrypt/api_key.go` 的 `AAD = "api-key:v1:"+id` 模式——把 ciphertext 从 A 记录复制到 B 记录解不开（解密密文时对不上 AAD）。
- master.key 派生用 HKDF（info 带用途标签），不直接 SHA256 一把梭（1Panel 的 `sha256("1panel:api-key:v1:"+key)` 是够用的低配版，Vesper 上 HKDF 成本相同）。
- **传输**：凭据解密只发生在 **DispatchTask 组装瞬间**，明文只在 mTLS 流内的 task payload；Agent 侧 op 参数结构体持有，**journal 按字段名 redact**（黑名单 password/secret/token/key/passphrase/cert + op 声明 `SensitiveFields()` 追加）。
- **静态**：PG 里只有 `secret_enc`；备份含 DB 必须连 master.key 一起备（备份文档写明）；`vesper-central backup` 把 key 打进加密备份包（可选 passphrase）。
- **轮换**：master key 轮换 = 后台任务全量 rewrap（DEK 重加密），凭据数量级小（<1000），分钟级完成。
- API Key secret 同库同信封（`api_keys.secret_enc`），reveal 接口独立权限码 + 审计。

**残余风险**：Central 运行时内存/磁盘换页含明文（通用问题）；master.key 与 DB 同机泄露 = 凭据全泄 → 缓解：key 文件 0600 + 独立属主 + Phase 5 KMS/env 注入选项。

## 6. SSH 与 Web Terminal 授权

**威胁**：终端 = 授权 shell，是权限模型里最高危的按钮；WS 劫持/CSRF/越权开壳；会话无人负责。

**设计**：

1. **独立权限码** `terminal:exec`（不进任何默认角色，Owner 显式授予或自定义角色组合）+ 可选 **re-auth**（开会话前 60s 内的二次认证凭证，1Panel `utils/terminal/auth_lease.go` 租约思想：签发短 TTL lease，WS 握手带 lease）。
2. **链路授权点集中在 Central**（ARCHITECTURE §3.3）：浏览器 WS → Central 校验 {session/APIKey + terminal:exec + server grant + lease} → 才向 Agent 发 `TerminalOpen` → Agent pty 起壳。**Agent 侧不做浏览器认证**（只信控制流指令），节点不开端口，所以没有"终端直连绕过 Central 审计"的路径。
3. **WS 加固**：Origin 校验（1Panel `middleware/websocket_origin.go` 同款中间件）+ cookie SameSite + 握手时 CSRF 头校验（WS 握手也是 HTTP 请求）+ 每会话速率/帧大小上限。
4. **运行用户**：Phase 2 pty 由 **root Helper 派生**（run_as 默认 root，D11 双进程模型）+ 完整审计；**Phase 4 可选**：`terminal.user` 映射（映射到节点 system user，`su - <user>` 经 argv exec + pty），给"Operator 开终端但落不到 root"的路径。
5. **审计**：会话级必审（who/server/start/end/bytes）；命令级录制（pty ringbuf 抓行，开关 + 默认 7 天保留）——1Panel `utils/terminal/ringbuf.go` 的现成思路。录屏内容脱敏策略：默认全录 + 保留期短；不承诺"录到一切"。
6. **SSH 场景**（Vesper 管"到别人 SSH"而非"别人 SSH 进来"）：Git Deploy 的 deploy key、远程 DB、跨节点 scp 类备份走 **credentials 库的 ssh_key 类型**；`vesper-agent` 不默认开 sshd。节点自身 SSH 访问是运维自己的事（面板不接管，M8 之外）。
7. **会话模型（D5 修订）**：终端不复用任务管线——独立 `terminal_sessions` 实体（ARCHITECTURE §3.4）：租约（60s 单次消费、无续期、断开重连 = 新租约新会话）、idle 15min / absolute 4h 双超时、五路关闭收敛（客户端主动/超时/shell 退出/管理员 kill/agent 离线——close_reason 映射见 ARCHITECTURE §3.4）、close_reason 与字节计数入审计。授权判定集中在 Central 握手点；**pty 由 root Helper 派生**（run_as 默认 root，Phase 4 映射系统用户）。**拒绝即审计**（denied 事件同表同审计流）。

## 7. 任意 Shell 执行风险（全局纪律）

**威胁**：面板演化过程中有人图省事加一个 `exec` op / API 透传命令字符串 → 审计与权限模型整体作废。

**设计（制度 + 机制双保险）**：

1. **制度**：AGENTS.md §3 写死"新 op 必须声明七要素"（名称/参数 schema/风险级/特权级/锁键/回滚/审计模板）；PR review 卡点：diff 里出现 `exec.Command("sh"` / `bash -c` / `zsh -c` 即打回（CI grep 规则 `scripts/lint-no-shell.sh`：禁止 `sh -c`、`bash -c`，白名单机制审批）。
2. **机制**：
   - Agent 统一 `execx` 包：只暴露 `Run(ctx, name string, args []string, opts...)`，**argv 形态**，内部拒绝 name 含空格/shell 元字符、args 里出现 `-c` 开头组合的白名单外情况；返回截断的 stdout/stderr（上限）+ 超时 context。
   - 文件路径类 op（M7/compose/nginx）：`safepath` 包统一做 Clean + Jail 前缀判定 + symlink 解析后重判（mini-panel `internal/safedir/` 的存在证明这是必踩坑）。
   - 用户可控字符串进 argv 的每个点（域名/用户名/备注/标签）过 op 级 validator（mini-panel `Argv checks every value` 纪律）：正则白名单优先（mini-panel 的 `webUserRe = ^[a-z][a-z0-9_-]{0,31}$` 模式），不用黑名单。
3. **合法的命令执行入口只有三个**，全部具名+审计：
   - `cron` 计划任务（命令字符串是 op 参数，**必审 + 风险级 write+ + 可选审批**；agent 侧经 execx argv 执行，任务体本身可以复杂，但入口受控）；
   - `deploy.run` / `git.*`（固定 argv 序列，仓库/分支受 credentials 与 validator 约束）；
   - `terminal:exec`（显式最高权限，§6 全套）。
4. **兜底**：即使有人违规加了透传 op，Central 审计中间件对**所有** DispatchTask 落审计（op 名+参数 redacted），Agent journal 二次留痕——事后可追。

## 8. 任务幂等性

**设计**（ARCHITECTURE §6.2 的展开）：

1. `idempotency_key` 来源：客户端生成（UI 重试同 key）或 Central 派生（`hash(task draft + creator + minute bucket)`）；`tasks.idempotency_key UNIQUE`（PG）+ Agent `journal.idempotency_key UNIQUE`（SQLite）——**两端都挡**。
2. Agent 执行序：**先写 journal（state=received + key）再执行**；收到重复 Dispatch 查 journal：succeeded/running 直接回放状态/进度，不二次执行。
3. 重放语义：DispatchTask 重试（网络层）与人工重试（UI）都携带原 key；人工"强制重跑"= 新任务新 key + `force` 标记（审计）。
4. 破坏性 op 的幂等特例：`backup.restore`、`site.remove` 类**天然不幂等**——注册表标 `idempotent=false`，重复派发**拒绝**（`already-completed` 应答）而非重放，要重跑必须显式新任务。
5. reconcile：断连重连后 Agent 上报 `journal_seq` 差集（哪些任务在断连期间完成/失败/仍在跑），Central 以 **Agent journal 为准**校正任务状态（节点是执行真相源——RFC-001 §6 原则的任务面投影）。

## 9. 任务超时与重试

| 层 | 规则 |
|---|---|
| 派发 | Central 写 `deadline`（任务级）+ `timeout`（执行级）；DispatchTask 消息携带，Agent 侧 `context.WithDeadline` 强制执行（**不信任 Central 自觉**） |
| 步骤 | SubTask 级 timeout/retry/ignoreErr（1Panel `SubTask{Retry, Timeout, IgnoreErr}` 语义）；步骤超时 → 杀 context → 按回滚栈处理 |
| 重试判定 | `retryable` 由 op 注册表声明（幂等 or 可安全重入）；**重试预算**：默认 ≤3 次、指数退避 5s/30s/120s + jitter；`retryable=false` 的 op 失败即终态，人工决定 |
| 不自动重放 | 断线恢复只 **reconcile 状态**，不自动重发任务（RFC-001 §7："timeout/断连 ≠ 失败，标 unknown，重连查 journal；不自动 retry 破坏性操作"）——unknown 任务在 UI 显示"待确认"，人点重试才重发 |
| Central 侧 | dispatcher 捞起 pending 用 `SKIP LOCKED`（多 dispatcher 安全）；dispatched 但流断 → 30s 无进展回炉 pending（幂等键保证不双跑）；running 超 deadline×1.5 → 标 unknown + 发 CancelTask |
| TTL | 任务带 `ttl`（默认 24h）：过期未派发的自动 `expired`，防止 Central 恢复后洪泛 replay 昨天的任务 |

## 10. Agent 断线恢复

**场景矩阵与对策**：

| 断线位置 | 行为 |
|---|---|
| 空闲断线 | 指数退避重连（1s→2s→...→60s cap + jitter）；Central 3 心跳（45s）标 offline + SSE 广播；重连 Hello 即恢复 online |
| 任务 running 中断线 | Central：任务标 **unknown**（不是 failed）；Agent：journal 记录中断点；重连后 Agent 续跑（op 自身可恢复）或上报终态；Central 按 journal 差集 reconcile；UI 显示"连接中断，状态待确认"+ 重连后自动收敛 |
| 指标断线 | metrics.db 环形缓冲（50 万行/256MB/24h 先到先删）+ `upload_cursor` 位点续传；重连后按位点批量补报；超出保留量的旧数据丢弃（监控可容忍） |
| Central 重启 | Agent 全量重连；Hello 带 `last_journal_seq`，Central 下发**重放清单**（dispatched/running 未终态任务 + 各自幂等键）；Agent 按 journal 去重 |
| Central 任务积压 | dispatcher 限速（每流并发上限，默认 4）+ 队列公平（per-server 轮转），防 100 节点重连风暴打爆单流 |
| 脑裂/双实例 | 同 agent_id 两条流：Central **只保留后到流**（关旧流）+ 审计安全事件；Agent 侧文件锁（`/run/vesper-agent.lock`）防同机双进程 |
| 时钟偏移 | deadline 用单调时钟（Agent 侧 `time.Now` + monotonic）；跨机只对账不比较时钟；证书有效期校验容忍 5min skew（NTP 建议写进文档） |

## 11. 操作审计

**双写模型**：

1. **Central 审计**（`audit_logs`，PG）：
   - 来源四类：REST 中间件（声明式元数据：handler tag 声明 `audit=action 模板`——1Panel `@x-panel-log` swagger 注释思路的 Go tag 版）、任务终态回调（correlation_id 串联）、认证事件（登录/失败/锁定/APIKey 使用）、**agent_rootd 转发**（rootd JSONL 审计经 RootdAuditBatch 上行，source_event_id 去重，ADR-0011 规格补充）。
   - 字段：actor（user/api_key/system）、ip、source、server、action、target、params_redacted、result、duration、correlation_id。
   - 检索：actor/action/server/时间/相关性五维 + 导出 CSV/JSON。
   - 防篡改：分区 + 保留策略先行；**哈希链**（prev_hash）Phase 5 评估（写放大 vs 合规）。
2. **Agent journal**（SQLite，节点真相）：每次 op 执行记录（含 Central 审计可能因 unknown/reconcile 缺失的部分）；重连对账后 Central 补录。
3. **串联**：`correlation_id` 从 REST 请求生成，贯穿 DispatchTask → 任务 → 审计 → agent journal（journal 存 correlation_id），一键从审计跳任务、从任务跳节点日志。
4. **敏感面**：审计写失败**不阻断业务**（mini-panel ctl Audit 钩子语义："A failure to write it is the business of Audit"）但落本地 error log + 指标计数；审计表自身访问权限 `audit:read`。

## 12. Agent 升级安全

**威胁**：升级通道 = 最高权限的远程代码投递路径（升级服务器被投毒 / 中间人 / 降级攻击 / 半升级状态）。

**设计**：

1. **产物签名**：release 资产 = 二进制 + `SHA256SUMS` + **cosign（或 minisign）签名**，签名公钥 **编译进二进制**（mini-panel 模式："a release is installed only when its signature matches the key built into the program"，`internal/update/` + `minisig/` + README 描述）；下载 → 校验 SHA256 → 验签 → 原子替换（写临时文件 + rename + 保留上一版 `.prev`）。
2. **通道**：升级指令经 mTLS 控制流下发（`UpgradeAgent{version, url, sha256, sig}`），产物从 Central 内置的 release 缓存或 GitHub release 拉取——**URL 只接受 https 且域名白名单**（github.com / api.github.com / 自建）。
3. **版本与能力协商**：Hello 带 `protocol_version` + `capabilities`；Central 派发前检查 op 兼容性（旧 agent 不接新 op）；**协议兼容窗口**：N/N-1 两个协议版本互操作（Phase 5 灰度时必需）。
4. **迁移安全**：升级前 agent 自动备份三库（`task.db`/`metrics.db` 滚动 + `vesper.db` 快照）；schema 迁移 append-only（新迁移只追加，旧二进制读新库的**已知兼容规则**写进迁移规范：加列可、改语义需双写期）；迁移失败 = 保留 `.prev` 二进制 + 回滚库文件。
5. **灰度**：server_groups 圈 canary 组 → 逐组推进 → 失败暂停 + 一键回退（`vesper-agent upgrade --rollback`）；升级事件全审计。
6. **Central 升级**：`vesper-central` 同套签名校验；`migrate` 子命令先行（PG dump 备份 → migrate → 起服务）；Docker 镜像同 digest 校验。
7. **降级保护**：agent 记录 `min_supported_version`，低于它的 Central 拒绝派发新 op（只读兼容）。
8. **双 unit 同版本**：vesper-agent 与 vesper-root 是同一二进制的两个模式，升级必须同版本——安装器原子替换二进制后**先起 rootd、再起 agent**（避免 helper-unavailable 窗口）；agent 对 helper-unavailable 做退避静默（不刷屏报错）；版本不一致（人为误操作）时 agent 心跳上报 `helper_version_mismatch` 安全事件。

## 13. 安全控制汇总表（Phase 归属）

| # | 控制 | Phase |
|---|---|---|
| 1 | op 注册表 + 风险级 + execx argv 纪律 + CI no-shell lint | 1 |
| 1b | **双进程分权**：vesper-agent(低权) + root Helper（UDS gRPC + SO_PEERCRED 白名单 + 二次校验 + root 审计 + 串行化） | 1 骨架 / 2–4 op 迁入 |
| 2 | enrollment token（hash/TTL/原子消费）+ mTLS + 证书生命周期 | 1 |
| 3 | session/CSRF/throttle + RBAC 权限码 + 审计中间件 | 1 |
| 4 | 任务幂等/journal/reconcile/超时/锁 + DispatchTask 必应答 | 1–2 |
| 5 | credentials envelope 加密 + redact | 1（基础）/4（全量） |
| 6 | Docker socket 策略 + 特权参数权限码 + agent 用户不进 docker 组 | 2 |
| 7 | 文件 jail + safepath + 符号链接重判 | 2 |
| 8 | terminal:exec + 租约 + **独立会话模型**（双超时/五路关闭/审计）+ WS Origin | 2 |
| 9 | 节点侧 ops.deny/require_reauth 本地策略（agent.yml + rootd.yml 两层） | 2（框架）/4（UI） |
| 10 | 证书自动轮换 + CA 双活 | 4 |
| 11 | 升级签名/灰度/回滚（双 unit 编排） | 5 |
| 12 | 审计哈希链 / KMS / re-auth 全面化 / Passkey / rootd fuzz | 5 |

## 14. 威胁建模速查（STRIDE 摘要）

| 面 | Spoofing | Tampering | Repudiation | Info disclosure | DoS | Elevation |
|---|---|---|---|---|---|---|
| enrollment | token 重放→hash+TTL+原子消费 | CSR 投毒→hint 校验+审批 | 无审计→enroll 审计 | token 泄露→10min+一次性 | 重连风暴→退避+jitter+限速 | — |
| 控制流 | 伪 agent→证书 SAN+吊销表 | 指令篡改→mTLS+journal 对账 | 无痕→双写审计 | 指标/任务参数→mTLS+redact | 流洪泛→帧上限+背压 | op 提权→注册表+风险级+本地 deny |
| REST | 会话劫持→HttpOnly+SameSite+CSRF+throttle | 参数注入→validator+safepath | 删审计→audit:read 独立+导出+链(评估) | APIKey 泄露→签名不传明文+IP 白名单+过期 | 登录爆破→throttle+锁定 | 越权→权限码×scope 双维判定 |
| 节点 | — | 二进制替换→签名+SHA256 | journal 删改→0600+Central 对账 | DB/密钥文件→0600+envelope | 磁盘满→保留清理+告警 | docker.sock→§2 策略 |
| 节点 Helper | 伪调用→**SO_PEERCRED 内核身份 + uid 白名单** | 帧篡改→UDS 本地 0660 + proto 解码 + 二次校验 | 删 root 审计→0600 root 属主 + Central 对账 | 参数含密→journal redact + UDS 内存态 | rootd 挂→systemd 拉起 + helper-unavailable 快速失败降级 | root op 提权→清单边界 + 风险级 + 本地 deny |