import { useState, type FormEvent } from "react";
import { Navigate, useNavigate } from "react-router-dom";
import { Eye, EyeOff } from "lucide-react";
import { useAuth } from "../stores/auth";
import { Button, Card, Input } from "../components/ui";

// Login: session cookie + CSRF. Redirects to the overview shell on success.
// Selectors are stable for the Playwright journey spec:
//   form input:not([type=password]) / form input[type=password] / button[type=submit]

export function LoginPage() {
  const me = useAuth((s) => s.me);
  const login = useAuth((s) => s.login);
  const nav = useNavigate();
  const [name, setName] = useState("admin");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [showPass, setShowPass] = useState(false);
  const [otpStep, setOtpStep] = useState(false);
  const [otp, setOtp] = useState("");

  if (me) return <Navigate to="/" replace />;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const otpRequired = await login(name, password, otpStep ? otp : undefined);
      if (otpRequired) {
        // second factor: show the otp field, stay on the page
        setOtpStep(true);
        setBusy(false);
        return;
      }
      nav("/", { replace: true });
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="vesper-login-bg flex h-full items-center justify-center bg-background p-4">
      <div className="vesper-rise w-full max-w-sm">
        <div className="mb-6 flex flex-col items-center gap-3 text-center">
          <span className="flex size-12 items-center justify-center rounded-xl bg-primary text-xl font-bold text-primary-foreground shadow-[0_0_36px_-6px_var(--color-primary)]">
            V
          </span>
          <div>
            <h1 className="text-xl font-semibold tracking-wide">Vesper</h1>
            <p className="mt-0.5 text-xs text-muted-foreground">维斯珀 · Quietly in Control.</p>
          </div>
        </div>
        <Card className="p-7">
          <form onSubmit={submit} className="space-y-4">
            <div>
              <label className="mb-1.5 block text-xs font-medium text-muted-foreground">用户名</label>
              <Input value={name} onChange={(e) => setName(e.target.value)} autoFocus autoComplete="username" />
            </div>
            <div>
              <label className="mb-1.5 block text-xs font-medium text-muted-foreground">密码</label>
              <div className="relative">
                <Input
                  type={showPass ? "text" : "password"}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  autoComplete="current-password"
                  className="pr-10"
                />
                <button
                  type="button"
                  onClick={() => setShowPass((v) => !v)}
                  aria-label={showPass ? "隐藏密码" : "显示密码"}
                  className="absolute inset-y-0 right-0 flex items-center px-3 text-muted-foreground hover:text-foreground"
                >
                  {showPass ? <EyeOff size={14} /> : <Eye size={14} />}
                </button>
              </div>
            </div>
            {otpStep && (
              <div>
                <label className="mb-1.5 block text-xs font-medium text-muted-foreground">动态验证码</label>
                <Input
                  value={otp}
                  onChange={(e) => setOtp(e.target.value)}
                  placeholder="6 位数字"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  className="font-mono"
                />
              </div>
            )}
            {error && <p className="text-xs text-destructive">{error}</p>}
            <Button type="submit" className="w-full" disabled={busy || (otpStep ? otp.length < 6 : !password)}>
              {busy ? "登录中…" : otpStep ? "验证" : "登录"}
            </Button>
          </form>
        </Card>
        <p className="mt-4 text-center text-[11px] text-muted-text">
          自托管多服务器运维面板 · Agent 经 mTLS 接入
        </p>
      </div>
    </div>
  );
}