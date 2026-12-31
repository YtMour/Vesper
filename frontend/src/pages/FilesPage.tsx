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

function modeStr(m: number | undefined): string {
  // protojson drops uint32 zeros — an entry with mode 0 arrives without the
  // field, so undefined is a real shape here (M2.10 tour caught the throw).
  const s = (m ?? 0).toString(8).padStart(4, "0");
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
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [cutNames, setCutNames] = useState<string[]>([]);
  const [pathEditing, setPathEditing] = useState(false);
  const [pathInput, setPathInput] = useState("");
  const [dragOver, setDragOver] = useState(false);
  const [dirSizes, setDirSizes] = useState<Record<string, string>>({});
  const [rowMenu, setRowMenu] = useState<{ x: number; y: number; entry: FileEntry } | null>(null);
  const [moving, setMoving] = useState<FileEntry | null>(null);
  const [moveDest, setMoveDest] = useState("");
  const [remarks, setRemarks] = useState<Record<string, string>>(() => {
    try {
      return JSON.parse(localStorage.getItem("vesper-file-remarks") ?? "{}");
    } catch {
      return {};
    }
  });
  const setRemark = (name: string, value: string) => {
    setRemarks((prev) => {
      const next = { ...prev };
      if (value.trim() === "") delete next[name];
      else next[name] = value;
      localStorage.setItem("vesper-file-remarks", JSON.stringify(next));
      return next;
    });
  };
  const [newFileOpen, setNewFileOpen] = useState(false);
  const [newFileName, setNewFileName] = useState("");
  const list = useFileList(sid, path);
  const post = useFilePost(sid);
  const toast = useUi((s) => s.toast);

  const crumbs = path === "/" ? [] : path.split("/").filter(Boolean);
  const busy = post.isPending;

  const go = (p: string) => setPath(p === "" ? "/" : p);
  const up = () => go(list.data?.parent ?? "/");

  const toggleSelect = (name: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };
  const allSelected = list.data ? list.data.entries.length > 0 && list.data.entries.every((e) => selected.has(e.name)) : false;
  const toggleAll = () => {
    if (!list.data) return;
    if (allSelected) setSelected(new Set());
    else setSelected(new Set(list.data.entries.map((e) => e.name)));
  };
  const selectedFull = (name: string) => (path === "/" ? `/${name}` : `${path}/${name}`);

  const batchDelete = async () => {
    const names = [...selected];
    if (names.length === 0) return;
    let ok = 0;
    for (const name of names) {
      try {
        await post.mutateAsync({ path: "/remove", body: { path: selectedFull(name), recursive: true } });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已删除 ${ok}/${names.length}`);
    setSelected(new Set());
    void list.refetch();
  };

  const batchRecycle = async () => {
    const names = [...selected];
    if (names.length === 0) return;
    let ok = 0;
    for (const name of names) {
      try {
        await post.mutateAsync({ path: "/recycle", body: { path: selectedFull(name) } });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已移入回收站 ${ok}/${names.length}`);
    setSelected(new Set());
    void list.refetch();
  };

  const batchCompress = async () => {
    const names = [...selected];
    if (names.length === 0) return;
    try {
      const r = (await post.mutateAsync({ path: "/compress", body: { path: selectedFull(names[0]), format: "gz" } })) as { path?: string };
      toast(`已压缩：${r.path}`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
    setSelected(new Set());
    void list.refetch();
  };

  const doCut = (names: string[]) => {
    setCutNames(names);
    toast(`已剪切 ${names.length} 项——去目标目录粘贴`);
  };

  const doPaste = async () => {
    if (cutNames.length === 0) return;
    let ok = 0;
    for (const name of cutNames) {
      try {
        const target = path === "/" ? `/${name}` : `${path}/${name}`;
        await post.mutateAsync({ path: "/move", body: { from: selectedFull(name), to: target } });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已粘贴 ${ok}/${cutNames.length}`);
    setCutNames([]);
    setSelected(new Set());
    void list.refetch();
  };

  const doMove = async () => {
    if (!moving) return;
    try {
      const from = selectedFull(moving.name);
      const to = moveDest.trim() || path;
      await post.mutateAsync({ path: "/move", body: { from, to: to === "/" ? `/${moving.name}` : `${to}/${moving.name}` } });
      toast(`已移动 ${moving.name} → ${to}`);
      setMoving(null);
      setMoveDest("");
      void list.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const calcDirSize = async (name: string) => {
    const full = selectedFull(name);
    try {
      // walk via list ops (one level) — cheap approximation: sum of the
      // directory's direct entries, recursing one level deep
      let total = 0;
      const walk = async (p: string, depth: number) => {
        const r = await api.get<{ result?: { result?: { entries?: { name: string; isDir: boolean; size: string }[] } } }>(
          `/api/v1/servers/${sid}/files?path=${encodeURIComponent(p)}`,
        );
        const inner = (r.result?.result ?? r.result) as { entries?: { name: string; isDir: boolean; size: string }[] } | undefined;
        for (const e of inner?.entries ?? []) {
          const childFull = p === "/" ? `/${e.name}` : `${p}/${e.name}`;
          if (e.isDir && depth < 3) {
            await walk(childFull, depth + 1);
          } else {
            total += Number(e.size);
          }
        }
      };
      await walk(full, 0);
      setDirSizes((prev) => ({ ...prev, [name]: fmtSize(String(total)) }));
    } catch {
      setDirSizes((prev) => ({ ...prev, [name]: "?" }));
    }
  };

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
      // GET /files/download?path=… — the download route is query-param GET
      // (useFilePost's POST shape 404s there; M2.10 fix).
      const full = path === "/" ? `/${e.name}` : `${path}/${e.name}`;
      const r = await api.get<{ result?: { result?: { content?: string; contentB64?: string } } }>(
        `/api/v1/servers/${sid}/files/download?path=${encodeURIComponent(full)}`,
      );
      const inner = (r.result?.result ?? r.result) as { content?: string; contentB64?: string } | undefined;
      const b64 = inner?.contentB64 ?? (inner?.content ? btoa(unescape(encodeURIComponent(inner.content))) : "");
      await browserDownload(e.name, b64);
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

      {cutNames.length > 0 && (
        <div className="flex items-center gap-2 rounded border border-border bg-muted/30 px-4 py-2 text-sm">
          <span className="text-muted-foreground">剪切板：{cutNames.length} 项</span>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => void doPaste()}>粘贴到当前目录</Button>
          <Button variant="ghost" size="sm" onClick={() => setCutNames([])}>清除</Button>
        </div>
      )}

      {selected.size > 0 && (
        <div className="flex items-center gap-2 rounded border border-border bg-muted/30 px-4 py-2 text-sm">
          <span className="text-muted-foreground">已选 {selected.size} 项</span>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => doCut([...selected])}>剪切</Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => void batchCompress()}>压缩</Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => void batchRecycle()}>回收站</Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => void batchDelete()}>删除</Button>
          <Button variant="ghost" size="sm" onClick={() => setSelected(new Set())}>取消</Button>
        </div>
      )}

      <div
        onDragOver={(e) => { e.preventDefault(); setDragOver(true); }}
        onDragLeave={() => setDragOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragOver(false);
          const f = e.dataTransfer.files?.[0];
          if (!f) return;
          setUploadName(f.name);
          const reader = new FileReader();
          reader.onload = () => {
            const result = reader.result as string;
            setUploadB64(result.split(",")[1] ?? "");
            setUploading(true);
          };
          reader.readAsDataURL(f);
        }}
      >
      <Card className={dragOver ? "ring-2 ring-primary/40" : ""}>
        <div className="flex items-center gap-1 border-b px-4 py-2 text-sm">
          <button
            className="text-muted-foreground hover:text-foreground cursor-pointer"
            onClick={() => go("/")}
            title="根目录"
          >
            <Home className="size-4" />
          </button>
          {pathEditing ? (
            <input
              className="ml-1 flex-1 rounded border border-border bg-background px-2 py-0.5 font-mono text-xs"
              value={pathInput}
              autoFocus
              onChange={(e) => setPathInput(e.target.value)}
              onBlur={() => setPathEditing(false)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  go(pathInput.trim() || "/");
                  setPathEditing(false);
                }
                if (e.key === "Escape") setPathEditing(false);
              }}
            />
          ) : (
            <button
              className="ml-1 text-muted-foreground hover:text-foreground cursor-pointer text-xs"
              title="编辑路径"
              onClick={() => { setPathInput(path); setPathEditing(true); }}
            >
              ✎
            </button>
          )}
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
          <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-muted-foreground border-b text-left text-xs">
              <tr>
                <th className="w-8 px-2 py-2">
                  <input type="checkbox" checked={allSelected} onChange={toggleAll} className="accent-primary" />
                </th>
                <th className="px-4 py-2">名称</th>
                <th className="px-4 py-2">大小</th>
                <th className="px-4 py-2">权限</th>
                <th className="px-4 py-2">修改时间</th>
                <th className="px-4 py-2">备注</th>
                <th className="px-4 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.data.entries.map((e) => {
                const full = path === "/" ? `/${e.name}` : `${path}/${e.name}`;
                return (
                  <tr
                    key={e.name}
                    className={`border-b last:border-0 hover:bg-muted/40 ${selected.has(e.name) ? "bg-primary/5" : ""} ${cutNames.includes(e.name) ? "opacity-50" : ""}`}
                    onContextMenu={(ev) => {
                      ev.preventDefault();
                      if (!selected.has(e.name)) toggleSelect(e.name);
                      setRowMenu({ x: ev.clientX, y: ev.clientY, entry: e });
                    }}
                  >
                    <td className="w-8 px-2 py-2">
                      <input
                        type="checkbox"
                        checked={selected.has(e.name)}
                        onChange={() => toggleSelect(e.name)}
                        className="accent-primary"
                      />
                    </td>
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
                    <td className="text-muted-foreground px-4 py-2">
                      {e.isDir ? (
                        dirSizes[e.name] ? (
                          <span>{dirSizes[e.name]}</span>
                        ) : (
                          <button className="cursor-pointer text-xs underline" onClick={() => void calcDirSize(e.name)}>
                            计算
                          </button>
                        )
                      ) : (
                        fmtSize(e.size)
                      )}
                    </td>
                    <td className="px-4 py-2">
                      <Mono>{modeStr(e.mode)}</Mono>
                    </td>
                    <td className="text-muted-foreground px-4 py-2 text-xs">{e.modTime}</td>
                    <td className="px-4 py-2">
                      <input
                        className="w-32 rounded border border-transparent bg-transparent px-1 py-0.5 text-xs hover:border-border focus:border-border focus:outline-none"
                        value={remarks[e.name] ?? ""}
                        placeholder="—"
                        onChange={(ev) => setRemark(e.name, ev.target.value)}
                      />
                    </td>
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
                          { label: "移动 / 改名", icon: <Replace className="size-3.5" />, onClick: () => { setMoving(e); setMoveDest(path); } },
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
          </div>
        ) : (
          <div className="text-muted-foreground flex h-32 flex-col items-center justify-center gap-2 text-sm">
            <FolderOpen className="size-5" />
            <div>空目录</div>
            <div className="text-xs">用「新建」或拖一个文件进来</div>
          </div>
        )}
      </Card>

      {viewing && <ViewerDialog sid={sid} entry={viewing} path={path} onClose={() => setViewing(null)} busy={busy} />}
      {moving && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={() => setMoving(null)}>
          <div onClick={(e) => e.stopPropagation()} className="w-full max-w-md">
            <Card>
              <CardHeader title={`移动「${moving.name}」`} />
              <div className="space-y-3 p-4">
                <div>
                  <label className="text-muted-foreground mb-1 block text-xs">目标目录</label>
                  <Input value={moveDest} onChange={(e) => setMoveDest(e.target.value)} placeholder="/var/www" />
                </div>
                <div className="text-muted-foreground text-xs">同目录 = 改名；跨目录 = 移动（EXDEV 自动 copy+remove）。</div>
              </div>
              <div className="flex justify-end gap-2 border-t p-4">
                <Button variant="outline" size="sm" onClick={() => setMoving(null)}>取消</Button>
                <Button size="sm" disabled={!moveDest.trim() || busy} onClick={() => void doMove()}>移动</Button>
              </div>
            </Card>
          </div>
        </div>
      )}

      {rowMenu && (
        <div
          className="fixed inset-0 z-50"
          onClick={() => setRowMenu(null)}
          onContextMenu={(e) => { e.preventDefault(); setRowMenu(null); }}
        >
          <div
            className="absolute min-w-44 rounded-[var(--radius-button)] border border-border bg-popover py-1 shadow-xl"
            style={{ left: rowMenu.x, top: rowMenu.y }}
            onClick={(e) => e.stopPropagation()}
          >
            {(() => {
              const e = rowMenu.entry;
              const full = path === "/" ? `/${e.name}` : `${path}/${e.name}`;
              const items: { label: string; icon?: React.ReactNode; danger?: boolean; onClick: () => void }[] = [];
              if (!e.isDir) {
                items.push({ label: "查看 / 编辑", icon: <Pencil className="size-3.5" />, onClick: () => { setViewing(e); setRowMenu(null); } });
                items.push({ label: "下载", icon: <Download className="size-3.5" />, onClick: () => { void downloadFile(e); setRowMenu(null); } });
              }
              items.push({ label: "重命名", icon: <Replace className="size-3.5" />, onClick: () => { setRenaming(e); setRowMenu(null); } });
              items.push({ label: "权限", icon: <Wrench className="size-3.5" />, onClick: () => { setChmodding(e); setRowMenu(null); } });
              items.push({ label: "属主 / 属组", icon: <UserCog className="size-3.5" />, onClick: () => { setChownning(e); setRowMenu(null); } });
              if (!e.isDir) {
                items.push({ label: "压缩", icon: <Archive className="size-3.5" />, onClick: () => { setCompressing(e); setRowMenu(null); } });
                if (/\.zip$|\.tar\.gz$|\.tgz$/.test(e.name)) {
                  items.push({ label: "解压", icon: <PackageOpen className="size-3.5" />, onClick: () => { setDecompressing(e); setRowMenu(null); } });
                }
              }
              items.push({ label: "剪切", icon: <Replace className="size-3.5" />, onClick: () => { doCut([e.name]); setRowMenu(null); } });
              items.push({
                label: "移入回收站",
                icon: <RecycleIcon className="size-3.5" />,
                onClick: async () => {
                  setRowMenu(null);
                  try {
                    await post.mutateAsync({ path: "/recycle", body: { path: full } });
                    toast(`已移入回收站：${e.name}`);
                    void list.refetch();
                  } catch (err) {
                    toast(errMessage(err), "error");
                  }
                },
              });
              items.push({ label: "删除", icon: <Trash2 className="size-3.5" />, danger: true, onClick: () => { setRemoving(e); setRowMenu(null); } });
              return items.map((it) => (
                <button
                  key={it.label}
                  onClick={it.onClick}
                  className={`flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-muted/60 ${it.danger ? "text-destructive" : ""}`}
                >
                  {it.icon}
                  {it.label}
                </button>
              ));
            })()}
          </div>
        </div>
      )}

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
                          await post.mutateAsync({ path: "", body: { path: target, content: "" } });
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
                      await post.mutateAsync({ path: "", body: { path: target, content: "" } });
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
      </div>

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
        description={removing?.isDir ? "目录连树删除（recursive）——不可恢复，要留就走回收站。" : "文件直接删除，不可恢复。"}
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
