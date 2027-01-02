// frontend/users-smoke.mjs — M2.16 users page.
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
  await page.waitForTimeout(1200);

  // nav entry
  await page.waitForSelector("nav >> text=用户与角色", { timeout: 8000 });
  await page.click("nav >> text=用户与角色");
  await page.waitForSelector("text=用户（", { timeout: 5000 });
  await page.waitForTimeout(1800);
  console.log("page loads:", (await page.locator("text=用户（").count()) > 0 ? "YES" : "NO");
  console.log("users listed:", (await page.locator("text=m21-operator").count()) > 0 ? "YES" : "NO");
  console.log("roles listed:", (await page.locator("text=owner").count()) > 0 ? "YES" : "NO");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m216-users.png" });

  // create a user via dialog
  await page.click("button:has-text('新建用户')");
  await page.waitForSelector("input[placeholder='operator2']", { timeout: 4000 });
  await page.fill("input[placeholder='operator2']", "m216-smoke");
  await page.fill("input[placeholder='m216-smoke']", "SMOKE");
  await page.fill("input[type='password']", "smoke123456");
  await page.locator("label:has-text('viewer') input").check();
  await page.click("div[role=dialog] button:has-text('创建')");
  await page.waitForTimeout(2000);
  const created = await page.locator("text=m216-smoke").count();
  console.log("create user:", created > 0 ? "YES" : "NO");
  if (created === 0) fail("no create");

  // role dialog opens with perms (role rows are divs, not trs)
  await page.locator("div.border-b", { hasText: "owner" }).locator("span:text('⋯')").first().click();
  await page.waitForTimeout(400);
  await page.locator("div.z-40 >> text=编辑权限").first().click();
  await page.waitForTimeout(1200);
  const permDlg = await page.locator("text=权限（").count();
  console.log("role editor:", permDlg > 0 ? "YES" : "NO");
  await page.keyboard.press("Escape");
  await page.waitForTimeout(400);

  // delete the smoke user
  await page.locator("tr:has-text('m216-smoke') >> span:text('⋯')").first().click();
  await page.waitForTimeout(400);
  await page.locator("div.z-40 >> text=删除").first().click();
  await page.waitForSelector("text=级联清", { timeout: 4000 });
  await page.click("div[role=dialog] button:has-text('删除')");
  await page.waitForTimeout(2000);
  // count the TABLE ROW, not any text — the success toast also says 已删除 m216-smoke
  console.log("delete user:", (await page.locator("tr:has-text('m216-smoke')").count()) === 0 ? "YES" : "NO");
  console.log(process.exitCode ? "USERS SMOKE: FAIL" : "USERS SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
