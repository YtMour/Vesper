import { useEffect, useState } from "react";
import { CheckCircle2, Eye, FileText, Globe, Lock, Network, Pencil, Plus, RefreshCw, RotateCw, Tags, Trash2, BadgeCheck, X } from "lucide-react";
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
  KeyValue,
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
  const [wizardKind, setWizardKind] = useState<"static" | "php" | "node" | "proxy">("static");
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
  // 站点详情抽屉（M2.11，1Panel website 的招牌）：六个对话框收进一个右侧
  // 抽屉，行菜单/表格入口都开抽屉的对应 tab。
  const [drawer, setDrawer] = useState<{ vhost: NginxVhost; tab: SiteDrawerTab } | null>(null);
  const siteRead = useSiteRead(sid, viewing);

  const openDrawer = (v: NginxVhost, tab: SiteDrawerTab) => {
    const domain = v.serverName.split(" ")[0] || v.listen;
    setDrawer({ vhost: v, tab });
    if (tab === "config") {
      setViewing(domain);
      void openEditor(domain);
    }
    if (tab === "logs") void openLogs(domain);
    if (tab === "domains") {
      setDomainsDomain(domain);
      setDomainNames(v.serverName);
    }
    if (tab === "proxy") setProxying(domain);
    if (tab === "ssl") {
      setSslDomain(domain);
      setCertbotDomain(domain);
    }
  };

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
      const r = (await post.mutateAsync({
        url: "/sites/create",
        body: {
          domain,
          root: root || undefined,
          port: port || undefined,
          template: wizardKind === "proxy" ? "static" : wizardKind,
        },
      })) as { file?: string };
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

      <Card className="relative overflow-hidden">
        <div className="pointer-events-none absolute inset-y-0 left-0 w-44 bg-gradient-to-r from-primary/12 to-transparent" aria-hidden />
        <CardHeader
          title={
            <span className="flex items-center gap-3">
              <span className="flex size-9 items-center justify-center rounded-lg bg-success/12 text-success">
                <Globe size={18} />
              </span>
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
              <Button
                variant="outline"
                size="sm"
                className="border-warning/30 text-warning hover:bg-warning/10"
                disabled={post.isPending}
                onClick={() => setRestarting(true)}
              >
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
                  <Td>
                    <span className="inline-flex items-center gap-1.5">
                      <Mono>{v.serverName || "—"}</Mono>
                      {v.serverName && v.serverName !== "_" && <Badge tone="accent">主</Badge>}
                    </span>
                  </Td>
                  <Td><Mono>{v.root || "—"}</Mono></Td>
                  <Td>{v.ssl ? <Badge tone="success">ssl</Badge> : "—"}</Td>
                  <Td className="text-xs text-muted-foreground"><Mono>{v.file}</Mono></Td>
                  <Td className={`${STICKY_TD} text-right`}>
                    <Menu
                      trigger={
                        <span className="cursor-pointer px-1 text-muted-foreground hover:text-foreground">⋯</span>
                      }
                      items={[
                        { label: "站点详情", icon: <Eye className="size-3.5" />, onClick: () => openDrawer(v, "overview") },
                        ...(!v.file.includes("sites-available") || v.file.endsWith("/default")
                          ? []
                          : [
                              { label: "编辑配置", icon: <Pencil className="size-3.5" />, onClick: () => openDrawer(v, "config") },
                              { label: "访问日志", icon: <FileText className="size-3.5" />, onClick: () => openDrawer(v, "logs") },
                              { label: "反向代理", icon: <Network className="size-3.5" />, onClick: () => openDrawer(v, "proxy") },
                              { label: "域名管理", icon: <Tags className="size-3.5" />, onClick: () => openDrawer(v, "domains") },
                              { label: "SSL 证书", icon: <Lock className="size-3.5" />, onClick: () => openDrawer(v, "ssl") },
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
              <Button
                variant="outline"
                size="sm"
                disabled={post.isPending || !recycleOpen || (recycle.data ?? []).length === 0}
                onClick={() => void doPurge()}
              >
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
              <div className="grid grid-cols-2 gap-2">
                {([
                  ["static", "静态站点", "文件服务 + try_files"],
                  ["php", "PHP 站点", "php8.3-fpm · index.php"],
                  ["node", "Node 站点", "反代 127.0.0.1:3000"],
                  ["proxy", "反向代理", "自定义上游"],
                ] as const).map(([k, label, hint]) => (
                  <button
                    key={k}
                    className={`rounded border px-3 py-2 text-left text-sm transition-colors ${
                      wizardKind === k ? "border-primary bg-primary/5" : "border-border hover:bg-muted"
                    }`}
                    onClick={() => setWizardKind(k)}
                  >
                    <span className="block">{label}</span>
                    <span className="block text-[11px] text-muted-foreground">{hint}</span>
                  </button>
                ))}
              </div>
            </>
          )}
          {wizardStep === 1 && wizardKind !== "proxy" && (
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

      {drawer && (
        <SiteDrawer
          drawer={drawer}
          vhost={drawer.vhost}
          tab={drawer.tab}
          onTab={(tab) => openDrawer(drawer.vhost, tab)}
          onClose={() => {
            setDrawer(null);
            setViewing("");
            setEditing("");
            setLogsDomain("");
            setProxying("");
            setDomainsDomain("");
            setSslDomain("");
          }}
          siteRead={siteRead}
          editing={editing}
          editContent={editContent}
          setEditContent={setEditContent}
          onSave={() => void doUpdate()}
          logsOut={logsOut}
          logFile={logFile}
          onLogFile={(f) => {
            setLogFile(f);
            void openLogs(drawer.vhost.serverName.split(" ")[0] || "");
          }}
          domainNames={domainNames}
          setDomainNames={setDomainNames}
          onDomains={() => void doDomains()}
          upstream={upstream}
          setUpstream={setUpstream}
          onProxy={() => void doProxy()}
          certFile={certFile}
          setCertFile={setCertFile}
          keyFile={keyFile}
          setKeyFile={setKeyFile}
          onSSL={() => void doSSL()}
          onSSLOff={() => {
            const d = drawer.vhost.serverName.split(" ")[0] || "";
            void doSSLOff(d);
          }}
          certbotEmail={certbotEmail}
          setCertbotEmail={setCertbotEmail}
          onCertbot={() => void doCertbot()}
          busy={post.isPending}
        />
      )}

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
// ---- 站点详情抽屉（M2.11） ----------------------------------------------------------

type SiteDrawerTab = "overview" | "config" | "domains" | "ssl" | "proxy" | "logs";

const DRAWER_TABS: Array<[SiteDrawerTab, string]> = [
  ["overview", "概览"],
  ["config", "配置"],
  ["domains", "域名"],
  ["ssl", "SSL 与证书"],
  ["proxy", "反代"],
  ["logs", "日志"],
];

function SiteDrawer(props: {
  drawer: { vhost: NginxVhost; tab: SiteDrawerTab };
  vhost: NginxVhost;
  tab: SiteDrawerTab;
  onTab: (t: SiteDrawerTab) => void;
  onClose: () => void;
  siteRead: { isLoading: boolean; isError: boolean; error: unknown; data?: { content?: string }; refetch: () => void };
  editing: string;
  editContent: string;
  setEditContent: (v: string) => void;
  onSave: () => void;
  logsOut: string | null;
  logFile: string;
  onLogFile: (f: string) => void;
  domainNames: string;
  setDomainNames: (v: string) => void;
  onDomains: () => void;
  upstream: string;
  setUpstream: (v: string) => void;
  onProxy: () => void;
  certFile: string;
  setCertFile: (v: string) => void;
  keyFile: string;
  setKeyFile: (v: string) => void;
  onSSL: () => void;
  onSSLOff: () => void;
  certbotEmail: string;
  setCertbotEmail: (v: string) => void;
  onCertbot: () => void;
  busy: boolean;
}) {
  const { vhost, tab } = props;
  const domain = vhost.serverName.split(" ")[0] || vhost.listen;

  // Esc 关抽屉（对话框栈之外的手写面板，自己管键盘）
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") props.onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [props.onClose]);

  return (
    <div className="fixed inset-0 z-50" role="dialog" aria-modal="true">
      <div className="absolute inset-0 bg-background/60 backdrop-blur-[1px]" onClick={props.onClose} />
      <div className="vesper-slide absolute inset-y-0 right-0 flex w-full max-w-2xl flex-col border-l border-border bg-card shadow-2xl">
        {/* header */}
        <div className="flex items-center gap-3 border-b border-border px-5 py-3">
          <div className="min-w-0">
            <div className="truncate text-sm font-semibold">{domain}</div>
            <div className="text-xs text-muted-foreground"><Mono>{vhost.file}</Mono></div>
          </div>
          <button onClick={props.onClose} aria-label="关闭" className="ml-auto rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground">
            <X size={15} />
          </button>
        </div>
        {/* tabs */}
        <div className="flex gap-1 overflow-x-auto border-b border-border px-3" role="tablist">
          {DRAWER_TABS.map(([id, label]) => (
            <button
              key={id}
              role="tab"
              aria-selected={tab === id}
              onClick={() => props.onTab(id)}
              className={`relative whitespace-nowrap px-3 py-2 text-sm transition-colors ${
                tab === id ? "font-medium text-primary" : "text-muted-foreground hover:text-foreground"
              }`}
            >
              {label}
              {tab === id && <span className="absolute inset-x-2 -bottom-px h-0.5 rounded-full bg-primary" />}
            </button>
          ))}
        </div>
        {/* body */}
        <div className="min-h-0 flex-1 overflow-y-auto p-5">
          {tab === "overview" && (
            <div className="space-y-4">
              <div className="space-y-1 rounded border border-border bg-muted/20 p-4 text-sm">
                <KeyValue k="listen" v={<Mono>{vhost.listen}</Mono>} />
                <KeyValue k="server_name" v={<Mono>{vhost.serverName || "—"}</Mono>} />
                <KeyValue k="root" v={<Mono>{vhost.root || "—"}</Mono>} />
                <KeyValue k="SSL" v={vhost.ssl ? <Badge tone="success">ssl</Badge> : <span className="text-muted-foreground">未启用</span>} />
                <KeyValue k="配置文件" v={<Mono className="text-xs">{vhost.file}</Mono>} />
              </div>
              <div className="text-xs text-muted-foreground">
                配置编辑、域名、SSL、反代、日志都在上面的 tab 里——改动落盘后 nginx -t + reload 由动作自己带。
              </div>
            </div>
          )}
          {tab === "config" && (
            <div className="flex h-full min-h-0 flex-col gap-2">
              {props.siteRead.isLoading && <SkeletonBlock rows={6} />}
              {props.siteRead.isError && <ErrorState error={props.siteRead.error} onRetry={() => props.siteRead.refetch()} />}
              {props.siteRead.data && (
                <CodeEditor
                  value={props.editContent}
                  fileName={`${props.editing || domain}.conf`}
                  onChange={props.setEditContent}
                  height="h-[52vh]"
                />
              )}
              <div className="flex justify-end gap-2">
                <Button size="sm" disabled={!props.editContent || props.busy} onClick={props.onSave}>保存并 reload</Button>
              </div>
            </div>
          )}
          {tab === "domains" && (
            <div className="space-y-3">
              <Input
                placeholder="域名列表（空格或逗号分隔，第一个是主域名）"
                value={props.domainNames}
                onChange={(e) => props.setDomainNames(e.target.value)}
              />
              <div className="text-xs text-muted-foreground">server_name 行重写；没有 listen 块时插在 listen 后。第一个是主域名。</div>
              <div className="flex justify-end">
                <Button size="sm" disabled={!props.domainNames || props.busy} onClick={props.onDomains}>应用</Button>
              </div>
            </div>
          )}
          {tab === "ssl" && (
            <div className="space-y-5">
              <div className="space-y-3">
                <div className="text-sm font-medium">证书文件</div>
                <Input placeholder="证书路径（绝对）" value={props.certFile} onChange={(e) => props.setCertFile(e.target.value)} />
                <Input placeholder="私钥路径（绝对）" value={props.keyFile} onChange={(e) => props.setKeyFile(e.target.value)} />
                <div className="flex justify-between gap-2">
                  <Button variant="outline" size="sm" disabled={props.busy} onClick={props.onSSLOff}>关闭 SSL</Button>
                  <Button size="sm" disabled={!props.certFile || !props.keyFile || props.busy} onClick={props.onSSL}>启用</Button>
                </div>
              </div>
              <div className="space-y-3 border-t border-border pt-4">
                <div className="text-sm font-medium">certbot 签发</div>
                <Input placeholder="邮箱（可选）" value={props.certbotEmail} onChange={(e) => props.setCertbotEmail(e.target.value)} />
                <div className="text-xs text-muted-foreground">certbot --webroot 签发 + vhost 重写成 SSL 形态。域名要解析到本机。</div>
                <div className="flex justify-end">
                  <Button size="sm" disabled={props.busy} onClick={props.onCertbot}>签发</Button>
                </div>
              </div>
            </div>
          )}
          {tab === "proxy" && (
            <div className="space-y-3">
              <Input placeholder="upstream（http://host:port）" value={props.upstream} onChange={(e) => props.setUpstream(e.target.value)} />
              <div className="text-xs text-muted-foreground">vhost 重写成 proxy_pass 块：标准转发头 Host/X-Real-IP/X-Forwarded-For/Proto + websocket upgrade。</div>
              <div className="flex justify-end">
                <Button size="sm" disabled={!props.upstream || props.busy} onClick={props.onProxy}>应用</Button>
              </div>
            </div>
          )}
          {tab === "logs" && (
            <div className="space-y-2">
              <div className="flex gap-2">
                <select
                  className="rounded border border-border bg-background px-2 py-1 text-xs"
                  value={props.logFile}
                  onChange={(e) => props.onLogFile(e.target.value)}
                >
                  <option value="access.log">access.log</option>
                  <option value="error.log">error.log</option>
                </select>
              </div>
              <pre className="max-h-[56vh] overflow-auto bg-muted/40 p-3 text-xs leading-5">{props.logsOut ?? "读取中…"}</pre>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
