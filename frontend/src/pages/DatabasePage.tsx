import { useState } from "react";
import { Database as DbIcon, KeyRound, Play, RefreshCw, SquareTerminal, Trash2, UserPlus } from "lucide-react";
import { errMessage } from "../lib/api";
import { useDbDatabases, useDbHistory, useDbList, useDbPost, useDbUsers, useLocalServer } from "../lib/hooks";
import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { DbDatabaseInfo, DbEngineInstance, DbUserInfo } from "../lib/types";
import { useUi } from "../stores/ui";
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
  Mono,
  Menu,
  PageHeader,
  Select,
  Skeleton,
  SkeletonRows,
  STICKY_TD,
  STICKY_TH,
  Table,
  Td,
  Th,
  Tr,
} from "../components/ui";

// 数据库（M2.3 batch 2）：引擎探测 + 库/用户列表 + 建库/drop/dump。
// postgres 走 psql（直连失败落 sudo -u postgres peer），mysql 走 socket
// auth，redis 无命名库（create/drop/dump 拒绝）。

// 专有名词大写——capitalize 会把 mysql 变成 "Mysql"
const ENGINE_DISPLAY: Record<string, string> = {
  postgres: "PostgreSQL",
  mysql: "MySQL",
  redis: "Redis",
};
const engineName = (e: string) => ENGINE_DISPLAY[e] ?? e;

