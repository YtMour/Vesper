import { useEffect, useMemo, useState } from "react";
import { ArrowDownToLine, ArrowUpFromLine, FileClock, Play, RefreshCw, Square, Terminal, Wrench } from "lucide-react";
import { fmtAgo, fmtBytes, fmtTime } from "../lib/format";
import {
  useComposeAction,
  useComposeFile,
  useComposeLogs,
  useComposeProjects,
  useComposeRegister,
  useComposeRollback,
  useComposeSave,
  useComposeStatus,
  useComposeValidate,
  useComposeVersions,
  useServers,
} from "../lib/hooks";
import { useAuth } from "../stores/auth";
import { errMessage } from "../lib/api";
import type { ComposeServiceStatus } from "../lib/types";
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
  PageHeader,
  Select,
  Spinner,
  StatusDot,
  Td,
  Th,
  Tr,
} from "../components/ui";

// Compose (M2.2): per-server project registry + docker compose ops.
// 10 ops — 9 dispatch through the task envelope (rootd, argv lane, no
// shell), compose.file.read is DB-direct. 202 responses mean "agent not
// settled yet": hooks poll the task and the list refetches on SSE.

export function ComposePage() {
  const servers = useServers();
  const list = servers.data ?? [];
  const [serverId, setServerId] = useState<string>("");
  const effective = serverId || list.find((s) => s.status === "online")?.id || list[0]?.id || "";

  return (
    <div className="space-y-6">
      <PageHeader
        title="Compose"
        description="docker compose 项目 — registry 落库 Central，动作经 rootd 以 argv 落到真实 CLI，无 shell"
        actions={
          <Select value={effective} onChange={(e) => setServerId(e.target.value)} className="w-56">
            {list.length === 0 && <option value="">暂无服务器</option>}
            {list.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}（{s.status}）
              </option>
            ))}
          </Select>
        }
      />
      {effective ? (
        <ComposeServerView serverId={effective} />
      ) : (
        <Card>
          <div className="p-5">
            <ErrorState error={new Error("暂无服务器")} />
          </div>
        </Card>
      )}
    </div>
  );
}

// ---- project list + register -----------------------------------------------------

