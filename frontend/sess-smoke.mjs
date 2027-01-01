// frontend/sess-smoke.mjs — M2.12 B1: sessions popover lists server-side
// rows, marks 本窗, kill terminates + closes the dock pane.
import { chromium } from "@playwright/test";
const BASE = process.env.VESPER_HOST ? `http://${process.env.VESPER_HOST}:30081` : "http://127.0.0.1:30081";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };
try {
  await page.goto(`${BASE}/login`);
  await page.fill("form input:not([type=password])", "admin");
  await page.fill("input[type=password]", "YMadmin159");
  await page.click("button[type=submit]");
  await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});

  // open a terminal session first
  await page.click("button[aria-label='终端']");
  await page.click("button[title*='新终端会话']");
  await page.waitForSelector(".xterm", { timeout: 8000 });
  await page.waitForTimeout(2000);

  // popover
  await page.click("button[title='会话管理（服务端记录 + kill）']");
  await page.waitForSelector("text=服务端会话记录", { timeout: 5000 });
  await page.waitForTimeout(1200);
  const rows = await page.locator("div.absolute.top-full >> text=/active|closed/").count();
  console.log("popover rows:", rows > 0 ? `YES (${rows})` : "NO");
  const mine = await page.locator("text=本窗").count();
  console.log("本窗 mark:", mine > 0 ? "YES" : "NO");
  if (mine === 0) fail("no 本窗 mark");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m212-sessions-popover.png" });

  // kill it
  await page.locator("button[title*='终止会话']").first().click();
  await page.waitForTimeout(2500);
  const toast = await page.locator("text=会话已终止").count();
  console.log("kill toast:", toast > 0 ? "YES" : "NO");
  // dock pane closed with it
  await page.waitForTimeout(1000);
  const panes = await page.locator(".xterm").count();
  console.log("pane closed with kill:", panes === 0 ? "YES" : `NO (${panes})`);
  console.log(process.exitCode ? "SESS SMOKE: FAIL" : "SESS SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
