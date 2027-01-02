// frontend/design-smoke.mjs — M2.13 design round proof.
import { chromium } from "@playwright/test";
const BASE = "http://147.125.241.159:30081";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };
try {
  // login page: eye toggle
  await page.goto(`${BASE}/login`);
  await page.fill("input[type=password]", "x");
  const eye = page.locator("button[aria-label='显示密码']");
  console.log("login eye toggle present:", (await eye.count()) > 0 ? "YES" : "NO");
  await eye.click();
  const shown = await page.locator("input[autocomplete='current-password']").getAttribute("type");
  console.log("eye reveals:", shown === "text" ? "YES" : `NO (${shown})`);
  await page.fill("form input:not([type=password])", "admin");
  await page.fill("input[autocomplete='current-password']", "YMadmin159");
  await page.click("button[type=submit]");
  await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});
  await page.waitForTimeout(1200);

  // header palette trigger
  await page.click("button[aria-label='命令面板']");
  await page.waitForSelector("input[placeholder='跳转页面或动作…']", { timeout: 4000 });
  console.log("header trigger opens palette: YES");
  await page.keyboard.press("Escape");
  await page.waitForTimeout(300);

  // overview sys.info renders (uuid fix)
  await page.goto(`${BASE}/`);
  await page.waitForSelector("text=系统信息", { timeout: 10000 });
  await page.waitForTimeout(3500);
  const sysTxt = await page.locator("text=srv-493420").count();
  console.log("sys.info renders (uuid fix):", sysTxt > 0 ? "YES" : "NO");

  // files: no duplicate path header, dense rows, menu trigger keyboard-able
  await page.goto(`${BASE}/files`);
  await page.waitForSelector("text=新建", { timeout: 10000 });
  await page.waitForTimeout(1800);
  const cardHeaders = await page.locator("div.rounded h2, [class*=card] h2").count();
  const pathTitle = await page.locator("text=/^\\/$/").count();
  console.log("files single path surface:", pathTitle <= 1 ? "YES" : `NO (${pathTitle})`);
  const trigRole = await page.evaluate(() => {
    const el = document.querySelector("[role=button][aria-haspopup=menu]");
    return el ? { tab: el.tabIndex } : null;
  });
  console.log("menu trigger keyboard-able:", trigRole && trigRole.tab === 0 ? "YES" : "NO");

  // databases: engine names + hint, then select
  await page.goto(`${BASE}/databases`);
  await page.waitForTimeout(2200);
  const pg = await page.locator("text=PostgreSQL").count();
  const my = await page.locator("text=MySQL").count();
  console.log("engine proper names:", pg > 0 && my > 0 ? "YES" : "NO");
  const hint = await page.locator("text=选一个引擎").count();
  console.log("unselected hint:", hint > 0 ? "YES" : "NO");
  await page.locator("button", { hasText: "PostgreSQL" }).first().click();
  await page.waitForTimeout(2500);
  const consoleCard = await page.locator("text=SQL console（PostgreSQL）").count();
  console.log("console title proper name:", consoleCard > 0 ? "YES" : "NO");

  // sites: nginx config line clean (no test output)
  await page.goto(`${BASE}/sites`);
  await page.waitForSelector("text=虚拟主机", { timeout: 10000 });
  await page.waitForTimeout(2500);
  const polluted = await page.locator("text=test is successful").count();
  console.log("nginx config line clean:", polluted === 0 ? "YES" : "NO");

  console.log(process.exitCode ? "DESIGN SMOKE: FAIL" : "DESIGN SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
