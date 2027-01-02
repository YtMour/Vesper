import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { UserCog, ShieldCheck, Plus, Pencil, Trash2, KeyRound } from "lucide-react";
import { api, errMessage } from "../lib/api";
import { fmtAgo } from "../lib/format";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  Dialog,
  Input,
  Menu,
  Mono,
  PageHeader,
  SkeletonRows,
  STICKY_TD,
} from "../components/ui";
import { useUi } from "../stores/ui";

// UsersPage (M2.16): the user & role management surface — the settings
// roadmap admitted "当前仅 SQL 直插" since Phase 1. Two tables, create/edit
// dialogs, role assignment. Guards live server-side (self-delete, last
// owner, builtin role) and surface as toast errors.

interface RoleRef {
  id: string;
  name: string;
}
interface UserRow {
  id: string;
  name: string;
  display_name: string;
  status: string;
  totp_enabled: boolean;
  last_login_at: string | null;
  last_login_ip: string;
  created_at: string;
  roles: RoleRef[];
}
interface RoleRow {
  id: string;
  name: string;
  builtin: boolean;
  description: string;
  permissions: string[];
  user_count: number;
}
interface PermRow {
  id: string;
  code: string;
  module: string;
}

export function UsersPage() {
  const qc = useQueryClient();
  const toast = useUi((s) => s.toast);
  const [editing, setEditing] = useState<UserRow | null>(null);
  const [creating, setCreating] = useState(false);
  const [deleting, setDeleting] = useState<UserRow | null>(null);
  const [roleEditing, setRoleEditing] = useState<RoleRow | null>(null);
  const [roleCreating, setRoleCreating] = useState(false);
  const [roleDeleting, setRoleDeleting] = useState<RoleRow | null>(null);

  const users = useQuery({
    queryKey: ["users"],
    queryFn: async () => {
      const r = await api.get<{ items: UserRow[] }>("/api/v1/users");
      return r.items ?? [];
    },
  });
  const roles = useQuery({
    queryKey: ["roles"],
    queryFn: async () => {
      const r = await api.get<{ items: RoleRow[] }>("/api/v1/roles");
      return r.items ?? [];
    },
  });

  const refresh = () => {
    void users.refetch();
    void roles.refetch();
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title="用户与角色"
        description="用户、角色与权限指派——守卫在服务端：不能删自己、最后一个 owner 不能动、内建角色只改权限不删"
        actions={
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={refresh}>
              刷新
            </Button>
            <Button size="sm" onClick={() => setCreating(true)}>
              <Plus size={14} /> 新建用户
            </Button>
          </div>
        }
      />

      <div className="grid gap-4 xl:grid-cols-[1fr_420px]">
        <Card>
          <CardHeader title={`用户（${users.data?.length ?? 0}）`} />
          {users.isLoading ? (
            <div className="p-4">
              <SkeletonRows cols={6} rows={4} />
            </div>
          ) : (
            <div className="max-h-[560px] overflow-auto">
              <table className="w-full min-w-[560px] text-sm">
                <thead className="text-muted-foreground border-b text-left text-xs sticky top-0 bg-card z-10">
                  <tr>
                    <th className="px-4 py-2">用户</th>
                    <th className="px-4 py-2">角色</th>
                    <th className="px-4 py-2">状态</th>
                    <th className="px-4 py-2">2FA</th>
                    <th className="px-4 py-2">最后登录</th>
                    <th className={`${STICKY_TD} px-4 py-2`} />
                  </tr>
                </thead>
                <tbody>
                  {(users.data ?? []).map((u) => (
                    <tr key={u.id} className="border-b last:border-0 hover:bg-muted/40">
                      <td className="px-4 py-2">
                        <span className="block font-medium">{u.display_name}</span>
                        <Mono className="text-xs text-muted-foreground">{u.name}</Mono>
                      </td>
                      <td className="px-4 py-2">
                        <span className="flex flex-wrap gap-1">
                          {u.roles.map((r) => (
                            <Badge key={r.id} tone={r.name === "owner" ? "accent" : r.name === "admin" ? "warning" : "muted"}>
                              {r.name}
                            </Badge>
                          ))}
                          {u.roles.length === 0 && <span className="text-xs text-muted-text">无</span>}
                        </span>
                      </td>
                      <td className="px-4 py-2">
                        <Badge tone={u.status === "active" ? "success" : u.status === "locked" ? "warning" : "muted"}>
                          {u.status}
                        </Badge>
                      </td>
                      <td className="px-4 py-2 text-xs">
                        {u.totp_enabled ? <ShieldCheck className="size-3.5 text-success" /> : <span className="text-muted-text">—</span>}
                      </td>
                      <td className="text-muted-foreground px-4 py-2 text-xs">
                        {u.last_login_at ? (
                          <span title={`${u.last_login_at} · ${u.last_login_ip}`}>{fmtAgo(u.last_login_at)}</span>
                        ) : (
                          "—"
                        )}
                      </td>
                      <td className={`${STICKY_TD} px-4 py-2 text-right`}>
                        <Menu
                          align="right"
                          trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                          items={[
                            { label: "编辑", icon: <Pencil className="size-3.5" />, onClick: () => setEditing(u) },
                            { label: "删除", icon: <Trash2 className="size-3.5 text-destructive" />, danger: true, onClick: () => setDeleting(u) },
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>

        <Card>
          <CardHeader
            title={`角色（${roles.data?.length ?? 0}）`}
            action={
              <Button variant="outline" size="sm" onClick={() => setRoleCreating(true)}>
                <Plus size={13} /> 新建
              </Button>
            }
          />
          <div className="max-h-[560px] overflow-auto">
            {(roles.data ?? []).map((r) => (
              <div key={r.id} className="flex items-center gap-3 border-b border-border/50 px-4 py-3 last:border-0">
                <span className="min-w-0 flex-1">
                  <span className="flex items-center gap-2">
                    <span className="font-medium">{r.name}</span>
                    {r.builtin && <Badge tone="muted">内建</Badge>}
                  </span>
                  <span className="block text-xs text-muted-foreground">
                    {r.permissions.length} 权限 · {r.user_count} 用户
                    {r.description && <span className="text-muted-text"> · {r.description}</span>}
                  </span>
                </span>
                <Menu
                  align="right"
                  trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                  items={[
                    { label: "编辑权限", icon: <Pencil className="size-3.5" />, onClick: () => setRoleEditing(r) },
                    ...(r.builtin
                      ? []
                      : [{ label: "删除", icon: <Trash2 className="size-3.5 text-destructive" />, danger: true, onClick: () => setRoleDeleting(r) }]),
                  ]}
                />
              </div>
            ))}
          </div>
        </Card>
      </div>

      {/* dialogs */}
      <UserDialog
        open={creating || !!editing}
        user={editing}
        roles={roles.data ?? []}
        onClose={() => {
          setCreating(false);
          setEditing(null);
        }}
        onDone={() => {
          setCreating(false);
          setEditing(null);
          refresh();
        }}
        toast={toast}
      />
      <RoleDialog
        open={roleCreating || !!roleEditing}
        role={roleEditing}
        onClose={() => {
          setRoleCreating(false);
          setRoleEditing(null);
        }}
        onDone={() => {
          setRoleCreating(false);
          setRoleEditing(null);
          refresh();
        }}
        toast={toast}
      />
      <ConfirmDialog
        open={!!deleting}
        title={`删除用户 ${deleting?.name ?? ""}`}
        description="级联清 user_roles / server_grants / sessions。最后一个 owner 不能删（服务端守卫）。"
        confirmLabel="删除"
        tone="danger"
        onClose={() => setDeleting(null)}
        onConfirm={async () => {
          try {
            await api.del(`/api/v1/users/${deleting!.id}`);
            toast(`已删除 ${deleting!.name}`, "success");
          } catch (e) {
            toast(errMessage(e), "error");
          } finally {
            setDeleting(null);
            refresh();
          }
        }}
      />
      <ConfirmDialog
        open={!!roleDeleting}
        title={`删除角色 ${roleDeleting?.name ?? ""}`}
        description="内建角色不能删；还有人挂着也不能删（服务端守卫）。"
        confirmLabel="删除"
        tone="danger"
        onClose={() => setRoleDeleting(null)}
        onConfirm={async () => {
          try {
            await api.del(`/api/v1/roles/${roleDeleting!.id}`);
            toast(`已删除角色 ${roleDeleting!.name}`, "success");
          } catch (e) {
            toast(errMessage(e), "error");
          } finally {
            setRoleDeleting(null);
            refresh();
          }
        }}
      />
    </div>
  );
}

// ---- user create/edit dialog -----------------------------------------------------

function UserDialog(props: {
  open: boolean;
  user: UserRow | null;
  roles: RoleRow[];
  onClose: () => void;
  onDone: () => void;
  toast: (m: string, k?: "success" | "error") => void;
}) {
  const { open, user, roles, onClose, onDone, toast } = props;
  const [name, setName] = useState("");
  const [display, setDisplay] = useState("");
  const [password, setPassword] = useState("");
  const [status, setStatus] = useState("active");
  const [roleIDs, setRoleIDs] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (open) {
      setName(user?.name ?? "");
      setDisplay(user?.display_name ?? "");
      setPassword("");
      setStatus(user?.status ?? "active");
      setRoleIDs(user?.roles.map((r) => r.id) ?? []);
    }
  }, [open, user]);

  if (!open) return null;

  const submit = async () => {
    setBusy(true);
    try {
      if (user) {
        await api.put(`/api/v1/users/${user.id}`, {
          display_name: display,
          status,
          password: password || undefined,
          role_ids: roleIDs,
        });
        toast(`已更新 ${user.name}`, "success");
      } else {
        await api.post("/api/v1/users", { name, display_name: display, password, role_ids: roleIDs });
        toast(`已创建 ${name}`, "success");
      }
      onDone();
    } catch (e) {
      toast(errMessage(e), "error");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={onClose} title={user ? `编辑用户 ${user.name}` : "新建用户"} width="480px">
      <div className="space-y-3 px-5 py-4">
        {!user && (
          <div>
            <label className="mb-1 block text-xs text-muted-foreground">用户名</label>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="operator2" className="font-mono" />
          </div>
        )}
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">显示名</label>
          <Input value={display} onChange={(e) => setDisplay(e.target.value)} placeholder={name || "显示名"} />
        </div>
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">
            {user ? "重置密码（留空不改）" : "密码"}
          </label>
          <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" />
        </div>
        {user && (
          <div>
            <label className="mb-1 block text-xs text-muted-foreground">状态</label>
            <div className="flex gap-2">
              {["active", "disabled", "locked"].map((s) => (
                <button
                  key={s}
                  className={`rounded border px-2.5 py-1 text-xs ${status === s ? "border-primary bg-primary/5" : "border-border"}`}
                  onClick={() => setStatus(s)}
                >
                  {s}
                </button>
              ))}
            </div>
          </div>
        )}
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">角色</label>
          <div className="flex flex-wrap gap-2">
            {roles.map((r) => (
              <label key={r.id} className="flex items-center gap-1.5 rounded border border-border px-2.5 py-1 text-xs">
                <input
                  type="checkbox"
                  className="accent-primary"
                  checked={roleIDs.includes(r.id)}
                  onChange={(e) =>
                    setRoleIDs((prev) => (e.target.checked ? [...prev, r.id] : prev.filter((x) => x !== r.id)))
                  }
                />
                {r.name}
              </label>
            ))}
          </div>
        </div>
        <div className="flex justify-end gap-2 pt-1">
          <Button variant="outline" onClick={onClose}>取消</Button>
          <Button disabled={busy || (!user && (!name || password.length < 6))} onClick={() => void submit()}>
            {user ? "保存" : "创建"}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}

// ---- role edit dialog (permissions grouped by module) ------------------------------

function RoleDialog(props: {
  open: boolean;
  role: RoleRow | null;
  onClose: () => void;
  onDone: () => void;
  toast: (m: string, k?: "success" | "error") => void;
}) {
  const { open, role, onClose, onDone, toast } = props;
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [codes, setCodes] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);

  const perms = useQuery({
    queryKey: ["permissions"],
    queryFn: async () => {
      const r = await api.get<{ items: PermRow[] }>("/api/v1/permissions");
      return r.items ?? [];
    },
    enabled: open,
  });

  useEffect(() => {
    if (open) {
      setName(role?.name ?? "");
      setDescription(role?.description ?? "");
      setCodes(role?.permissions ?? []);
    }
  }, [open, role]);

  if (!open) return null;

  const submit = async () => {
    setBusy(true);
    try {
      if (role) {
        await api.put(`/api/v1/roles/${role.id}`, { description, codes });
        toast(`已更新角色 ${role.name}`, "success");
      } else {
        await api.post("/api/v1/roles", { name, description, codes });
        toast(`已创建角色 ${name}`, "success");
      }
      onDone();
    } catch (e) {
      toast(errMessage(e), "error");
    } finally {
      setBusy(false);
    }
  };

  // group by module, modules in first-appearance order
  const byModule = new Map<string, PermRow[]>();
  for (const p of perms.data ?? []) {
    if (!byModule.has(p.module)) byModule.set(p.module, []);
    byModule.get(p.module)!.push(p);
  }

  return (
    <Dialog open onClose={onClose} title={role ? `角色权限 · ${role.name}` : "新建角色"} width="560px">
      <div className="space-y-3 px-5 py-4">
        {!role && (
          <div>
            <label className="mb-1 block text-xs text-muted-foreground">角色名</label>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="deployer" className="font-mono" />
          </div>
        )}
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">描述</label>
          <Input value={description} onChange={(e) => setDescription(e.target.value)} placeholder="可选" />
        </div>
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">
            权限（{codes.length} / {perms.data?.length ?? 0}）
          </label>
          <div className="max-h-72 space-y-2.5 overflow-y-auto rounded border border-border p-3">
            {perms.isLoading && <SkeletonRows cols={2} rows={4} />}
            {[...byModule.entries()].map(([mod, list]) => (
              <div key={mod}>
                <div className="mb-1 font-mono text-[10px] text-muted-text">{mod}</div>
                <div className="flex flex-wrap gap-1.5">
                  {list.map((p) => (
                    <label
                      key={p.id}
                      className={`flex items-center gap-1.5 rounded border px-2 py-0.5 text-[11px] ${
                        codes.includes(p.code) ? "border-primary/50 bg-primary/5" : "border-border"
                      }`}
                    >
                      <input
                        type="checkbox"
                        className="accent-primary"
                        checked={codes.includes(p.code)}
                        onChange={(e) =>
                          setCodes((prev) => (e.target.checked ? [...prev, p.code] : prev.filter((x) => x !== p.code)))
                        }
                      />
                      <Mono>{p.code}</Mono>
                    </label>
                  ))}
                </div>
              </div>
            ))}
          </div>
        </div>
        <div className="flex justify-end gap-2 pt-1">
          <Button variant="outline" onClick={onClose}>取消</Button>
          <Button disabled={busy || (!role && !name)} onClick={() => void submit()}>
            {role ? "保存" : "创建"}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}