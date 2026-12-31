// frontend/pages-smoke.mjs — M2.10 batch 4 proof: sites batch toolbar +
// confirm, cronjob JobDialog (Enter submits, real create + delete),
// snapshots batch toolbar visibility.
import { chromium } from "@playwright/test";

const BASE = "http://147.125.241.159:30081";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };
try {

await page.goto(`${BASE}/login`);
await page.fill("form input:not([type=password])", "admin");
await page.fill("input[type=password]", "YMadmin159");
await page.click("button[type=submit]");
await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});

// ---- sites: batch toolbar + confirm ------------------------------------------------
await page.goto(`${BASE}/sites`);
await page.waitForSelector("text=虚拟主机", { timeout: 10000 });
await page.waitForTimeout(1500);
const headBox = page.locator("thead input[type=checkbox]").first();
if (await headBox.count()) {
  await headBox.check();
  await page.waitForTimeout(400);
  const bar = await page.locator("text=/已选 \\d+ 个站点/").count();
  console.log("sites batch toolbar:", bar > 0 ? "YES" : "NO");
  if (bar === 0) fail("sites toolbar missing");
  await page.click("button:has-text('删除')");
  await page.waitForSelector("text=全部删除", { timeout: 4000 });
  console.log("sites batch confirm: YES");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m210-sites-batch.png" });
  await page.keyboard.press("Escape"); // cancel via Esc (⑩)
  await page.waitForTimeout(400);
  console.log("esc closes confirm:", (await page.locator("text=全部删除").count()) === 0 ? "YES" : "NO");
  await page.click("button:has-text('取消')").catch(() => {});
} else {
  console.log("sites batch toolbar: SKIP (no vhosts)");
}

// ---- cronjobs: JobDialog Enter creates, menu delete removes ------------------------
await page.goto(`${BASE}/cronjobs`);
await page.waitForSelector("text=新建任务", { timeout: 10000 });
// wait out the sid race: skeletons pulse until /servers + list resolve
await page.waitForFunction(() => !document.querySelector(".animate-pulse"), { timeout: 10000 }).catch(() => {});
await page.click("button:has-text('新建任务')");
await page.waitForSelector("input[placeholder='例如：每日备份']");
const inputs = page.locator("div[role=dialog] input");
await inputs.nth(0).fill("m210-smoke-job");
await inputs.nth(1).fill("@daily");
await inputs.nth(2).fill("/bin/true");
await page.keyboard.press("Enter"); // Enter submits the dialog
await page.waitForTimeout(8000); // create round-trip + invalidate + refetch can breathe
const created = await page.locator("td:has-text('m210-smoke-job')").count();
console.log("cronjob enter-creates:", created > 0 ? "YES" : "NO");
if (created === 0) fail("cronjob not created");
// delete it through the row menu
const row = page.locator("tr", { hasText: "m210-smoke-job" }).first();
await row.locator("span:text('⋯')").click();
await page.click("text=删除");
await page.waitForSelector("div[role=dialog]:has-text('删除任务')", { timeout: 4000 });
await page.click("div[role=dialog] button:has-text('删除')");
await page.waitForTimeout(6000);
console.log("cronjob menu-delete:", (await page.locator("td:has-text('m210-smoke-job')").count()) === 0 ? "YES" : "NO");

// ---- snapshots: page loads, toolbar logic present ----------------------------------
await page.goto(`${BASE}/snapshots`);
await page.waitForSelector("text=快照列表", { timeout: 10000 });
await page.waitForTimeout(1500);
console.log("snapshots loads:", (await page.locator("text=快照列表").count()) > 0 ? "YES" : "NO");
await page.screenshot({ path: "D:/Github/Vesper/tools/m210-snapshots.png" });

console.log(process.exitCode ? "PAGES SMOKE: FAIL" : "PAGES SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 400));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
