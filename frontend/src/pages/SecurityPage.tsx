import { useState } from "react";
import { Ban, CheckCircle2, Pencil, RefreshCw, RotateCw, ShieldAlert, XCircle } from "lucide-react";
import { errMessage } from "../lib/api";
import { useCertList, useFail2banStatus, useLocalServer, useSecPost, useSshdConfig } from "../lib/hooks";
import type { CertInfo } from "../lib/types";
import type { F2BJail } from "../lib/types";
import { useUi } from "../stores/ui";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  ConfirmDialog,
  Dialog,
  ErrorState,
  Input,
  Mono,
  PageHeader,
  Spinner,
  Table,
  Td,
  Th,
  Tr,
} from "../components/ui";

// 安全（M2.3 batch 3）：sshd 配置 + validate/reload/restart，fail2ban
// jail 状态 + ban/unban。restart 要 force——坏了配置再重启就是把自己
// 锁在 SSH 外面，所以 restart 前先 sshd -t。

export function SecurityPage() {
  const { local } = useLocalServer();
  const sid = local?.id;
  const toast = useUi((s) => s.toast);
  const sshd = useSshdConfig(sid);
  const f2b = useFail2banStatus(sid);
  const certs = useCertList(sid);
  const post = useSecPost(sid);
  const [issuing, setIssuing] = useState(false);
  const [issueDomain, setIssueDomain] = useState("");
  const [issueEmail, setIssueEmail] = useState("");
  const [restarting, setRestarting] = useState(false);
  const [banDialog, setBanDialog] = useState<F2BJail | null>(null);
  const [banIp, setBanIp] = useState("");
  const [settingDirective, setSettingDirective] = useState<{ key: string; value: string } | null>(null);

  const doValidate = async () => {
    try {
      const r = (await post.mutateAsync({ url: "/security/sshd/validate" })) as { ok?: boolean; output?: string };
      if (r.ok) toast("sshd -t 通过");
      else toast(`sshd -t 不通过：${r.output}`, "error");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doReload = async () => {
    try {
      await post.mutateAsync({ url: "/security/sshd/action", body: { action: "reload" } });
      toast("sshd 已 reload");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doRestart = async () => {
    try {
      await post.mutateAsync({ url: "/security/sshd/action", body: { action: "restart", force: true } });
      toast("sshd 已 restart");
      setRestarting(false);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doSshdSet = async () => {
    if (!settingDirective) return;
    try {
      const r = (await post.mutateAsync({ url: "/security/sshd/set", body: { key: settingDirective.key, value: settingDirective.value } })) as { file?: string };
      toast(`已写入 ${r.file}：${settingDirective.key} ${settingDirective.value}`.trim());
      setSettingDirective(null);
      void sshd.refetch();
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doBan = async () => {
    if (!banDialog) return;
    try {
      await post.mutateAsync({
        url: "/security/fail2ban/action",
        body: { jail: banDialog.name, action: "ban", ip: banIp },
      });
      toast(`${banIp} 已封禁（${banDialog.name}）`);
      setBanDialog(null);
      setBanIp("");
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  const doUnban = async (jail: F2BJail, ip: string) => {
    try {
      await post.mutateAsync({
        url: "/security/fail2ban/action",
        body: { jail: jail.name, action: "unban", ip },
      });
      toast(`${ip} 已解封（${jail.name}）`);
    } catch (e) {
      toast(errMessage(e), "error");
    }
  };

  return (
    <div className="space-y-4">
      <PageHeader
        title="安全"
        description="sshd 配置与 fail2ban 封禁"
        actions={
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void sshd.refetch();
              void f2b.refetch();
              void certs.refetch();
            }}
          >
            <RefreshCw className="size-3.5" /> 刷新
          </Button>
        }
      />

      {/* sshd */}
      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              sshd
              {sshd.data && (
                <Mono className="text-xs text-muted-foreground">{sshd.data.configPath}</Mono>
              )}
            </span>
          }
          action={
            <span className="flex gap-2">
              <Button variant="outline" size="sm" disabled={post.isPending} onClick={() => void doValidate()}>
                <CheckCircle2 className="size-3.5" /> 校验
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
        {sshd.isLoading && <div className="p-4"><Spinner /></div>}
        {sshd.isError && <div className="p-4"><ErrorState error={sshd.error} onRetry={() => void sshd.refetch()} /></div>}
        {sshd.data && (
          <Table>
            <thead>
              <tr>
                <Th>指令</Th>
                <Th>值</Th>
                <Th>来源文件</Th>
                <Th className="text-right">操作</Th>
              </tr>
            </thead>
            <tbody>
              {(sshd.data.directives ?? []).map((d, i) => (
                <Tr key={d.file + d.key + i}>
                  <Td><Mono>{d.key}</Mono></Td>
                  <Td><Mono>{d.value}</Mono></Td>
                  <Td className="text-xs text-muted-foreground"><Mono>{d.file}</Mono></Td>
                  <Td className="text-right">
                    <Button variant="ghost" size="sm" title="改值" onClick={() => setSettingDirective({ key: d.key, value: d.value })}>
                      <Pencil className="size-3.5" />
                    </Button>
                  </Td>
                </Tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>

      {/* fail2ban */}
      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              fail2ban
              {f2b.data && (
                <>
                  <Badge tone={f2b.data.running ? "success" : f2b.data.installed ? "warning" : "muted"}>
                    {f2b.data.running ? "运行中" : f2b.data.installed ? "未运行" : "未安装"}
                  </Badge>
                  {f2b.data.version && <Mono className="text-xs text-muted-foreground">{f2b.data.version}</Mono>}
                </>
              )}
            </span>
          }
        />
        {f2b.isLoading && <div className="p-4"><Spinner /></div>}
        {f2b.isError && <div className="p-4"><ErrorState error={f2b.error} onRetry={() => void f2b.refetch()} /></div>}
        {f2b.data && !f2b.data.installed && (
          <div className="flex items-center gap-2 p-4 text-sm text-muted-foreground">
            <ShieldAlert className="size-4" /> fail2ban-client 不在 PATH——装上就有数据。
          </div>
        )}
        {f2b.data && f2b.data.installed && !f2b.data.running && (
          <div className="flex items-center gap-2 p-4 text-sm text-muted-foreground">
            <ShieldAlert className="size-4" /> 已安装但服务没跑（systemctl start fail2ban）。
          </div>
        )}
        {f2b.data && !f2b.data.installed && (
          <div className="flex items-center justify-between p-4">
            <span className="flex items-center gap-2 text-sm text-muted-foreground">
              <ShieldAlert className="size-4" /> fail2ban-client 不在 PATH。
            </span>
            <Button size="sm" disabled={post.isPending} onClick={async () => {
              try {
                const r = (await post.mutateAsync({ url: "/security/fail2ban/install", body: { force: true } })) as { installed?: boolean };
                toast(r.installed ? "fail2ban 已就绪" : "fail2ban 已安装");
                void f2b.refetch();
              } catch (e) {
                toast(errMessage(e), "error");
              }
            }}>安装 fail2ban</Button>
          </div>
        )}
        {f2b.data && f2b.data.running && (
          <Table>
            <thead>
              <tr>
                <Th>Jail</Th>
                <Th className="text-right">失败中</Th>
                <Th className="text-right">封禁中</Th>
                <Th>封禁 IP</Th>
                <Th className="text-right">操作</Th>
              </tr>
            </thead>
            <tbody>
              {(f2b.data.jails ?? []).map((j) => (
                <Tr key={j.name}>
                  <Td><Mono>{j.name}</Mono></Td>
                  <Td className="text-right tabular-nums">{j.currentlyFailed}</Td>
                  <Td className="text-right tabular-nums">{j.currentlyBanned}</Td>
                  <Td>
                    <span className="flex flex-wrap gap-1">
                      {(j.bannedIps ?? []).map((ip) => (
                        <span key={ip} className="inline-flex items-center gap-1 rounded bg-muted px-1.5 py-0.5 text-xs">
                          <Mono>{ip}</Mono>
                          <button
                            className="text-muted-foreground hover:text-foreground"
                            disabled={post.isPending}
                            onClick={() => void doUnban(j, ip)}
                            title="解封"
                          >
                            <XCircle className="size-3" />
                          </button>
                        </span>
                      ))}
                    </span>
                  </Td>
                  <Td className="text-right">
                    <Button variant="ghost" size="sm" onClick={() => setBanDialog(j)}>
                      <Ban className="size-3.5" /> 封 IP
                    </Button>
                  </Td>
                </Tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>

      {/* certs */}
      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              证书
              {certs.data && (
                <Badge tone={certs.data.installed ? "success" : "muted"}>
                  {certs.data.installed ? "certbot" : "未安装"}
                </Badge>
              )}
            </span>
          }
          action={
            <Button size="sm" disabled={post.isPending} onClick={() => setIssuing(true)}>
              签发证书
            </Button>
          }
        />
        {certs.isLoading && <div className="p-4"><Spinner /></div>}
        {certs.isError && <div className="p-4"><ErrorState error={certs.error} onRetry={() => void certs.refetch()} /></div>}
        {certs.data && !certs.data.installed && (
          <div className="p-4 text-sm text-muted-foreground">certbot 不在 PATH。</div>
        )}
        {certs.data && certs.data.installed && (certs.data.certs ?? []).length === 0 && (
          <div className="p-4 text-sm text-muted-foreground">还没有证书。</div>
        )}
        {certs.data && (certs.data.certs ?? []).length > 0 && (
          <Table>
            <thead>
              <tr>
                <Th>域名</Th>
                <Th>SAN</Th>
                <Th>到期</Th>
                <Th>状态</Th>
              </tr>
            </thead>
            <tbody>
              {(certs.data.certs ?? []).map((c: CertInfo) => (
                <Tr key={c.domain}>
                  <Td><Mono>{c.domain}</Mono></Td>
                  <Td className="text-xs text-muted-foreground">{c.sans.join(", ") || "—"}</Td>
                  <Td className="text-xs"><Mono>{c.expiry}</Mono></Td>
                  <Td>
                    <Badge tone={c.status === "VALID" ? "success" : c.status === "EXPIRED" ? "destructive" : "muted"}>
                      {c.status}
                    </Badge>
                  </Td>
                </Tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>

      <Dialog open={issuing} onClose={() => setIssuing(false)} title="签发证书（certbot webroot）">
        <div className="space-y-3">
          <Input placeholder="域名" value={issueDomain} onChange={(e) => setIssueDomain(e.target.value)} autoFocus />
          <Input placeholder="邮箱（可选）" value={issueEmail} onChange={(e) => setIssueEmail(e.target.value)} />
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setIssuing(false)}>取消</Button>
            <Button
              size="sm"
              disabled={!issueDomain || post.isPending}
              onClick={async () => {
                try {
                  const r = (await post.mutateAsync({ url: "/security/certs/issue", body: { domain: issueDomain, email: issueEmail } })) as {
                    cert_path?: string;
                  };
                  toast(`证书已签发：${r.cert_path}`);
                  setIssuing(false);
                  setIssueDomain("");
                  void certs.refetch();
                } catch (e) {
                  toast(errMessage(e), "error");
                }
              }}
            >
              签发
            </Button>
          </div>
        </div>
      </Dialog>

      <ConfirmDialog
        open={restarting}
        title="重启 sshd"
        description="restart 会断开现有 SSH 会话（引擎会先跑 sshd -t，配置坏了直接拒绝）。"
        confirmLabel="重启"
        tone="danger"
        busy={post.isPending}
        onConfirm={() => void doRestart()}
        onClose={() => setRestarting(false)}
      />

      <Dialog open={!!settingDirective} onClose={() => setSettingDirective(null)} title={`改指令 ${settingDirective?.key ?? ""}`}>
        <div className="space-y-3">
          <Input
            placeholder="值（留空 = 从 drop-in 移除）"
            value={settingDirective?.value ?? ""}
            onChange={(e) => setSettingDirective((prev) => prev ? { ...prev, value: e.target.value } : prev)}
            autoFocus
          />
          <div className="text-xs text-muted-foreground">写入 /etc/ssh/sshd_config.d/50-vesper.conf，之后用校验 + reload 生效。</div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setSettingDirective(null)}>取消</Button>
            <Button size="sm" disabled={post.isPending} onClick={() => void doSshdSet()}>写入</Button>
          </div>
        </div>
      </Dialog>

      <Dialog open={!!banDialog} onClose={() => setBanDialog(null)} title={`封禁 IP（${banDialog?.name ?? ""}）`}>
        <div className="space-y-3">
          <Input placeholder="IPv4 / IPv6" value={banIp} onChange={(e) => setBanIp(e.target.value)} autoFocus />
          <div className="flex justify-end gap-2">
            <Button variant="outline" size="sm" onClick={() => setBanDialog(null)}>取消</Button>
            <Button size="sm" disabled={!banIp || post.isPending} onClick={() => void doBan()}>封禁</Button>
          </div>
        </div>
      </Dialog>
    </div>
  );
}