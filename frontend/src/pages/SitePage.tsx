import { useState } from "react";
import { CheckCircle2, Eye, FileText, Globe, Lock, Network, Pencil, Plus, RefreshCw, RotateCw, Tags, Trash2, BadgeCheck } from "lucide-react";
import { errMessage } from "../lib/api";
import { useLocalServer, useNginxPost, useNginxStatus, useNginxVhosts, useSiteRead } from "../lib/hooks";
import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { NginxVhost } from "../lib/types";
import { useUi } from "../stores/ui";
import { CodeEditor } from "../components/editor/CodeEditor";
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
  Menu,
  Mono,
  PageHeader,
  SkeletonBlock,
  SkeletonRows,
  STICKY_TD,
  STICKY_TH,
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
  const [creating, setCreating] = useState(false);
  const [domain, setDomain] = useState("");
  const [root, setRoot] = useState("");
  const [port, setPort] = useState("80");
  const [wizardStep, setWizardStep] = useState(0);
  const [wizardKind, setWizardKind] = useState<"static" | "proxy">("static");
  const [wizardUpstream, setWizardUpstream] = useState("");
  const [removing, setRemoving] = useState<NginxVhost | null>(null);
  const [sslDomain, setSslDomain] = useState<string>("");
  const [certFile, setCertFile] = useState("");
  const [keyFile, setKeyFile] = useState("");
  const [editing, setEditing] = useState<string>("");
  const [editContent, setEditContent] = useState("");
  const [proxying, setProxying] = useState<string>("");
  const [upstream, setUpstream] = useState("");
  const [certbotDomain, setCertbotDomain] = useState<string>("");
  const [certbotEmail, setCertbotEmail] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [batchRemoving, setBatchRemoving] = useState(false);
  const [domainsDomain, setDomainsDomain] = useState<string>("");
  const [domainNames, setDomainNames] = useState("");
  const [logsDomain, setLogsDomain] = useState<string>("");
  const [logsOut, setLogsOut] = useState<string | null>(null);
  const [logFile, setLogFile] = useState("access.log");
  const [recycleOpen, setRecycleOpen] = useState(false);
  const [purging, setPurging] = useState<string | null>(null);
  const [viewing, setViewing] = useState<string>("");
  const siteRead = useSiteRead(sid, viewing);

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

  const doCreate = async () => {
    try {
      const r = (await post.mutateAsync({ url: "/sites/create", body: { domain, root: root || undefined, port: port || undefined } })) as {
        file?: string;
      };
      if (wizardKind === "proxy" && wizardUpstream) {
        await post.mutateAsync({ url: "/sites/proxy", body: { domain, upstream: wizardUpstream } });
        toast(`站点 ${domain} 已创建并反代到 ${wizardUpstream}`);
      } else {
        toast(`站点 ${domain} 已创建：${r.file}`);
      }
      setCreating(false);
      setWizardStep(0);
      setWizardKind("static");
      setWizardUpstream("");
      setDomain("");
      setRoot("");
      setPort("80");
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doRemove = async () => {
    if (!removing) return;
    try {
      await post.mutateAsync({ url: "/sites/remove", body: { domain: removing.serverName.split(" ")[0] } });
      toast(`站点 ${removing.serverName} 已删除`);
      setRemoving(null);
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doSSL = async () => {
    try {
      await post.mutateAsync({ url: "/sites/ssl", body: { domain: sslDomain, cert_file: certFile, key_file: keyFile } });
      toast(`${sslDomain} SSL 已启用`);
      setSslDomain("");
      setCertFile("");
      setKeyFile("");
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doSSLOff = async (domain: string) => {
    try {
      await post.mutateAsync({ url: "/sites/ssl/off", body: { domain } });
      toast(`${domain} SSL 已关闭`);
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const openEditor = async (domain: string) => {
    setEditing(domain);
    setEditContent("");
    try {
      const r = await api.get<{ status: string; result?: { result?: { content?: string } } }>(
        `/api/v1/servers/${sid}/sites/read?domain=${encodeURIComponent(domain)}`,
      );
      const inner = (r.result?.result ?? r.result) as { content?: string } | undefined;
      setEditContent(inner?.content ?? "");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doUpdate = async () => {
    try {
      await post.mutateAsync({ url: "/sites/update", body: { domain: editing, content: editContent } });
      toast(`站点 ${editing} 已更新`);
      setEditing("");
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const openLogs = async (domain: string) => {
    setLogsDomain(domain);
    setLogsOut(null);
    try {
      const r = await api.get<{ status: string; result?: { result?: { content?: string; path?: string } } }>(
        `/api/v1/servers/${sid}/sites/logs?domain=${encodeURIComponent(domain)}&lines=200`,
      );
      const inner = (r.result?.result ?? r.result) as { content?: string; path?: string } | undefined;
      setLogsOut((inner?.content || "(无日志)") + (inner?.path ? `\n--- ${inner.path}` : ""));
    } catch (e) {
      setLogsOut("错误：" + errMessage(e));
    }
  };

  const recycle = useQuery({
    queryKey: ["site-recycle", sid],
    queryFn: async () => {
      const r = await api.get<{ status: string; result?: { result?: { entries?: { name: string; domain: string; created: string }[] } } }>(
        `/api/v1/servers/${sid}/sites/recycle`,
      );
      const inner = (r.result?.result ?? r.result) as { entries?: { name: string; domain: string; created: string }[] } | undefined;
      return inner?.entries ?? [];
    },
    enabled: !!sid && recycleOpen,
  });

  const doPurge = async (name?: string) => {
    try {
      await post.mutateAsync({ url: "/sites/recycle/purge", body: { name: name ?? "" } });
      toast(name ? "已清除" : "回收站已清空");
      setPurging(null);
      void recycle.refetch();
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doProxy = async () => {
    try {
      await post.mutateAsync({ url: "/sites/proxy", body: { domain: proxying, upstream } });
      toast(`${proxying} → ${upstream} 反代已生效`);
      setProxying("");
      setUpstream("");
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doDomains = async () => {
    try {
      const names = domainNames.split(/[\s,]+/).map((s) => s.trim()).filter(Boolean);
      await post.mutateAsync({ url: "/sites/domains", body: { domain: domainsDomain, names } });
      toast(`${domainsDomain} 域名已更新`);
      setDomainsDomain("");
      setDomainNames("");
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doCertbot = async () => {
    try {
      const r = (await post.mutateAsync({ url: "/sites/certbot", body: { domain: certbotDomain, email: certbotEmail } })) as {
        cert_path?: string;
      };
      toast(`${certbotDomain} 证书已签发：${r.cert_path}`);
      setCertbotDomain("");
      setCertbotEmail("");
      void vhosts.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const selectedVhosts = (vhosts.data ?? []).filter((v) => selected.has(v.serverName || v.file));
  const batchDeleteSites = async () => {
    let ok = 0;
    for (const v of selectedVhosts) {
      try {
        await post.mutateAsync({ url: "/sites/remove", body: { domain: v.serverName.split(" ")[0] } });
        ok++;
      } catch {
        // keep going
      }
    }
    toast(`已删除 ${ok}/${selectedVhosts.length}`);
    setSelected(new Set());
    void vhosts.refetch();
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
        {status.isLoading && <SkeletonBlock rows={2} />}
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
        <CardHeader
          title="虚拟主机"
          action={
            <Button size="sm" disabled={!local} title={local ? undefined : "等本机服务器解析完成"} onClick={() => setCreating(true)}>
              <Plus className="size-3.5" /> 新建站点
            </Button>
          }
        />
        {vhosts.isLoading && (
          <Table>
            <thead>
              <tr>
                <Th className="w-8"> </Th><Th>listen</Th><Th>server_name</Th><Th>root</Th><Th>SSL</Th><Th>来源</Th><Th className="text-right">操作</Th>
              </tr>
            </thead>
            <tbody><SkeletonRows cols={7} rows={4} /></tbody>
          </Table>
        )}
        {vhosts.isError && <div className="p-4"><ErrorState error={vhosts.error} onRetry={() => void vhosts.refetch()} /></div>}
        {vhosts.data && vhosts.data.length === 0 && (
          <EmptyState title="没有解析到 server 块" hint="nginx 配置里一个 server { } 都没有——建一个站点试试" />
        )}
        {selected.size > 0 && (
          <div className="flex items-center gap-2 border-b border-border bg-muted/30 px-4 py-2 text-sm">
            <span className="text-muted-foreground">已选 {selected.size} 个站点</span>
            <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => setBatchRemoving(true)}>
              <Trash2 className="size-3.5" /> 删除
            </Button>
            <Button variant="ghost" size="sm" onClick={() => setSelected(new Set())}>取消</Button>
          </div>
        )}
        {vhosts.data && vhosts.data.length > 0 && (
          <Table>
            <thead>
              <tr>
                <Th className="w-8">
                  <input
                    type="checkbox"
                    className="accent-primary"
                    aria-label="全选"
                    checked={vhosts.data.length > 0 && vhosts.data.every((v) => selected.has(v.serverName || v.file))}
                    onChange={(e) => {
                      if (e.target.checked) setSelected(new Set(vhosts.data.map((v) => v.serverName || v.file)));
                      else setSelected(new Set());
                    }}
                  />
                </Th>
                <Th>listen</Th>
                <Th>server_name</Th>
                <Th>root</Th>
                <Th>SSL</Th>
                <Th>来源</Th>
                <Th className={`${STICKY_TH} text-right`}>操作</Th>
              </tr>
            </thead>
            <tbody>
              {vhosts.data.map((v, i) => (
                <Tr key={v.file + i} className={`group hover:bg-muted/40 ${selected.has(v.serverName || v.file) ? "bg-primary/5" : ""}`}>
                  <Td>
                    <input
                      type="checkbox"
                      className="accent-primary"
                      checked={selected.has(v.serverName || v.file)}
                      onChange={() => {
                        setSelected((prev) => {
                          const next = new Set(prev);
                          const key = v.serverName || v.file;
                          if (next.has(key)) next.delete(key);
                          else next.add(key);
                          return next;
                        });
                      }}
                    />
                  </Td>
                  <Td><Mono>{v.listen}</Mono></Td>
                  <Td><Mono>{v.serverName || "—"}</Mono></Td>
                  <Td><Mono>{v.root || "—"}</Mono></Td>
                  <Td>{v.ssl ? <Badge tone="success">ssl</Badge> : "—"}</Td>
                  <Td className="text-xs text-muted-foreground"><Mono>{v.file}</Mono></Td>
                  <Td className={`${STICKY_TD} text-right`}>
                    <Menu
                      trigger={
                        <span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>
                      }
                      items={[
                        { label: "查看配置", icon: <Eye className="size-3.5" />, onClick: () => setViewing(v.serverName.split(" ")[0] || v.listen) },
                        ...(!v.file.includes("sites-available") || v.file.endsWith("/default")
                          ? []
                          : [
                              { label: "编辑配置", icon: <Pencil className="size-3.5" />, onClick: () => void openEditor(v.serverName.split(" ")[0] || "") },
                              { label: "访问日志", icon: <FileText className="size-3.5" />, onClick: () => void openLogs(v.serverName.split(" ")[0] || "") },
                              { label: "反向代理", icon: <Network className="size-3.5" />, onClick: () => setProxying(v.serverName.split(" ")[0] || "") },
                              { label: "域名管理", icon: <Tags className="size-3.5" />, onClick: () => { setDomainsDomain(v.serverName.split(" ")[0] || ""); setDomainNames(v.serverName); } },
                              { label: "SSL 证书", icon: <Lock className="size-3.5" />, onClick: () => setSslDomain(v.serverName.split(" ")[0] || "") },
                              { label: "certbot 签发", icon: <BadgeCheck className="size-3.5" />, onClick: () => setCertbotDomain(v.serverName.split(" ")[0] || "") },
                            ]),
                        { label: "删除站点", icon: <Trash2 className="size-3.5" />, danger: true, onClick: () => setRemoving(v) },
                      ]}
                    />
                  </Td>
                </Tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>

      <Card>
        <CardHeader
          title="回收站"
          action={
            <span className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => setRecycleOpen((v) => !v)}>
                {recycleOpen ? "收起" : "展开"}
              </Button>
              <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => void doPurge()}>
                清空
              </Button>
            </span>
          }
        />
        {recycleOpen && (
          <>
            {recycle.isLoading && <SkeletonBlock rows={2} />}
            {recycle.data && recycle.data.length === 0 && (
              <EmptyState title="回收站是空的" hint="删除的站点 vhost 会在这里留一份副本" />
            )}
            {recycle.data && recycle.data.length > 0 && (
              <Table>
                <thead>
                  <tr>
                    <Th>条目</Th>
                    <Th>域名</Th>
                    <Th>时间</Th>
                    <Th className={`${STICKY_TH} text-right`}>操作</Th>
                  </tr>
                </thead>
                <tbody>
                  {recycle.data.map((e) => (
                    <Tr key={e.name} className="group hover:bg-muted/40">
                      <Td><Mono className="text-xs">{e.name}</Mono></Td>
                      <Td><Mono>{e.domain}</Mono></Td>
                      <Td className="text-xs text-muted-foreground">{e.created}</Td>
                      <Td className={`${STICKY_TD} text-right`}>
                        <Button variant="ghost" size="sm" onClick={() => setPurging(e.name)}>
                          <Trash2 className="size-3.5" />
                        </Button>
                      </Td>
                    </Tr>
                  ))}
                </tbody>
              </Table>
            )}
          </>
        )}
      </Card>

      <Dialog
        open={creating}
        onClose={() => setCreating(false)}
        title={`新建站点（${wizardStep + 1}/3）`}
        onSubmit={
          wizardStep === 0
            ? () => domain.trim() && setWizardStep(1)
            : wizardStep === 1
              ? () => setWizardStep(2)
              : () => void doCreate()
        }
      >
        <div className="space-y-3">
          {wizardStep === 0 && (
            <>
              <div className="text-xs text-muted-foreground">第 1 步 · 域名</div>
              <Input placeholder="域名（如 example.com）" value={domain} onChange={(e) => setDomain(e.target.value)} />
              <div className="flex gap-2">
                <button
                  className={`flex-1 rounded border px-3 py-2 text-sm ${wizardKind === "static" ? "border-primary bg-primary/5" : "border-border"}`}
                  onClick={() => setWizardKind("static")}
                >
                  静态站点
                </button>
                <button
                  className={`flex-1 rounded border px-3 py-2 text-sm ${wizardKind === "proxy" ? "border-primary bg-primary/5" : "border-border"}`}
                  onClick={() => setWizardKind("proxy")}
                >
                  反向代理
                </button>
              </div>
            </>
          )}
          {wizardStep === 1 && wizardKind === "static" && (
            <>
              <div className="text-xs text-muted-foreground">第 2 步 · 文档根与端口</div>
              <Input placeholder="root（默认 /var/www/<域名>）" value={root} onChange={(e) => setRoot(e.target.value)} />
              <Input placeholder="端口（默认 80）" value={port} onChange={(e) => setPort(e.target.value)} />
            </>
          )}
          {wizardStep === 1 && wizardKind === "proxy" && (
            <>
              <div className="text-xs text-muted-foreground">第 2 步 · 上游</div>
              <Input placeholder="upstream（http://host:port）" value={wizardUpstream} onChange={(e) => setWizardUpstream(e.target.value)} />
              <Input placeholder="端口（默认 80）" value={port} onChange={(e) => setPort(e.target.value)} />
            </>
          )}
          {wizardStep === 2 && (
            <>
              <div className="text-xs text-muted-foreground">第 3 步 · 确认</div>
              <div className="space-y-1 rounded border border-border bg-muted/30 p-3 text-sm">
                <div>域名 <Mono>{domain}</Mono></div>
                <div>类型 <Mono>{wizardKind === "static" ? "静态" : "反代"}</Mono></div>
                {wizardKind === "static" && <div>root <Mono>{root || `/var/www/${domain}`}</Mono></div>}
                {wizardKind === "proxy" && <div>upstream <Mono>{wizardUpstream}</Mono></div>}
                <div>端口 <Mono>{port || "80"}</Mono></div>
              </div>
            </>
          )}
          <div className="flex justify-between">
            <Button variant="outline" size="sm" disabled={wizardStep === 0} onClick={() => setWizardStep((s) => s - 1)}>上一步</Button>
            <span className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => setCreating(false)}>取消</Button>
              {wizardStep < 2 ? (
                <Button size="sm" disabled={wizardStep === 0 && !domain.trim()} onClick={() => setWizardStep((s) => s + 1)}>下一步</Button>
              ) : (
                <Button size="sm" disabled={!domain || post.isPending} onClick={() => void doCreate()}>创建</Button>
              )}
            </span>
          </div>
        </div>
      </Dialog>

      <Dialog open={!!viewing} onClose={() => setViewing("")} title={`配置 ${viewing}`}>
        <div className="space-y-2">
          {siteRead.isLoading && <SkeletonBlock rows={5} />}
          {siteRead.isError && <ErrorState error={siteRead.error} onRetry={() => void siteRead.refetch()} />}
          {siteRead.data && (
            <pre className="max-h-[50vh] overflow-auto bg-muted/40 p-3 text-xs leading-5">{siteRead.data.content}</pre>
          )}
        </div>
      </Dialog>

      <Dialog open={!!editing} onClose={() => setEditing("")} title={`编辑配置（${editing}）`}
        onSubmit={editing && editContent && !post.isPending ? () => void doUpdate() : undefined}>
        <div className="space-y-2">
          <CodeEditor
            value={editContent}
            fileName={`${editing}.conf`}
            onChange={(v) => setEditContent(v)}
            height="h-[50vh]"
          />
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setEditing("")}>取消</Button>
            <Button size="sm" disabled={!editContent || post.isPending} onClick={() => void doUpdate()}>保存并 reload</Button>
          </div>
        </div>
      </Dialog>

      <Dialog open={!!logsDomain} onClose={() => setLogsDomain("")} title={`访问日志（${logsDomain}）`}>
        <div className="space-y-2">
          <div className="flex gap-2">
            <select
              className="rounded border border-border bg-background px-2 py-1 text-xs"
              value={logFile}
              onChange={(e) => {
                setLogFile(e.target.value);
                void openLogs(logsDomain);
              }}
            >
              <option value="access.log">access.log</option>
              <option value="error.log">error.log</option>
            </select>
          </div>
          <pre className="max-h-[60vh] overflow-auto bg-muted/40 p-3 text-xs leading-5">{logsOut ?? "读取中…"}</pre>
        </div>
      </Dialog>

      <Dialog open={!!proxying} onClose={() => setProxying("")} title={`反向代理（${proxying}）`}
        onSubmit={proxying && upstream && !post.isPending ? () => void doProxy() : undefined}>
        <div className="space-y-3">
          <Input placeholder="upstream（http://host:port）" value={upstream} onChange={(e) => setUpstream(e.target.value)} autoFocus />
          <div className="text-xs text-muted-foreground">vhost 重写成 proxy_pass 块，标准转发头 + websocket upgrade。</div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setProxying("")}>取消</Button>
            <Button size="sm" disabled={!proxying || !upstream || post.isPending} onClick={() => void doProxy()}>应用</Button>
          </div>
        </div>
      </Dialog>

      <Dialog open={!!domainsDomain} onClose={() => setDomainsDomain("")} title={`域名（${domainsDomain}）`}
        onSubmit={domainsDomain && domainNames && !post.isPending ? () => void doDomains() : undefined}>
        <div className="space-y-3">
          <Input placeholder="域名列表（空格或逗号分隔，第一个是主域名）" value={domainNames} onChange={(e) => setDomainNames(e.target.value)} autoFocus />
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setDomainsDomain("")}>取消</Button>
            <Button size="sm" disabled={!domainsDomain || !domainNames || post.isPending} onClick={() => void doDomains()}>应用</Button>
          </div>
        </div>
      </Dialog>

      <Dialog open={!!certbotDomain} onClose={() => setCertbotDomain("")} title={`certbot 签发（${certbotDomain}）`}
        onSubmit={certbotDomain && !post.isPending ? () => void doCertbot() : undefined}>
        <div className="space-y-3">
          <Input placeholder="邮箱（可选）" value={certbotEmail} onChange={(e) => setCertbotEmail(e.target.value)} autoFocus />
          <div className="text-xs text-muted-foreground">certbot --webroot 签发 + vhost 重写成 SSL 形态。域名要解析到本机。</div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setCertbotDomain("")}>取消</Button>
            <Button size="sm" disabled={!certbotDomain || post.isPending} onClick={() => void doCertbot()}>签发</Button>
          </div>
        </div>
      </Dialog>

      <Dialog open={!!sslDomain} onClose={() => setSslDomain("")} title={`启用 SSL（${sslDomain}）`}
        onSubmit={sslDomain && certFile && keyFile && !post.isPending ? () => void doSSL() : undefined}>
        <div className="space-y-3">
          <Input placeholder="证书路径（绝对）" value={certFile} onChange={(e) => setCertFile(e.target.value)} autoFocus />
          <Input placeholder="私钥路径（绝对）" value={keyFile} onChange={(e) => setKeyFile(e.target.value)} />
          <div className="flex justify-between gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={post.isPending}
              onClick={() => {
                setSslDomain("");
                void doSSLOff(sslDomain);
              }}
            >
              关闭 SSL
            </Button>
            <span className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => setSslDomain("")}>取消</Button>
              <Button size="sm" disabled={!sslDomain || !certFile || !keyFile || post.isPending} onClick={() => void doSSL()}>
                启用
              </Button>
            </span>
          </div>
        </div>
      </Dialog>

      <ConfirmDialog
        open={!!purging}
        title={purging ? `清除 ${purging}` : "清空回收站"}
        description="删除回收站里的 vhost 文件副本。"
        confirmLabel="清除"
        tone="danger"
        busy={post.isPending}
        onConfirm={() => void doPurge(purging ?? undefined)}
        onClose={() => setPurging(null)}
      />

      <ConfirmDialog
        open={!!removing}
        title={`删除站点 ${removing?.serverName ?? ""}`}
        description="移除 sites-enabled 符号链接和 sites-available 文件，然后 nginx -t + reload。"
        confirmLabel="删除"
        tone="danger"
        busy={post.isPending}
        onConfirm={() => void doRemove()}
        onClose={() => setRemoving(null)}
      />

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

      <ConfirmDialog
        open={batchRemoving}
        title={`删除 ${selected.size} 个站点`}
        description="逐个执行 site.remove：sites-enabled 符号链接 + sites-available 文件进回收站，每个都 nginx -t + reload。单个失败不拦其余。"
        confirmLabel="全部删除"
        tone="danger"
        busy={post.isPending}
        onConfirm={async () => {
          await batchDeleteSites();
          setBatchRemoving(false);
        }}
        onClose={() => setBatchRemoving(false)}
      />
    </div>
  );
}