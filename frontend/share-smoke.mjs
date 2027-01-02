// frontend/share-smoke.mjs — M2.16 file share: dialog + public page.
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
  await page.goto(`${BASE}/files`);
  await page.waitForSelector("text=新建", { timeout: 10000 });
  await page.waitForTimeout(1800);

  // navigate to /var/lib/vesper (root / is read-only — files can't be
  // created there), via the name button that calls go(full)
  const goDir = async (target) => {
    // walk segment by segment from /
    for (const seg of target.split("/").filter(Boolean)) {
      await page.locator("tbody tr button", { hasText: seg }).first().click();
      await page.waitForTimeout(1400);
    }
  };
  await goDir("var");
  await goDir("lib");
  await goDir("vesper");

  // create a known file here, then share it
  const NAME = "m216-share.txt";
  await page.evaluate(() => {
    const btn = [...document.querySelectorAll("button")].find((b) => b.textContent.includes("新建"));
    btn?.click();
  });
  await page.waitForTimeout(600);
  // the 新建 button opens a menu? no — it opens the new-file dialog directly
  if ((await page.locator("input[placeholder='文件名']").count()) === 0) {
    await page.locator("div.z-40 >> text=新建文件").first().click();
  }
  await page.fill("input[placeholder='文件名']", NAME);
  await page.click("div[role=dialog] button:has-text('创建')");
  await page.waitForTimeout(2000);

  const row = page.locator("tbody tr", { hasText: NAME }).first();
  if ((await row.count()) === 0) fail("file not created");
  await row.locator("span:text('⋯')").first().click();
  await page.waitForTimeout(300);
  await page.locator("div.z-40 >> text=分享").first().click();
  await page.waitForSelector("text=创建链接", { timeout: 4000 });
  console.log("share dialog: YES");

  await page.click("button:has-text('创建链接')");
  await page.waitForTimeout(2500);
  const linkCount = await page.locator("div[role=dialog] a[target='_blank']").count();
  console.log("link created:", linkCount > 0 ? "YES" : "NO");
  if (linkCount === 0) fail("no link");
  const href = await page.locator("div[role=dialog] a[target='_blank']").first().getAttribute("href");
  console.log("href:", href);

  // open the public page in a fresh context (no cookies)
  const ctx2 = await browser.newContext();
  const p2 = await ctx2.newPage();
  await p2.goto(href);
  await p2.waitForTimeout(1800);
  const title = await p2.title();
  console.log("public page:", title.includes("Vesper") ? "YES" : title);
  await p2.screenshot({ path: "D:/Github/Vesper/tools/m216-share.png" });
  await ctx2.close();

  // revoke via dialog
  await page.locator("div[role=dialog] button[title='撤销']").first().click();
  await page.waitForTimeout(1500);
  console.log(
    "revoked:",
    (await page.locator("div[role=dialog] >> text=还没有分享链接").count()) > 0 ? "YES" : "NO",
  );
  // cleanup: close dialog, delete the file
  await page.keyboard.press("Escape");
  await page.waitForTimeout(400);
  await row.locator("span:text('⋯')").first().click();
  await page.waitForTimeout(300);
  await page.locator("div.z-40 >> text=删除").first().click();
  await page.waitForSelector("text=移入回收站, text=删除", { timeout: 4000 }).catch(() => {});
  await page.locator("div[role=dialog] button:has-text('删除'), div[role=dialog] button:has-text('移入回收站')").first().click().catch(() => {});
  await page.waitForTimeout(1500);
  console.log(process.exitCode ? "SHARE SMOKE: FAIL" : "SHARE SMOKE: OK");
} catch (e) {
  console.log("SMOKE THREW:", String(e).slice(0, 300));
  process.exitCode = 1;
} finally {
  await browser.close().catch(() => {});
}