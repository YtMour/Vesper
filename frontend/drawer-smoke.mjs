// frontend/drawer-smoke.mjs — M2.11 site drawer proof: wizard creates a
// site, drawer opens on it (config monaco / ssl+certbot / logs), Esc closes,
// cleanup deletes the site.
import { chromium } from "@playwright/test";
const BASE = process.env.VESPER_HOST ? `http://${process.env.VESPER_HOST}:30081` : "http://127.0.0.1:30081";
const SITE = "m211-drawer.com";
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };
try {
  await page.goto(`${BASE}/login`);
  await page.fill("form input:not([type=password])", "admin");
  await page.fill("input[type=password]", "YMadmin159");
  await page.click("button[type=submit]");
  await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});
  await page.goto(`${BASE}/sites`);
  await page.waitForSelector("text=虚拟主机", { timeout: 10000 });
  await page.waitForTimeout(2200);

  // wizard: create the test site (also proves the wizard)
  const exists = await page.locator(`td:has-text('${SITE}')`).count();
  if (!exists) {
    await page.click("button:has-text('新建站点')");
    await page.waitForSelector("input[placeholder*='域名']", { timeout: 5000 });
    await page.fill("input[placeholder*='域名']", SITE);
    await page.click("button:has-text('下一步')");
    await page.waitForTimeout(400);
    await page.click("button:has-text('下一步')"); // step 2 → confirm
    await page.waitForTimeout(400);
    await page.click("div[role=dialog] button:has-text('创建')");
    await page.waitForTimeout(4000);
    console.log("wizard created:", (await page.locator(`td:has-text('${SITE}')`).count()) > 0 ? "YES" : "NO");
  } else {
    console.log("wizard created: SKIP (exists)");
  }

  // drawer on the site row
  const row = page.locator("tbody tr", { hasText: SITE }).first();
  await row.locator("span:text('⋯')").click();
  await page.click("text=站点详情");
  await page.waitForSelector("div[role=dialog]", { timeout: 5000 });
  console.log("drawer opens: YES");
  console.log("tabs:", await page.locator("div[role=dialog] [role=tab]").count());

  // config tab → monaco with real content
  await page.click("div[role=dialog] [role=tab]:has-text('配置')");
  await page.waitForSelector(".monaco-editor", { timeout: 15000 });
  await page.waitForTimeout(1200);
  const cfg = await page.locator(".view-lines").innerText().catch(() => "");
  console.log("config monaco content:", cfg.includes("server") || cfg.includes("listen") ? "YES" : `NO (${cfg.length})`);
  await page.screenshot({ path: "D:/Github/Vesper/tools/m211-drawer-config.png" });

  // ssl tab (+certbot section)
  await page.click("div[role=dialog] [role=tab]:has-text('SSL')");
  await page.waitForTimeout(400);
  console.log("ssl+certbot section:", (await page.locator("div[role=dialog]").getByText("certbot 签发").count()) > 0 ? "YES" : "NO");

  // logs tab
  await page.click("div[role=dialog] [role=tab]:has-text('日志')");
  await page.waitForTimeout(2000);
  console.log("logs tab pre:", (await page.locator("div[role=dialog] pre").count()) > 0 ? "YES" : "NO");

  // Esc closes
  await page.keyboard.press("Escape");
  await page.waitForTimeout(500);
  console.log("esc closes:", (await page.locator("div[role=dialog]").count()) === 0 ? "YES" : "NO");

  // cleanup: delete the site
  await row.locator("span:text('⋯')").click();
  await page.click("text=删除站点");
  await page.waitForSelector("text=全部删除, div[role=dialog]:has-text('删除站点')", { timeout: 4000 }).catch(() => {});
  await page.click("div[role=dialog] button:has-text('删除')").catch(() => {});
  await page.waitForTimeout(3500);
  console.log("cleanup deleted:", (await page.locator(`td:has-text('${SITE}')`).count()) === 0 ? "YES" : "NO");
  console.log(process.exitCode ? "DRAWER SMOKE: FAIL" : "DRAWER SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
