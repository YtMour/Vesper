# ADR-0011 — Agent 权限架构：低权限主进程 + Privileged Helper 双进程

- **状态**：Proposed（**R1 修订**：R0 原案"root 单进程 + 注册表"改为双进程，待最终签署）
- **日期**：2026-12-22
- **相关**：ARCHITECTURE.md §2.3、SECURITY_DESIGN.md §1/§2/§14、TECH_STACK.md §2/§5、REFERENCE_ANALYSIS.md §I.4/Part V

## 背景

R0 原案：Agent 以 root 单进程运行，靠 typed op 注册表 + 风险分级 + 审计纪律收敛风险，mini-panel 式 root helper 拆分留作 Phase 5 可选。R1 评审推翻：**不直接以 root 单进程作为最终架构**——主进程尽量低权限，独立 Privileged Helper 负责必须 root 的操作，两者经 Unix Domain Socket 通信，SO_PEERCRED 验证调用者，Helper 只允许固定 typed operations，禁止通用 shell，高风险操作加参数验证与审计。蓝本是 mini-panel 的 `mpn web`（非 root）/`mpn root`（root）双进程模型（`internal/ctl/transport.go`：SO_PEERCRED uid 白名单、变更串行、stdin 传密、root 侧审计钩子）。

## 决策

1. **进程拓扑**：同一二进制 `vesper-agent` 双模式——`serve`（主进程，用户 `vesper-agent` 系统账户）+ `root-serve`（Helper，root）；两个 systemd unit（`vesper-agent.service` / `vesper-root.service`），安装器一次放置二进制并创建低权用户。
2. **通道**：UDS `/run/vesper/root.sock`（目录 0755，socket 0660 root:vesper-agent），承载 **gRPC-over-UDS**，复用 buf 生成的同一套 op 参数 message（`PrivilegedService.Invoke` / `InvokeStream`）。socket 归属：目录由 systemd `RuntimeDirectory=vesper` 创建，rootd 启动时建 socket 并 chmod 0660 root:vesper-agent。
3. **身份**：Helper 每连接取 **SO_PEERCRED**（`x/sys/ucred`，内核保证不可伪造），uid 必须命中 `/etc/vesper/rootd.yml`（0600 root）白名单（默认仅 vesper-agent uid）；无 token 无 TLS——文件权限 + 内核身份即认证。
4. **固定 typed op 清单**：注册表每 op 声明 `privilege: agent | root`；**Helper 只认自己清单内的 op**；主进程被完全攻陷时，攻击者能力边界 = Helper 清单 + 每 op 参数 schema。**无通用 shell 接口**（execx argv 纪律两侧通用）。
5. **二次校验**：Helper 侧独立重跑参数 domain 校验（不信任主进程），mini-panel "every value is checked again" 纪律。
6. **高风险加验证与审计**：destructive 级 op 在 Helper 侧过 jail 重判/正则白名单/锁键串行；Helper 写 **rootd 本地 append-only 审计**（`/var/log/vesper/rootd/audit-*.jsonl`，0600 root 属主——不写 agent 的 vesper.db，保单写者纪律），agent tail + offset 游标转发 Central；root 面留痕不依赖主进程诚实（取证兜底 = 磁盘 root 属主文件；rootd 直推留 Phase 5）。
7. **并发模型**：变更类 op 按锁键串行（mini-panel Server.mu 同理）；`InvokeStream`（进度/终端字节）独立并发通道，per-session 上限。
8. **Docker 不进组**：vesper-agent 用户不进 docker 组（进组 = root 等价）；docker/compose op 全标 root 经 Helper。
9. **故障域**：rootd 挂 → root op 快速失败 `helper-unavailable`（退避静默），非特权功能照常；心跳上报 Helper 健康与版本一致性。rootd 重启 → 终端会话 stream EOF → agent 逐会话关闭（shell_exit + helper_restarted 审计标记）；**rootd 启动清扫孤儿 pty**（pid 记录，ADR-0005 §9）。

**复杂度评估**：UDS gRPC server/client + peer cred + 白名单 + 串行化 + root 审计 ≈ **800–1200 LOC**；op 实现只写一份（注册表路由），逐 op 边际成本 ≈ 0；Phase 1 增量 **+1–1.5 周**；热点在终端流式双通道、双进程故障语义、测试矩阵（peer 伪造/序列化竞争）、双 unit 安装编排。

## 理由

- **最小权限的实质**：主进程是攻陷概率最高面（解析最多外部输入：gRPC 帧、任务参数、指标、文件流），root 单进程把它的最坏后果放大到全网 root；分权后主进程被攻陷 = 普通用户 + Helper 清单边界。
- **SO_PEERCRED 是内核担保**：比 token/文件指纹强一个量级（1Panel Proxy-Id 文件可被改，mini-panel uid 不可伪造）。
- **Helper 代码面极薄**：与主进程共享 ops 包，只加"验 peer/校验/执行/审计"四件事——不是新攻击面类别，是受控入口。
- **注册表 review 升级为安全卡点**：新 root op = 新攻击面，七要素（名称/参数 schema/风险级/特权级/锁键/回滚/审计模板）+ Helper 校验测试缺一不可——制度有了物理载体。
- 参考项目已验证：mini-panel 双进程跑在真实 VPS 生态上（SO_PEERCRED/串行/stdin 传密全在生产）。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| root 单进程 + 注册表纪律（R0 原案） | 可行但 root 常驻面大、docker.sock 天然可达、审计依赖主进程诚实；R1 评审判定分权收益 > +1.5 周成本 |
| net/rpc + JSON over UDS（mini-panel 原形态） | 手搓信封/超时/流式；gRPC-over-UDS 复用契约零新序列化 |
| 每 op sudo 提权（sudoers 白名单命令） | sudoers 粒度 = 命令行前缀，参数注入面大；审计散在 sudo log |
| Helper 独立二进制/独立代码库 | 代码漂移风险；同二进制双模式保证原子升级与共享 ops |
| vesper-agent 进 docker 组 | 进组即 root 等价，分权作废 |
| Capability 拆分（CAP_DAC_OVERRIDE 等细粒度） | Phase 1 就拆会拖慢基座；留 Phase 5 精细化（rootd 仍全 root 起步） |

## 影响

- **注册表**：`privilege` 列成为 op 元数据必填；root op 需 Helper 校验测试（七要素 +1）。
- **代码**：agent internal 新增 `rootd/`、`helper/`；executor 透明代理。
- **部署**：installer 创建 vesper-agent 用户 + `/run/vesper/` + 双 unit + rootd.yml；升级双 unit 编排（先 rootd 后 agent，SECURITY §12.8）。
- **测试**：伪 uid peer 测试进集成矩阵；helper-unavailable 降级测试；root op 迁移逐域回归。
- **安全文档**：SECURITY §1 重写、§2 docker 策略、§13/§14 更新。

## 实施阶段

- **Phase 1**：双进程骨架（UDS gRPC、SO_PEERCRED 白名单、二次校验、串行化、root 审计、systemd×2、安装器建用户）+ `helper.ping` + 测试 canary op；业务 ops 全非特权，验证代理链路。
- **Phase 2**：docker/compose/systemd/pty(终端)/jail 外文件写迁入 Helper。
- **Phase 3**：nginx/site/ssl/git/db 特权 op 迁入。
- **Phase 4**：backup/restore（受保护目录、S3 凭据注入）。
- **Phase 5**：可选精细化——AmbientCapabilities 拆权、secret side-channel、per-class socket、资源限额、rootd fuzz。