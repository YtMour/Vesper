// tools/m210-smoke.mjs — browser-level check of the useFilePost /files fix:
// login → /files → /opt → mkdir + new-file via the UI → rows appear →
// batch delete → gone. Pre-fix every mutation 404'd (flat URL, no /files).
import { chromium } from "@playwright/test";

const BASE = "http://147.125.241.159:30081";
const shot = (p, n) => p.screenshot({ path: `D:/Github/Vesper/tools/${n}.png`, fullPage: false });

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const fail = (m) => { console.log("FAIL:", m); process.exitCode = 1; };

// login
await page.goto(`${BASE}/login`);
await page.fill("form input:not([type=password])", "admin");
await page.fill("input[type=password]", "YMadmin159");
await page.click("button[type=submit]");
await page.waitForURL(`${BASE}/`, { timeout: 10000 }).catch(() => {});
console.log("logged in:", page.url());

// files page → /opt via the editable path bar
await page.goto(`${BASE}/files`);
await page.waitForSelector("text=新建", { timeout: 10000 });
await page.click("button[title='编辑路径']");
await page.fill("input.font-mono", "/opt");
await page.keyboard.press("Enter");
await page.waitForTimeout(1500);

// mkdir through the UI
await page.click("text=新建");
await page.click("text=新建目录");
await page.waitForSelector("input[placeholder='目录名']");
await page.fill("input[placeholder='目录名']", "m210-smoke-dir");
await page.click("button:has-text('创建')");
await page.waitForTimeout(2500);
const hasDir = await page.locator("td:has-text('m210-smoke-dir')").count();
console.log("mkdir row appears:", hasDir > 0 ? "YES" : "NO");
if (hasDir === 0) fail("mkdir did not land — check toast");

// new file through the UI
await page.click("text=新建");
await page.click("text=新建文件");
await page.waitForSelector("input[placeholder='文件名']");
await page.fill("input[placeholder='文件名']", "m210-smoke.txt");
await page.click("button:has-text('创建')");
await page.waitForTimeout(2500);
const hasFile = await page.locator("td:has-text('m210-smoke.txt')").count();
console.log("write row appears:", hasFile > 0 ? "YES" : "NO");
if (hasFile === 0) fail("write did not land");
await shot(page, "m210-files-after-write");

// batch delete both
const boxes = page.locator("tbody input[type=checkbox]");
const n = await boxes.count();
for (let i = 0; i < n; i++) {
  const row = boxes.nth(i).locator("xpath=ancestor::tr");
  const txt = await row.textContent();
  if (txt.includes("m210-smoke")) await boxes.nth(i).check();
}
await page.waitForTimeout(300);
await page.click("button:has-text('删除')");
await page.waitForTimeout(4000);
const leftDir = await page.locator("td:has-text('m210-smoke-dir')").count();
const leftFile = await page.locator("td:has-text('m210-smoke.txt')").count();
console.log("batch delete cleaned:", leftDir === 0 && leftFile === 0 ? "YES" : `NO (dir=${leftDir} file=${leftFile})`);
if (leftDir + leftFile > 0) fail("batch delete left rows");
await shot(page, "m210-files-after-delete");

console.log(process.exitCode ? "SMOKE: FAIL" : "SMOKE: OK");
await browser.close();