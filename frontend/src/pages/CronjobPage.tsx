import { useMemo, useState } from "react";
import {
  CalendarClock,
  FileText,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { errMessage } from "../lib/api";
import {
  useCronjobLogs,
  useCronjobPost,
  useCronjobs,
  useLocalServer,
} from "../lib/hooks";
import type { Cronjob } from "../lib/types";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  Menu,
  CardHeader,
  ConfirmDialog,
  ErrorState,
  Input,
  Mono,
  PageHeader,
  Spinner,
} from "../components/ui";

// 计划任务（M2.3）：任务存 rootd 状态文件，每次变更整表重渲染
// /etc/cron.d/vesper——调度器就是系统 cron，面板重启不丢任务。执行输出
// 重定向进 /var/log/vesper/cron/<id>.log，「立即运行」用来先试跑再等排期。

const SPEC_HINT = "分 时 日 月 星期，或 @daily / @weekly 等宏。例：0 2 * * *";

export function CronjobPage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const jobs = useCronjobs(sid);
  const post = useCronjobPost(sid);
  const toast = useUi((s) => s.toast);

  const [editing, setEditing] = useState<Cronjob | null>(null);
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState<Cronjob | null>(null);
  const [logJob, setLogJob] = useState<Cronjob | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());

  const list = useMemo(() => jobs.data?.jobs ?? [], [jobs.data]);
  const busy = post.isPending;

  const runNow = async (job: Cronjob) => {
    try {
      const res = (await post.mutateAsync({
        path: `/cronjobs/${job.id}/run`,
        body: {},
      })) as { exitCode?: number; output?: string; durationMs?: string } | undefined;
      const code = res?.exitCode ?? 0;
      toast(code === 0 ? `运行成功（${res?.durationMs ?? "?"}ms）` : `退出码 ${code}`, code === 0 ? "success" : "error");
      if (res?.output) setLogJob(job);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const toggle = async (job: Cronjob) => {
    try {
      await post.mutateAsync({
        path: `/cronjobs/${job.id}/toggle`,
        body: { enabled: !job.enabled },
      });
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const batchDeleteJobs = async () => {
    const ids = [...selected];
    let ok = 0;
    for (const id of ids) {
      try {
        await post.mutateAsync({ path: `/cronjobs/${id}`, method: "DELETE" });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已删除 ${ok}/${ids.length}`);
    setSelected(new Set());
    void jobs.refetch();
  };

  const doRemove = async () => {
    if (!removing) return;
    try {
      await post.mutateAsync({ path: `/cronjobs/${removing.id}`, method: "DELETE" });
      setRemoving(null);
      toast("任务已删除");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  if (jobs.isLoading) {
    return (
      <div className="flex h-64 items-center justify-center">
        <Spinner />
      </div>
    );
  }
  if (jobs.error) {
    return <ErrorState error={jobs.error} onRetry={() => void jobs.refetch()} />;
  }

  return (
    <div className="space-y-4">
      <PageHeader
        title="计划任务"
        description={`${list.length} 个任务 · /etc/cron.d/vesper${jobs.data?.fileSynced === false ? " · 文件与状态不一致" : ""}`}
        actions={
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => void jobs.refetch()}>
              <RefreshCw className="size-3.5" />
              刷新
            </Button>
            <Button size="sm" onClick={() => setCreating(true)}>
              <Plus className="size-3.5" />
              新建任务
            </Button>
          </div>
        }
      />

      {selected.size > 0 && (
        <div className="flex items-center gap-2 rounded border border-border bg-muted/30 px-4 py-2 text-sm">
          <span className="text-muted-foreground">已选 {selected.size} 个任务</span>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => void batchDeleteJobs()}>
            <Trash2 className="size-3.5" /> 批量删除
          </Button>
          <Button variant="ghost" size="sm" onClick={() => setSelected(new Set())}>取消</Button>
        </div>
      )}

      <Card>
        <CardHeader title="任务" />
        {list.length === 0 ? (
          <div className="text-muted-foreground p-4 text-sm">
            暂无任务。新建后写入 /etc/cron.d/vesper，系统 cron 按分钟粒度执行；命令输出重定向进日志文件。
          </div>
        ) : (
          <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-muted-foreground border-b text-left text-xs">
              <tr>
                <th className="w-8 px-2 py-2">
                  <input
                    type="checkbox"
                    className="accent-primary"
                    checked={list.length > 0 && list.every((j) => selected.has(j.id))}
                    onChange={(e) => {
                      if (e.target.checked) setSelected(new Set(list.map((j) => j.id)));
                      else setSelected(new Set());
                    }}
                  />
                </th>
                <th className="px-4 py-2">名称</th>
                <th className="px-4 py-2">调度</th>
                <th className="px-4 py-2">命令</th>
                <th className="px-4 py-2">状态</th>
                <th className="px-4 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.map((j) => (
                <tr key={j.id} className={`border-b last:border-0 hover:bg-muted/40 ${selected.has(j.id) ? "bg-primary/5" : ""}`}>
                  <td className="w-8 px-2 py-2">
                    <input
                      type="checkbox"
                      className="accent-primary"
                      checked={selected.has(j.id)}
                      onChange={() => {
                        setSelected((prev) => {
                          const next = new Set(prev);
                          if (next.has(j.id)) next.delete(j.id);
                          else next.add(j.id);
                          return next;
                        });
                      }}
                    />
                  </td>
                  <td className="px-4 py-2 font-medium">{j.name}</td>
                  <td className="px-4 py-2">
                    <Mono>{j.spec}</Mono>
                  </td>
                  <td className="text-muted-foreground max-w-64 truncate px-4 py-2" title={j.command}>
                    <Mono>{j.command}</Mono>
                  </td>
                  <td className="px-4 py-2">
                    <button
                      className="cursor-pointer"
                      disabled={busy}
                      onClick={() => void toggle(j)}
                      title={j.enabled ? "点击停用" : "点击启用"}
                    >
                      <Badge tone={j.enabled ? "success" : "muted"}>
                        {j.enabled ? "启用" : "停用"}
                      </Badge>
                    </button>
                  </td>
                  <td className="px-4 py-2 text-right">
                    <Menu
                      trigger={<span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>}
                      items={[
                        { label: "立即运行", icon: <Play className="size-3.5" />, onClick: () => void runNow(j) },
                        { label: "日志", icon: <FileText className="size-3.5" />, onClick: () => setLogJob(j) },
                        { label: "编辑", icon: <Pencil className="size-3.5" />, onClick: () => setEditing(j) },
                        { label: "删除", icon: <Trash2 className="size-3.5" />, danger: true, onClick: () => setRemoving(j) },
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

      {(creating || editing) && (
        <JobDialog
          job={editing}
          busy={busy}
          onClose={() => {
            setCreating(false);
            setEditing(null);
          }}
          onSubmit={async (body) => {
            try {
              if (editing) {
                await post.mutateAsync({ path: `/cronjobs/${editing.id}`, body, method: "PUT" });
                toast("任务已更新");
              } else {
                await post.mutateAsync({ path: "/cronjobs", body });
                toast("任务已创建");
              }
              setCreating(false);
              setEditing(null);
            } catch (e) {
              toast(errMessage(e), "error");
            }
          }}
        />
      )}

      <ConfirmDialog
        open={!!removing}
        title={`删除任务「${removing?.name ?? ""}」`}
        description={removing ? `${removing.spec} · ${removing.command} —— 日志文件保留。` : ""}
        confirmLabel="删除"
        tone="danger"
        busy={busy}
        onClose={() => setRemoving(null)}
        onConfirm={doRemove}
      />

      {logJob && <LogDialog job={logJob} sid={sid} onClose={() => setLogJob(null)} />}
    </div>
  );
}

function JobDialog(props: {
  job: Cronjob | null;
  busy: boolean;
  onClose: () => void;
  onSubmit: (body: { name: string; spec: string; command: string }) => void | Promise<void>;
}) {
  const [name, setName] = useState(props.job?.name ?? "");
  const [spec, setSpec] = useState(props.job?.spec ?? "0 2 * * *");
  const [command, setCommand] = useState(props.job?.command ?? "");

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-lg">
        <Card>
          <CardHeader title={props.job ? `编辑任务 #${props.job.id}` : "新建任务"} />
          <div className="space-y-3 p-4">
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">名称</label>
              <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="例如：每日备份" />
            </div>
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">调度（{SPEC_HINT}）</label>
              <Input value={spec} onChange={(e) => setSpec(e.target.value)} placeholder="0 2 * * *" />
            </div>
            <div>
              <label className="text-muted-foreground mb-1 block text-xs">命令（一行，≤1000 字符，% 自动转义）</label>
              <Input
                value={command}
                onChange={(e) => setCommand(e.target.value)}
                placeholder="/usr/local/bin/backup.sh"
                className="font-mono"
              />
            </div>
          </div>
          <div className="flex justify-end gap-2 border-t p-4">
            <Button variant="outline" size="sm" onClick={props.onClose}>
              取消
            </Button>
            <Button
              size="sm"
              disabled={props.busy || !name.trim() || !spec.trim() || !command.trim()}
              onClick={() => void props.onSubmit({ name: name.trim(), spec: spec.trim(), command: command.trim() })}
            >
              {props.job ? "保存" : "创建"}
            </Button>
          </div>
        </Card>
      </div>
    </div>
  );
}

function LogDialog(props: { job: Cronjob; sid: string | undefined; onClose: () => void }) {
  const logs = useCronjobLogs(props.sid, props.job.id, 200);
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={props.onClose}>
      <div onClick={(e) => e.stopPropagation()} className="w-full max-w-3xl">
        <Card>
          <CardHeader
            title={`日志 · ${props.job.name}`}
            action={
              <span className="text-muted-foreground text-xs">
                {logs.data ? `${logs.data.sizeBytes} 字节 · ${logs.data.modifiedAt || "无输出"}` : ""}
              </span>
            }
          />
          <div className="p-4">
            {logs.isLoading ? (
              <div className="flex h-40 items-center justify-center">
                <Spinner />
              </div>
            ) : logs.data && logs.data.lines.length > 0 ? (
              <pre className="bg-muted/30 max-h-96 overflow-auto rounded p-3 text-xs">
                {logs.data.lines.join("\n")}
              </pre>
            ) : (
              <div className="text-muted-foreground flex h-40 items-center justify-center text-sm">
                <span className="inline-flex items-center gap-2">
                  <CalendarClock className="size-4" />
                  暂无输出——任务跑过一次后这里会有内容
                </span>
              </div>
            )}
          </div>
        </Card>
      </div>
    </div>
  );
}