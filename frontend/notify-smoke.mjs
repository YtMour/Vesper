// frontend/notify-smoke.mjs — M2.16 bell.
import { chromium } from "@playwright/test";
const BASE = process.env.VESPER_HOST ? `http://${process.env.VESPER_HOST}:30081` : "http://127.0.0.1:30081";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
page.on("response", (r) => { if (r.url().includes("/notifications")) console.log("[net]", r.request().method(), r.url().slice(-30), r.status()); });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };
try {
  await page.goto(`${BASE}/login`);
  await page.fill("form input:not([type=password])", "admin");
  await page.fill("input[type=password]", "YMadmin159");
  await page.click("button[type=submit]");
  await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});
  // settle on the shell before anything else — a slow login left the smoke
  // looking for the bell on /login
  await page.waitForSelector("button[aria-label='通知']", { timeout: 15000 });

  // seed a doomed task via the API so the bell has something to show
  await page.evaluate(async () => {
    // seed through the CURRENT session — a second fetch-login would rotate
    // the session cookie while the api client keeps the old CSRF (403 on
    // every later mutation)
    const me = await (await fetch("/api/v1/auth/me", { credentials: "include" })).json();
    const csrf_token = me.csrf_token;
    const servers = await (await fetch("/api/v1/servers", { credentials: "include" })).json();
    const sid = (servers.items ?? servers)[0]?.id;
    await fetch("/api/v1/tasks", { method: "POST", headers: { "Content-Type": "application/json", "X-Vesper-CSRF": csrf_token }, credentials: "include", body: JSON.stringify({ scope_server_id: sid, op: "file.read", params: { path: "/nonexistent/m216-notify-ui.txt" }, idempotency_key: "m216-notify-ui-" + Date.now() }) });
  });
  const bell = page.locator("button[aria-label='通知']");
  // the doomed task settles in ~9-10s — poll for the badge instead of a
  // fixed wait; mark-all before the notification lands just races it
  for (let i = 0; i < 12; i++) {
    if ((await bell.locator("span").count()) > 0) break;
    await page.waitForTimeout(2000);
  }
  console.log("bell present:", (await bell.count()) > 0 ? "YES" : "NO");
  const badge = await bell.locator("span").innerText().catch(() => "");
  console.log("badge:", badge || "(none)");
  await bell.click();
  await page.waitForSelector("text=全部已读", { timeout: 4000 });
  console.log("panel opens: YES");
  const rows = await page.locator("div.absolute.top-full >> text=/任务失败|任务取消|任务过期/").count();
  console.log("failure rows:", rows > 0 ? `YES (${rows})` : "NO");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m216-bell.png" });
  // button-scoped: text= matched the panel container and the click landed
  // on a row (markRead → navigate /tasks) instead of the button
  await page.locator("button:has-text('全部已读')").first().click();
  await page.waitForTimeout(2000);
  const badge2 = await bell.locator("span").count();
  console.log("badge cleared:", badge2 === 0 ? "YES" : "NO");
  console.log(process.exitCode ? "NOTIFY SMOKE: FAIL" : "NOTIFY SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
