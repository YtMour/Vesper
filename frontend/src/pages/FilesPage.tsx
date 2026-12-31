import { useState } from "react";
import {
  Archive,
  ChevronRight,
  Download,
  FileText,
  Trash2 as RecycleIcon,
  Folder,
  FolderOpen,
  FolderPlus,
  Home,
  Upload,
  Link2,
  PackageOpen,
  Pencil,
  RefreshCw,
  Replace,
  Trash2,
  UserCog,
  Wrench,
} from "lucide-react";
import { api, errMessage } from "../lib/api";
import { useFileList, useFilePost, useFileRead, useLocalServer } from "../lib/hooks";
import type { FileEntry } from "../lib/types";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  ErrorState,
  Input,
  Menu,
  Mono,
  PageHeader,
  Spinner,
} from "../components/ui";

// 文件管理（M2.3）：全机 root 级。路径纪律——".."、反斜杠、控制字符
// 直接拒，不悄悄 Clean。删除只删文件或空目录（递归留 M2.4）；读取
// ≤64KB 文本，二进制拒绝；写入 ≤1MB。

function fmtSize(size: string): string {
  const n = Number(size);
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(1)} GB`;
}

function modeStr(m: number): string {
  const s = m.toString(8).padStart(4, "0");
  const digits = s.length >= 4 ? s.slice(-3) : s;
  const out: string[] = [];
  for (const ch of digits) {
    const v = Number(ch);
    out.push(v & 4 ? "r" : "-", v & 2 ? "w" : "-", v & 1 ? "x" : "-");
  }
  return out.join("");
}

async function browserDownload(name: string, b64: string) {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  const blob = new Blob([bytes]);
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

export function FilesPage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const [path, setPath] = useState("/");
  const [viewing, setViewing] = useState<FileEntry | null>(null);
  const [mkdirOpen, setMkdirOpen] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [binOpen, setBinOpen] = useState(false);
  const [bin, setBin] = useState<{ name: string; created: string; isDir: boolean; size: string }[] | null>(null);
  const [uploadName, setUploadName] = useState("");
  const [uploadB64, setUploadB64] = useState("");
  const [renaming, setRenaming] = useState<FileEntry | null>(null);
  const [chmodding, setChmodding] = useState<FileEntry | null>(null);
  const [chownning, setChownning] = useState<FileEntry | null>(null);
  const [compressing, setCompressing] = useState<FileEntry | null>(null);
  const [decompressing, setDecompressing] = useState<FileEntry | null>(null);
  const [removing, setRemoving] = useState<FileEntry | null>(null);
  const [newFileOpen, setNewFileOpen] = useState(false);
  const [newFileName, setNewFileName] = useState("");
  const list = useFileList(sid, path);
  const post = useFilePost(sid);
  const toast = useUi((s) => s.toast);

  const crumbs = path === "/" ? [] : path.split("/").filter(Boolean);
  const busy = post.isPending;

  const go = (p: string) => setPath(p === "" ? "/" : p);
  const up = () => go(list.data?.parent ?? "/");

  const doRemove = async () => {
    if (!removing) return;
    try {
      await post.mutateAsync({
        path: "/remove",
        body: { path: path === "/" ? `/${removing.name}` : `${path}/${removing.name}`, recursive: removing.isDir },
      });
      setRemoving(null);
      toast(removing.isDir ? "目录已删除" : "已删除");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const downloadFile = async (e: FileEntry) => {
    try {
      const r = await post.mutateAsync({ path: "/download", body: { path: path === "/" ? `/${e.name}` : `${path}/${e.name}` } }) as {
        contentB64?: string;
      };
      await browserDownload(e.name, r.contentB64 ?? "");
      toast(`已下载 ${e.name}`);
    } catch (err) {
      toast(errMessage(err), "error");
    }
  };

  const doUpload = async () => {
    try {
      const target = path === "/" ? `/${uploadName}` : `${path}/${uploadName}`;
      await post.mutateAsync({ path: "/upload", body: { path: target, content_b64: uploadB64 } });
      toast(`已上传 ${uploadName}`);
      setUploading(false);
      setUploadName("");
      setUploadB64("");
      void list.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  if (list.isLoading) {
    return (
      <div className="flex h-64 items-center justify-center">
        <Spinner />
      </div>
    );
  }
  if (list.error) {
    return <ErrorState error={list.error} onRetry={() => void list.refetch()} />;
  }

  return (
    <div className="space-y-4">
      <PageHeader
        title="文件"
        description={`${list.data?.entries.length ?? 0} 项 · root 全机`}
        actions={
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => void list.refetch()}>
              <RefreshCw className="size-3.5" />
              刷新
            </Button>
            <Menu
              align="left"
              trigger={
                <Button size="sm">
                  <FolderPlus className="size-3.5" />
                  新建
                </Button>
              }
              items={[
                { label: "新建目录", icon: <Folder className="size-3.5" />, onClick: () => setMkdirOpen(true) },
                { label: "新建文件", icon: <FileText className="size-3.5" />, onClick: () => setNewFileOpen(true) },
              ]}
            />
            <Menu
              align="left"
              trigger={
                <Button variant="outline" size="sm">
                  <Upload className="size-3.5" />
                  上传 / 下载
                </Button>
              }
              items={[
                { label: "上传文件", icon: <Upload className="size-3.5" />, onClick: () => setUploading(true) },
                { label: "回收站", icon: <RecycleIcon className="size-3.5" />, onClick: () => setBinOpen((v) => !v) },
              ]}
            />
          </div>
        }
      />

      <Card>
        <div className="flex items-center gap-1 border-b px-4 py-2 text-sm">
          <button
            className="text-muted-foreground hover:text-foreground cursor-pointer"
            onClick={() => go("/")}
            title="根目录"
          >
            <Home className="size-4" />
          </button>
          {crumbs.map((c, i) => {
            const p = "/" + crumbs.slice(0, i + 1).join("/");
            return (
              <span key={p} className="flex items-center gap-1">
                <ChevronRight className="text-muted-foreground size-3.5" />
                <button className="hover:underline cursor-pointer" onClick={() => go(p)}>
                  {c}
                </button>
              </span>
            );
          })}
          {path !== "/" && (
            <button className="text-muted-foreground ml-2 cursor-pointer text-xs" onClick={up}>
              上一级
            </button>
          )}
        </div>
        <CardHeader title={path} />
        {list.data && list.data.entries.length > 0 ? (
          <table className="w-full text-sm">
            <thead className="text-muted-foreground border-b text-left text-xs">
              <tr>
                <th className="px-4 py-2">名称</th>
                <th className="px-4 py-2">大小</th>
                <th className="px-4 py-2">权限</th>
                <th className="px-4 py-2">修改时间</th>
                <th className="px-4 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.data.entries.map((e) => {
                const full = path === "/" ? `/${e.name}` : `${path}/${e.name}`;
                return (
                  <tr key={e.name} className="border-b last:border-0">
                    <td className="px-4 py-2">
                      <button
                        className="flex cursor-pointer items-center gap-2"
                        onClick={() => (e.isDir ? go(full) : setViewing({ ...e, name: e.name }))}
                      >
                        {e.isDir ? (
                          <Folder className="size-4 text-blue-400" />
                        ) : e.isLink ? (
                          <Link2 className="size-4 text-muted-foreground" />
                        ) : (
                          <FileText className="text-muted-foreground size-4" />
                        )}
                        {e.isLink ? (
                          <span className="inline-flex items-center gap-1">
                            {e.name}
                            <Badge tone="muted">链接</Badge>
                          </span>
                        ) : (
                          e.name
                        )}
                      </button>
                    </td>
                    <td className="text-muted-foreground px-4 py-2">{e.isDir ? "—" : fmtSize(e.size)}</td>
                    <td className="px-4 py-2">
                      <Mono>{modeStr(e.mode)}</Mono>
                    </td>
                    <td className="text-muted-foreground px-4 py-2 text-xs">{e.modTime}</td>
                    <td className="px-4 py-2 text-right">
                      <Menu
                        trigger={
                          <span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>
                        }
                        items={[
                          ...(!e.isDir
                            ? [
                                { label: "查看 / 编辑", icon: <Pencil className="size-3.5" />, onClick: () => setViewing(e) },
                                { label: "下载", icon: <Download className="size-3.5" />, onClick: () => void downloadFile(e) },
                              ]
                            : []),
                          { label: "重命名", icon: <Replace className="size-3.5" />, onClick: () => setRenaming(e) },
                          { label: "权限", icon: <Wrench className="size-3.5" />, onClick: () => setChmodding(e) },
                          { label: "属主 / 属组", icon: <UserCog className="size-3.5" />, onClick: () => setChownning(e) },
                          ...(!e.isDir
                            ? [
                                { label: "压缩", icon: <Archive className="size-3.5" />, onClick: () => setCompressing(e) },
                                ...(/\.zip$|\.tar\.gz$|\.tgz$/.test(e.name)
                                  ? [{ label: "解压", icon: <PackageOpen className="size-3.5" />, onClick: () => setDecompressing(e) }]
                                  : []),
                              ]
                            : []),
                          {
                            label: "移入回收站",
                            icon: <RecycleIcon className="size-3.5" />,
                            onClick: async () => {
                              try {
                                const full = path === "/" ? `/${e.name}` : `${path}/${e.name}`;
                                await post.mutateAsync({ path: "/recycle", body: { path: full } });
                                toast(`已移入回收站：${e.name}`);
                                void list.refetch();
                              } catch (err) {
                                toast(errMessage(err), "error");
                              }
                            },
                          },
                          { label: "删除", icon: <Trash2 className="size-3.5" />, danger: true, onClick: () => setRemoving(e) },
                        ]}
                      />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        ) : (
          <div className="text-muted-foreground flex h-32 items-center justify-center gap-2 text-sm">
            <FolderOpen className="size-4" />
            空目录
          </div>
        )}
      </Card>

      {viewing && <ViewerDialog sid={sid} entry={viewing} path={path} onClose={() => setViewing(null)} busy={busy} />}
      {newFileOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={() => setNewFileOpen(false)}>
          <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
            <Card>
              <CardHeader title="新建文件" />
              <div className="space-y-3 p-4">
                <Input
                  placeholder="文件名"
                  value={newFileName}
                  onChange={(e) => setNewFileName(e.target.value)}
                  autoFocus
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && newFileName) {
                      void (async () => {
                        try {
                          const target = path === "/" ? `/${newFileName}` : `${path}/${newFileName}`;
                          await post.mutateAsync({ path: "/write", body: { path: target, content: "" } });
                          toast(`已创建 ${newFileName}`);
                          setNewFileOpen(false);
                          setNewFileName("");
                          void list.refetch();
                        } catch (err) {
                          toast(errMessage(err), "error");
                        }
                      })();
                    }
                  }}
                />
              </div>
              <div className="flex justify-end gap-2 border-t p-4">
                <Button variant="outline" size="sm" onClick={() => setNewFileOpen(false)}>取消</Button>
                <Button size="sm" disabled={!newFileName || busy} onClick={() => {
                  void (async () => {
                    try {
                      const target = path === "/" ? `/${newFileName}` : `${path}/${newFileName}`;
                      await post.mutateAsync({ path: "/write", body: { path: target, content: "" } });
                      toast(`已创建 ${newFileName}`);
                      setNewFileOpen(false);
                      setNewFileName("");
                      void list.refetch();
                    } catch (err) {
                      toast(errMessage(err), "error");
                    }
                  })();
                }}>创建</Button>
              </div>
            </Card>
          </div>
        </div>
      )}

      {mkdirOpen && <MkdirDialog path={path} busy={busy} onClose={() => setMkdirOpen(false)} onDone={() => setMkdirOpen(false)} />}
      {renaming && <RenameDialog entry={renaming} path={path} busy={busy} onClose={() => setRenaming(null)} onDone={() => setRenaming(null)} />}
      {chmodding && <ChmodDialog entry={chmodding} path={path} busy={busy} onClose={() => setChmodding(null)} onDone={() => setChmodding(null)} />}
      <Card>
        <CardHeader
          title="文件回收站"
          action={
            <span className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => {
                setBinOpen((v) => !v);
                if (!binOpen) {
                  api.get<{ result?: { result?: { entries?: { name: string; created: string; isDir: boolean; size: string }[] } } }>(
                    `/api/v1/servers/${sid}/files/recycle`,
                  ).then((r) => {
                    const inner = (r.result?.result ?? r.result) as { entries?: { name: string; created: string; isDir: boolean; size: string }[] } | undefined;
                    setBin(inner?.entries ?? []);
                  }).catch(() => setBin([]));
                }
              }}>
                {binOpen ? "收起" : "展开"}
              </Button>
              {binOpen && bin && bin.length > 0 && (
                <Button variant="outline" size="sm" disabled={post.isPending} onClick={async () => {
                  try {
                    await post.mutateAsync({ path: "/recycle/purge", body: { name: "" } });
                    toast("回收站已清空");
                    setBin([]);
                  } catch (e) {
                    toast(errMessage(e), "error");
                  }
                }}>清空</Button>
              )}
            </span>
          }
        />
        {binOpen && (
          <>
            {bin === null && <div className="p-4"><Spinner /></div>}
            {bin !== null && bin.length === 0 && (
              <div className="p-4 text-sm text-muted-foreground">回收站是空的。</div>
            )}
            {bin !== null && bin.length > 0 && (
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b text-left text-muted-foreground">
                    <th className="px-4 py-2">条目</th>
                    <th className="px-4 py-2">时间</th>
                    <th className="px-4 py-2 text-right">操作</th>
                  </tr>
                </thead>
                <tbody>
                  {bin.map((e) => (
                    <tr key={e.name} className="border-b last:border-0">
                      <td className="px-4 py-2"><Mono className="text-xs">{e.name}</Mono></td>
                      <td className="px-4 py-2 text-xs text-muted-foreground">{e.created}</td>
                      <td className="px-4 py-2 text-right">
                        <Button variant="ghost" size="sm" onClick={async () => {
                          try {
                            await post.mutateAsync({ path: "/recycle/purge", body: { name: e.name } });
                            toast("已清除");
                            setBin((prev) => prev ? prev.filter((x) => x.name !== e.name) : prev);
                          } catch (err) {
                            toast(errMessage(err), "error");
                          }
                        }}>
                          <Trash2 className="size-3.5" />
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </>
        )}
      </Card>

      {uploading && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={() => setUploading(false)}>
          <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
            <Card>
              <CardHeader title="上传文件" />
              <div className="space-y-3 p-4">
                <div>
                  <label className="text-muted-foreground mb-1 block text-xs">文件名</label>
                  <Input value={uploadName} onChange={(e) => setUploadName(e.target.value)} placeholder="archive.tar.gz" />
                </div>
                <div>
                  <label className="text-muted-foreground mb-1 block text-xs">内容（≤16MB）</label>
                  <input
                    type="file"
                    className="block w-full text-xs"
                    onChange={(e) => {
                      const f = e.target.files?.[0];
                      if (!f) return;
                      setUploadName(f.name);
                      const reader = new FileReader();
                      reader.onload = () => {
                        const result = reader.result as string;
                        setUploadB64(result.split(",")[1] ?? "");
                      };
                      reader.readAsDataURL(f);
                    }}
                  />
                </div>
                {uploadB64 && <div className="text-muted-foreground text-xs">已读 {Math.round(uploadB64.length * 0.75 / 1024)} KB</div>}
              </div>
              <div className="flex justify-end gap-2 border-t p-4">
                <Button variant="outline" size="sm" onClick={() => setUploading(false)}>取消</Button>
                <Button size="sm" disabled={!uploadName || !uploadB64 || post.isPending} onClick={() => void doUpload()}>上传</Button>
              </div>
            </Card>
          </div>
        </div>
      )}

      {chownning && <ChownDialog entry={chownning} path={path} busy={busy} onClose={() => setChownning(null)} onDone={() => setChownning(null)} />}
      {compressing && <CompressDialog entry={compressing} path={path} busy={busy} onClose={() => setCompressing(null)} onDone={() => setCompressing(null)} />}
      {decompressing && <DecompressDialog entry={decompressing} path={path} busy={busy} onClose={() => setDecompressing(null)} onDone={() => setDecompressing(null)} />}

      <ConfirmDialog
        open={!!removing}
        title={`删除「${removing?.name ?? ""}」`}
        description={removing?.isDir ? "只删空目录——非空会被拒绝（递归删除留 M2.4）。" : "文件直接删除，不可恢复。"}
        confirmLabel="删除"
        tone="danger"
        busy={busy}
        onClose={() => setRemoving(null)}
        onConfirm={doRemove}
      />
    </div>
  );
}

function ViewerDialog(props: {
  sid: string | undefined;
  entry: FileEntry;
  path: string;
  busy: boolean;
  onClose: () => void;
}) {
  const full = props.path === "/" ? `/${props.entry.name}` : `${props.path}/${props.entry.name}`;
  const content = useFileRead(props.sid, full);
  const post = useFilePost(props.sid);
  const toast = useUi((s) => s.toast);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");

  const save = async () => {
    try {
      await post.mutateAsync({ path: "", body: { path: full, content: draft } });
      setEditing(false);
      void content.refetch();
      toast("已保存");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-4xl">
        <Card>
          <CardHeader
            title={props.entry.name}
            action={
              <div className="flex items-center gap-2">
                <span className="text-muted-foreground text-xs">
                  {fmtSize(props.entry.size)}
                  {content.data?.truncated ? " · 已截断" : ""}
                </span>
                {!editing && (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setDraft(content.data?.content ?? "");
                      setEditing(true);
                    }}
                  >
                    <Pencil className="size-3.5" />
                    编辑
                  </Button>
                )}
                {editing && (
                  <>
                    <Button variant="outline" size="sm" onClick={() => setEditing(false)}>
                      取消
                    </Button>
                    <Button size="sm" disabled={props.busy} onClick={() => void save()}>
                      保存
                    </Button>
                  </>
                )}
              </div>
            }
          />
          <div className="p-4">
            {content.isLoading ? (
              <div className="flex h-64 items-center justify-center">
                <Spinner />
              </div>
            ) : editing ? (
              <textarea
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                className="bg-muted/30 h-96 w-full rounded p-3 font-mono text-xs outline-none"
                spellCheck={false}
              />
            ) : (
              <pre className="bg-muted/30 h-96 overflow-auto rounded p-3 text-xs">{content.data?.content ?? ""}</pre>
            )}
          </div>
        </Card>
      </div>
    </div>
  );
}

function MkdirDialog(props: { path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState("");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const submit = async () => {
    try {
      await post.mutateAsync({
        path: "/mkdir",
        body: { path: props.path === "/" ? `/${name.trim()}` : `${props.path}/${name.trim()}` },
      });
      props.onDone();
      toast("目录已创建");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
        <Card>
          <CardHeader title="新建目录" />
          <div className="p-4">
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="目录名"
              autoFocus
              onKeyDown={(e) => e.key === "Enter" && name.trim() && void submit()}
            />
          </div>
          <div className="flex justify-end gap-2 border-t p-4">
            <Button variant="outline" size="sm" onClick={props.onClose}>
              取消
            </Button>
            <Button size="sm" disabled={props.busy || !name.trim()} onClick={() => void submit()}>
              创建
            </Button>
          </div>
        </Card>
      </div>
    </div>
  );
}

function RenameDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState(props.entry.name);
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const from = props.path === "/" ? `/${props.entry.name}` : `${props.path}/${props.entry.name}`;
  const submit = async () => {
    try {
      const to = props.path === "/" ? `/${name.trim()}` : `${props.path}/${name.trim()}`;
      await post.mutateAsync({ path: "/move", body: { from, to } });
      props.onDone();
      toast("已重命名");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
        <Card>
          <CardHeader title={`重命名「${props.entry.name}」`} />
          <div className="p-4">
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoFocus
              onKeyDown={(e) => e.key === "Enter" && name.trim() && void submit()}
            />
          </div>
          <div className="flex justify-end gap-2 border-t p-4">
            <Button variant="outline" size="sm" onClick={props.onClose}>
              取消
            </Button>
            <Button size="sm" disabled={props.busy || !name.trim() || name === props.entry.name} onClick={() => void submit()}>
              重命名
            </Button>
          </div>
        </Card>
      </div>
    </div>
  );
}

function ChmodDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [mode, setMode] = useState(props.entry.mode.toString(8));
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = props.path === "/" ? `/${props.entry.name}` : `${props.path}/${props.entry.name}`;
  const submit = async () => {
    try {
      await post.mutateAsync({ path: "/chmod", body: { path: full, mode: mode.trim() } });
      props.onDone();
      toast("权限已更新");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
        <Card>
          <CardHeader title={`权限「${props.entry.name}」`} />
          <div className="space-y-3 p-4">
            <Mono>{mode}</Mono>
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">八进制（如 755 / 644）</label>
              <Input value={mode} onChange={(e) => setMode(e.target.value)} />
            </div>
            <div className="text-muted-foreground text-xs">
              当前 {modeStr(props.entry.mode)}（八进制 {props.entry.mode.toString(8)}）
            </div>
          </div>
          <div className="flex justify-end gap-2 border-t p-4">
            <Button variant="outline" size="sm" onClick={props.onClose}>
              取消
            </Button>
            <Button size="sm" disabled={props.busy} onClick={() => void submit()}>
              应用
            </Button>
          </div>
        </Card>
      </div>
    </div>
  );
}
function ChownDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [user, setUser] = useState("");
  const [group, setGroup] = useState("");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = props.path === "/" ? `/${props.entry.name}` : `${props.path}/${props.entry.name}`;
  const submit = async () => {
    try {
      await post.mutateAsync({ path: "/chown", body: { path: full, user: user.trim(), group: group.trim() } });
      props.onDone();
      toast("属主/属组已更新");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
        <Card>
          <CardHeader title={`属主/属组「${props.entry.name}」`} />
          <div className="space-y-3 p-4">
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">属主（用户名或 uid，留空不变）</label>
              <Input value={user} onChange={(e) => setUser(e.target.value)} placeholder="root" />
            </div>
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">属组（组名或 gid，留空不变）</label>
              <Input value={group} onChange={(e) => setGroup(e.target.value)} placeholder="www-data" />
            </div>
          </div>
          <div className="flex justify-end gap-2 border-t p-4">
            <Button variant="outline" size="sm" onClick={props.onClose}>取消</Button>
            <Button size="sm" disabled={props.busy || (!user.trim() && !group.trim())} onClick={() => void submit()}>应用</Button>
          </div>
        </Card>
      </div>
    </div>
  );
}

function CompressDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [format, setFormat] = useState("gz");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = props.path === "/" ? `/${props.entry.name}` : `${props.path}/${props.entry.name}`;
  const submit = async () => {
    try {
      const r = (await post.mutateAsync({ path: "/compress", body: { path: full, format } })) as { path?: string; size?: string };
      props.onDone();
      toast(`已压缩：${r.path}`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
        <Card>
          <CardHeader title={`压缩「${props.entry.name}」`} />
          <div className="space-y-3 p-4">
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">格式</label>
              <div className="flex gap-2">
                <Button variant={format === "gz" ? "subtle" : "outline"} size="sm" onClick={() => setFormat("gz")}>tar.gz</Button>
                <Button variant={format === "zip" ? "subtle" : "outline"} size="sm" onClick={() => setFormat("zip")}>zip</Button>
              </div>
            </div>
            <div className="text-muted-foreground text-xs">产物与源同目录，源文件保留。</div>
          </div>
          <div className="flex justify-end gap-2 border-t p-4">
            <Button variant="outline" size="sm" onClick={props.onClose}>取消</Button>
            <Button size="sm" disabled={props.busy} onClick={() => void submit()}>压缩</Button>
          </div>
        </Card>
      </div>
    </div>
  );
}

function DecompressDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [dest, setDest] = useState("");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = props.path === "/" ? `/${props.entry.name}` : `${props.path}/${props.entry.name}`;
  const submit = async () => {
    try {
      const r = (await post.mutateAsync({ path: "/decompress", body: { path: full, dest: dest.trim() } })) as { dest?: string };
      props.onDone();
      toast(`已解压到 ${r.dest}`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
        <Card>
          <CardHeader title={`解压「${props.entry.name}」`} />
          <div className="space-y-3 p-4">
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">目标目录（留空 = 压缩包所在目录）</label>
              <Input value={dest} onChange={(e) => setDest(e.target.value)} placeholder="/var/www" />
            </div>
            <div className="text-muted-foreground text-xs">.zip 和 .tar.gz 都认；zip-slip 有守卫。</div>
          </div>
          <div className="flex justify-end gap-2 border-t p-4">
            <Button variant="outline" size="sm" onClick={props.onClose}>取消</Button>
            <Button size="sm" disabled={props.busy} onClick={() => void submit()}>解压</Button>
          </div>
        </Card>
      </div>
    </div>
  );
}
