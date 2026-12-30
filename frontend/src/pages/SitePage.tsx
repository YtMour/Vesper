import { useState } from "react";
import { CheckCircle2, Globe, RefreshCw, RotateCw } from "lucide-react";
import { errMessage } from "../lib/api";
import { useLocalServer, useNginxPost, useNginxStatus, useNginxVhosts } from "../lib/hooks";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  ErrorState,
  Mono,
  PageHeader,
  Spinner,
  Table,
  Td,
  Th,
  Tr,
} from "../components/ui";

// 站点（M2.3 batch 4）：nginx status + vhost 解析 + test/reload/restart。
// restart 要 force——瞬断所有站点；引擎先跑 nginx -t，配置坏了直接拒。
// vhost CRUD 留 M2.4（站点面完整切片）。

export function SitePage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const toast = useUi((s) => s.toast);
  const status = useNginxStatus(sid);
  const vhosts = useNginxVhosts(sid);
  const post = useNginxPost(sid);
  const [restarting, setRestarting] = useState(false);

  const doTest = async () => {
    try {
      const r = (await post.mutateAsync({ url: "/nginx/action", body: { action: "test" } })) as { output?: string };
      toast(`nginx -t 通过：${r.output}`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doReload = async () => {
    try {
      await post.mutateAsync({ url: "/nginx/action", body: { action: "reload" } });
      toast("nginx 已 reload");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doRestart = async () => {
    try {
      await post.mutateAsync({ url: "/nginx/action", body: { action: "restart", force: true } });
      toast("nginx 已 restart");
      setRestarting(false);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title="站点"
        description="nginx 状态、虚拟主机与服务动作"
        actions={
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void status.refetch();
              void vhosts.refetch();
            }}
          >
            <RefreshCw className="size-3.5" /> 刷新
          </Button>
        }
      />

      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              nginx
              {status.data && (
                <Badge tone={status.data.running ? "success" : status.data.installed ? "warning" : "muted"}>
                  {status.data.running ? "运行中" : status.data.installed ? "未运行" : "未安装"}
                </Badge>
              )}
            </span>
          }
          action={
            <span className="flex gap-2">
              <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => void doTest()}>
                <CheckCircle2 className="size-3.5" /> nginx -t
              </Button>
              <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => void doReload()}>
                <RotateCw className="size-3.5" /> reload
              </Button>
              <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => setRestarting(true)}>
                restart
              </Button>
            </span>
          }
        />
        {status.isLoading && <div className="p-4"><Spinner /></div>}
        {status.isError && <div className="p-4"><ErrorState error={status.error} onRetry={() => void status.refetch()} /></div>}
        {status.data && (
          <div className="space-y-1 px-4 pb-4 text-sm text-muted-foreground">
            {status.data.installed ? (
              <>
                <div>版本 <Mono>{status.data.version || "—"}</Mono> · unit <Mono>{status.data.unit}</Mono></div>
                {status.data.configPath && <div>配置 <Mono>{status.data.configPath}</Mono></div>}
              </>
            ) : (
              <div className="flex items-center gap-2">
                <Globe className="size-4" /> nginx 不在 PATH——装上就有 vhost 数据。
              </div>
            )}
          </div>
        )}
      </Card>

      <Card>
        <CardHeader title="虚拟主机" />
        {vhosts.isLoading && <div className="p-4"><Spinner /></div>}
        {vhosts.isError && <div className="p-4"><ErrorState error={vhosts.error} onRetry={() => void vhosts.refetch()} /></div>}
        {vhosts.data && vhosts.data.length === 0 && (
          <div className="p-4 text-sm text-muted-foreground">没有解析到 server 块。</div>
        )}
        {vhosts.data && vhosts.data.length > 0 && (
          <Table>
            <thead>
              <tr>
                <Th>listen</Th>
                <Th>server_name</Th>
                <Th>root</Th>
                <Th>SSL</Th>
                <Th>来源</Th>
              </tr>
            </thead>
            <tbody>
              {vhosts.data.map((v, i) => (
                <Tr key={v.file + i}>
                  <Td><Mono>{v.listen}</Mono></Td>
                  <Td><Mono>{v.serverName || "—"}</Mono></Td>
                  <Td><Mono>{v.root || "—"}</Mono></Td>
                  <Td>{v.ssl ? <Badge tone="success">ssl</Badge> : "—"}</Td>
                  <Td className="text-xs text-muted-foreground"><Mono>{v.file}</Mono></Td>
                </Tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>

      <ConfirmDialog
        open={restarting}
        title="重启 nginx"
        description="restart 会瞬断所有站点（引擎会先跑 nginx -t，配置坏了直接拒绝）。"
        confirmLabel="重启"
        tone="danger"
        busy={post.isPending}
        onConfirm={() => void doRestart()}
        onClose={() => setRestarting(false)}
      />
    </div>
  );
}