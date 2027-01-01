// frontend/chips-smoke.mjs — M2.12 B3/B4: task family chips, audit result
// chips, overview quick entries, settings roadmap honesty.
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
  await page.waitForTimeout(1200);

  // overview quick entries
  const termBtn = await page.locator("button:has-text('终端')").count();
  console.log("overview quick entries:", termBtn > 0 ? "YES" : "NO");
  if (termBtn === 0) fail("no quick entries");

  // tasks chips
  await page.goto(`${BASE}/tasks`);
  await page.waitForSelector("text=任务中心", { timeout: 10000 }).catch(() => {});
  await page.waitForTimeout(2500);
  const chipFile = page.locator("button", { hasText: /^file \d+$/ }).first();
  const chipCount = await page.locator("button:text-matches('^(file|docker|site|db|sysinfo|nginx|process|cronjob|snapshot) \\\\d+$')").count();
  console.log("task family chips:", chipCount > 0 ? `YES (${chipCount})` : "NO");
  if (chipCount > 0) {
    await chipFile.click().catch(async () => {
      await page.locator("button:text-matches('^\\\\w+ \\\\d+$')").first().click();
    });
    await page.waitForTimeout(600);
    console.log("chip filters (no crash): YES");
  }
  await page.screenshot({ path: "D:/Github/Vesper/tools/m212-task-chips.png" });

  // audit chips
  await page.goto(`${BASE}/audit`);
  await page.waitForSelector("text=审计日志", { timeout: 10000 });
  await page.waitForTimeout(2500);
  const resChip = await page.locator("button:text-matches('^success \\\\d+$')").count();
  console.log("audit result chips:", resChip > 0 ? "YES" : "NO");
  if (resChip > 0) {
    await page.locator("button:text-matches('^success \\\\d+$')").first().click();
    await page.waitForTimeout(600);
    console.log("result chip filters: YES");
  }
  await page.screenshot({ path: "D:/Github/Vesper/tools/m212-audit-chips.png" });

  // settings roadmap honesty
  await page.goto(`${BASE}/settings`);
  await page.waitForSelector("text=路线图", { timeout: 10000 });
  const honest = await page.locator("text=已落地划掉").count();
  console.log("settings roadmap updated:", honest > 0 ? "YES" : "NO");
  const kbd = await page.locator("kbd:has-text('Ctrl+K')").count();
  console.log("settings palette hint:", kbd > 0 ? "YES" : "NO");
  console.log(process.exitCode ? "CHIPS SMOKE: FAIL" : "CHIPS SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