function ComposeServerView({ serverId }: { serverId: string }) {
  const can = useAuth((s) => s.can);
  const projects = useComposeProjects(serverId);
  const [selected, setSelected] = useState<string>("");
  const [registerOpen, setRegisterOpen] = useState(false);

  const items = projects.data?.items ?? [];
  // Selection survives refetches; drop it if the project vanished.
  useEffect(() => {
    if (selected && items.length > 0 && !items.some((p) => p.name === selected)) setSelected("");
  }, [items, selected]);

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title="项目"
          action={
            <div className="flex items-center gap-2">
              <button
                onClick={() => void projects.refetch()}
                className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
                aria-label="刷新"
              >
                <RefreshCw size={14} className={projects.isFetching ? "animate-spin" : ""} />
              </button>
              {can("compose:admin") && (
                <Button size="sm" onClick={() => setRegisterOpen(true)}>
                  注册项目
                </Button>
              )}
            </div>
          }
        />
        {projects.isError && (
          <div className="px-5 pb-3">
            <ErrorState error={projects.error} onRetry={() => void projects.refetch()} />
          </div>
        )}
        {projects.data?.discovery === "error" && projects.data.discovery_error !== "discovery pending" && (
          <div className="px-5 pb-3 text-xs text-warning">
            discovery 失败：{projects.data.discovery_error}（registry 仍在，动作可用）
          </div>
        )}
        {items.length === 0 && !projects.isLoading ? (
          <div className="p-5">
            <EmptyState
              title="没有 compose 项目"
              hint="自动发现 docker compose 容器，或点「注册项目」纳管一份 compose 文件"
            />
          </div>
        ) : items.length > 0 ? (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-border text-left text-xs uppercase tracking-wider text-muted-foreground">
                  <Th className="w-52">项目</Th>
                  <Th>来源</Th>
                  <Th className="w-72">工作目录</Th>
                  <Th className="w-32">容器</Th>
                  <Th className="w-24">版本</Th>
                  <Th className="w-36">部署</Th>
                </tr>
              </thead>
              <tbody>
                {items.map((p) => (
                  <Tr
                    key={p.name}
                    onClick={() => setSelected(selected === p.name ? "" : p.name)}
                    className="cursor-pointer"
                  >
                    <Td>
                      <span className="flex items-center gap-2">
                        <Mono>{p.name}</Mono>
                        {selected === p.name && <Spinner className="size-3 opacity-0" />}
                      </span>
                    </Td>
                    <Td>
                      {p.managed ? (
                        <Badge tone="info">纳管</Badge>
                      ) : (
                        <Badge tone="muted">发现</Badge>
                      )}
                    </Td>
                    <Td className="text-xs">
                      <Mono>{p.working_dir || "—"}</Mono>
                    </Td>
                    <Td className="tabular-nums">
                      {p.containers_running} / {p.containers_total}
                    </Td>
                    <Td className="tabular-nums">{p.last_version ?? "—"}</Td>
                    <Td className="text-xs text-muted-text">
                      {p.last_deployed_at ? fmtAgo(p.last_deployed_at) : "—"}
                    </Td>
                  </Tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="flex items-center gap-3 p-5 text-sm text-muted-foreground">
            <Spinner /> 发现 compose 项目…
          </div>
        )}
      </Card>

      {selected && <ComposeProjectDetail serverId={serverId} project={selected} />}

      <RegisterDialog serverId={serverId} open={registerOpen} onClose={() => setRegisterOpen(false)} />
    </div>
  );
}

function RegisterDialog({
  serverId,
  open,
  onClose,
}: {
  serverId: string;
  open: boolean;
  onClose: () => void;
}) {
  const reg = useComposeRegister(serverId);
  const [name, setName] = useState("");
  const [workingDir, setWorkingDir] = useState("");
  const [fileName, setFileName] = useState("docker-compose.yml");

  return (
    <Dialog open={open} onClose={onClose} title="注册 compose 项目">
      <div className="space-y-3">
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">项目名（a-z0-9._-，≤63）</label>
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="web" />
        </div>
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">工作目录（绝对路径，作 jail 根）</label>
          <Input value={workingDir} onChange={(e) => setWorkingDir(e.target.value)} placeholder="/opt/web" />
        </div>
        <div>
          <label className="mb-1 block text-xs text-muted-foreground">文件名（相对工作目录）</label>
          <Input value={fileName} onChange={(e) => setFileName(e.target.value)} />
        </div>
        {reg.isError && <p className="text-xs text-destructive">{errMessage(reg.error)}</p>}
      </div>
      <div className="mt-4 flex justify-end gap-2">
        <Button variant="outline" size="sm" onClick={onClose}>
          取消
        </Button>
        <Button
          size="sm"
          disabled={!name || !workingDir.startsWith("/")}
          onClick={() =>
            reg.mutate(
              { name, working_dir: workingDir, file_name: fileName },
              { onSuccess: () => { setName(""); setWorkingDir(""); onClose(); } },
            )
          }
        >
          {reg.isPending && <Spinner className="size-3" />} 注册
        </Button>
      </div>
    </Dialog>
  );
}

// ---- project detail: actions + services + editor + versions + logs ----------------

function ComposeProjectDetail({ serverId, project }: { serverId: string; project: string }) {
  const can = useAuth((s) => s.can);
  const status = useComposeStatus(serverId, project);
  const file = useComposeFile(serverId, project);
  const versions = useComposeVersions(serverId, project);
  const action = useComposeAction(serverId);
  const logs = useComposeLogs(serverId);
  const save = useComposeSave(serverId);
  const validate = useComposeValidate(serverId);
  const rollback = useComposeRollback(serverId);

  const [draft, setDraft] = useState<string | null>(null);
  const [upAfterSave, setUpAfterSave] = useState(false);
  const [issues, setIssues] = useState<{ valid?: boolean; issues?: Array<Record<string, unknown>> } | null>(null);
  const [confirmDown, setConfirmDown] = useState(false);
  const [confirmRollback, setConfirmRollback] = useState<number | null>(null);
  const [actionOut, setActionOut] = useState<string>("");
  const [logOut, setLogOut] = useState<string>("");
  const [showLogs, setShowLogs] = useState(false);

  const content = draft ?? file.data?.content ?? "";
  const dirty = draft !== null && draft !== (file.data?.content ?? "");
  const services = useMemo(() => status.data ?? [], [status.data]);
  const canAdmin = can("compose:admin");

  function runAction(a: "up" | "down" | "restart" | "pull") {
    setActionOut("");
    action.mutate(
      { action: a, project },
      {
        onSuccess: (res) => {
          const out = `exit=${res.exitCode ?? 0}${res.exitCode ? " ⚠" : ""}\n${res.output ?? ""}`;
          setActionOut(out);
          if (res.exitCode === 0) setActionOut((s) => `✓ ${a} 完成\n${out}`);
          else setActionOut((s) => `⚠ ${a} exit=${res.exitCode}\n${out}`);
        },
        onError: (e) => setActionOut(`✗ ${a}: ${errMessage(e)}`),
      },
    );
  }

  return (
    <div className="space-y-4">
      {/* header row */}
      <div className="flex flex-wrap items-center gap-3">
        <h2 className="text-base font-semibold">
          <Mono>{project}</Mono>
        </h2>
        <Badge tone={status.data ? "info" : "muted"}>
          {services.length > 0 ? `${services.length} services` : "—"}
        </Badge>
        <span className="ml-auto flex items-center gap-2">
          {canAdmin && (
            <>
              <Button size="sm" variant="outline" disabled={action.isPending} onClick={() => runAction("up")}>
                <Play size={13} /> up
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={action.isPending}
                onClick={() => setConfirmDown(true)}
              >
                <Square size={13} /> down
              </Button>
              <Button size="sm" variant="outline" disabled={action.isPending} onClick={() => runAction("restart")}>
                <RefreshCw size={13} /> restart
              </Button>
              <Button size="sm" variant="outline" disabled={action.isPending} onClick={() => runAction("pull")}>
                <ArrowDownToLine size={13} /> pull
              </Button>
            </>
          )}
          <Button size="sm" variant="outline" disabled={logs.isPending} onClick={() => {
            setShowLogs((v) => !v);
            if (!showLogs) {
              logs.mutate({ project, tail: 200 }, { onSuccess: (r) => setLogOut(r.logs ?? "") });
            }
          }}>
            <Terminal size={13} /> logs
          </Button>
        </span>
      </div>

      {/* action output */}
      {actionOut && (
        <Card className="p-3">
          <pre className="max-h-40 overflow-auto whitespace-pre-wrap text-xs text-muted-foreground">{actionOut}</pre>
        </Card>
      )}

      {/* services */}
      <Card>
        <CardHeader
          title="服务状态"
          action={
            <button
              onClick={() => void status.refetch()}
              className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
              aria-label="刷新服务"
            >
              <RefreshCw size={13} className={status.isFetching ? "animate-spin" : ""} />
            </button>
          }
        />
        {status.isError ? (
          <div className="px-5 pb-4">
            <ErrorState error={status.error} onRetry={() => void status.refetch()} />
          </div>
        ) : services.length === 0 ? (
          <div className="flex items-center gap-3 p-5 text-sm text-muted-foreground">
            {status.isLoading ? <><Spinner /> 读取中…</> : "无运行中的服务（up 之后再看）"}
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-border text-left text-xs uppercase tracking-wider text-muted-foreground">
                  <Th className="w-44">Service</Th>
                  <Th className="w-48">Image</Th>
                  <Th className="w-24">State</Th>
                  <Th>Ports</Th>
                  <Th className="w-40">Container</Th>
                </tr>
              </thead>
              <tbody>
                {services.map((s: ComposeServiceStatus) => (
                  <Tr key={s.service + (s.containerId ?? "")}>
                    <Td><Mono>{s.service}</Mono></Td>
                    <Td className="text-xs"><Mono>{s.image}</Mono></Td>
                    <Td>
                      <span className="flex items-center gap-1.5">
                        <StatusDot status={s.state ?? ""} />
                        <span className="text-xs">{s.state ?? "—"}</span>
                      </span>
                    </Td>
                    <Td className="text-xs">{s.ports || "—"}</Td>
                    <Td className="text-xs"><Mono>{s.containerId ? s.containerId.slice(0, 12) : "—"}</Mono></Td>
                  </Tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-3">
        {/* editor */}
        <Card className="xl:col-span-2">
          <CardHeader
            title={<>compose 文件 <Mono className="text-xs">{file.data?.file_name ?? ""}</Mono> v{file.data?.version ?? 0}</>}
            action={
              <span className="text-xs text-muted-text">
                {file.data?.content_sha256 ? <Mono>{file.data.content_sha256.slice(0, 12)}</Mono> : "—"}
              </span>
            }
          />
          <div className="p-4 pt-0">
            <textarea
              value={content}
              onChange={(e) => setDraft(e.target.value)}
              spellCheck={false}
              rows={18}
              className="w-full resize-y rounded-md border border-border bg-background p-3 font-mono text-xs leading-5 focus:outline-none focus:ring-1 focus:ring-ring"
            />
            {issues && (
              <div className="mt-2 space-y-1">
                {issues.valid === false && issues.issues?.length === 0 && (
                  <p className="text-xs text-warning">校验无结果（检查 agent 是否在线）</p>
                )}
                {issues.valid && <p className="text-xs text-success">✓ 校验通过{issues.issues?.length ? `（${issues.issues.length} 条 warning）` : ""}</p>}
                {issues.issues?.map((it, i) => (
                  <p key={i} className={`text-xs ${it.severity === "error" ? "text-destructive" : "text-warning"}`}>
                    [{String(it.severity ?? "")}] {String(it.path ?? "")}{it.line ? `:${String(it.line)}` : ""}{" "}
                    {String(it.message ?? "")}
                  </p>
                ))}
              </div>
            )}
            {save.isError && <p className="mt-2 text-xs text-destructive">{errMessage(save.error)}</p>}
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={validate.isPending || !canAdmin}
                onClick={() =>
                  validate.mutate(
                    { project, content },
                    {
                      onSuccess: (r) => {
                        setIssues(r as { valid?: boolean; issues?: Array<Record<string, unknown>> });
                      },
                      onError: (e) => setIssues({ valid: false, issues: [{ severity: "error", message: errMessage(e) }] }),
                    },
                  )
                }
              >
                {validate.isPending ? <Spinner className="size-3" /> : <Wrench size={13} />} 校验
              </Button>
              <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
                <input
                  type="checkbox"
                  checked={upAfterSave}
                  onChange={(e) => setUpAfterSave(e.target.checked)}
                  disabled={!canAdmin}
                />
                保存后 up
              </label>
              <Button
                size="sm"
                disabled={!canAdmin || !dirty || save.isPending}
                onClick={() =>
                  save.mutate(
                    { project, content, up: upAfterSave },
                    { onSuccess: () => { setDraft(null); setIssues(null); } },
                  )
                }
              >
                {save.isPending ? <Spinner className="size-3" /> : <ArrowUpFromLine size={13} />} 保存{dirty ? " *" : ""}
              </Button>
              {draft !== null && !save.isPending && (
                <Button size="sm" variant="ghost" onClick={() => { setDraft(null); setIssues(null); }}>
                  放弃修改
                </Button>
              )}
            </div>
          </div>
        </Card>

        {/* versions */}
        <Card>
          <CardHeader title={<span className="flex items-center gap-1.5"><FileClock size={14} /> 版本历史</span>} />
          {versions.isLoading ? (
            <div className="flex items-center gap-3 p-5 text-sm text-muted-foreground"><Spinner /> 读取中…</div>
          ) : (versions.data ?? []).length === 0 ? (
            <div className="p-5 text-sm text-muted-text">还没有版本 — 保存第一个文件生成 v1</div>
          ) : (
            <ul className="max-h-[520px] divide-y divide-border overflow-y-auto">
              {(versions.data ?? []).map((v) => (
                <li key={v.version} className="flex items-center gap-2 px-4 py-2.5 text-xs">
                  <Mono className="w-8">v{v.version}</Mono>
                  <div className="min-w-0 flex-1">
                    <p className="truncate">{v.note || "—"}</p>
                    <p className="text-muted-text">
                      {fmtBytes(v.bytes)} · {v.created_by} · {fmtTime(v.created_at)}
                    </p>
                  </div>
                  {canAdmin && (
                    <Button size="sm" variant="ghost" disabled={rollback.isPending} onClick={() => setConfirmRollback(v.version)}>
                      回滚
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>

      {/* logs */}
      {showLogs && (
        <Card>
          <CardHeader
            title="日志（tail 200）"
            action={
              <button
                onClick={() => logs.mutate({ project, tail: 200 }, { onSuccess: (r) => setLogOut(r.logs ?? "") })}
                className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
                aria-label="刷新日志"
              >
                <RefreshCw size={13} className={logs.isPending ? "animate-spin" : ""} />
              </button>
            }
          />
          <div className="p-4 pt-0">
            {logs.isError ? (
              <ErrorState error={logs.error} onRetry={() => logs.mutate({ project, tail: 200 }, { onSuccess: (r) => setLogOut(r.logs ?? "") })} />
            ) : (
              <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-md border border-border bg-background p-3 font-mono text-[11px] leading-4">
                {logOut || "—"}
              </pre>
            )}
          </div>
        </Card>
      )}

      <ConfirmDialog
        open={confirmDown}
        onClose={() => setConfirmDown(false)}
        onConfirm={() => {
          setConfirmDown(false);
          runAction("down");
        }}
        title={`down ${project}`}
        description="compose down：停掉并移除该项目全部容器与网络（不删卷）。"
        confirmLabel="down"
        busy={action.isPending}
      />
      <ConfirmDialog
        open={confirmRollback !== null}
        onClose={() => setConfirmRollback(null)}
        onConfirm={() => {
          const v = confirmRollback!;
          setConfirmRollback(null);
          rollback.mutate(
            { project, version: v },
            {
              onSuccess: () => { setDraft(null); setIssues(null); },
            },
          );
        }}
        title={`回滚到 v${confirmRollback}`}
        description="旧内容写回磁盘并重新 up，记为一个新版本（note: rollback）。"
        confirmLabel="回滚"
        busy={rollback.isPending}
      />
    </div>
  );
}