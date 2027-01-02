import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  History as HistoryIcon,
  Share2,
  Archive,
  ChevronRight,
  Copy,
  Download,
  FileText,
  Trash2 as RecycleIcon,
  Folder,
  FolderOpen,
  FolderPlus,
  FolderInput,
  Home,
  Upload,
  Link2,
  PackageOpen,
  Pencil,
  RefreshCw,
  Replace,
  Star,
  Trash2,
  UserCog,
  Wrench,
} from "lucide-react";
import { api, errMessage } from "../lib/api";
import { useFileList, useFilePost, useFileRead, useLocalServer } from "../lib/hooks";
import type { FileEntry } from "../lib/types";
import { fmtBytes } from "../lib/format";
import { useUi } from "../stores/ui";
import { CodeEditor } from "../components/editor/CodeEditor";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  Dialog,
  ErrorState,
  Input,
  Menu,
  Mono,
  PageHeader,
  SkeletonBlock,
  SkeletonRows,
  STICKY_TD,
  STICKY_TH,
} from "../components/ui";

// 文件管理（M2.3）：全机 root 级。路径纪律——".."、反斜杠、控制字符
// 直接拒，不悄悄 Clean。删除只删文件或空目录（递归留 M2.4）；读取
// ≤64KB 文本，二进制拒绝；写入 ≤1MB。
//
// M2.10 体验补完：收藏列（localStorage，全路径键）+ 只看收藏过滤；
// 复制/移动统一走 PathPickerDialog（1Panel 式目录浏览器，file.copy op）；
// 全部对话框收进共享 Dialog（Esc 关 / Enter 提交 / 自动聚焦 / 栈顶优先）；
// 列表加载换 SkeletonRows；操作列 sticky；批量删除带确认。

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

/** /files 相对拼接：base + name，base="/" 时不再多一道斜杠。 */
function childPath(base: string, name: string): string {
  return base === "/" ? `/${name}` : `${base}/${name}`;
}