function fmtBytes(size: string): string {
  const n = Number(size);
  if (!Number.isFinite(n) || n === 0) return "0";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

export function DatabasePage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const toast = useUi((s) => s.toast);
  const list = useDbList(sid);
  const post = useDbPost(sid);
  const [selected, setSelected] = useState<string>("");
  const [tab, setTab] = useState<"databases" | "users">("databases");
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState("");
  const [dropping, setDropping] = useState<DbDatabaseInfo | null>(null);
  const [dumping, setDumping] = useState<DbDatabaseInfo | null>(null);
  const [consoleSql, setConsoleSql] = useState("select version();");
  const [consoleOut, setConsoleOut] = useState<string | null>(null);
  const [consoleRunning, setConsoleRunning] = useState(false);
  const history = useDbHistory(sid);
  const [consoleTabs, setConsoleTabs] = useState<{ id: number; db: string; sql: string }[]>([{ id: 1, db: "", sql: "select version();" }]);
  const [activeTab, setActiveTab] = useState(1);
  const [nextTabId, setNextTabId] = useState(2);
  const [addingUser, setAddingUser] = useState(false);
  const [newUser, setNewUser] = useState("");
  const [newPass, setNewPass] = useState("");
  const [droppingUser, setDroppingUser] = useState<DbUserInfo | null>(null);
  const [grantingUser, setGrantingUser] = useState<DbUserInfo | null>(null);
  const [grantDb, setGrantDb] = useState("");
  const [grantPrivs, setGrantPrivs] = useState("SELECT,INSERT,UPDATE,DELETE");
  const [selectedDbs, setSelectedDbs] = useState<Set<string>>(new Set());
  const [batchDropping, setBatchDropping] = useState(false);

  const dbs = useDbDatabases(sid, selected);
  const users = useDbUsers(sid, selected);
  const [consoleDb, setConsoleDb] = useState("");

  const engines: DbEngineInstance[] = list.data ?? [];
  const active = engines.find((e) => e.engine === selected);
  const running = engines.filter((e) => e.running);

  const doCreate = async () => {
    try {
      await post.mutateAsync({ url: "/databases/create", body: { engine: selected, name: newName } });
      setCreating(false);
      setNewName("");
      toast(`库 ${newName} 已创建`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doDrop = async () => {
    if (!dropping) return;
    try {
      await post.mutateAsync({ url: "/databases/drop", body: { engine: selected, name: dropping.name } });
      toast(`库 ${dropping.name} 已删除`);
      setDropping(null);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doDump = async () => {
    if (!dumping) return;
    try {
      const r = (await post.mutateAsync({ url: "/databases/dump", body: { engine: selected, name: dumping.name } })) as {
        file?: string;
        size?: string;
      };
      toast(`dump 完成：${r.file}（${fmtBytes(r.size ?? "0")}）`);
      setDumping(null);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doRunQuery = async () => {
    const tab = consoleTabs.find((t) => t.id === activeTab);
    if (!tab || consoleRunning) return;
    setConsoleRunning(true);
    try {
      const r = await api.get<{ status: string; result?: { result?: { output?: string } } }>(
        `/api/v1/servers/${sid}/databases/query?engine=${selected}&database=${encodeURIComponent(tab.db)}&sql=${encodeURIComponent(tab.sql)}`,
      );
      const inner = (r.result?.result ?? r.result) as { output?: string } | undefined;
      setConsoleOut(inner?.output ?? "(无输出)");
      void history.refetch();
    } catch (e) {
      setConsoleOut("错误：" + errMessage(e));
    } finally {
      setConsoleRunning(false);
    }
  };

  const doAddUser = async () => {
    try {
      await post.mutateAsync({ url: "/databases/user/create", body: { engine: selected, name: newUser, password: newPass } });
      toast(`用户 ${newUser} 已创建`);
      setAddingUser(false);
      setNewUser("");
      setNewPass("");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doGrant = async () => {
    if (!grantingUser) return;
    try {
      await post.mutateAsync({ url: "/databases/user/grant", body: { engine: selected, name: grantingUser.name, database: grantDb, privileges: grantPrivs } });
      toast(`${grantingUser.name} → ${grantDb} 已授权`);
      setGrantingUser(null);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doDropUser = async () => {
    if (!droppingUser) return;
    try {
      await post.mutateAsync({ url: "/databases/user/drop", body: { engine: selected, name: droppingUser.name } });
      toast(`用户 ${droppingUser.name} 已删除`);
      setDroppingUser(null);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  // 批量 drop（M2.10 ①）：逐个执行，系统库名单里的跳过
  const SYSTEM_DBS = ["postgres", "template0", "template1", "information_schema", "mysql", "performance_schema", "sys"];
  const batchDropDbs = async () => {
    const names = [...selectedDbs].filter((n) => !SYSTEM_DBS.includes(n));
    let ok = 0;
    for (const name of names) {
      try {
        await post.mutateAsync({ url: "/databases/drop", body: { engine: selected, name } });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已删除 ${ok}/${names.length}`);
    setSelectedDbs(new Set());
    void dbs.refetch();
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title="数据库"
        description="引擎探测、库与用户、建库 / drop / dump"
        actions={
          <Button variant="outline" size="sm" onClick={() => void list.refetch()}>
            <RefreshCw className="size-3.5" /> 刷新
          </Button>
        }
      />

      {/* 引擎卡 */}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
        {(list.isLoading ? [] : engines).map((e) => (
          <button
            key={e.engine}
            onClick={() => {
              setSelected(e.engine);
              setTab("databases");
            }}
            className={`rounded-lg border p-3 text-left transition-colors ${
              selected === e.engine ? "border-primary bg-primary/5" : "border-border hover:border-primary/40"
            }`}
          >
            <div className="flex items-center gap-2">
              <DbIcon className="size-4 text-muted-foreground" />
              <span className="font-medium">{engineName(e.engine)}</span>
              <Badge tone={e.running ? "success" : e.installed ? "warning" : "muted"}>
                {e.running ? "运行中" : e.installed ? "未运行" : "未安装"}
              </Badge>
            </div>
            <div className="mt-1 text-xs text-muted-foreground">
              {e.running ? `端口 ${e.port}${e.version ? ` · ${e.version}` : ""}` : e.installed ? "CLI 在，端口不通" : "无 CLI"}
            </div>
          </button>
        ))}
        {list.isLoading &&
          [0, 1, 2].map((i) => (
            <div key={i} className="rounded-lg border border-border p-3">
              <Skeleton className="h-4 w-24 opacity-60" />
              <Skeleton className="mt-2 h-3 w-32 opacity-40" />
            </div>
          ))}
        {list.isError && <ErrorState error={list.error} onRetry={() => void list.refetch()} />}
      </div>

      {!selected && !list.isLoading && (
        <Card>
          <div className="flex flex-col items-center gap-1.5 px-6 py-10 text-center">
            <DbIcon className="size-5 text-muted-foreground" aria-hidden />
            <p className="text-sm text-secondary-text">选一个引擎</p>
            <p className="text-xs text-muted-text">库与用户列表、SQL console 出现在这里</p>
          </div>
        </Card>
      )}

      {/* 选中引擎的库/用户 */}
      {selected && active?.running && (
        <Card>
          <CardHeader
            title={
              <span className="flex items-center gap-2">
                {engineName(selected)}
                <span className="flex gap-1">
                  <Button
                    variant={tab === "databases" ? "subtle" : "ghost"}
                    size="sm"
                    onClick={() => setTab("databases")}
                  >
                    数据库
                  </Button>
                  <Button variant={tab === "users" ? "subtle" : "ghost"} size="sm" onClick={() => setTab("users")}>
                    用户
                  </Button>
                </span>
              </span>
            }
            action={
              tab === "databases" && selected !== "redis" ? (
                <Button size="sm" onClick={() => setCreating(true)}>
                  新建数据库
                </Button>
              ) : undefined
            }
          />
          {tab === "databases" && (
            <>
              {dbs.isError && <div className="p-4"><ErrorState error={dbs.error} onRetry={() => void dbs.refetch()} /></div>}
              {selectedDbs.size > 0 && selected !== "redis" && (
                <div className="flex items-center gap-2 border-b border-border bg-muted/30 px-4 py-2 text-sm">
                  <span className="text-muted-foreground">已选 {selectedDbs.size} 个库</span>
                  <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => setBatchDropping(true)}>
                    <Trash2 className="size-3.5" /> 删除
                  </Button>
                  <Button variant="ghost" size="sm" onClick={() => setSelectedDbs(new Set())}>取消</Button>
                </div>
              )}
              {dbs.data && (
                <Table>
                  <thead>
                    <tr>
                      {selected !== "redis" && (
                        <Th className="w-8">
                          <input
                            type="checkbox"
                            className="accent-primary"
                            aria-label="全选"
                            checked={(dbs.data ?? []).length > 0 && dbs.data.every((d) => selectedDbs.has(d.name))}
                            onChange={(e) => {
                              if (e.target.checked) setSelectedDbs(new Set(dbs.data.map((d) => d.name)));
                              else setSelectedDbs(new Set());
                            }}
                          />
                        </Th>
                      )}
                      <Th>名称</Th>
                      <Th className="text-right">{selected === "redis" ? "键数" : "大小"}</Th>
                      {selected !== "redis" && <Th className={`${STICKY_TH} text-right`}>操作</Th>}
                    </tr>
                  </thead>
                  <tbody>
                    {dbs.isLoading ? (
                      <SkeletonRows cols={selected === "redis" ? 2 : 3} rows={4} />
                    ) : (
                      dbs.data.map((d: DbDatabaseInfo) => (
                        <Tr key={d.name} className={`group hover:bg-muted/40 ${selectedDbs.has(d.name) ? "bg-primary/5" : ""}`}>
                          {selected !== "redis" && (
                            <Td>
                              <input
                                type="checkbox"
                                className="accent-primary"
                                aria-label={`选择 ${d.name}`}
                                checked={selectedDbs.has(d.name)}
                                onChange={() => {
                                  setSelectedDbs((prev) => {
                                    const next = new Set(prev);
                                    if (next.has(d.name)) next.delete(d.name);
                                    else next.add(d.name);
                                    return next;
                                  });
                                }}
                              />
                            </Td>
                          )}
                          <Td><Mono>{d.name}</Mono></Td>
                          <Td className="text-right tabular-nums">
                            {selected === "redis" ? d.size : fmtBytes(d.size)}
                          </Td>
                          {selected !== "redis" && (
                            <Td className={`${STICKY_TD} text-right`}>
                              <span className="flex justify-end gap-1">
                                <Button variant="ghost" size="sm" onClick={() => setDumping(d)}>
                                  <Play className="size-3.5" /> dump
                                </Button>
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  disabled={SYSTEM_DBS.includes(d.name)}
                                  title={SYSTEM_DBS.includes(d.name) ? "系统库" : undefined}
                                  onClick={() => setDropping(d)}
                                >
                                  <Trash2 className="size-3.5" />
                                </Button>
                              </span>
                            </Td>
                          )}
                        </Tr>
                      ))
                    )}
                  </tbody>
                </Table>
              )}
              {!dbs.isLoading && dbs.data && dbs.data.length === 0 && (
                <EmptyState title="还没有数据库" hint="点「新建数据库」建第一个——CREATE DATABASE 走引擎 CLI" />
              )}
            </>
          )}
          {tab === "users" && (
            <>
              <div className="flex justify-end px-4 pt-3">
                <Button size="sm" onClick={() => setAddingUser(true)}>
                  <UserPlus className="size-3.5" /> 新建用户
                </Button>
              </div>
              {users.isError && <div className="p-4"><ErrorState error={users.error} onRetry={() => void users.refetch()} /></div>}
              {users.data && (
                <Table>
                  <thead>
                    <tr>
                      <Th>用户</Th>
                      {selected === "mysql" && <Th>主机</Th>}
                      <Th className={`${STICKY_TH} text-right`}>操作</Th>
                    </tr>
                  </thead>
                  <tbody>
                    {users.isLoading ? (
                      <SkeletonRows cols={selected === "mysql" ? 3 : 2} rows={4} />
                    ) : (
                      users.data.map((u: DbUserInfo) => (
                        <Tr key={u.name + u.host} className="group hover:bg-muted/40">
                          <Td><Mono>{u.name}</Mono></Td>
                          {selected === "mysql" && <Td><Mono>{u.host}</Mono></Td>}
                          <Td className={`${STICKY_TD} text-right`}>
                            <Menu
                              align="right"
                              trigger={
                                <span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>
                              }
                              items={[
                                { label: "授权", icon: <KeyRound className="size-3.5" />, onClick: () => { setGrantingUser(u); setGrantDb(consoleTabs.find((t) => t.id === activeTab)?.db ?? ""); } },
                                {
                                  label: "删除用户",
                                  icon: <Trash2 className="size-3.5" />,
                                  danger: true,
                                  onClick: () => setDroppingUser(u),
                                },
                              ]}
                            />
                          </Td>
                        </Tr>
                      ))
                    )}
                  </tbody>
                </Table>
              )}
              {!users.isLoading && users.data && users.data.length === 0 && (
                <EmptyState title="还没有数据库用户" hint="点「新建用户」——应用账号走 CREATE USER + GRANT" />
              )}
            </>
          )}
        </Card>
      )}

      {/* SQL console */}
      {selected && active?.running && selected !== "redis" && (
        <Card>
          <CardHeader title={`SQL console（${engineName(selected)}）`} />
          <div className="space-y-2 px-4 pb-4">
            <div className="flex items-center gap-1 border-b border-border">
              {consoleTabs.map((t) => (
                <button
                  key={t.id}
                  onClick={() => setActiveTab(t.id)}
                  className={`flex items-center gap-1 px-3 py-1.5 text-xs ${activeTab === t.id ? "border-b-2 border-primary font-medium text-primary" : "text-muted-foreground"}`}
                >
                  {t.db || "未选库"}
                  {consoleTabs.length > 1 && (
                    <span
                      onClick={(e) => {
                        e.stopPropagation();
                        // 关的是当前标签 → 落到相邻那个（M2.10 ⑨：以前关完
                        // activeTab 指向死 id，console 空白像坏了）
                        const idx = consoleTabs.findIndex((x) => x.id === t.id);
                        const next = consoleTabs.filter((x) => x.id !== t.id);
                        setConsoleTabs(next);
                        if (activeTab === t.id) setActiveTab(next.length ? next[Math.min(idx, next.length - 1)].id : 0);
                      }}
                      className="ml-1 text-muted-foreground hover:text-foreground"
                    >
                      ×
                    </span>
                  )}
                </button>
              ))}
              <button
                onClick={() => {
                  const id = nextTabId;
                  setNextTabId(id + 1);
                  setConsoleTabs((tabs) => [...tabs, { id, db: "", sql: "" }]);
                  setActiveTab(id);
                }}
                className="px-2 py-1.5 text-xs text-muted-foreground hover:text-foreground"
              >
                +
              </button>
            </div>
            <div className="flex flex-wrap gap-2">
              <Select
                className="min-w-0 flex-1 sm:flex-none"
                value={consoleTabs.find((t) => t.id === activeTab)?.db ?? ""}
                onChange={(e) => {
                  const db = e.target.value;
                  setConsoleTabs((tabs) => tabs.map((t) => (t.id === activeTab ? { ...t, db } : t)));
                }}
              >
                <option value="">（不选库）</option>
                {(dbs.data ?? []).map((d) => (
                  <option key={d.name} value={d.name}>{d.name}</option>
                ))}
              </Select>
              <Button size="sm" disabled={consoleRunning} onClick={() => void doRunQuery()}>
                <SquareTerminal className="size-3.5" /> {consoleRunning ? "执行中…" : "执行"}
              </Button>
            </div>
            <textarea
              className="h-32 w-full rounded border border-border bg-muted/30 p-2 font-mono text-xs"
              value={consoleTabs.find((t) => t.id === activeTab)?.sql ?? ""}
              onChange={(e) => {
                const sql = e.target.value;
                setConsoleTabs((tabs) => tabs.map((t) => (t.id === activeTab ? { ...t, sql } : t)));
              }}
              onKeyDown={(e) => {
                if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                  e.preventDefault();
                  void doRunQuery();
                }
              }}
              placeholder="SQL…（Ctrl+Enter 执行）"
            />
            {consoleOut !== null && (
              <pre className="max-h-64 overflow-auto bg-muted/40 p-2 text-xs leading-5">{consoleOut}</pre>
            )}
            {(history.data?.length ?? 0) > 0 && (
              <div className="max-h-32 overflow-auto rounded border border-border">
                <div className="border-b border-border px-2 py-1 text-xs text-muted-foreground">历史</div>
                {history.data!.map((h) => (
                  <button
                    key={h.id}
                    onClick={() => setConsoleTabs((tabs) => tabs.map((t) => (t.id === activeTab ? { ...t, sql: h.sql, db: h.database } : t)))}
                    className="block w-full truncate px-2 py-1 text-left font-mono text-xs hover:bg-muted/40"
                    title={`${h.database} · ${h.ok ? "ok" : h.errorMsg} · ${h.createdAt}`}
                  >
                    {h.sql}
                  </button>
                ))}
              </div>
            )}
          </div>
        </Card>
      )}

      {selected && active && !active.running && (
        <Card>
          <div className="p-4 text-sm text-muted-foreground">
            {active.installed ? `${active.engine} CLI 已安装但端口 ${active.port} 不通。` : `${active.engine} 未安装（无 CLI）。`}
          </div>
        </Card>
      )}

      <Dialog
        open={creating}
        onClose={() => setCreating(false)}
        title="新建数据库"
        onSubmit={newName.trim() && !post.isPending ? () => void doCreate() : undefined}
      >
        <div className="space-y-3">
          <Input placeholder="库名" value={newName} onChange={(e) => setNewName(e.target.value)} autoFocus />
          <div className="text-xs text-muted-foreground">CREATE DATABASE 走 {selected} CLI，建在引擎默认表空间。</div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setCreating(false)}>取消</Button>
            <Button size="sm" disabled={!newName || post.isPending} onClick={() => void doCreate()}>创建</Button>
          </div>
        </div>
      </Dialog>

      <ConfirmDialog
        open={!!dropping}
        title={`删除数据库 ${dropping?.name ?? ""}`}
        description={
          <>
            {selected} 执行 <Mono className="text-secondary-foreground">DROP DATABASE {dropping?.name}</Mono>——整库带走，不可撤销。
            <span className="mt-1 block text-xs text-muted-text">要留就先 dump 一份（行内 dump 按钮）。</span>
          </>
        }
        confirmLabel="删除"
        tone="danger"
        busy={post.isPending}
        onConfirm={() => void doDrop()}
        onClose={() => setDropping(null)}
      />

      <Dialog open={addingUser} onClose={() => setAddingUser(false)} title="新建用户"
        onSubmit={newUser.trim() && newPass.length >= 8 && !post.isPending ? () => void doAddUser() : undefined}>
        <div className="space-y-3">
          <Input placeholder="用户名" value={newUser} onChange={(e) => setNewUser(e.target.value)} autoFocus />
          <Input placeholder="密码（≥8 位）" type="password" value={newPass} onChange={(e) => setNewPass(e.target.value)} />
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setAddingUser(false)}>取消</Button>
            <Button size="sm" disabled={!newUser || newPass.length < 8 || post.isPending} onClick={() => void doAddUser()}>创建</Button>
          </div>
        </div>
      </Dialog>

      <Dialog open={!!grantingUser} onClose={() => setGrantingUser(null)} title={`授权 ${grantingUser?.name ?? ""}`}
        onSubmit={grantDb && grantPrivs.trim() && !post.isPending ? () => void doGrant() : undefined}>
        <div className="space-y-3">
          <Select value={grantDb} onChange={(e) => setGrantDb(e.target.value)}>
            {(dbs.data ?? []).map((d) => (
              <option key={d.name} value={d.name}>{d.name}</option>
            ))}
          </Select>
          <Input value={grantPrivs} onChange={(e) => setGrantPrivs(e.target.value)} placeholder="SELECT,INSERT,UPDATE,DELETE" />
          <div className="text-xs text-muted-foreground">逗号分隔。白名单：ALL / SELECT / INSERT / UPDATE / DELETE / CREATE / DROP / REFERENCES / TRIGGER / TEMPORARY。</div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setGrantingUser(null)}>取消</Button>
            <Button size="sm" disabled={!grantDb || !grantPrivs || post.isPending} onClick={() => void doGrant()}>授权</Button>
          </div>
        </div>
      </Dialog>

      <ConfirmDialog
        open={!!droppingUser}
        title={`删除用户 ${droppingUser?.name ?? ""}`}
        description={
          <>
            {selected} 执行 <Mono className="text-secondary-foreground">DROP USER / DROP ROLE</Mono>——不可撤销，
            这个用户名下的授权一起走。
          </>
        }
        confirmLabel="删除"
        tone="danger"
        busy={post.isPending}
        onConfirm={() => void doDropUser()}
        onClose={() => setDroppingUser(null)}
      />

      <ConfirmDialog
        open={!!dumping}
        title={`导出 ${dumping?.name ?? ""}`}
        description={
          <>{selected === "mysql" ? "mysqldump" : "pg_dump"} 输出到 rootd 的 dump 目录——大库会等一会儿（预算 5 分钟）。</>
        }
        confirmLabel="导出"
        busy={post.isPending}
        onConfirm={() => void doDump()}
        onClose={() => setDumping(null)}
      />

      <ConfirmDialog
        open={batchDropping}
        title={`删除 ${selectedDbs.size} 个库`}
        description={
          <>
            逐个执行 <Mono className="text-secondary-foreground">DROP DATABASE</Mono>（{selected}）——系统库自动跳过，
            单个失败不拦其余。要留的先 dump。
          </>
        }
        confirmLabel="全部删除"
        tone="danger"
        busy={post.isPending}
        onClose={() => setBatchDropping(false)}
        onConfirm={async () => {
          await batchDropDbs();
          setBatchDropping(false);
        }}
      />
    </div>
  );
}