# ADR-0015 — 备份远端：Storage Provider 接口先行（Local + S3Compatible）

- **状态**：Proposed（**R1 修订**：R0 原案"S3 兼容 SDK 直接上"改为接口先行，待最终签署）
- **日期**：2026-12-22
- **相关**：MODULE_DESIGN.md M14、TECH_STACK.md §5、DEVELOPMENT_ROADMAP.md Phase 4

## 背景

备份有两层：Central 自备份（PG dump + pki + config）与节点备份任务（compose/站点/DB/卷 → 远端）。R0 原案直接绑 S3 兼容 SDK（minio client 或 aws sdk v2）。R1 评审：**先设计 Backup Storage Provider 接口，至少 LocalStorage + S3Compatible 两种实现，业务逻辑放 Phase 4**。参考教训：mini-panel 用 rclone 覆盖全部远端，代价是拖进整片云 SDK 的 indirect 依赖树；1Panel 备份模块直接绑本地目录 + 单一远端形态。

## 决策

1. **接口**（共享 Go 语义；**拓扑**：S3Compatible 与 Central 自备份跑在 Central 侧 `internal/storage`；节点本地备份经 Helper 用 LocalStorage；节点远端备份由节点流向 Central 中转——替代方案 4）：

   ```go
   type Provider interface {
       Name() string
       Put(ctx context.Context, key string, r io.Reader, size int64) (ObjectInfo, error)
       Get(ctx context.Context, key string) (io.ReadCloser, error)
       List(ctx context.Context, prefix string) ([]ObjectInfo, error)
       Delete(ctx context.Context, key string) error
       Stat(ctx context.Context, key string) (ObjectInfo, error)
       Capabilities() Capabilities // multipart / range-get / server-side-encrypt / max-object-size
   }
   ```

2. **实现**：
   - `LocalStorage`：根目录 jail（路径穿越防护同 safepath 纪律）+ tmp 文件 + `rename` 原子写 + fsync 语义可配；开发/测试/自托管小场景默认。
   - `S3Compatible`：endpoint/url-style(path)/region/签名版本可配，覆盖 MinIO、Cloudflare R2、Backblaze B2、阿里云 OSS、AWS S3；凭据走 credentials 库（envelope 加密）；**SDK 首选 aws-sdk-go-v2 s3**（官方、维护最稳），minio-go 作备选（许可与依赖面更轻但社区节奏放缓——Phase 4 落地前复核）。
3. **密钥与配置**：provider 配置（类型/endpoint/bucket/prefix/凭据引用）进 settings/credentials；备份对象 key 规范 `vesper/<scope>/<server>/<backup-id>/...` + MANIFEST（文件清单 + SHA256 + 签名——mini-panel `internal/backup/` 模式）。**大文件**：流式 Put + provider 内部 multipart（Capabilities 声明）；恢复走 range-get + MANIFEST SHA256 逐文件校验。
4. **健康检查**：provider `Stat` 探测 + 定期 `Put` 心跳对象（Phase 4）。
5. **业务与接口分离**：接口 + LocalStorage Phase 1/2 落地（开发、测试、Dogfood 全用 Local）；S3Compatible + 备份业务（策略/恢复向导/MANIFEST 校验）Phase 4。

## 理由

- **接口隔离依赖树**：S3 SDK 只被 S3Compatible 实现 import；LocalStorage 零依赖让单元测试/集成测试不碰网络（testcontainers 也不够——直接文件系统断言）。
- **可测试性**：备份/恢复的验收（MANIFEST 校验、断点、并发锁）在 Local 上跑全量用例，S3 只测协议适配层。
- **用户场景**：自托管用户大量只有本地/NAS/MinIO，不是人人有 S3——Local 是一等公民不是测试桩。
- **rclone 教训**：mini-panel 的依赖树证明"一个 CLI 覆盖所有远端"的税有多重；Vesper 只要 Put/Get/List/Delete/Stat 五个动词，接口化后远端扩展 = 加一个实现。

## 替代方案

| 方案 | 否决理由 |
|---|---|
| 直接写死 S3 SDK（R0 原案） | Local 用户被迫起 MinIO；测试要 mock 整个 S3 协议；依赖树绑死 |
| rclone sidecar（mini-panel 路线） | 依赖树巨大；exec 边界丢类型；错误分类难——接口化后 rclone 可作第三实现（Phase 5+ 再议） |
| restic（内容寻址去重） | 去重收益在"多机同镜像"场景才显现；Phase 4 先做 tar+压缩的朴素备份，restic 留作增强 |
| 节点直推远端（Agent 持 S3 凭据） | 凭据下发全网节点，Central 被攻陷面扩大；经 Central 中转 + Provider 凭据单点更收敛（大文件流控见 ADR-0004 同款机制） |