function loadJsonMap(key: string): Record<string, string> {
  try {
    return JSON.parse(localStorage.getItem(key) ?? "{}");
  } catch {
    return {};
  }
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
  const [historyOf, setHistoryOf] = useState<FileEntry | null>(null);
  const [shareOf, setShareOf] = useState<FileEntry | null>(null);
  // 复制/移动共用一个 transfer 态 + PathPicker（M2.10 ⑦）
  const [transfer, setTransfer] = useState<{ mode: "move" | "copy"; entry: FileEntry } | null>(null);
  const [batchRemoving, setBatchRemoving] = useState(false);
  const [purgeAllOpen, setPurgeAllOpen] = useState(false);
  const [remarks, setRemarks] = useState<Record<string, string>>(() => loadJsonMap("vesper-file-remarks"));
  const [favorites, setFavorites] = useState<Record<string, boolean>>(() => {
    try {
      return JSON.parse(localStorage.getItem("vesper-file-favorites") ?? "{}");
    } catch {
      return {};
    }
  });
  const [favFilter, setFavFilter] = useState(false);
  const [newFileOpen, setNewFileOpen] = useState(false);
  const [newFileName, setNewFileName] = useState("");
  const list = useFileList(sid, path);
  const post = useFilePost(sid);
  const toast = useUi((s) => s.toast);

  const crumbs = path === "/" ? [] : path.split("/").filter(Boolean);
  const busy = post.isPending;

  const setRemark = (name: string, value: string) => {
    setRemarks((prev) => {
      const next = { ...prev };
      if (value.trim() === "") delete next[name];
      else next[name] = value;
      localStorage.setItem("vesper-file-remarks", JSON.stringify(next));
      return next;
    });
  };
  const toggleFav = (full: string) => {
    setFavorites((prev) => {
      const next = { ...prev };
      if (next[full]) delete next[full];
      else next[full] = true;
      localStorage.setItem("vesper-file-favorites", JSON.stringify(next));
      return next;
    });
  };

  const go = (p: string) => setPath(p === "" ? "/" : p);
  const up = () => go(list.data?.parent ?? "/");
  const selectedFull = (name: string) => childPath(path, name);

  const allEntries = list.data?.entries ?? [];
  // M2.15: sortable columns — dirs keep their own block, then the chosen key.
  const [sortBy, setSortBy] = useState<"name" | "size" | "time" | "mode">("name");
  const [sortDir, setSortDir] = useState<1 | -1>(1);
  const sorted = [...allEntries].sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
    let r = 0;
    if (sortBy === "name") r = a.name.localeCompare(b.name);
    else if (sortBy === "size") r = Number(a.size) - Number(b.size);
    else if (sortBy === "time") r = (a.modTime || "").localeCompare(b.modTime || "");
    else r = String(a.mode ?? 0).localeCompare(String(b.mode ?? 0));
    return r * sortDir;
  });
  const toggleSort = (k: "name" | "size" | "time" | "mode") => {
    if (sortBy === k) setSortDir((d) => (d === 1 ? -1 : 1));
    else {
      setSortBy(k);
      setSortDir(1);
    }
  };
  const shown = favFilter ? sorted.filter((e) => favorites[selectedFull(e.name)]) : sorted;
  const favCount = allEntries.filter((e) => favorites[selectedFull(e.name)]).length;

  const allSelected = shown.length > 0 && shown.every((e) => selected.has(e.name));
  const toggleAll = () => {
    if (allSelected) setSelected(new Set());
    else setSelected(new Set(shown.map((e) => e.name)));
  };
  const toggleSelect = (name: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  };

  // 右键菜单：Esc 也关（M2.10 ⑩）
  useEffect(() => {
    if (!rowMenu) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setRowMenu(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [rowMenu]);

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
        const target = childPath(path, name);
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

  // 复制/移动共用（M2.10 ⑦）：file.copy / file.move，目标目录来自 PathPicker
  const doTransfer = async (dir: string) => {
    if (!transfer) return;
    const { mode, entry } = transfer;
    const from = selectedFull(entry.name);
    const to = childPath(dir, entry.name);
    try {
      if (mode === "copy") {
        const r = (await post.mutateAsync({ path: "/copy", body: { from, to } })) as { size?: string };
        toast(`已复制 ${entry.name} → ${dir}（${fmtSize(r.size ?? "0")}）`);
      } else {
        await post.mutateAsync({ path: "/move", body: { from, to } });
        toast(`已移动 ${entry.name} → ${dir}`);
      }
      setTransfer(null);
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
          const childFull = childPath(p, e.name);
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
        body: { path: selectedFull(removing.name), recursive: removing.isDir },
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
      const r = await api.get<{ result?: { result?: { content?: string; contentB64?: string } } }>(
        `/api/v1/servers/${sid}/files/download?path=${encodeURIComponent(selectedFull(e.name))}`,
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
      const target = childPath(path, uploadName);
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

  const createFile = async () => {
    try {
      const target = childPath(path, newFileName);
      await post.mutateAsync({ path: "", body: { path: target, content: "" } });
      toast(`已创建 ${newFileName}`);
      setNewFileOpen(false);
      setNewFileName("");
      void list.refetch();
    } catch (err) {
      toast(errMessage(err), "error");
    }
  };

  const reloadBin = () => {
    api
      .get<{ result?: { result?: { entries?: { name: string; created: string; isDir: boolean; size: string }[] } } }>(
        `/api/v1/servers/${sid}/files/recycle`,
      )
      .then((r) => {
        const inner = (r.result?.result ?? r.result) as { entries?: { name: string; created: string; isDir: boolean; size: string }[] } | undefined;
        setBin(inner?.entries ?? []);
      })
      .catch(() => setBin([]));
  };

  const rowMenuItems = (e: FileEntry) => {
    const full = selectedFull(e.name);
    const items: { label: string; icon?: React.ReactNode; danger?: boolean; onClick: () => void }[] = [];
    if (!e.isDir) {
      items.push({ label: "查看 / 编辑", icon: <Pencil className="size-3.5" />, onClick: () => { setViewing(e); setRowMenu(null); } });
      items.push({ label: "下载", icon: <Download className="size-3.5" />, onClick: () => { void downloadFile(e); setRowMenu(null); } });
      items.push({ label: "历史", icon: <HistoryIcon className="size-3.5" />, onClick: () => { setHistoryOf(e); setRowMenu(null); } });
      items.push({ label: "分享", icon: <Share2 className="size-3.5" />, onClick: () => { setShareOf(e); setRowMenu(null); } });
    }
    items.push({ label: "复制到…", icon: <Copy className="size-3.5" />, onClick: () => { setTransfer({ mode: "copy", entry: e }); setRowMenu(null); } });
    items.push({ label: "移动到…", icon: <FolderInput className="size-3.5" />, onClick: () => { setTransfer({ mode: "move", entry: e }); setRowMenu(null); } });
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
    return items;
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title="文件"
        description={`${allEntries.length} 项 · root 全机`}
        actions={
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => void list.refetch()}>
              <RefreshCw className="size-3.5" />
              刷新
            </Button>
            <Button
              variant={favFilter ? "subtle" : "outline"}
              size="sm"
              onClick={() => setFavFilter((v) => !v)}
              title="只看当前目录的收藏"
            >
              <Star className={`size-3.5 ${favFilter ? "fill-warning text-warning" : ""}`} />
              收藏{favCount > 0 ? ` ${favCount}` : ""}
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
                { label: "回收站", icon: <RecycleIcon className="size-3.5" />, onClick: () => { setBinOpen((v) => !v); if (!binOpen) reloadBin(); } },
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
          <Button variant="outline" size="sm" disabled={busy} onClick={() => setBatchRemoving(true)}>删除</Button>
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
            <button
              className="ml-auto cursor-pointer rounded border border-border px-2 py-0.5 text-xs text-muted-foreground transition-colors hover:border-primary/40 hover:text-foreground"
              onClick={up}
            >
              上一级
            </button>
          )}
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[820px] text-sm">
            <thead className="text-muted-foreground border-b text-left text-xs">
              <tr>
                <th className="w-8 px-2 py-1.5">
                  <input type="checkbox" checked={allSelected} onChange={toggleAll} className="accent-primary" aria-label="全选" />
                </th>
                <th className="w-8 px-2 py-1.5" title="收藏" />
                <th className="cursor-pointer px-4 py-1.5 select-none" onClick={() => toggleSort("name")}>名称{sortBy === "name" && (sortDir === 1 ? " ↑" : " ↓")}</th>
                <th className="cursor-pointer px-4 py-1.5 select-none" onClick={() => toggleSort("size")}>大小{sortBy === "size" && (sortDir === 1 ? " ↑" : " ↓")}</th>
                <th className="cursor-pointer px-4 py-1.5 select-none" onClick={() => toggleSort("mode")}>权限{sortBy === "mode" && (sortDir === 1 ? " ↑" : " ↓")}</th>
                <th className="cursor-pointer px-4 py-1.5 select-none" onClick={() => toggleSort("time")}>修改时间{sortBy === "time" && (sortDir === 1 ? " ↑" : " ↓")}</th>
                <th className="px-4 py-1.5">备注</th>
                <th className={`${STICKY_TH} px-4 py-1.5 text-right`}> </th>
              </tr>
            </thead>
            <tbody>
              {list.isLoading ? (
                <SkeletonRows cols={8} rows={7} />
              ) : shown.length > 0 ? (
                shown.map((e) => {
                  const full = childPath(path, e.name);
                  return (
                    <tr
                      key={e.name}
                      className={`group border-b last:border-0 hover:bg-muted/40 ${selected.has(e.name) ? "bg-primary/5" : ""} ${cutNames.includes(e.name) ? "opacity-50" : ""}`}
                      onContextMenu={(ev) => {
                        ev.preventDefault();
                        if (!selected.has(e.name)) toggleSelect(e.name);
                        setRowMenu({ x: ev.clientX, y: ev.clientY, entry: e });
                      }}
                    >
                      <td className="w-8 px-2 py-1.5">
                        <input
                          type="checkbox"
                          checked={selected.has(e.name)}
                          onChange={() => toggleSelect(e.name)}
                          className="accent-primary"
                          aria-label={`选择 ${e.name}`}
                        />
                      </td>
                      <td className="w-8 px-2 py-1.5">
                        <button
                          className="cursor-pointer text-muted-text hover:text-warning"
                          onClick={() => toggleFav(full)}
                          title={favorites[full] ? "取消收藏" : "收藏"}
                        >
                          <Star className={`size-3.5 ${favorites[full] ? "fill-warning text-warning" : ""}`} />
                        </button>
                      </td>
                      <td className="px-4 py-1.5">
                        <button
                          className="flex cursor-pointer items-center gap-2 text-left"
                          onClick={() => (e.isDir ? go(full) : setViewing({ ...e, name: e.name }))}
                        >
                          {e.isDir ? (
                            <Folder className="size-4 text-info" />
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
                      <td className="text-muted-foreground px-4 py-1.5">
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
                      <td className="px-4 py-1.5">
                        <Mono>{modeStr(e.mode)}</Mono>
                      </td>
                      <td className="text-muted-foreground px-4 py-1.5 text-xs">{e.modTime}</td>
                      <td className="px-4 py-1.5">
                        <input
                          className="w-32 rounded border border-transparent bg-transparent px-1 py-0.5 text-xs hover:border-border focus:border-border focus:outline-none"
                          value={remarks[e.name] ?? ""}
                          placeholder="—"
                          onChange={(ev) => setRemark(e.name, ev.target.value)}
                        />
                      </td>
                      <td className={`${STICKY_TD} px-4 py-1.5 text-right`}>
                        <Menu
                          align="right"
                          trigger={
                            <span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>
                          }
                          items={[
                            ...(!e.isDir
                              ? [
                                  { label: "查看 / 编辑", icon: <Pencil className="size-3.5" />, onClick: () => setViewing(e) },
                                  { label: "下载", icon: <Download className="size-3.5" />, onClick: () => void downloadFile(e) },
                                  // M2.16: these lived in rowMenuItems (the floating
                                  // right-click menu) only — the ⋯ menu renders its
                                  // own inline list and never got them.
                                  { label: "历史", icon: <HistoryIcon className="size-3.5" />, onClick: () => setHistoryOf(e) },
                                  { label: "分享", icon: <Share2 className="size-3.5" />, onClick: () => setShareOf(e) },
                                ]
                              : []),
                            { label: "复制到…", icon: <Copy className="size-3.5" />, onClick: () => { setTransfer({ mode: "copy", entry: e }); } },
                            { label: "移动到…", icon: <FolderInput className="size-3.5" />, onClick: () => { setTransfer({ mode: "move", entry: e }); } },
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
                })
              ) : null}
            </tbody>
          </table>
          {!list.isLoading && shown.length === 0 && (
            <div className="text-muted-foreground flex h-32 flex-col items-center justify-center gap-2 text-sm">
              {favFilter && favCount === 0 ? (
                <>
                  <Star className="size-5" />
                  <div>这个目录还没有收藏</div>
                  <div className="text-xs">点行首的星星收藏，再开右上角「收藏」过滤</div>
                </>
              ) : (
                <>
                  <FolderOpen className="size-5" />
                  <div>空目录</div>
                  <div className="text-xs">用「新建」或拖一个文件进来</div>
                </>
              )}
            </div>
          )}
        </div>
      </Card>
      </div>

      {viewing && <ViewerDialog sid={sid} entry={viewing} path={path} busy={busy} onClose={() => setViewing(null)} />}

      {transfer && (
        <PathPickerDialog
          sid={sid}
          title={`${transfer.mode === "copy" ? "复制" : "移动"}「${transfer.entry.name}」`}
          confirmLabel={transfer.mode === "copy" ? "复制到这里" : "移动到这里"}
          initialDir={path}
          busy={busy}
          onClose={() => setTransfer(null)}
          onPick={(dir) => void doTransfer(dir)}
        />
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
            {rowMenuItems(rowMenu.entry).map((it) => (
              <button
                key={it.label}
                onClick={it.onClick}
                className={`flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-muted/60 ${it.danger ? "text-destructive" : ""}`}
              >
                {it.icon}
                {it.label}
              </button>
            ))}
          </div>
        </div>
      )}

      <Dialog
        open={newFileOpen}
        onClose={() => setNewFileOpen(false)}
        title="新建文件"
        onSubmit={newFileName.trim() && !busy ? () => void createFile() : undefined}
        footer={
          <>
            <Button variant="ghost" onClick={() => setNewFileOpen(false)}>取消</Button>
            <Button disabled={!newFileName.trim() || busy} onClick={() => void createFile()}>创建</Button>
          </>
        }
      >
        <Input
          placeholder="文件名"
          value={newFileName}
          onChange={(e) => setNewFileName(e.target.value)}
        />
        <p className="mt-2 text-xs text-muted-text">创建在 <Mono className="text-secondary-foreground">{path}</Mono>，内容为空——建完点行「查看 / 编辑」写内容。</p>
      </Dialog>

      {mkdirOpen && <MkdirDialog path={path} busy={busy} onClose={() => setMkdirOpen(false)} onDone={() => setMkdirOpen(false)} />}
      {renaming && <RenameDialog entry={renaming} path={path} busy={busy} onClose={() => setRenaming(null)} onDone={() => setRenaming(null)} />}
      {chmodding && <ChmodDialog entry={chmodding} path={path} busy={busy} onClose={() => setChmodding(null)} onDone={() => setChmodding(null)} />}

      <Card>
        <CardHeader
          title="文件回收站"
          action={
            <span className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => { setBinOpen((v) => !v); if (!binOpen) reloadBin(); }}>
                {binOpen ? "收起" : "展开"}
              </Button>
              {binOpen && bin !== null && bin.length > 0 && (
                <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => setPurgeAllOpen(true)}>清空</Button>
              )}
            </span>
          }
        />
        {binOpen && (
          <>
            {bin === null && <SkeletonBlock rows={3} />}
            {bin !== null && bin.length === 0 && (
              <div className="p-4 text-sm text-muted-foreground">回收站是空的。</div>
            )}
            {bin !== null && bin.length > 0 && (
              <div className="overflow-x-auto">
              <table className="w-full min-w-[480px] text-sm">
                <thead>
                  <tr className="border-b text-left text-muted-foreground">
                    <th className="px-4 py-2">条目</th>
                    <th className="px-4 py-2">时间</th>
                    <th className={`${STICKY_TH} px-4 py-1.5 text-right`}>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {bin.map((e) => (
                    <tr key={e.name} className="group border-b last:border-0">
                      <td className="px-4 py-1.5"><Mono className="text-xs">{e.name}</Mono></td>
                      <td className="px-4 py-2 text-xs text-muted-foreground">{e.created}</td>
                      <td className={`${STICKY_TD} px-4 py-1.5 text-right`}>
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
              </div>
            )}
          </>
        )}
      </Card>

      <Dialog
        open={uploading}
        onClose={() => setUploading(false)}
        title="上传文件"
        onSubmit={uploadName && uploadB64 && !post.isPending ? () => void doUpload() : undefined}
        footer={
          <>
            <Button variant="ghost" onClick={() => setUploading(false)}>取消</Button>
            <Button disabled={!uploadName || !uploadB64 || post.isPending} onClick={() => void doUpload()}>上传</Button>
          </>
        }
      >
        <div className="space-y-3">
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
          {uploadB64 && <div className="text-muted-foreground text-xs">已读 {Math.round(uploadB64.length * 0.75 / 1024)} KB · 上传到 <Mono className="text-secondary-foreground">{path}</Mono></div>}
        </div>
      </Dialog>

      {historyOf && (
        <HistoryDialog
          entry={historyOf}
          path={path}
          onClose={() => setHistoryOf(null)}
          onRestored={() => {
            setHistoryOf(null);
            void list.refetch();
          }}
        />
      )}
      {shareOf && <ShareDialog entry={shareOf} path={path} onClose={() => setShareOf(null)} />}

      {chownning && <ChownDialog entry={chownning} path={path} busy={busy} onClose={() => setChownning(null)} onDone={() => setChownning(null)} />}
      {compressing && <CompressDialog entry={compressing} path={path} busy={busy} onClose={() => setCompressing(null)} onDone={() => setCompressing(null)} />}
      {decompressing && <DecompressDialog entry={decompressing} path={path} busy={busy} onClose={() => setDecompressing(null)} onDone={() => setDecompressing(null)} />}

      <ConfirmDialog
        open={!!removing}
        title={`删除「${removing?.name ?? ""}」`}
        description={
          removing?.isDir
            ? `${selectedFull(removing.name)} 连树删除（recursive）——不可恢复，要留就走回收站。`
            : `${selectedFull(removing?.name ?? "")} 直接删除，不可恢复。`
        }
        confirmLabel="删除"
        tone="danger"
        busy={busy}
        onClose={() => setRemoving(null)}
        onConfirm={doRemove}
      />

      <ConfirmDialog
        open={batchRemoving}
        title={`删除 ${selected.size} 个条目`}
        description="逐个执行：文件直接删，目录连树删（recursive）——都不可恢复。要留的先「回收站」。"
        confirmLabel="全部删除"
        tone="danger"
        busy={busy}
        onClose={() => setBatchRemoving(false)}
        onConfirm={async () => {
          await batchDelete();
          setBatchRemoving(false);
        }}
      />

      <ConfirmDialog
        open={purgeAllOpen}
        title="清空文件回收站"
        description={`回收站里 ${bin?.length ?? 0} 个条目全部永久删除——不可恢复。单个条目不急的话可以只点它自己的删除。`}
        confirmLabel="清空"
        tone="danger"
        busy={busy}
        onClose={() => setPurgeAllOpen(false)}
        onConfirm={async () => {
          try {
            await post.mutateAsync({ path: "/recycle/purge", body: { name: "" } });
            toast("回收站已清空");
            setBin([]);
          } catch (e) {
            toast(errMessage(e), "error");
          }
          setPurgeAllOpen(false);
        }}
      />
    </div>
  );
}

// ---- PathPicker（M2.10 ⑦，1Panel 式目录浏览器） ------------------------------------

function PathPickerDialog(props: {
  sid: string | undefined;
  title: string;
  confirmLabel: string;
  initialDir: string;
  busy: boolean;
  onClose: () => void;
  onPick: (dir: string) => void;
}) {
  const [dir, setDir] = useState(props.initialDir);
  const [draft, setDraft] = useState(props.initialDir);
  const list = useFileList(props.sid, dir);
  const dirs = (list.data?.entries ?? []).filter((e) => e.isDir);
  const crumbs = dir === "/" ? [] : dir.split("/").filter(Boolean);

  const go = (p: string) => {
    const np = p === "" ? "/" : p;
    setDir(np);
    setDraft(np);
  };

  return (
    <Dialog
      open
      onClose={props.onClose}
      title={props.title}
      width="max-w-lg"
      onSubmit={props.busy ? undefined : () => props.onPick(dir)}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose} disabled={props.busy}>取消</Button>
          <Button onClick={() => props.onPick(dir)} disabled={props.busy}>{props.confirmLabel}</Button>
        </>
      }
    >
      <div className="space-y-2.5">
        <div className="flex items-center gap-2">
          <Input
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            placeholder="/var/www"
            className="font-mono text-xs"
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                go(draft.trim() || "/");
              }
            }}
          />
          {dir !== "/" && (
            <Button variant="outline" size="sm" onClick={() => go(list.data?.parent ?? "/")}>上一级</Button>
          )}
        </div>
        <div className="text-muted-foreground flex flex-wrap items-center gap-1 text-xs">
          <button className="hover:underline cursor-pointer" onClick={() => go("/")}>根</button>
          {crumbs.map((c, i) => {
            const p = "/" + crumbs.slice(0, i + 1).join("/");
            return (
              <span key={p} className="flex items-center gap-1">
                <ChevronRight size={12} />
                <button className="hover:underline cursor-pointer" onClick={() => go(p)}>{c}</button>
              </span>
            );
          })}
        </div>
        <div className="max-h-64 overflow-y-auto rounded border border-border">
          {list.isLoading ? (
            <SkeletonBlock rows={4} />
          ) : (
            <div className="py-1">
              {dir !== "/" && (
                <button
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm text-muted-foreground hover:bg-muted/60"
                  onClick={() => go(list.data?.parent ?? "/")}
                >
                  <ChevronRight className="size-3.5 rotate-180" />
                  上一级
                </button>
              )}
              {dirs.map((d) => (
                <button
                  key={d.name}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-muted/60"
                  onClick={() => go(childPath(dir, d.name))}
                >
                  <Folder className="size-4 shrink-0 text-info" />
                  <span className="truncate">{d.name}</span>
                </button>
              ))}
              {dirs.length === 0 && (
                <p className="px-3 py-2 text-xs text-muted-text">没有子目录——直接在上方输入框敲路径，Enter 跳转。</p>
              )}
            </div>
          )}
        </div>
        <p className="text-muted-text text-xs">点目录进入；「{props.confirmLabel}」落在上方输入框显示的目录。移动时同目录同名 = 改名。</p>
      </div>
    </Dialog>
  );
}

// ---- 对话框（全部走共享 Dialog：Esc 关 / Enter 提交 / 自动聚焦） ----------------------

function ViewerDialog(props: {
  sid: string | undefined;
  entry: FileEntry;
  path: string;
  busy: boolean;
  onClose: () => void;
}) {
  const full = childPath(props.path, props.entry.name);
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
    <Dialog
      open
      onClose={props.onClose}
      width="max-w-4xl"
      title={
        <span className="flex items-center gap-2">
          {props.entry.name}
          <span className="text-muted-foreground text-xs font-normal">
            {fmtSize(props.entry.size)}
            {content.data?.truncated ? " · 已截断" : ""}
          </span>
        </span>
      }
      footer={
        editing ? (
          <>
            <Button variant="ghost" onClick={() => setEditing(false)}>取消</Button>
            <Button disabled={props.busy} onClick={() => void save()}>保存</Button>
          </>
        ) : (
          <Button
            variant="outline"
            onClick={() => {
              setDraft(content.data?.content ?? "");
              setEditing(true);
            }}
          >
            <Pencil className="size-3.5" />
            编辑
          </Button>
        )
      }
    >
      {content.isLoading ? (
        <SkeletonBlock rows={8} />
      ) : (
        <CodeEditor
          value={editing ? draft : (content.data?.content ?? "")}
          fileName={props.entry.name}
          onChange={(v) => setDraft(v)}
          readOnly={!editing}
          height="h-96"
        />
      )}
    </Dialog>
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
        body: { path: childPath(props.path, name.trim()) },
      });
      props.onDone();
      toast("目录已创建");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <Dialog
      open
      onClose={props.onClose}
      title="新建目录"
      onSubmit={name.trim() && !props.busy ? () => void submit() : undefined}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose}>取消</Button>
          <Button disabled={props.busy || !name.trim()} onClick={() => void submit()}>创建</Button>
        </>
      }
    >
      <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="目录名" />
      <p className="mt-2 text-xs text-muted-text">建在 <Mono className="text-secondary-foreground">{props.path}</Mono> 下。</p>
    </Dialog>
  );
}

function RenameDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState(props.entry.name);
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const from = childPath(props.path, props.entry.name);
  const submit = async () => {
    try {
      const to = childPath(props.path, name.trim());
      await post.mutateAsync({ path: "/move", body: { from, to } });
      props.onDone();
      toast("已重命名");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };
  return (
    <Dialog
      open
      onClose={props.onClose}
      title={`重命名「${props.entry.name}」`}
      onSubmit={name.trim() && name.trim() !== props.entry.name && !props.busy ? () => void submit() : undefined}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose}>取消</Button>
          <Button disabled={props.busy || !name.trim() || name === props.entry.name} onClick={() => void submit()}>重命名</Button>
        </>
      }
    >
      <Input value={name} onChange={(e) => setName(e.target.value)} />
      <p className="mt-2 text-xs text-muted-text">同目录改名走 file.move——改到别的目录用行菜单「复制 / 移动到…」。带扩展名一起写全。</p>
    </Dialog>
  );
}

function ChmodDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [mode, setMode] = useState(props.entry.mode?.toString(8) ?? "644");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = childPath(props.path, props.entry.name);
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
    <Dialog
      open
      onClose={props.onClose}
      title={`权限「${props.entry.name}」`}
      onSubmit={mode.trim() && !props.busy ? () => void submit() : undefined}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose}>取消</Button>
          <Button disabled={props.busy || !mode.trim()} onClick={() => void submit()}>应用</Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">八进制（如 755 / 644）</label>
          <Input value={mode} onChange={(e) => setMode(e.target.value)} />
        </div>
        <div className="text-muted-foreground text-xs">
          当前 {modeStr(props.entry.mode)}（八进制 {(props.entry.mode ?? 0).toString(8)}）· 上限 07777
        </div>
      </div>
    </Dialog>
  );
}

function ChownDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [user, setUser] = useState("");
  const [group, setGroup] = useState("");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = childPath(props.path, props.entry.name);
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
    <Dialog
      open
      onClose={props.onClose}
      title={`属主/属组「${props.entry.name}」`}
      onSubmit={(user.trim() || group.trim()) && !props.busy ? () => void submit() : undefined}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose}>取消</Button>
          <Button disabled={props.busy || (!user.trim() && !group.trim())} onClick={() => void submit()}>应用</Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">属主（用户名或 uid，留空不变）</label>
          <Input value={user} onChange={(e) => setUser(e.target.value)} placeholder="root" />
        </div>
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">属组（组名或 gid，留空不变）</label>
          <Input value={group} onChange={(e) => setGroup(e.target.value)} placeholder="www-data" />
        </div>
      </div>
    </Dialog>
  );
}

function CompressDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [format, setFormat] = useState("gz");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = childPath(props.path, props.entry.name);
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
    <Dialog
      open
      onClose={props.onClose}
      title={`压缩「${props.entry.name}」`}
      onSubmit={!props.busy ? () => void submit() : undefined}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose}>取消</Button>
          <Button disabled={props.busy} onClick={() => void submit()}>压缩</Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">格式</label>
          <div className="flex gap-2">
            <Button variant={format === "gz" ? "subtle" : "outline"} size="sm" onClick={() => setFormat("gz")}>tar.gz</Button>
            <Button variant={format === "zip" ? "subtle" : "outline"} size="sm" onClick={() => setFormat("zip")}>zip</Button>
          </div>
        </div>
        <div className="text-muted-foreground text-xs">产物与源同目录，源文件保留。</div>
      </div>
    </Dialog>
  );
}

