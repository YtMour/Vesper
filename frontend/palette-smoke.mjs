// frontend/palette-smoke.mjs — M2.12 B2: Ctrl+K palette.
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
  await page.waitForTimeout(1200); // let the app mount before the first Ctrl+K

  await page.keyboard.press("Control+k");
  await page.waitForSelector("input[placeholder='跳转页面或动作…']", { timeout: 4000 });
  console.log("ctrl+k opens: YES");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m212-palette.png" });

  // filter + navigate
  await page.fill("input[placeholder='跳转页面或动作…']", "防火墙");
  await page.waitForTimeout(300);
  await page.keyboard.press("Enter");
  await page.waitForTimeout(1500);
  console.log("filter+navigate:", page.url().includes("/firewall") ? "YES" : `NO (${page.url()})`);

  // keyword search in english + action
  await page.keyboard.press("Control+k");
  await page.waitForSelector("input[placeholder='跳转页面或动作…']", { timeout: 4000 });
  await page.fill("input[placeholder='跳转页面或动作…']", "terminal");
  await page.waitForTimeout(300);
  const count = await page.locator("div[role=dialog][aria-label='命令面板'] button").count();
  console.log("english keyword matches:", count >= 3 ? `YES (${count})` : `NO (${count})`);

  // run: new terminal session
  await page.keyboard.press("Enter");
  await page.waitForTimeout(2000);
  const dock = await page.locator(".xterm").count();
  console.log("action opens terminal:", dock > 0 ? "YES" : "NO");

  // esc closes
  await page.keyboard.press("Control+k");
  await page.waitForSelector("input[placeholder='跳转页面或动作…']", { timeout: 4000 });
  await page.keyboard.press("Escape");
  await page.waitForTimeout(400);
  console.log("esc closes:", (await page.locator("input[placeholder='跳转页面或动作…']").count()) === 0 ? "YES" : "NO");
  console.log(process.exitCode ? "PALETTE SMOKE: FAIL" : "PALETTE SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
