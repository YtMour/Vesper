import { useState } from "react";
import { useAuth } from "../stores/auth";
import { useUi } from "../stores/ui";
import { errMessage } from "../lib/api";
import { fmtBytes, fmtEpoch, fmtTime } from "../lib/format";
import {
  useDockerImageInspect,
  useDockerImages,
  useDockerNetworks,
  useDockerPost,
  useDockerVolumes,
} from "../lib/hooks";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  Dialog,
  EmptyState,
  ErrorState,
  Input,
  LoadingRow,
  Menu,
  Mono,
  Table,
  Td,
  Th,
  Tr,
} from "./ui";

// docker-tabs.tsx — M2.1.5: Images / Networks / Volumes tabs. Every
// mutation is a typed op through the same
// task envelope as the container actions; the four removes are
// destructive rootd-side (intent-first audit pair) and get a
// ConfirmDialog here.

const enc = encodeURIComponent;

// ---- Images ------------------------------------------------------------------

export function ImagesTab({ serverId }: { serverId: string }) {
  const can = useAuth((s) => s.can);
  const images = useDockerImages(serverId);
  const post = useDockerPost(serverId, [["docker", "images", serverId]]);
  const toast = useUi((s) => s.toast);
  const canAdmin = can("docker:admin");

  const [pullOpen, setPullOpen] = useState(false);
  const [pullRef, setPullRef] = useState("");
  const [pruning, setPruning] = useState(false);
  const [inspectTarget, setInspectTarget] = useState<string | null>(null);
  const [removeTarget, setRemoveTarget] = useState<string | null>(null);
  const inspect = useDockerImageInspect(serverId, inspectTarget ?? undefined);

  const doPull = () => {
    const ref = pullRef.trim();
    if (!ref) return;
    post.mutate(
      { path: "/docker/images/pull", body: { reference: ref } },
      {
        onSuccess: (r) => {
          const res = r as { status?: string };
          toast("拉取完成", "success", res.status ?? ref);
          setPullOpen(false);
          setPullRef("");
        },
        onError: (e) => toast(`拉取 ${ref} 失败`, "error", errMessage(e)),
      },
    );
  };

  const doRemove = () => {
    if (!removeTarget) return;
    post.mutate(
      { path: `/docker/images/${enc(removeTarget)}/remove`, body: { force: false } },
      {
        onSuccess: () => {
          toast(`已移除 ${removeTarget}`, "success");
          setRemoveTarget(null);
        },
        onError: (e) => toast("移除失败", "error", errMessage(e)),
      },
    );
  };

  return (
    <Card>
      <CardHeader
        title="镜像"
        action={
          <span className="flex gap-2">
            {canAdmin && (
              <Button variant="outline" size="sm" onClick={() => setPruning(true)}>
                清理悬空镜像
              </Button>
            )}
            {canAdmin && (
              <Button variant="outline" size="sm" onClick={() => setPullOpen(true)}>
                拉取镜像
              </Button>
            )}
          </span>
        }
      />
      <Table>
        <thead>
          <tr>
            <Th>镜像</Th>
            <Th className="w-28">大小</Th>
            <Th className="w-44">创建</Th>
            <Th className="w-24">容器</Th>
            <Th className="w-16" />
          </tr>
        </thead>
        <tbody>
          {images.isLoading && <LoadingRow colSpan={5} />}
          {images.error && (
            <tr>
              <td colSpan={5}>
                <ErrorState error={images.error} onRetry={() => void images.refetch()} />
              </td>
            </tr>
          )}
          {images.data?.length === 0 && (
            <tr>
              <td colSpan={5}>
                <EmptyState title="暂无镜像" hint="拉取一个开始" />
              </td>
            </tr>
          )}
          {images.data?.map((im) => {
            const label = im.tags?.length ? im.tags.join(", ") : im.id;
            return (
              <Tr key={im.id}>
                <Td>
                  <div className="flex flex-col">
                    <span className="max-w-md truncate text-sm">{label}</span>
                    <Mono className="text-[11px] text-muted-text">{im.id}</Mono>
                  </div>
                </Td>
                <Td className="tabular-nums">{fmtBytes(Number(im.size))}</Td>
                <Td className="text-muted-foreground">{fmtEpoch(im.created)}</Td>
                <Td className="tabular-nums">{im.containers}</Td>
                <Td>
                  {canAdmin && (
                    <Menu
                      trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                      items={[
                        { label: "详情", onClick: () => setInspectTarget(im.tags?.[0] ?? im.id) },
                        {
                          label: "移除",
                          danger: true,
                          onClick: () => setRemoveTarget(im.tags?.[0] ?? im.id),
                        },
                      ]}
                    />
                  )}
                </Td>
              </Tr>
            );
          })}
        </tbody>
      </Table>

      <Dialog
        open={pullOpen}
        onClose={() => setPullOpen(false)}
        title="拉取镜像"
        footer={
          <>
            <Button variant="ghost" onClick={() => setPullOpen(false)} disabled={post.isPending}>
              取消
            </Button>
            <Button variant="primary" onClick={doPull} disabled={post.isPending || !pullRef.trim()}>
              {post.isPending && <span className="mr-1.5 inline-block size-3 animate-spin rounded-full border-2 border-current border-t-transparent" />}
              {post.isPending ? "拉取中…" : "拉取"}
            </Button>
          </>
        }
      >
        <label className="mb-1.5 block text-xs text-muted-foreground">镜像引用</label>
        <Input
          placeholder="nginx:alpine / registry.local/app:v1"
          value={pullRef}
          onChange={(e) => setPullRef(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && doPull()}
          autoFocus
        />
        <p className="mt-2 text-xs text-muted-text">大镜像要几分钟——任务在后台跑，超时去任务中心看。</p>
      </Dialog>

      <Dialog
        open={inspectTarget !== null}
        onClose={() => setInspectTarget(null)}
        title={<Mono>{inspectTarget ?? ""}</Mono>}
        width="max-w-lg"
      >
        {inspect.isLoading && <LoadingRow colSpan={1} label="读取 inspect…" />}
        {inspect.error && <ErrorState error={inspect.error} onRetry={() => void inspect.refetch()} />}
        {inspect.data && (
          <div className="space-y-2 text-sm">
            <div className="flex justify-between"><span className="text-muted-foreground">ID</span><Mono>{inspect.data.id}</Mono></div>
            <div className="flex justify-between"><span className="text-muted-foreground">Tags</span><span>{inspect.data.tags?.join(", ") ?? "—"}</span></div>
            <div className="flex justify-between"><span className="text-muted-foreground">Digests</span><span className="max-w-xs truncate">{inspect.data.repoDigests?.join(", ") ?? "—"}</span></div>
            <div className="flex justify-between"><span className="text-muted-foreground">Created</span><span>{inspect.data.created}</span></div>
            <div className="flex justify-between"><span className="text-muted-foreground">Size</span><span className="tabular-nums">{fmtBytes(Number(inspect.data.size))}</span></div>
            <div className="flex justify-between"><span className="text-muted-foreground">Platform</span><span>{inspect.data.os}/{inspect.data.architecture}</span></div>
            <div className="flex justify-between"><span className="text-muted-foreground">Docker Version</span><span>{inspect.data.dockerVersion || "—"}</span></div>
            <div className="flex justify-between"><span className="text-muted-foreground">Parent</span><Mono>{inspect.data.parent || "—"}</Mono></div>
          </div>
        )}
      </Dialog>

      <ConfirmDialog
        open={removeTarget !== null}
        onClose={() => setRemoveTarget(null)}
        onConfirm={doRemove}
        busy={post.isPending}
        title="移除镜像"
        confirmLabel="移除"
        description={
          <>
            移除 <Mono>{removeTarget}</Mono> —— 有容器引用时需要 force（daemon 会拒绝非 force）。这是 destructive op，rootd 走 intent-first 审计。
          </>
        }
      />

      <ConfirmDialog
        open={pruning}
        onClose={() => setPruning(false)}
        onConfirm={() => {
          post.mutate(
            { path: "/docker/images/prune", body: { force: true } },
            {
              onSuccess: (r) => {
                const res = r as { ids?: string[] } | undefined;
                toast(`已清理 ${res?.ids?.length ?? 0} 个悬空镜像`, "success");
                setPruning(false);
                void images.refetch();
              },
              onError: (e) => toast("清理失败", "error", errMessage(e)),
            },
          );
        }}
        busy={post.isPending}
        title="清理悬空镜像"
        confirmLabel="清理"
        description="删除所有 <none>:<none> 悬空镜像（docker image prune -f）。被容器引用的会跳过。"
      />
    </Card>
  );
}

// ---- Networks ------------------------------------------------------------------

export function NetworksTab({ serverId }: { serverId: string }) {
  const can = useAuth((s) => s.can);
  const networks = useDockerNetworks(serverId);
  const post = useDockerPost(serverId, [["docker", "networks", serverId]]);
  const toast = useUi((s) => s.toast);
  const canAdmin = can("docker:admin");

  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [subnet, setSubnet] = useState("");
  const [removeTarget, setRemoveTarget] = useState<string | null>(null);

  const doCreate = () => {
    const n = name.trim();
    if (!n) return;
    post.mutate(
      { path: "/docker/networks", body: { name: n, driver: "bridge", subnet: subnet.trim() } },
      {
        onSuccess: () => {
          toast(`网络 ${n} 已创建`, "success");
          setCreateOpen(false);
          setName("");
          setSubnet("");
        },
        onError: (e) => toast("创建失败", "error", errMessage(e)),
      },
    );
  };

  const doRemove = () => {
    if (!removeTarget) return;
    post.mutate(
      { path: `/docker/networks/${enc(removeTarget)}/remove` },
      {
        onSuccess: () => {
          toast(`网络 ${removeTarget} 已移除`, "success");
          setRemoveTarget(null);
        },
        onError: (e) => toast("移除失败", "error", errMessage(e)),
      },
    );
  };

  return (
    <Card>
      <CardHeader
        title="网络"
        action={
          canAdmin && (
            <Button variant="outline" size="sm" onClick={() => setCreateOpen(true)}>
              创建网络
            </Button>
          )
        }
      />
      <Table>
        <thead>
          <tr>
            <Th>名称</Th>
            <Th className="w-32">ID</Th>
            <Th className="w-24">Driver</Th>
            <Th className="w-24">Scope</Th>
            <Th className="w-24">创建</Th>
            <Th className="w-16" />
          </tr>
        </thead>
        <tbody>
          {networks.isLoading && <LoadingRow colSpan={6} />}
          {networks.error && (
            <tr>
              <td colSpan={6}>
                <ErrorState error={networks.error} onRetry={() => void networks.refetch()} />
              </td>
            </tr>
          )}
          {networks.data?.length === 0 && (
            <tr>
              <td colSpan={6}>
                <EmptyState title="暂无网络" />
              </td>
            </tr>
          )}
          {networks.data?.map((n) => (
            <Tr key={n.id}>
              <Td>
                <div className="flex items-center gap-2">
                  <span className="text-sm">{n.name}</span>
                  {n.internal && <Badge tone="muted">internal</Badge>}
                </div>
              </Td>
              <Td><Mono className="text-xs">{n.id}</Mono></Td>
              <Td>{n.driver}</Td>
              <Td>{n.scope}</Td>
              <Td className="text-muted-foreground">{fmtTime(n.created)}</Td>
              <Td>
                {canAdmin && !["host", "none"].includes(n.name) && (
                  <Menu
                    trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                    items={[{ label: "移除", danger: true, onClick: () => setRemoveTarget(n.name) }]}
                  />
                )}
              </Td>
            </Tr>
          ))}
        </tbody>
      </Table>

      <Dialog
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title="创建网络"
        footer={
          <>
            <Button variant="ghost" onClick={() => setCreateOpen(false)} disabled={post.isPending}>取消</Button>
            <Button variant="primary" onClick={doCreate} disabled={post.isPending || !name.trim()}>
              {post.isPending ? "创建中…" : "创建"}
            </Button>
          </>
        }
      >
        <label className="mb-1.5 block text-xs text-muted-foreground">名称</label>
        <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="vesper-net" autoFocus />
        <label className="mb-1.5 mt-3 block text-xs text-muted-foreground">子网（可选，CIDR）</label>
        <Input value={subnet} onChange={(e) => setSubnet(e.target.value)} placeholder="172.28.0.0/16" />
      </Dialog>

      <ConfirmDialog
        open={removeTarget !== null}
        onClose={() => setRemoveTarget(null)}
        onConfirm={doRemove}
        busy={post.isPending}
        title="移除网络"
        confirmLabel="移除"
        description={<>移除网络 <Mono>{removeTarget}</Mono> —— 有容器挂着时 daemon 会拒绝。destructive op。</>}
      />
    </Card>
  );
}

// ---- Volumes ---------------------------------------------------------------------

export function VolumesTab({ serverId }: { serverId: string }) {
  const can = useAuth((s) => s.can);
  const volumes = useDockerVolumes(serverId);
  const post = useDockerPost(serverId, [["docker", "volumes", serverId]]);
  const toast = useUi((s) => s.toast);
  const canAdmin = can("docker:admin");

  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [removeTarget, setRemoveTarget] = useState<string | null>(null);

  const doCreate = () => {
    const n = name.trim();
    if (!n) return;
    post.mutate(
      { path: "/docker/volumes", body: { name: n } },
      {
        onSuccess: () => {
          toast(`卷 ${n} 已创建`, "success");
          setCreateOpen(false);
          setName("");
        },
        onError: (e) => toast("创建失败", "error", errMessage(e)),
      },
    );
  };

  const doRemove = () => {
    if (!removeTarget) return;
    post.mutate(
      { path: `/docker/volumes/${enc(removeTarget)}/remove`, body: { force: false } },
      {
        onSuccess: () => {
          toast(`卷 ${removeTarget} 已移除`, "success");
          setRemoveTarget(null);
        },
        onError: (e) => toast("移除失败", "error", errMessage(e)),
      },
    );
  };

  return (
    <Card>
      <CardHeader
        title="卷"
        action={
          canAdmin && (
            <Button variant="outline" size="sm" onClick={() => setCreateOpen(true)}>
              创建卷
            </Button>
          )
        }
      />
      <Table>
        <thead>
          <tr>
            <Th>名称</Th>
            <Th className="w-24">Driver</Th>
            <Th>挂载点</Th>
            <Th className="w-44">创建</Th>
            <Th className="w-16" />
          </tr>
        </thead>
        <tbody>
          {volumes.isLoading && <LoadingRow colSpan={5} />}
          {volumes.error && (
            <tr>
              <td colSpan={5}>
                <ErrorState error={volumes.error} onRetry={() => void volumes.refetch()} />
              </td>
            </tr>
          )}
          {volumes.data?.length === 0 && (
            <tr>
              <td colSpan={5}>
                <EmptyState title="暂无卷" />
              </td>
            </tr>
          )}
          {volumes.data?.map((v) => (
            <Tr key={v.name}>
              <Td className="text-sm">{v.name}</Td>
              <Td>{v.driver}</Td>
              <Td><Mono className="text-xs text-muted-text">{v.mountpoint}</Mono></Td>
              <Td className="text-muted-foreground">{fmtTime(v.createdAt)}</Td>
              <Td>
                {canAdmin && (
                  <Menu
                    trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                    items={[{ label: "移除", danger: true, onClick: () => setRemoveTarget(v.name) }]}
                  />
                )}
              </Td>
            </Tr>
          ))}
        </tbody>
      </Table>

      <Dialog
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title="创建卷"
        footer={
          <>
            <Button variant="ghost" onClick={() => setCreateOpen(false)} disabled={post.isPending}>取消</Button>
            <Button variant="primary" onClick={doCreate} disabled={post.isPending || !name.trim()}>
              {post.isPending ? "创建中…" : "创建"}
            </Button>
          </>
        }
      >
        <label className="mb-1.5 block text-xs text-muted-foreground">名称</label>
        <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="vesper-data" autoFocus />
      </Dialog>

      <ConfirmDialog
        open={removeTarget !== null}
        onClose={() => setRemoveTarget(null)}
        onConfirm={doRemove}
        busy={post.isPending}
        title="移除卷"
        confirmLabel="移除"
        description={<>移除卷 <Mono>{removeTarget}</Mono> —— 卷里有容器引用时需要 force。destructive op。</>}
      />
    </Card>
  );
}