function DecompressDialog(props: { entry: FileEntry; path: string; busy: boolean; onClose: () => void; onDone: () => void }) {
  const [dest, setDest] = useState("");
  const post = useFilePost(useLocalServer().local?.id);
  const toast = useUi((s) => s.toast);
  const full = childPath(props.path, props.entry.name);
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
    <Dialog
      open
      onClose={props.onClose}
      title={`解压「${props.entry.name}」`}
      onSubmit={!props.busy ? () => void submit() : undefined}
      footer={
        <>
          <Button variant="ghost" onClick={props.onClose}>取消</Button>
          <Button disabled={props.busy} onClick={() => void submit()}>解压</Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <label className="text-muted-foreground mb-1 block text-xs">目标目录（留空 = 压缩包所在目录）</label>
          <Input value={dest} onChange={(e) => setDest(e.target.value)} placeholder="/var/www" />
        </div>
        <div className="text-muted-foreground text-xs">.zip 和 .tar.gz 都认；zip-slip 有守卫。</div>
      </div>
    </Dialog>
  );
}
// ---- 文件历史（M2.14, 1Panel file history 吸纳） ----------------------------------

interface HistoryItem {
  id: string;
  path: string;
  size: number;
  mode: number;
  ts: string;
}

function HistoryDialog(props: {
  entry: FileEntry | null;
  path: string;
  onClose: () => void;
  onRestored: () => void;
}) {
  const { entry, path, onClose, onRestored } = props;
  const toast = useUi((s) => s.toast);
  const { local } = useLocalServer();
  const sid = local?.id;
  const [confirming, setConfirming] = useState<HistoryItem | null>(null);
  const [busy, setBusy] = useState(false);
  const full = entry ? childPath(path, entry.name) : "";

  const hist = useQuery({
    queryKey: ["file-history", full],
    queryFn: async () => {
      const r = await api.get<{ result?: { items?: HistoryItem[] } }>(
        `/api/v1/servers/${sid}/files/history?path=${encodeURIComponent(full)}&limit=20`,
      );
      return (r.result?.items ?? []) as HistoryItem[];
    },
    enabled: !!entry && !!sid,
  });

  useEffect(() => {
    if (!entry) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        if (confirming) setConfirming(null);
        else onClose();
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [entry, confirming, onClose]);

  if (!entry) return null;

  const restore = async (item: HistoryItem) => {
    setBusy(true);
    try {
      await api.post(`/api/v1/servers/${sid}/files/history/restore`, { id: item.id });
      toast(`已还原 ${item.path}`, "success");
      onRestored();
    } catch (e) {
      toast(errMessage(e), "error");
    } finally {
      setBusy(false);
      setConfirming(null);
    }
  };

  return (
    <>
      <Dialog open onClose={onClose} title={`历史 · ${entry.name}`} width="576px">
        <div className="max-h-80 overflow-y-auto">
          {hist.isLoading && <SkeletonRows cols={2} rows={3} />}
          {!hist.isLoading && (hist.data ?? []).length === 0 && (
            <p className="px-5 py-6 text-center text-sm text-muted-foreground">
              这个文件还没有快照——写或上传覆盖它之前会自动存一份
            </p>
          )}
          {(hist.data ?? []).map((it) => (
            <div key={it.id} className="flex items-center gap-3 border-b border-border/50 px-5 py-2.5 text-sm last:border-0">
              <span className="min-w-0 flex-1">
                <span className="block text-xs text-muted-foreground">{it.ts.replace("T", " ").slice(0, 19)}</span>
                <span className="block text-xs text-muted-text">
                  {fmtSize(String(it.size))} · {modeStr(it.mode)}
                </span>
              </span>
              <Button variant="outline" size="sm" disabled={busy} onClick={() => setConfirming(it)}>
                还原
              </Button>
            </div>
          ))}
        </div>
      </Dialog>
      {confirming && (
        <Dialog open onClose={() => setConfirming(null)} title="还原快照" width="448px">
          <div className="space-y-4 px-5 py-4">
            <p className="text-sm text-secondary-text">
              把 <Mono>{confirming.ts.replace("T", " ").slice(0, 19)}</Mono> 的快照拷回{" "}
              <Mono>{confirming.path}</Mono>。当前内容会先存一份快照再还原。
            </p>
            <div className="flex justify-end gap-2">
              <Button variant="outline" onClick={() => setConfirming(null)}>取消</Button>
              <Button disabled={busy} onClick={() => void restore(confirming)}>还原</Button>
            </div>
          </div>
        </Dialog>
      )}
    </>
  );
}

// ---- 文件分享（M2.16, 1Panel file share 吸纳） --------------------------------------

interface ShareRow {
  token: string;
  path: string;
  size: number;
  downloads: number;
  created_at: string;
  expires_at: string;
}

function ShareDialog(props: { entry: FileEntry | null; path: string; onClose: () => void }) {
  const { entry, path, onClose } = props;
  const toast = useUi((s) => s.toast);
  const { local } = useLocalServer();
  const sid = local?.id;
  const [hours, setHours] = useState(24);
  const [busy, setBusy] = useState(false);
  const full = entry ? childPath(path, entry.name) : "";

  const shares = useQuery({
    queryKey: ["file-shares", sid],
    queryFn: async () => {
      const r = await api.get<{ items?: ShareRow[] }>(`/api/v1/servers/${sid}/files/shares`);
      return (r.items ?? []) as ShareRow[];
    },
    enabled: !!entry && !!sid,
  });

  useEffect(() => {
    if (!entry) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [entry, onClose]);

  if (!entry) return null;

  const mine = (shares.data ?? []).filter((s) => s.path === full);
  const link = (token: string) => `${window.location.origin}/share/${token}`;

  const create = async () => {
    setBusy(true);
    try {
      await api.post(`/api/v1/servers/${sid}/files/share`, { path: full, expires_hours: hours });
      toast("分享链接已创建", "success");
      void shares.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (token: string) => {
    try {
      await api.del(`/api/v1/servers/${sid}/files/shares/${token}`);
      toast("已撤销", "success");
      void shares.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  return (
    <Dialog open onClose={onClose} title={`分享 · ${entry.name}`} width="560px">
      <div className="space-y-4 px-5 py-4">
        <div className="flex items-center gap-2">
          <label className="text-xs text-muted-foreground">有效期</label>
          {[1, 24, 168].map((h) => (
            <button
              key={h}
              className={`rounded border px-2.5 py-1 text-xs ${hours === h ? "border-primary bg-primary/5" : "border-border"}`}
              onClick={() => setHours(h)}
            >
              {h === 1 ? "1 小时" : h === 24 ? "24 小时" : "7 天"}
            </button>
          ))}
          <Button size="sm" className="ml-auto" disabled={busy} onClick={() => void create()}>
            创建链接
          </Button>
        </div>
        <div className="max-h-64 space-y-2 overflow-y-auto">
          {shares.isLoading && <SkeletonRows cols={2} rows={2} />}
          {!shares.isLoading && mine.length === 0 && (
            <p className="py-3 text-center text-xs text-muted-foreground">这个文件还没有分享链接</p>
          )}
          {mine.map((s) => (
            <div key={s.token} className="rounded border border-border p-2.5">
              <div className="flex items-center gap-2">
                <Mono className="min-w-0 flex-1 truncate text-xs">{link(s.token)}</Mono>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void navigator.clipboard.writeText(link(s.token))}
                >
                  复制
                </Button>
                <a
                  href={link(s.token)}
                  target="_blank"
                  rel="noreferrer"
                  className="rounded border border-border px-2 py-1 text-xs text-muted-foreground hover:text-foreground"
                >
                  打开
                </a>
                <button
                  onClick={() => void revoke(s.token)}
                  title="撤销"
                  className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-destructive"
                >
                  <Trash2 className="size-3.5" />
                </button>
              </div>
              <div className="mt-1 text-[11px] text-muted-text">
                {fmtBytes(s.size)} · 下载 {s.downloads} 次 · 过期 {s.expires_at.replace("T", " ").slice(0, 16)}
              </div>
            </div>
          ))}
        </div>
        <p className="text-[11px] text-muted-text">
          公开链接免认证——拿到 token 的人都能读。元数据在 central，内容走正常 file.read。
        </p>
      </div>
    </Dialog>
  );
}
