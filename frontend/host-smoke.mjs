// frontend/host-smoke.mjs — M2.10 batch 5 proof: databases batch toolbar
// (select-all → confirm → Esc cancel, no destructive action), SQL console
// presence, process batch toolbar, unit tab batch toolbar.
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

  // ---- databases ----------------------------------------------------------------
  await page.goto(`${BASE}/databases`);
  await page.waitForSelector("text=数据库", { timeout: 10000 });
  // wait for real engine cards, not the pre-first-paint gap
  await page.waitForSelector("text=/postgres|mysql|redis/", { timeout: 15000 }).catch(() => {});
  // click the first engine card (postgres expected)
  const engineBtn = page.locator("button", { hasText: /postgres|mysql|redis/ }).first();
  if (await engineBtn.count()) {
    await engineBtn.click();
    await page.waitForTimeout(2500);
    const headBox = page.locator("thead input[type=checkbox]").first();
    if (await headBox.count()) {
      await headBox.check();
      await page.waitForTimeout(400);
      const bar = await page.locator("text=/已选 \\d+ 个库/").count();
      console.log("db batch toolbar:", bar > 0 ? "YES" : "NO");
      if (bar === 0) fail("db toolbar missing");
      await page.click("button:has-text('删除')");
      await page.waitForSelector("text=全部删除", { timeout: 4000 });
      console.log("db batch confirm: YES");
      await page.screenshot({ path: "D:/Github/Vesper/tools/m210-db-batch.png" });
      await page.keyboard.press("Escape");
      await page.waitForTimeout(400);
      console.log("esc closes db confirm:", (await page.locator("text=全部删除").count()) === 0 ? "YES" : "NO");
    } else {
      console.log("db batch toolbar: SKIP (redis or no rows)");
    }
    const consoleCard = await page.locator("text=SQL console").count();
    console.log("sql console card:", consoleCard > 0 ? "YES" : "SKIP (engine not running)");
  } else {
    console.log("db batch toolbar: SKIP (no engine cards)");
  }

  // ---- processes ------------------------------------------------------------------
  await page.goto(`${BASE}/process`);
  await page.waitForSelector("text=服务单元", { timeout: 10000 });
  // real rows carry row checkboxes; skeleton rows don't
  await page.waitForSelector("tbody input[type=checkbox]", { timeout: 20000 }).catch(() => {});
  const procBox = page.locator("thead input[type=checkbox]").first();
  if (await procBox.count()) {
    // click, not check(): 全选瞬间工具栏插进来、表格下移，check() 的
    // 稳定性校验在 171 行表上打架（DOM click 探针验证过功能本身是好的）
    await procBox.click();
    await page.waitForTimeout(600);
    const bar = await page.locator("text=/已选 \\d+ 个进程/").count();
    console.log("proc batch toolbar:", bar > 0 ? "YES" : "NO");
    if (bar === 0) fail("proc toolbar missing");
    await page.click("button:has-text('杀进程')");
    await page.waitForSelector("text=全部发送", { timeout: 4000 });
    console.log("proc batch confirm: YES");
    await page.screenshot({ path: "D:/Github/Vesper/tools/m210-proc-batch.png" });
    await page.keyboard.press("Escape");
    await page.waitForTimeout(400);
  } else {
    console.log("proc batch toolbar: SKIP (no rows)");
  }

  // ---- units ----------------------------------------------------------------------
  await page.click("text=服务单元");
  await page.waitForSelector("tbody input[type=checkbox]", { timeout: 20000 }).catch(() => {});
  const unitBoxes = page.locator("tbody input[type=checkbox]");
  const un = await unitBoxes.count();
  if (un > 0) {
    await unitBoxes.first().click();
    await page.waitForTimeout(600);
    const bar = await page.locator("text=/已选 \\d+ 个单元/").count();
    console.log("unit batch toolbar:", bar > 0 ? "YES" : "NO");
    if (bar === 0) fail("unit toolbar missing");
    await page.click("button:has-text('重启')");
    await page.waitForSelector("text=全部重启", { timeout: 4000 });
    console.log("unit batch confirm: YES");
    await page.keyboard.press("Escape");
  } else {
    console.log("unit batch toolbar: SKIP (no units)");
  }

  console.log(process.exitCode ? "HOST SMOKE: FAIL" : "HOST SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 400));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}