import { useState } from "react";
import { Camera, FileText, RefreshCw, RotateCcw, ShieldCheck, ShieldAlert, Trash2, Upload } from "lucide-react";
import { errMessage } from "../lib/api";
import { useSnapshotPost, useSnapshots, useLocalServer } from "../lib/hooks";
import { api } from "../lib/api";
import { useQuery } from "@tanstack/react-query";
import type { SnapshotItem } from "../lib/types";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  Dialog,
  ErrorState,
  Input,
  Mono,
  PageHeader,
  Spinner,
} from "../components/ui";

// 快照（M2.3）：stamp 目录 + MANIFEST last + HMAC 签名。远端上传和
// recover 留 M2.4（ADR-0015 storage provider 侧）。没有 MANIFEST 的目录
// = 未完成快照，删除会被拒绝。

function fmtSize(size: string): string {
  const n = Number(size);
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function SnapshotsPage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const snaps = useSnapshots(sid);
  const post = useSnapshotPost(sid);
  const toast = useUi((s) => s.toast);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [deleting, setDeleting] = useState<SnapshotItem | null>(null);
  const [recovering, setRecovering] = useState<SnapshotItem | null>(null);
  const [uploading, setUploading] = useState<SnapshotItem | null>(null);
  const [remoteDir, setRemoteDir] = useState("/var/lib/vesper/rootd/remote");
  const s3 = useQuery({
    queryKey: ["snapshot-s3", sid],
    queryFn: async () => {
      const r = await api.get<{ result?: { result?: { configured?: boolean; bucket?: string; prefix?: string; endpoint?: string; region?: string; tool?: string } } }>(
        `/api/v1/servers/${sid}/snapshots/s3`,
      );
      return (r.result?.result ?? r.result) as { configured?: boolean; bucket?: string; prefix?: string; endpoint?: string; region?: string; tool?: string } | undefined;
    },
    enabled: !!sid,
  });
  const [viewing, setViewing] = useState<SnapshotItem | null>(null);
  const [manifest, setManifest] = useState<string | null>(null);

  const doCreate = async () => {
    try {
      const r = (await post.mutateAsync({ url: "/snapshots", body: { name } })) as {
        stamp?: string;
        size?: string;
        files?: string;
      };
      setCreating(false);
      setName("");
      toast(`快照 ${r.stamp} 已创建（${r.files} 个文件）`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doRecover = async () => {
    if (!recovering) return;
    try {
      const r = (await post.mutateAsync({ url: "/snapshots/recover", body: { stamp: recovering.stamp, force: true } })) as {
        restored?: string;
      };
      toast(`快照 ${recovering.stamp} 已恢复（${r.restored} 个文件）`);
      setRecovering(null);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doUpload = async () => {
    if (!uploading) return;
    try {
      const r = (await post.mutateAsync({ url: "/snapshots/upload", body: { stamp: uploading.stamp, remote_dir: remoteDir } })) as {
        remote_path?: string;
      };
      toast(`已上传：${r.remote_path}`);
      setUploading(null);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doDelete = async () => {
    if (!deleting) return;
    try {
      await post.mutateAsync({ url: "/snapshots/delete", body: { stamp: deleting.stamp } });
      setDeleting(null);
      toast("快照已删除");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const viewManifest = async (s: SnapshotItem) => {
    setViewing(s);
    setManifest(null);
    try {
      const r = await (
        await fetch(`/api/v1/servers/${sid}/snapshots/manifest?stamp=${s.stamp}`, { credentials: "include" })
      ).json();
      setManifest(r?.result?.content ?? r?.content ?? JSON.stringify(r));
    } catch {
      setManifest("(读取失败)");
    }
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title="快照"
        description={`${snaps.data?.snapshots.length ?? 0} 个 · agent 状态目录 + root 备份根`}
        actions={
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => void snaps.refetch()}>
              <RefreshCw className="size-3.5" />
            </Button>
            <Button size="sm" onClick={() => setCreating(true)}>
              <Camera className="size-3.5" />
              创建快照
            </Button>
          </div>
        }
      />

      <Card>
        <CardHeader title="快照列表" />
        {snaps.isLoading ? (
          <div className="flex h-48 items-center justify-center">
            <Spinner />
          </div>
        ) : snaps.error ? (
          <ErrorState error={snaps.error} onRetry={() => void snaps.refetch()} />
        ) : (
          <table className="w-full text-sm">
            <thead className="text-muted-foreground border-b text-left text-xs">
              <tr>
                <th className="px-4 py-2">Stamp</th>
                <th className="px-4 py-2">名称</th>
                <th className="px-4 py-2">文件</th>
                <th className="px-4 py-2">大小</th>
                <th className="px-4 py-2">签名</th>
                <th className="px-4 py-2" />
              </tr>
            </thead>
            <tbody>
              {(snaps.data?.snapshots ?? []).map((s) => (
                <tr key={s.stamp} className="border-b last:border-0">
                  <td className="px-4 py-2">
                    <Mono>{s.stamp}</Mono>
                  </td>
                  <td className="px-4 py-2">{s.name || <span className="text-muted-foreground">—</span>}</td>
                  <td className="text-muted-foreground px-4 py-2 text-xs">{s.files}</td>
                  <td className="text-muted-foreground px-4 py-2 text-xs">{fmtSize(s.size)}</td>
                  <td className="px-4 py-2">
                    {!s.hasManifest ? (
                      <Badge tone="destructive">未完成</Badge>
                    ) : s.macValid ? (
                      <span className="inline-flex items-center gap-1 text-xs">
                        <ShieldCheck className="size-3.5 text-green-500" />
                        已签名
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1 text-xs">
                        <ShieldAlert className="size-3.5 text-amber-500" />
                        未签名
                      </span>
                    )}
                  </td>
                  <td className="px-4 py-2">
                    <div className="flex justify-end gap-1">
                      <Button variant="ghost" size="sm" onClick={() => void viewManifest(s)} title="MANIFEST">
                        <FileText className="size-3.5" />
                      </Button>
                      <Button variant="ghost" size="sm" onClick={() => setRecovering(s)} title="恢复">
                        <RotateCcw className="size-3.5" />
                      </Button>
                      <Button variant="ghost" size="sm" onClick={() => setUploading(s)} title="上传">
                        <Upload className="size-3.5" />
                      </Button>
                      <Button variant="ghost" size="sm" onClick={() => setDeleting(s)} title="删除">
                        <Trash2 className="size-3.5" />
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
              {(snaps.data?.snapshots ?? []).length === 0 && (
                <tr>
                  <td colSpan={6} className="text-muted-foreground py-8 text-center text-sm">
                    还没有快照——点「创建快照」打第一个
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        )}
      </Card>

      <ConfirmDialog
        open={creating}
        title="创建快照"
        description="打包 agent 状态目录（agent.db、mTLS 材料、rootd 状态）到 stamp 目录。MANIFEST 最后写入——没有它的目录是未完成快照。"
        confirmLabel="创建"
        tone="primary"
        busy={post.isPending}
        onClose={() => setCreating(false)}
        onConfirm={() => void doCreate()}
        extra={
          <Input placeholder="备注（可选）" value={name} onChange={(e) => setName(e.target.value)} />
        }
      />

      <ConfirmDialog
        open={!!recovering}
        title={`恢复快照 ${recovering?.stamp ?? ""}`}
        description="files.tar.gz 解回活动树，逐文件 SHA-256 对照 MANIFEST。快照根不.extract 进自己。force = 面板在跑也恢复（best-effort 覆盖）。"
        confirmLabel="恢复"
        tone="danger"
        busy={post.isPending}
        onConfirm={() => void doRecover()}
        onClose={() => setRecovering(null)}
      />

      <Dialog open={!!uploading} onClose={() => setUploading(null)} title={`上传快照 ${uploading?.stamp ?? ""}`}>
        <div className="space-y-3">
          <Input value={remoteDir} onChange={(e) => setRemoteDir(e.target.value)} placeholder="/var/lib/vesper/rootd/remote" />
          <div className="text-muted-foreground text-xs">tarball + MANIFEST 拷进远端目录（storage provider 骨架，S3 等留 ADR-0015）。</div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setUploading(null)}>取消</Button>
            <Button size="sm" disabled={!remoteDir || post.isPending} onClick={() => void doUpload()}>上传</Button>
          </div>
        </div>
      </Dialog>

      <ConfirmDialog
        open={!!deleting}
        title={`删除快照 ${deleting?.stamp ?? ""}`}
        description={
          deleting?.hasManifest
            ? "整个 stamp 目录删除（tarball + MANIFEST）。没有 MANIFEST 的目录会被拒绝——手工清理。"
            : "这个目录没有 MANIFEST——是未完成快照，删除会被拒绝。"
        }
        confirmLabel="删除"
        tone="danger"
        busy={post.isPending}
        onClose={() => setDeleting(null)}
        onConfirm={() => void doDelete()}
      />

      {viewing && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={() => setViewing(null)}>
          <div onClick={(e) => e.stopPropagation()} className="w-full max-w-3xl">
            <Card>
              <CardHeader title={`MANIFEST — ${viewing.stamp}`} />
              <div className="p-4">
                <pre className="bg-muted/30 max-h-[480px] overflow-auto rounded p-3 text-xs">
                  {manifest ?? "读取中…"}
                </pre>
              </div>
            </Card>
          </div>
        </div>
      )}
    </div>
  );
}