## 影响

- `internal/storage/`（接口 + Local + S3）Phase 1 定型接口、Phase 2 Local 实现、Phase 4 S3 + 业务。
- credentials 库新增 `s3` 类型（access_key/secret/endpoint 字段组，redact 规则）。
- 备份任务对象模型：`backup_jobs`/`backup_sets`/`backup_objects`（MANIFEST 落 PG）Phase 4。
- 恢复向导依赖 MANIFEST 签名校验（防篡改备份——AGPL 时代的运维现实）。

## 实施阶段

- **Phase 1**：接口定义进 `internal/storage`（类型 + 文档 + 能力探测语义）。
- **Phase 2**：LocalStorage 实现 + 全量接口测试（文件 jail、原子写、并发）。
- **Phase 4**：S3Compatible（aws-sdk-go-v2）+ 备份业务（策略/任务/恢复向导/MANIFEST 签名）+ provider 健康检查 + 凭据 UI。
- **Phase 5+**：rclone/restic 第三实现评估、分块上传调优、跨 region 复制策略。

---

## 规格补充：LocalStorage（Owner 签署准备，2026-12-22）

### 固定根目录

- 配置单点：`storage.local.root`（Central 侧默认 `/var/lib/vesper/backups`；节点侧经 Helper 用同配置项，默认同路径）。**进程启动时固定**，运行期不可变；Provider 接口没有 per-call root 参数。
- 根目录权限 0750（属主 = 进程运行用户）；内部布局：`<root>/<key>` + `<root>/.tmp/`（原子写暂存，与根同文件系统——rename 原子性的前提）。

### 对象 ID 映射

- **key 即对象 ID**（无独立对象表）：key 由 Central 备份服务从元数据构造 `vesper/<scope>/<server_id>/<backup_id>/...`（backup_id = UUIDv7，天然不撞）；LocalStorage **不解析 key 语义**，只做字符集 + jail 校验。
- MANIFEST 固定位于 `<key>/MANIFEST`；List 按前缀 walk，返回相对 key（排序稳定）。

### 路径穿越防护（五道闸，全部在 LocalStorage 内部）

1. **接口层禁令**：Provider 五动词只收 `key string`，**无路径参数**——调用方传不了绝对路径（接口即边界）。
2. 字符集白名单：key 段仅 `[A-Za-z0-9._-]`；拒绝 NUL/反斜杠/空段/`.`/`..` 段/绝对前缀。
3. `filepath.Clean` 后与根做 **prefix 判定**（`<root>/` 含分隔符）。
4. symlink 纪律：逐段 Lstat walk，任何软链越界即拒（末段可 O_NOFOLLOW）。
5. 越界 = `ErrObjectPath` 协议错误（非 panic）+ 审计事件。

### 覆盖策略

- Put = **create-or-replace，原子**：写 `<root>/.tmp/<rand>.part` → fsync → `rename`（同 fs 原子替换）；size 已知则预检磁盘余量（Capabilities.max_object_size 语义）。
- 约定层面备份流**只增不改**（backup_id 唯一）；覆盖只发生在重跑同名 backup-id 的修复场景——覆盖写审计事件。
- Delete = unlink + 空目录自下而上 prune；Stat 返回 size/mtime。

### 权限边界

- 节点侧：Helper（root）经 LocalStorage 写 `/var/lib/vesper/backups`，目录属主 root 0750；节点备份对象**不经过主进程**。
- Central 侧：Central 进程用户 0750 自持。
- **禁止调用方直接传任意系统绝对路径**（第 1 闸）；jail 外对象只可能来自磁盘手工放置——List 按 key walk 不会漏出根外。

### DP-3：对象 ID 形态（多方案，待 owner 确认）

| 方案 | 利 | 弊 |
|---|---|---|
| **key 即 ID**（倾向） | 零额外表；key 可读可审计；S3 语义对齐 | 改 key 规则 = 改存储路径（版本化前缀可破） |
| 不透明 object_id + 映射表 | 路径规则可自由演进 | 多一张表 + 一次 join；单人项目收益薄 |

**倾向 key 即 ID**；映射表留作 Phase 5+ 存储迁移需求出现时再加。