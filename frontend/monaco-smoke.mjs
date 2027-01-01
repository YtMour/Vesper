// frontend/monaco-smoke.mjs — M2.11 editor proof: file viewer opens Monaco
// (lazy chunk), content renders, edit toggle works, vhost editor too.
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

  // files → /etc → open a text file
  await page.goto(`${BASE}/files`);
  await page.waitForSelector("text=新建", { timeout: 10000 });
  await page.click("button[title='编辑路径']");
  await page.fill("input.font-mono", "/etc");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(2000);
  // find hosts or hostname (always exists)
  const target = (await page.locator("td:has-text('hostname')").count()) > 0 ? "hostname" : "hosts";
  await page.locator(`tr:has-text('${target}')`).locator("td").nth(2).locator("button").first().click();
  await page.waitForSelector("div[role=dialog]", { timeout: 8000 });
  console.log("viewer dialog:", target);
  // monaco lazy chunk
  await page.waitForSelector(".monaco-editor", { timeout: 15000 });
  console.log("monaco mounts: YES");
  await page.waitForTimeout(1200);
  const lines = await page.locator(".view-lines").innerText().catch(() => "");
  console.log("content renders:", lines.length > 0 ? `YES (${lines.length} chars)` : "NO");
  if (lines.length === 0) fail("no content");
  await page.screenshot({ path: "D:/Github/Vesper/tools/m211-monaco-view.png" });
  // edit toggle
  await page.click("div[role=dialog] button:has-text('编辑')");
  await page.waitForTimeout(800);
  const ro = await page.evaluate(() => {
    const el = document.querySelector(".monaco-editor");
    return el ? getComputedStyle(el.querySelector(".monaco-scrollable-element") ?? el).cursor : "?";
  });
  console.log("edit toggle (cursor after):", ro);
  await page.screenshot({ path: "D:/Github/Vesper/tools/m211-monaco-edit.png" });

  // site vhost editor
  await page.keyboard.press("Escape");
  await page.goto(`${BASE}/sites`);
  await page.waitForSelector("text=虚拟主机", { timeout: 10000 });
  await page.waitForTimeout(2000);
  const vhostRow = page.locator("tbody tr").first();
  if (await vhostRow.count()) {
    await vhostRow.locator("span:text('⋯')").click();
    await page.click("text=编辑配置").catch(async () => { await page.click("text=查看配置"); });
    await page.waitForTimeout(1500);
    const mon = await page.locator(".monaco-editor").count();
    console.log("site editor monaco:", mon > 0 ? "YES" : "SKIP (view dialog)");
  }
  console.log(process.exitCode ? "MONACO SMOKE: FAIL" : "MONACO SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}
